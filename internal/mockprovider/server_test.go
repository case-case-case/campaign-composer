package mockprovider_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"campaigncomposer/internal/mockprovider"
)

const message = `{"to":"+900000000001","subject":"Konu","body":"Merhaba"}`

// quiet is a provider without random faults or delays.
func quiet() *mockprovider.Server {
	return mockprovider.New(mockprovider.Config{Limit: 100})
}

func call(h http.Handler, method, path, key, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if key != "" {
		req.Header.Set("Idempotency-Key", key)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func send(h http.Handler, ch, key, body string) *httptest.ResponseRecorder {
	return call(h, http.MethodPost, "/v1/"+ch+"/messages", key, body)
}

// serve runs the provider on a real connection, which drops and timeouts need.
// The client never reuses a connection: net/http silently sends a request with an
// Idempotency-Key again when a reused connection closes without an answer.
func serve(t *testing.T, s *mockprovider.Server) (*httptest.Server, *http.Client) {
	t.Helper()
	srv := httptest.NewServer(s)
	t.Cleanup(srv.Close)
	return srv, &http.Client{Transport: &http.Transport{DisableKeepAlives: true}}
}

func post(ctx context.Context, t *testing.T, client *http.Client, url, key string) (*http.Response, error) {
	t.Helper()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url+"/v1/sms/messages", strings.NewReader(message))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Idempotency-Key", key)
	return client.Do(req)
}

func id(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	var answer struct{ ID string }
	if err := json.Unmarshal(rec.Body.Bytes(), &answer); err != nil || answer.ID == "" {
		t.Fatalf("answer %d %q has no id: %v", rec.Code, rec.Body, err)
	}
	return answer.ID
}

func delivered(entries []mockprovider.Entry) int {
	n := 0
	for _, e := range entries {
		if e.Delivered {
			n++
		}
	}
	return n
}

func wantStatus(t *testing.T, rec *httptest.ResponseRecorder, want int) {
	t.Helper()
	if rec.Code != want {
		t.Fatalf("status = %d, want %d (%q)", rec.Code, want, rec.Body)
	}
}

func TestSameKeyDeliversOnce(t *testing.T) {
	s := quiet()
	first := send(s, "sms", "k1", message)
	second := send(s, "sms", "k1", message)
	wantStatus(t, first, http.StatusAccepted)
	wantStatus(t, second, http.StatusAccepted)
	if a, b := id(t, first), id(t, second); a != b {
		t.Errorf("ids differ: %q and %q", a, b)
	}
	log := s.Log()
	if len(log) != 2 || !log[0].Delivered || log[1].Delivered {
		t.Fatalf("log = %+v, want 2 entries with only the first delivered", log)
	}
	if log[0].Channel != "sms" || log[0].Key != "k1" || log[0].Status != 202 || log[0].At.IsZero() {
		t.Errorf("entry = %+v", log[0])
	}
}

func TestSimultaneousSameKey(t *testing.T) {
	s := quiet()
	start := make(chan struct{})
	answers := make([]*httptest.ResponseRecorder, 50)
	var wg sync.WaitGroup
	for i := range answers {
		wg.Go(func() {
			<-start
			answers[i] = send(s, "sms", "k1", message)
		})
	}
	close(start)
	wg.Wait()

	want := id(t, answers[0])
	for _, rec := range answers {
		wantStatus(t, rec, http.StatusAccepted)
		if got := id(t, rec); got != want {
			t.Errorf("id = %q, want %q", got, want)
		}
	}
	if log := s.Log(); len(log) != 50 || delivered(log) != 1 {
		t.Errorf("%d entries, %d delivered, want 50 and 1", len(log), delivered(log))
	}
}

func TestSameKeyOtherBody(t *testing.T) {
	s := quiet()
	wantStatus(t, send(s, "sms", "k1", message), http.StatusAccepted)
	wantStatus(t, send(s, "sms", "k1", `{"to":"+900000000001","body":"Baska"}`), http.StatusUnprocessableEntity)
	wantStatus(t, send(s, "email", "k1", message), http.StatusUnprocessableEntity)
	log := s.Log()
	if n := delivered(log); n != 1 {
		t.Errorf("delivered = %d, want 1", n)
	}
	for _, e := range log[1:] {
		if e.Status != http.StatusUnprocessableEntity {
			t.Errorf("entry = %+v, want status 422", e)
		}
	}
}

func TestMissingKey(t *testing.T) {
	s := quiet()
	wantStatus(t, send(s, "sms", "", message), http.StatusBadRequest)
	if n := delivered(s.Log()); n != 0 {
		t.Errorf("delivered = %d, want 0", n)
	}
}

func TestBadRequests(t *testing.T) {
	large := `{"to":"a","body":"` + strings.Repeat("x", 64<<10) + `"}`
	tests := []struct {
		name, method, path, body string
		want, entries            int
	}{
		{"not JSON", "POST", "/v1/sms/messages", "hello", 400, 1},
		{"two values", "POST", "/v1/sms/messages", message + message, 400, 1},
		{"no recipient", "POST", "/v1/sms/messages", `{"body":"x"}`, 400, 1},
		{"no text", "POST", "/v1/sms/messages", `{"to":"x"}`, 400, 1},
		{"over 64 KB", "POST", "/v1/sms/messages", large, 400, 1},
		{"no subject", "POST", "/v1/email/messages", `{"to":"x","body":"y"}`, 202, 1},
		{"other method", "GET", "/v1/sms/messages", "", 405, 1},
		{"unknown channel", "POST", "/v1/push/messages", message, 404, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := quiet()
			wantStatus(t, call(s, tt.method, tt.path, "k1", tt.body), tt.want)
			if n := len(s.Log()); n != tt.entries {
				t.Errorf("entries = %d, want %d", n, tt.entries)
			}
		})
	}
}

func TestDropAccepts(t *testing.T) {
	s := quiet()
	s.Script("sms", "drop")
	srv, client := serve(t, s)

	if resp, err := post(t.Context(), t, client, srv.URL, "k1"); err == nil {
		resp.Body.Close()
		t.Fatalf("got status %d, want a connection error", resp.StatusCode)
	}
	log := s.Log()
	if len(log) != 1 || !log[0].Delivered || log[0].Status != 0 {
		t.Fatalf("log = %+v, want one delivered entry with status 0", log)
	}

	resp, err := post(t.Context(), t, client, srv.URL, "k1")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusAccepted || delivered(s.Log()) != 1 {
		t.Errorf("status = %d, delivered = %d, want 202 and 1", resp.StatusCode, delivered(s.Log()))
	}
}

func TestSlowAcceptsAfterClientGaveUp(t *testing.T) {
	s := quiet()
	s.Script("sms", "slow:1m")
	srv := httptest.NewServer(s)
	client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}}

	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	if resp, err := post(ctx, t, client, srv.URL, "k1"); err == nil {
		resp.Body.Close()
		t.Fatalf("got status %d, want a timeout", resp.StatusCode)
	}
	if log := s.Log(); len(log) != 1 || !log[0].Delivered || log[0].Status != 202 {
		t.Errorf("log = %+v, want one delivered entry with status 202", log)
	}

	// Close waits for running handlers, so it returns only if the delay ended early.
	closed := make(chan struct{})
	go func() { srv.Close(); close(closed) }()
	select {
	case <-closed:
	case <-time.After(5 * time.Second):
		t.Fatal("the delay went on after the client left")
	}
}

func TestSlowAnswers(t *testing.T) {
	s := quiet()
	s.Script("sms", "slow:100ms")
	start := time.Now()
	wantStatus(t, send(s, "sms", "k1", message), http.StatusAccepted)
	if took := time.Since(start); took < 100*time.Millisecond {
		t.Errorf("answered after %v, want at least 100ms", took)
	}
}

func TestNormalDelay(t *testing.T) {
	s := mockprovider.New(mockprovider.Config{Limit: 100, MinDelay: 50 * time.Millisecond, MaxDelay: 60 * time.Millisecond})
	start := time.Now()
	wantStatus(t, send(s, "sms", "k1", message), http.StatusAccepted)
	if took := time.Since(start); took < 50*time.Millisecond {
		t.Errorf("answered after %v, want at least 50ms", took)
	}
}

func TestLimit(t *testing.T) {
	s := quiet()
	for i := range 100 {
		wantStatus(t, send(s, "sms", strconv.Itoa(i), message), http.StatusAccepted)
	}
	over := send(s, "sms", "100", message)
	wantStatus(t, over, http.StatusTooManyRequests)
	if got := over.Header().Get("Retry-After"); got != "1" {
		t.Errorf("Retry-After = %q, want 1", got)
	}
	// A repeated key still counts and still meets the limit.
	wantStatus(t, send(s, "sms", "0", message), http.StatusTooManyRequests)
	wantStatus(t, send(s, "email", "e", message), http.StatusAccepted)
	if n := delivered(s.Log()); n != 101 {
		t.Errorf("delivered = %d, want 101", n)
	}

	time.Sleep(1100 * time.Millisecond)
	wantStatus(t, send(s, "sms", "100", message), http.StatusAccepted)
}

// logged is an entry without its channel, with the arrival as time since a start.
type logged struct {
	At        time.Duration
	Key       string
	Status    int
	Delivered bool
}

func wantLog(t *testing.T, s *mockprovider.Server, start time.Time, want ...logged) {
	t.Helper()
	var got []logged
	for _, e := range s.Log() {
		got = append(got, logged{e.At.Sub(start), e.Key, e.Status, e.Delivered})
	}
	if !slices.Equal(got, want) {
		t.Errorf("log = %+v, want %+v", got, want)
	}
}

func TestLimitWindow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := mockprovider.New(mockprovider.Config{Limit: 1})
		start := time.Now()
		wantStatus(t, send(s, "sms", "a", message), http.StatusAccepted)
		time.Sleep(time.Second - 1)
		wantStatus(t, send(s, "sms", "b", message), http.StatusTooManyRequests)
		time.Sleep(time.Second)
		wantStatus(t, send(s, "sms", "b", message), http.StatusAccepted)
		wantLog(t, s, start,
			logged{0, "a", http.StatusAccepted, true},
			logged{time.Second - 1, "b", http.StatusTooManyRequests, false},
			logged{2*time.Second - 1, "b", http.StatusAccepted, true})
	})
}

// slowReader hands over its text only after a pause.
type slowReader struct {
	pause time.Duration
	text  *strings.Reader
}

func (r *slowReader) Read(p []byte) (int, error) {
	time.Sleep(r.pause)
	r.pause = 0
	return r.text.Read(p)
}

func TestLogHoldsArrivalTime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := quiet()
		start := time.Now()
		var wg sync.WaitGroup
		wg.Go(func() {
			body := &slowReader{300 * time.Millisecond, strings.NewReader(message)}
			req := httptest.NewRequest(http.MethodPost, "/v1/sms/messages", body)
			req.Header.Set("Idempotency-Key", "late")
			s.ServeHTTP(httptest.NewRecorder(), req)
		})
		time.Sleep(100 * time.Millisecond)
		wantStatus(t, send(s, "sms", "quick", message), http.StatusAccepted)
		wg.Wait()
		wantLog(t, s, start,
			logged{0, "late", http.StatusAccepted, true},
			logged{100 * time.Millisecond, "quick", http.StatusAccepted, true})
	})
}

// A delay after an unread body would not notice the client leaving.
func TestRefusalsAnswerAtOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := mockprovider.New(mockprovider.Config{Limit: 100, MinDelay: time.Minute, MaxDelay: time.Minute})
		start := time.Now()
		wantStatus(t, send(s, "sms", "", message), http.StatusBadRequest)
		wantStatus(t, call(s, http.MethodGet, "/v1/sms/messages", "a", ""), http.StatusMethodNotAllowed)
		wantStatus(t, send(s, "sms", "a", strings.Repeat("x", 64<<10+1)), http.StatusBadRequest)
		wantStatus(t, send(s, "sms", "a", "hello"), http.StatusBadRequest)
		if took := time.Since(start); took != 0 {
			t.Errorf("the refusals took %v, want no delay", took)
		}
	})
}

func TestDefaultConfig(t *testing.T) {
	want := mockprovider.Config{
		MinDelay: 20 * time.Millisecond, MaxDelay: 150 * time.Millisecond,
		SlowRate: 0.01, ErrorRate: 0.03, ThrottleRate: 0.005, DropRate: 0.01,
		Limit: 100, Seed: 1,
	}
	if got := mockprovider.DefaultConfig(); got != want {
		t.Errorf("DefaultConfig() = %+v, want %+v", got, want)
	}
}

func TestRandomSlowRange(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := mockprovider.New(mockprovider.Config{Limit: 1000, SlowRate: 1, Seed: 1})
		shortest, longest := time.Hour, time.Duration(0)
		for i := range 200 {
			start := time.Now()
			send(s, "sms", strconv.Itoa(i), message)
			took := time.Since(start)
			shortest, longest = min(shortest, took), max(longest, took)
		}
		if shortest < time.Second || shortest > 1100*time.Millisecond ||
			longest < 2900*time.Millisecond || longest > 3*time.Second {
			t.Errorf("delays from %v to %v, want the whole of 1s to 3s", shortest, longest)
		}
	})
}

func TestLimitCountsEveryArrival(t *testing.T) {
	s := mockprovider.New(mockprovider.Config{Limit: 2})
	wantStatus(t, send(s, "sms", "", message), http.StatusBadRequest)
	s.Script("sms", "500")
	wantStatus(t, send(s, "sms", "a", message), http.StatusInternalServerError)
	wantStatus(t, send(s, "sms", "b", message), http.StatusTooManyRequests)
}

func TestScriptDecidesOverLimit(t *testing.T) {
	s := mockprovider.New(mockprovider.Config{Limit: 1})
	s.Script("sms", "ok", "ok")
	wantStatus(t, send(s, "sms", "a", message), http.StatusAccepted)
	wantStatus(t, send(s, "sms", "b", message), http.StatusAccepted)
	wantStatus(t, send(s, "sms", "c", message), http.StatusTooManyRequests)
}

func TestScriptedRefusalsAcceptNothing(t *testing.T) {
	for fault, want := range map[string]int{
		"500": 500, "400": 400, "429:1": 429, "429date:1": 429, "429none": 429, "429bad": 429,
	} {
		t.Run(fault, func(t *testing.T) {
			s := quiet()
			s.Script("sms", fault)
			wantStatus(t, send(s, "sms", "k1", message), want)
			if log := s.Log(); log[0].Delivered || log[0].Status != want {
				t.Errorf("entry = %+v", log[0])
			}
			// The script is used up and the key is still new.
			wantStatus(t, send(s, "sms", "k1", message), http.StatusAccepted)
			if n := delivered(s.Log()); n != 1 {
				t.Errorf("delivered = %d, want 1", n)
			}
		})
	}
}

func TestInvalidRequestKeepsScript(t *testing.T) {
	s := quiet()
	s.Script("sms", "500")
	wantStatus(t, send(s, "sms", "", message), http.StatusBadRequest)
	wantStatus(t, send(s, "email", "a", message), http.StatusAccepted)
	wantStatus(t, send(s, "sms", "b", message), http.StatusInternalServerError)
}

func TestRetryAfterFormats(t *testing.T) {
	s := quiet()
	s.Script("sms", "429:2", "429date:2", "429none", "429bad")

	if got := send(s, "sms", "a", message).Header().Get("Retry-After"); got != "2" {
		t.Errorf("429:2 gave %q", got)
	}

	before := time.Now()
	h := send(s, "sms", "b", message).Header()
	until, err := http.ParseTime(h.Get("Retry-After"))
	if err != nil {
		t.Fatalf("429date:2 gave %q: %v", h.Get("Retry-After"), err)
	}
	date, err := http.ParseTime(h.Get("Date"))
	if err != nil {
		t.Fatalf("Date = %q: %v", h.Get("Date"), err)
	}
	// Whole seconds must never bring the sender back early, by either clock.
	if until.Before(before.Add(2*time.Second)) || until.Sub(date) < 2*time.Second {
		t.Errorf("Retry-After %v is too early for Date %v, asked at %v", until, date, before)
	}

	if got := send(s, "sms", "c", message).Header().Values("Retry-After"); len(got) != 0 {
		t.Errorf("429none gave %q", got)
	}
	bad := send(s, "sms", "d", message).Header().Get("Retry-After")
	if _, err := strconv.Atoi(bad); bad == "" || err == nil {
		t.Errorf("429bad gave %q", bad)
	}
	if _, err := http.ParseTime(bad); err == nil {
		t.Errorf("429bad gave a date: %q", bad)
	}
}

func TestRandomServerErrors(t *testing.T) {
	s := mockprovider.New(mockprovider.Config{Limit: 100, ErrorRate: 1, Seed: 1})
	seen := map[int]bool{}
	for range 40 {
		seen[send(s, "sms", "k1", message).Code] = true
	}
	if len(seen) != 2 || !seen[500] || !seen[503] {
		t.Errorf("statuses = %v, want 500 and 503", seen)
	}
	if n := delivered(s.Log()); n != 0 {
		t.Errorf("delivered = %d, want 0", n)
	}
}

func TestRandomThrottleAlternatesFormats(t *testing.T) {
	s := mockprovider.New(mockprovider.Config{Limit: 100, ThrottleRate: 1, Seed: 1})
	for i := range 10 {
		rec := send(s, "sms", "k1", message)
		wantStatus(t, rec, http.StatusTooManyRequests)
		after := rec.Header().Get("Retry-After")
		seconds, err := strconv.Atoi(after)
		if i%2 == 0 {
			if err != nil || seconds < 1 || seconds > 3 {
				t.Errorf("answer %d: Retry-After = %q, want 1 to 3 seconds", i, after)
			}
		} else if _, err := http.ParseTime(after); err != nil {
			t.Errorf("answer %d: Retry-After = %q, want a date", i, after)
		}
	}
	if n := delivered(s.Log()); n != 0 {
		t.Errorf("delivered = %d, want 0", n)
	}
}

func TestRandomDropAccepts(t *testing.T) {
	s := mockprovider.New(mockprovider.Config{Limit: 100, DropRate: 1})
	srv, client := serve(t, s)
	if resp, err := post(t.Context(), t, client, srv.URL, "k1"); err == nil {
		resp.Body.Close()
		t.Fatalf("got status %d, want a connection error", resp.StatusCode)
	}
	if log := s.Log(); len(log) != 1 || !log[0].Delivered || log[0].Status != 0 {
		t.Errorf("log = %+v", log)
	}
}

func TestRandomSlowAccepts(t *testing.T) {
	s := mockprovider.New(mockprovider.Config{Limit: 100, SlowRate: 1})
	srv, client := serve(t, s)
	ctx, cancel := context.WithTimeout(t.Context(), 500*time.Millisecond)
	defer cancel()
	if resp, err := post(ctx, t, client, srv.URL, "k1"); err == nil {
		resp.Body.Close()
		t.Fatalf("answered %d within 500ms, want 1 to 3 seconds", resp.StatusCode)
	}
	if n := delivered(s.Log()); n != 1 {
		t.Errorf("delivered = %d, want 1", n)
	}
}

func TestRatesShareOneDraw(t *testing.T) {
	// Separate draws would leave about a quarter of the requests without a fault.
	s := mockprovider.New(mockprovider.Config{Limit: 1000, ErrorRate: 0.5, ThrottleRate: 0.5, Seed: 1})
	for i := range 100 {
		if code := send(s, "sms", strconv.Itoa(i), message).Code; code == http.StatusAccepted {
			t.Fatalf("request %d was accepted", i)
		}
	}
}

func TestLogEndpoint(t *testing.T) {
	s := quiet()
	if got := strings.TrimSpace(call(s, "GET", "/v1/log", "", "").Body.String()); got != "[]" {
		t.Errorf("empty log = %q, want []", got)
	}
	send(s, "sms", "k1", message)
	rec := call(s, "GET", "/v1/log", "", "")
	wantStatus(t, rec, http.StatusOK)
	var entries []mockprovider.Entry
	if err := json.Unmarshal(rec.Body.Bytes(), &entries); err != nil || len(entries) != 1 || !entries[0].Delivered {
		t.Fatalf("log = %q: %v", rec.Body, err)
	}
	for _, secret := range []string{"+900000000001", "Merhaba", "Konu"} {
		if strings.Contains(rec.Body.String(), secret) {
			t.Errorf("log holds %q", secret)
		}
	}
}

func TestControlFaults(t *testing.T) {
	s := quiet()
	put := func(body string) *httptest.ResponseRecorder {
		return call(s, http.MethodPut, "/control/faults", "", body)
	}
	wantStatus(t, put(`{"channel":"sms","faults":["500","500"]}`), http.StatusNoContent)
	// A new script replaces the old one.
	wantStatus(t, put(`{"channel":"sms","faults":["400"]}`), http.StatusNoContent)

	for name, body := range map[string]string{
		"not JSON":          `nope`,
		"unknown fault":     `{"channel":"sms","faults":["ok","boom"]}`,
		"zero duration":     `{"channel":"sms","faults":["slow:0s"]}`,
		"bad duration":      `{"channel":"sms","faults":["slow:fast"]}`,
		"negative duration": `{"channel":"sms","faults":["slow:-1s"]}`,
		"bad seconds":       `{"channel":"sms","faults":["429:x"]}`,
		"negative seconds":  `{"channel":"sms","faults":["429date:-1"]}`,
		"extra argument":    `{"channel":"sms","faults":["500:1"]}`,
		"unknown channel":   `{"channel":"push","faults":["ok"]}`,
		"no faults":         `{"channel":"sms"}`,
		"misspelled field":  `{"channel":"sms","fault":["ok"]}`,
		"two values":        `{"channel":"sms","faults":[]}{}`,
	} {
		t.Run(name, func(t *testing.T) {
			wantStatus(t, put(body), http.StatusBadRequest)
		})
	}

	wantStatus(t, send(s, "sms", "a", message), http.StatusBadRequest)
	wantStatus(t, send(s, "sms", "a", message), http.StatusAccepted)
}

func TestScriptPanicsOnMistakes(t *testing.T) {
	for _, tt := range [][2]string{{"sms", "boom"}, {"push", "ok"}} {
		t.Run(tt[0]+" "+tt[1], func(t *testing.T) {
			defer func() {
				if recover() == nil {
					t.Error("no panic")
				}
			}()
			quiet().Script(tt[0], tt[1])
		})
	}
}

func TestHealthz(t *testing.T) {
	rec := call(quiet(), "GET", "/healthz", "", "")
	wantStatus(t, rec, http.StatusOK)
}
