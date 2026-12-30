package main

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"campaigncomposer/internal/channel"
	"campaigncomposer/internal/httpapi"
	"campaigncomposer/internal/llm"
	"campaigncomposer/internal/testdb"
)

const patience = time.Minute

// A stream that never ends fails its test after a while.
var client = &http.Client{Timeout: patience}

// running is a server as main starts it, with other limits.
type running struct {
	address string
	stop    context.CancelFunc
	ended   chan error
}

func start(t *testing.T, l limits, handler func(stopping context.Context) http.Handler) running {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(context.Background())
	t.Cleanup(stop)
	r := running{listener.Addr().String(), stop, make(chan error, 1)}
	go func() { r.ended <- serve(ctx, listener, handler(ctx), l) }()
	return r
}

func (r running) dial(t *testing.T, request string) net.Conn {
	t.Helper()
	conn, err := net.Dial("tcp", r.address)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	_ = conn.SetDeadline(time.Now().Add(patience))
	if _, err := io.WriteString(conn, strings.ReplaceAll(request, "\n", "\r\n")); err != nil {
		t.Fatal(err)
	}
	return conn
}

func api(pool *pgxpool.Pool, model llm.Client) func(context.Context) http.Handler {
	return func(stopping context.Context) http.Handler {
		return httpapi.New(httpapi.Deps{Pool: pool, LLM: model, Stopping: stopping})
	}
}

const unfinished = "POST /api/campaigns HTTP/1.1\nHost: localhost\nContent-Type: application/json\nContent-Length: 100\n\n{"

// Claim: a body that never arrives is given up, whether a handler waits for it or
// not.
func TestBodyThatNeverArrives(t *testing.T) {
	r := start(t, limits{read: 200 * time.Millisecond, write: patience, shutdown: patience}, api(testdb.New(t), &llm.Mock{}))
	for _, request := range []string{unfinished, strings.Replace(unfinished, "/api/campaigns", "/api/nothing", 1)} {
		answer, err := io.ReadAll(r.dial(t, request)) // ends when the server closes the connection
		if err != nil || !strings.HasPrefix(string(answer), "HTTP/1.1 40") {
			t.Errorf("answered %q, %v", answer, err)
		}
	}
}

// Claim: a browser that doesn't read an ordinary answer is given up.
func TestAnswerThatNobodyReads(t *testing.T) {
	written := make(chan error, 1)
	r := start(t, limits{read: patience, write: 200 * time.Millisecond, shutdown: patience}, func(context.Context) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, err := w.Write(make([]byte, 64<<20)) // more than any buffer takes
			written <- err
		})
	})
	r.dial(t, "GET / HTTP/1.1\nHost: localhost\n\n")
	select {
	case err := <-written:
		if err == nil {
			t.Error("everything went into a buffer, so nothing was tested")
		}
	case <-time.After(patience):
		t.Error("the handler still waits")
	}
}

// Claim: a browser can use its connection again after a pause that is longer than
// the limit for reading a request.
func TestConnectionStaysOpenBetweenRequests(t *testing.T) {
	if defaultLimits.idle != time.Minute {
		t.Errorf("the default is %s, want 1m", defaultLimits.idle)
	}
	const read = 500 * time.Millisecond
	r := start(t, limits{read: read, write: patience, idle: patience, shutdown: patience}, func(context.Context) http.Handler {
		return http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})
	})
	const request = "GET / HTTP/1.1\r\nHost: localhost\r\n\r\n"
	conn := r.dial(t, "")
	answers := bufio.NewReader(conn)
	for range 2 {
		if _, err := io.WriteString(conn, request); err != nil {
			t.Fatal(err)
		}
		if _, err := http.ReadResponse(answers, nil); err != nil {
			t.Fatal(err)
		}
		time.Sleep(2 * read)
	}
}

// slow is a model that thinks for longer than the limits of the server.
type slow struct{ llm.Mock }

// The limits are a fifth of it. An ordinary answer has to fit into them, also on a
// busy machine.
const thinking = 3 * time.Second

func (s *slow) ProposeSegment(ctx context.Context, r llm.SegmentRequest) ([]byte, error) {
	select {
	case <-time.After(thinking):
		return s.Mock.ProposeSegment(ctx, r)
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// Claim: the limits are for one body and one answer. A stream lasts as long as it
// takes.
func TestStreamsOutliveTheLimits(t *testing.T) {
	pool := testdb.New(t)
	r := start(t, limits{read: thinking / 5, write: thinking / 5, shutdown: patience}, api(pool, &slow{}))
	post := func(path, body string) string {
		t.Helper()
		res, err := client.Post("http://"+r.address+path, "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		answer, err := io.ReadAll(res.Body)
		if err != nil {
			t.Errorf("%s: %v after %q", path, err, answer)
		}
		return string(answer)
	}
	_, rest, _ := strings.Cut(post("/api/campaigns", `{"brief":"Ankara'daki müşterilere indirim"}`), `"id":"`)
	id, _, _ := strings.Cut(rest, `"`)
	if got := post("/api/campaigns/"+id+"/generate", `{"revision":1,"part":"all"}`); !strings.Contains(got, "event: content_final") {
		t.Errorf("generated %q", got)
	}

	// A GET has no body, which Go treats in another way.
	sending := testdb.Campaign(t, pool, channel.SMS, 1)
	res, err := client.Get("http://" + r.address + "/api/campaigns/" + sending + "/events")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	timer := time.AfterFunc(thinking, func() {
		_, _ = pool.Exec(context.Background(), `UPDATE messages SET state = 'sent'`)
	})
	defer timer.Stop()
	if got, err := io.ReadAll(res.Body); err != nil || !strings.Contains(string(got), `"completed":true`) {
		t.Errorf("watched %q, %v", got, err)
	}
}

// Claim: a client that is stuck delays the shutdown, but doesn't make it fail.
func TestShutdownWithAStuckClient(t *testing.T) {
	r := start(t, limits{read: patience, write: patience, shutdown: 300 * time.Millisecond}, api(testdb.New(t), &llm.Mock{}))
	r.dial(t, unfinished)
	time.Sleep(100 * time.Millisecond) // until the handler reads
	r.stop()
	select {
	case err := <-r.ended:
		if err != nil {
			t.Errorf("serve returned %v", err)
		}
	case <-time.After(patience):
		t.Fatal("the server is still running")
	}
}

func TestAllowedHosts(t *testing.T) {
	for value, want := range map[string][]string{
		"": nil, " , ": nil, "api": {"api"}, " API , My.Example,": {"api", "my.example"}, "192.168.1.5": {"192.168.1.5"},
	} {
		got, err := allowedHosts(value)
		if err != nil || !slices.Equal(got, want) {
			t.Errorf("%q: %q, %v, want %q", value, got, err, want)
		}
	}
	for _, value := range []string{"http://api", "api:8080", "*", "*.example", "api/", "api web", "api,web:1", "[::1]"} {
		if got, err := allowedHosts(value); err == nil || !strings.Contains(fmt.Sprint(err), "ALLOWED_HOSTS") {
			t.Errorf("%q: %q, %v, want an error that names the variable", value, got, err)
		}
	}
}
