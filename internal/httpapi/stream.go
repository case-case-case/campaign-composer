package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"time"
)

// stream sends server-sent events. ctx ends when the browser leaves, when a write
// fails and when the server shuts down.
type stream struct {
	ctx     context.Context
	cancel  context.CancelFunc
	r       *http.Request
	w       http.ResponseWriter
	control *http.ResponseController
	limit   time.Duration

	forget func() bool // stops waiting for the shutdown
	mu     sync.Mutex  // one write at a time
	pings  sync.WaitGroup
}

// openStream sends the headers and a first comment, so that the browser knows at
// once that it is connected. The caller has to defer close right after it.
func (a *api) openStream(w http.ResponseWriter, r *http.Request) *stream {
	ctx, cancel := context.WithCancel(r.Context())
	s := &stream{ctx: ctx, cancel: cancel, r: r, w: w, control: http.NewResponseController(w), limit: a.writeLimit,
		forget: context.AfterFunc(a.Stopping, cancel)}
	writeStreamHeader(w)
	_ = s.comment() // a failure has cancelled ctx
	s.pings.Go(func() {
		ticker := time.NewTicker(a.ping)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				_ = s.comment()
			case <-ctx.Done():
				return
			}
		}
	})
	return s
}

func writeStreamHeader(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
}

// close ends the stream. If the handler has panicked, the browser gets an error
// event, because it is too late for a status. That works only if close itself is
// deferred: recover does nothing in a function that a deferred one calls.
func (s *stream) close() {
	if recover() != nil {
		logPanic(s.r)
		e := internalError()
		_ = s.send("error", map[string]string{"code": e.Code, "message": e.Message})
	}
	s.forget()
	s.cancel()
	s.pings.Wait() // nobody may write after the handler has returned
}

// send writes one event. The JSON has no line breaks in it, so it is one line.
func (s *stream) send(name string, data any) error {
	line, err := json.Marshal(data)
	if err != nil {
		return fmt.Errorf("encode %s event: %w", name, err)
	}
	return s.write("event: " + name + "\ndata: " + string(line) + "\n\n")
}

// comment writes a line that the browser ignores.
func (s *stream) comment() error { return s.write(":\n\n") }

// write waits for the browser for a limited time only. After a failure the rest
// of the stream would be unreadable, so nothing more is written.
func (s *stream) write(text string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.ctx.Err(); err != nil {
		return err
	}
	err := s.control.SetWriteDeadline(time.Now().Add(s.limit))
	if err == nil {
		_, err = s.w.Write([]byte(text))
	}
	if err == nil {
		err = s.control.Flush()
	}
	if err == nil {
		// The limit is for this write, not for the pause after it.
		err = s.control.SetWriteDeadline(time.Time{})
	}
	if err != nil {
		s.cancel()
		return fmt.Errorf("write to the browser: %w", err)
	}
	return nil
}
