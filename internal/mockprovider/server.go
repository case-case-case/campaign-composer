// Package mockprovider stands in for an external SMS and email service. It keeps
// everything in memory and can be told to fail.
package mockprovider

import (
	cryptorand "crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"slices"
	"sync"
	"time"

	"campaigncomposer/internal/channel"
)

const maxBody = 64 << 10

// Server is the provider. It is safe for use by many clients at once.
type Server struct {
	config Config
	mux    *http.ServeMux

	mu       sync.Mutex
	rng      *rand.Rand
	arrivals map[string][]time.Time // per channel, the last second only
	scripts  map[string][]fault
	// Accepted keys are never removed while the process runs: forgetting one
	// would remove the duplicate protection.
	accepted         map[string]message
	entries          []Entry
	throttleWithDate bool
}

// message is what is remembered about an accepted key.
type message struct {
	id      string
	channel string
	body    [sha256.Size]byte
}

// outcome is how to answer one request.
type outcome struct {
	fault
	id    string
	delay time.Duration
}

// New returns a provider that has seen no requests.
func New(config Config) *Server {
	s := &Server{
		config:   config,
		mux:      http.NewServeMux(),
		rng:      rand.New(rand.NewPCG(config.Seed, config.Seed)),
		arrivals: map[string][]time.Time{},
		scripts:  map[string][]fault{},
		accepted: map[string]message{},
	}
	// No method in the pattern: a request with a wrong one still counts as arrived.
	s.mux.HandleFunc("/v1/{channel}/messages", s.handleMessage)
	s.mux.HandleFunc("GET /v1/log", s.handleLog)
	s.mux.HandleFunc("PUT /control/faults", s.handleFaults)
	s.mux.HandleFunc("GET /healthz", func(http.ResponseWriter, *http.Request) {})
	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mux.ServeHTTP(w, r)
}

// Script replaces the faults of a channel. Each is used by one valid request, in
// order. A name it doesn't know is a mistake in a test, so it panics.
func (s *Server) Script(ch string, faults ...string) {
	if err := s.script(ch, faults); err != nil {
		panic(err)
	}
}

func (s *Server) script(ch string, names []string) error {
	if !known(ch) {
		return fmt.Errorf("unknown channel %q", ch)
	}
	faults := make([]fault, len(names))
	for i, name := range names {
		f, err := parseFault(name)
		if err != nil {
			return err
		}
		faults[i] = f
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.scripts[ch] = faults
	return nil
}

func known(ch string) bool {
	return slices.Contains(channel.All, channel.Channel(ch))
}

// arrive counts a request and says whether it is over the limit of its channel.
func (s *Server) arrive(ch string) (at time.Time, over bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	at = time.Now()
	recent := s.arrivals[ch]
	for len(recent) > 0 && at.Sub(recent[0]) >= time.Second {
		recent = recent[1:]
	}
	s.arrivals[ch] = append(recent, at)
	return at, len(s.arrivals[ch]) > s.config.Limit
}

func (s *Server) handleMessage(w http.ResponseWriter, r *http.Request) {
	ch := r.PathValue("channel")
	if !known(ch) {
		http.NotFound(w, r)
		return
	}
	at, over := s.arrive(ch)
	entry := Entry{At: at, Channel: ch, Key: r.Header.Get("Idempotency-Key")}

	body, status, err := readMessage(w, r)
	if err != nil {
		entry.Status = status
		s.mu.Lock()
		s.record(entry)
		s.mu.Unlock()
		// No delay: with the body unread, it would not end when the client leaves.
		http.Error(w, err.Error(), status)
		return
	}

	out := s.decide(entry, over, sha256.Sum256(body))
	wait(r, out.delay)
	switch {
	case out.drop:
		drop(w)
	case out.status == http.StatusAccepted:
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(out.status)
		// A write that fails means the client left; the message stays accepted.
		_ = json.NewEncoder(w).Encode(map[string]string{"id": out.id})
	default:
		setRetryAfter(w.Header(), out.after, out.seconds)
		http.Error(w, http.StatusText(out.status), out.status)
	}
}

// readMessage checks the request and returns its body, or the status to refuse it with.
func readMessage(w http.ResponseWriter, r *http.Request) ([]byte, int, error) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		return nil, http.StatusMethodNotAllowed, errors.New("use POST")
	}
	if r.Header.Get("Idempotency-Key") == "" {
		return nil, http.StatusBadRequest, errors.New("Idempotency-Key is required")
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
	if err != nil {
		return nil, http.StatusBadRequest, errors.New("body can't be read or is over 64 KB")
	}
	var fields struct{ To, Subject, Body string }
	if err := json.Unmarshal(body, &fields); err != nil || fields.To == "" || fields.Body == "" {
		return nil, http.StatusBadRequest, errors.New(`body must be JSON with "to" and "body"`)
	}
	return body, 0, nil
}

// decide picks the outcome of a valid request, accepts its key and logs it, all
// under one lock. So the log is complete before the client can notice anything,
// and simultaneous requests with one key make one delivery.
func (s *Server) decide(entry Entry, over bool, body [sha256.Size]byte) outcome {
	s.mu.Lock()
	defer s.mu.Unlock()

	var f fault
	switch script := s.scripts[entry.Channel]; {
	case len(script) > 0:
		f, s.scripts[entry.Channel] = script[0], script[1:]
	case over:
		f = fault{status: http.StatusTooManyRequests, after: retrySeconds, seconds: 1}
	default:
		f = s.randomFault()
	}

	out := outcome{fault: f, delay: f.slow}
	if out.delay == 0 {
		out.delay = s.normalDelay()
	}
	if out.status == 0 {
		previous, seen := s.accepted[entry.Key]
		switch {
		case !seen:
			previous = message{id: cryptorand.Text(), channel: entry.Channel, body: body}
			s.accepted[entry.Key] = previous
			entry.Delivered = true
			out.status, out.id = http.StatusAccepted, previous.id
		case previous.channel == entry.Channel && previous.body == body:
			out.status, out.id = http.StatusAccepted, previous.id
		default:
			out.status = http.StatusUnprocessableEntity
		}
	}
	if !out.drop {
		entry.Status = out.status
	}
	s.record(entry)
	return out
}

// wait ends early when the client goes away. The request is then aborted, because
// returning from the handler would answer 200.
func wait(r *http.Request, delay time.Duration) {
	if delay <= 0 {
		return
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-timer.C:
	case <-r.Context().Done():
		panic(http.ErrAbortHandler)
	}
}

// drop closes the connection without an answer.
func drop(w http.ResponseWriter) {
	conn, _, err := http.NewResponseController(w).Hijack()
	if err != nil {
		// This connection can't be taken over; aborting closes it too.
		panic(http.ErrAbortHandler)
	}
	_ = conn.Close()
}

func (s *Server) handleLog(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(s.Log())
}

func (s *Server) handleFaults(w http.ResponseWriter, r *http.Request) {
	var request struct {
		Channel string   `json:"channel"`
		Faults  []string `json:"faults"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody))
	// A misspelled field must not silently empty a script.
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&request); err != nil || request.Faults == nil || decoder.Decode(&struct{}{}) != io.EOF {
		http.Error(w, `body must be {"channel": "...", "faults": [...]}`, http.StatusBadRequest)
		return
	}
	if err := s.script(request.Channel, request.Faults); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
