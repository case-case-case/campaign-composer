package httpapi_test

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"campaigncomposer/internal/channel"
	"campaigncomposer/internal/httpapi"
	"campaigncomposer/internal/llm"
	"campaigncomposer/internal/testdb"
)

// talker writes text until nobody takes it any more.
type talker struct {
	llm.Mock
	pieces  atomic.Int32
	stopped chan struct{}
}

// maxPieces is as much as one answer may have, at one byte each. The events around
// them make that about 4 MB, far more than the buffers take. On macOS those are
// larger than the test asks for.
const maxPieces = llm.MaxOutput

func (m *talker) WriteMessages(ctx context.Context, _ llm.MessagesRequest, onText func(field, text string)) ([]byte, error) {
	defer close(m.stopped)
	for ctx.Err() == nil && m.pieces.Load() < maxPieces {
		onText("email_body", "x")
		m.pieces.Add(1)
	}
	return nil, ctx.Err()
}

// smallBuffers makes a write wait as soon as the other side stops reading.
type smallBuffers struct{ net.Listener }

func (l smallBuffers) Accept() (net.Conn, error) {
	conn, err := l.Listener.Accept()
	if err == nil {
		err = conn.(*net.TCPConn).SetWriteBuffer(4096)
	}
	return conn, err
}

// Claim: a browser that keeps the connection open but doesn't read any more
// can't keep the model busy.
func TestBrowserThatStopsReading(t *testing.T) {
	const writeLimit = 300 * time.Millisecond
	pool := testdb.New(t)
	model := &talker{stopped: make(chan struct{})}
	server := httptest.NewUnstartedServer(httpapi.NewWithTimes(httpapi.Deps{Pool: pool, LLM: model}, time.Minute, writeLimit))
	server.Listener = smallBuffers{server.Listener}
	server.Start()
	t.Cleanup(server.Close)
	a := &app{t: t, pool: pool, url: server.URL}
	id := a.create("Ankara'ya indirim").Campaign.ID

	dialer := net.Dialer{Control: func(_, _ string, raw syscall.RawConn) (err error) {
		if e := raw.Control(func(fd uintptr) {
			err = syscall.SetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_RCVBUF, 4096)
		}); e != nil {
			return e
		}
		return err
	}}
	conn, err := dialer.Dial("tcp", server.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	body := `{"revision":1,"part":"all"}`
	if _, err := conn.Write([]byte("POST /api/campaigns/" + id + "/generate HTTP/1.1\r\nHost: localhost\r\nContent-Type: application/json\r\n" +
		"Content-Length: 27\r\n\r\n" + body)); err != nil {
		t.Fatal(err)
	}
	// Nothing is read from conn, and it stays open until the end of the test.
	wait(t, "the model to stop", model.stopped)
	if n := model.pieces.Load(); n >= maxPieces {
		t.Fatalf("all %d pieces went into the buffers, so nothing was tested", n)
	}
}

// Claim: an open stream doesn't hold up the shutdown, and ends properly.
func TestShutdownEndsGeneration(t *testing.T) {
	const writeLimit = 50 * time.Millisecond
	pool := testdb.New(t)
	stopping, stop := context.WithCancel(ctx)
	defer stop()
	model := newSlowModel()
	defer model.release()
	server := httptest.NewServer(httpapi.NewWithTimes(httpapi.Deps{Pool: pool, LLM: model, Stopping: stopping}, time.Hour, writeLimit))
	t.Cleanup(server.Close)
	a := &app{t: t, pool: pool, url: server.URL}
	// The first comment comes at once: the next one would take an hour.
	stream := newEvents(t, a.generate(a.create("Ankara'ya indirim").Campaign.ID, 1, "all").Body)
	stream.next()
	wait(t, "the model to be called", model.started)
	time.Sleep(2 * writeLimit) // the limit is for one write, not for the time between two

	stop()
	shutDown(t, server.Config)
	wait(t, "the model to stop", model.stopped)
	if list := stream.rest(); len(list) != 0 {
		t.Errorf("events %v", list)
	}
}

// Claim: the same for somebody who watches a campaign.
func TestShutdownEndsTracking(t *testing.T) {
	pool := testdb.New(t)
	stopping, stop := context.WithCancel(ctx)
	defer stop()
	server := httptest.NewServer(httpapi.New(httpapi.Deps{Pool: pool, LLM: &llm.Mock{}, Stopping: stopping}))
	t.Cleanup(server.Close)
	a := &app{t: t, pool: pool, url: server.URL}
	id := testdb.Campaign(t, pool, channel.SMS, 1)
	stream := newEvents(t, a.request("GET", "/api/campaigns/"+id+"/events", "").Body)
	stream.next()
	stream.next()
	stop()
	shutDown(t, server.Config)
	for _, e := range stream.rest() { // one may have been on its way
		if readTotals(t, e).Completed {
			t.Error("the campaign isn't completed")
		}
	}
}

func shutDown(t *testing.T, server *http.Server) {
	t.Helper()
	limited, cancel := context.WithTimeout(ctx, 5*time.Second) // as in cmd/api
	defer cancel()
	if err := server.Shutdown(limited); err != nil {
		t.Fatalf("shut down: %v", err)
	}
}
