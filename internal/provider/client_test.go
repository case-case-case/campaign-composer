package provider_test

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"campaigncomposer/internal/mockprovider"
	"campaigncomposer/internal/provider"
)

var sms = provider.Request{ID: "message-1", Channel: "sms", Recipient: "+900000000001", Body: "Merhaba Deniz"}

// generous is a request timeout that no healthy local request reaches.
const generous = 5 * time.Second

func serve(t *testing.T, h http.Handler) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return srv
}

// mock is a provider without random faults or delays.
func mock(t *testing.T) (*mockprovider.Server, string) {
	t.Helper()
	s := mockprovider.New(mockprovider.Config{Limit: 1000})
	return s, serve(t, s).URL
}

func send(url string, req provider.Request) provider.Result {
	return provider.New(url, generous).Send(context.Background(), req)
}

// closedPort is an address where nothing listens.
func closedPort(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	return "http://" + l.Addr().String()
}

// answer writes a fixed answer after reading the request.
func answer(status int, header http.Header, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		for name, values := range header {
			w.Header()[name] = values
		}
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}
}

func TestOutcomes(t *testing.T) {
	tests := []struct {
		fault   string
		timeout time.Duration
		want    provider.Result
	}{
		{"ok", generous, provider.Result{Outcome: provider.Accepted}},
		{"429:2", generous, provider.Result{Outcome: provider.Throttled, RetryAfter: 2 * time.Second, HasRetryAfter: true, Reason: "http_429"}},
		{"429none", generous, provider.Result{Outcome: provider.Throttled, Reason: "http_429"}},
		{"429bad", generous, provider.Result{Outcome: provider.Throttled, Reason: "http_429"}},
		{"400", generous, provider.Result{Outcome: provider.Refused, Reason: "http_400"}},
		{"500", generous, provider.Result{Outcome: provider.Uncertain, Reason: "http_500"}},
		{"drop", generous, provider.Result{Outcome: provider.Uncertain, Reason: "connection_lost"}},
		{"slow:5s", 300 * time.Millisecond, provider.Result{Outcome: provider.Uncertain, Reason: "timeout"}},
	}
	for _, tt := range tests {
		t.Run(tt.fault, func(t *testing.T) {
			s, url := mock(t)
			s.Script("sms", tt.fault)
			got := provider.New(url, tt.timeout).Send(context.Background(), sms)
			if accepted := got.Outcome == provider.Accepted; accepted != (got.ProviderID != "") {
				t.Errorf("ProviderID = %q with outcome %d", got.ProviderID, got.Outcome)
			}
			got.ProviderID = ""
			if got != tt.want {
				t.Errorf("Send = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestStatusesOutsideTheMock(t *testing.T) {
	tests := []struct {
		status  int
		body    string
		outcome provider.Outcome
		id      string
		reason  string
	}{
		{200, `{"id":"abc"}`, provider.Accepted, "abc", ""},
		{202, ``, provider.Accepted, "", ""},
		{202, `{}`, provider.Accepted, "", ""},
		{202, `{"id":"abc`, provider.Accepted, "", ""},
		{202, `{"id":7}`, provider.Accepted, "", ""},
		{202, `{"id":"` + strings.Repeat("a", 64<<10) + `"}`, provider.Accepted, "", ""},
		{204, ``, provider.Accepted, "", ""},
		{401, `{"id":"abc"}`, provider.Refused, "", "http_401"},
		{422, ``, provider.Refused, "", "http_422"},
		{503, ``, provider.Uncertain, "", "http_503"},
		{304, ``, provider.Uncertain, "", "http_304"},
	}
	for _, tt := range tests {
		got := send(serve(t, answer(tt.status, nil, tt.body)).URL, sms)
		want := provider.Result{Outcome: tt.outcome, ProviderID: tt.id, Reason: tt.reason}
		if got != want {
			t.Errorf("status %d body %.20q: Send = %+v, want %+v", tt.status, tt.body, got, want)
		}
	}
}

func TestAcceptedWhenTheBodyIsCutOff(t *testing.T) {
	srv := serve(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		conn, buf, err := http.NewResponseController(w).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		defer conn.Close()
		_, _ = buf.WriteString("HTTP/1.1 202 Accepted\r\nContent-Length: 100\r\n\r\n{\"id\":\"ab")
		_ = buf.Flush()
	}))
	want := provider.Result{Outcome: provider.Accepted}
	if got := send(srv.URL, sms); got != want {
		t.Errorf("Send = %+v, want %+v", got, want)
	}
}

func TestAcceptedWhenTheBodyNeverEnds(t *testing.T) {
	srv := serve(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		w.WriteHeader(http.StatusAccepted)
		_ = http.NewResponseController(w).Flush()
		<-r.Context().Done()
	}))
	got := provider.New(srv.URL, 300*time.Millisecond).Send(context.Background(), sms)
	if want := (provider.Result{Outcome: provider.Accepted}); got != want {
		t.Errorf("Send = %+v, want %+v", got, want)
	}
}

func TestRequestAsTheProviderReceivesIt(t *testing.T) {
	tests := []struct {
		req        provider.Request
		path, body string
	}{
		{sms, "/v1/sms/messages", `{"to":"+900000000001","body":"Merhaba Deniz"}`},
		{
			provider.Request{ID: "message-2", Channel: "email", Recipient: "d@example.com", Subject: "Konu", Body: "Merhaba"},
			"/v1/email/messages", `{"to":"d@example.com","subject":"Konu","body":"Merhaba"}`,
		},
	}
	for _, tt := range tests {
		var calls atomic.Int32
		srv := serve(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			body, _ := io.ReadAll(r.Body)
			if r.Method != http.MethodPost || r.URL.RequestURI() != tt.path {
				t.Errorf("request = %s %s, want POST %s", r.Method, r.URL.RequestURI(), tt.path)
			}
			if got := r.Header.Values("Idempotency-Key"); len(got) != 1 || got[0] != tt.req.ID {
				t.Errorf("Idempotency-Key = %q, want %q", got, tt.req.ID)
			}
			if got := r.Header.Get("Content-Type"); got != "application/json" {
				t.Errorf("Content-Type = %q", got)
			}
			if string(body) != tt.body {
				t.Errorf("body = %s, want %s", body, tt.body)
			}
			w.WriteHeader(http.StatusAccepted)
		}))
		send(srv.URL+"/", tt.req) // a trailing slash in the setting is harmless
		if calls.Load() != 1 {
			t.Errorf("%d requests, want 1", calls.Load())
		}
	}
}

// Go's transport resends a request with an Idempotency-Key by itself when a
// reused connection closes without an answer.
func TestOneSendIsOneRequest(t *testing.T) {
	s, url := mock(t)
	s.Script("sms", "ok", "drop")
	client := provider.New(url, generous)
	if got := client.Send(context.Background(), sms); got.Outcome != provider.Accepted {
		t.Fatalf("first Send = %+v", got)
	}
	second := sms
	second.ID = "message-2"
	if got := client.Send(context.Background(), second); got.Outcome != provider.Uncertain {
		t.Errorf("second Send = %+v, want Uncertain", got)
	}
	if entries := s.Log(); len(entries) != 2 {
		t.Errorf("provider got %d requests, want 2: %+v", len(entries), entries)
	}
}

func TestRedirectIsNotFollowed(t *testing.T) {
	for _, status := range []int{301, 302, 303, 307, 308} {
		var calls atomic.Int32
		srv := serve(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if calls.Add(1) == 1 {
				http.Redirect(w, r, "/elsewhere", status)
				return
			}
			w.WriteHeader(http.StatusAccepted)
		}))
		got := send(srv.URL, sms)
		if got.Outcome != provider.Uncertain || got.Reason == "" || calls.Load() != 1 {
			t.Errorf("%d: Send = %+v after %d requests", status, got, calls.Load())
		}
	}
}

func TestNotSent(t *testing.T) {
	want := provider.Result{Outcome: provider.NotSent, Reason: "unreachable"}
	// .invalid is reserved and never resolves.
	for _, url := range []string{closedPort(t), "http://provider.invalid"} {
		if got := send(url, sms); got != want {
			t.Errorf("%s: Send = %+v, want %+v", url, got, want)
		}
	}
}

// A connection attempt that is never answered must end while the request still
// has time left, or it would look as if the request might have arrived.
func TestConnectTimesOutBeforeTheRequest(t *testing.T) {
	s, url := mock(t)
	client := provider.New(url, time.Second)
	client.StallConnects()
	got := client.Send(context.Background(), sms)
	if want := (provider.Result{Outcome: provider.NotSent, Reason: "unreachable"}); got != want {
		t.Errorf("Send = %+v, want %+v", got, want)
	}
	if n := len(s.Log()); n != 0 {
		t.Errorf("provider got %d requests", n)
	}
}

func TestCancelledWhileOnItsWay(t *testing.T) {
	s, url := mock(t)
	s.Script("sms", "slow:5s")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	result := make(chan provider.Result)
	go func() { result <- provider.New(url, generous).Send(ctx, sms) }()
	for deadline := time.Now().Add(generous); len(s.Log()) == 0; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the request never arrived")
		}
	}
	cancel()
	if got, want := <-result, (provider.Result{Outcome: provider.Uncertain, Reason: "connection_lost"}); got != want {
		t.Errorf("Send = %+v, want %+v", got, want)
	}
}

func TestCallerDeadline(t *testing.T) {
	s, url := mock(t)
	s.Script("sms", "slow:5s")
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	got := provider.New(url, generous).Send(ctx, sms)
	if want := (provider.Result{Outcome: provider.Uncertain, Reason: "timeout"}); got != want {
		t.Errorf("Send = %+v, want %+v", got, want)
	}
}

func TestUnknownChannelSendsNothing(t *testing.T) {
	var calls atomic.Int32
	srv := serve(t, http.HandlerFunc(func(http.ResponseWriter, *http.Request) { calls.Add(1) }))
	for _, ch := range []string{"", "push", "sms/../email"} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("channel %q: no panic", ch)
				}
			}()
			req := sms
			req.Channel = ch
			send(srv.URL, req)
		}()
	}
	if calls.Load() != 0 {
		t.Errorf("%d requests were sent", calls.Load())
	}
}

// Reason is stored, logged and shown, and a provider may repeat what it was sent.
func TestReasonNeverRepeatsTheProvider(t *testing.T) {
	for _, status := range []int{302, 400, 429, 500} {
		srv := serve(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			body, _ := io.ReadAll(r.Body)
			w.Header().Set("Retry-After", string(body))
			w.Header().Set("Location", "/"+sms.Recipient)
			w.WriteHeader(status)
			_, _ = w.Write(body)
		}))
		got := send(srv.URL, sms)
		for _, private := range []string{sms.Recipient, "Merhaba", "Deniz", srv.URL} {
			if strings.Contains(got.Reason+got.ProviderID, private) {
				t.Errorf("status %d: Reason %q holds %q", status, got.Reason, private)
			}
		}
	}
	// An answer that isn't HTTP ends up in Go's error text.
	srv := serve(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		conn, _, err := http.NewResponseController(w).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		defer conn.Close()
		_, _ = io.WriteString(conn, sms.Recipient+" "+sms.Body+"\r\n\r\n")
	}))
	if got := send(srv.URL, sms); got.Reason != "connection_lost" {
		t.Errorf("Reason = %q, want connection_lost", got.Reason)
	}
}

func TestKeepsConnectionsFor64RequestsAtOnce(t *testing.T) {
	const atOnce = 64
	var opened atomic.Int32
	var arrived sync.WaitGroup
	// Holds every request until all have arrived, so each needs its own connection.
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		arrived.Done()
		arrived.Wait()
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, strings.Repeat("x", 8<<10))
	}))
	srv.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		if state == http.StateNew {
			opened.Add(1)
		}
	}
	srv.Start()
	t.Cleanup(srv.Close)

	client := provider.New(srv.URL, generous)
	for range 2 {
		arrived.Add(atOnce)
		var sends sync.WaitGroup
		for range atOnce {
			sends.Go(func() {
				if got := client.Send(context.Background(), sms); got.Outcome != provider.Refused {
					t.Errorf("Send = %+v", got)
				}
			})
		}
		sends.Wait()
	}
	if n := opened.Load(); n != atOnce {
		t.Errorf("%d connections were opened, want %d", n, atOnce)
	}
}

func TestParseRetryAfter(t *testing.T) {
	now := time.Date(2026, 12, 30, 12, 0, 0, 500_000_000, time.UTC)
	date := func(d time.Duration) string { return now.Add(d).UTC().Format(http.TimeFormat) }
	tests := []struct {
		name, after, date string
		want              time.Duration
		ok                bool
	}{
		{"seconds", "5", "", 5 * time.Second, true},
		{"zero", "0", "", 0, true},
		{"seconds ignore the date", "5", date(time.Hour), 5 * time.Second, true},
		{"date against the Date header", date(time.Hour + 5*time.Second), date(time.Hour), 5 * time.Second, true},
		{"no Date header", date(5 * time.Second), "", 4500 * time.Millisecond, true},
		{"unreadable Date header", date(5 * time.Second), "today", 4500 * time.Millisecond, true},
		{"past date", date(-time.Minute), "", 0, true},
		{"date far ahead", "Fri, 31 Dec 9999 23:59:59 GMT", "", 1<<63 - 1, true},
		{"more seconds than a Duration holds", "9223372037", "", 1<<63 - 1, true},
		{"missing", "", "", 0, false},
		{"words", "abc", "", 0, false},
		{"negative", "-1", "", 0, false},
		{"plus sign", "+1", "", 0, false},
		{"decimals", "1.5", "", 0, false},
		{"too long for any number", "99999999999999999999", "", 0, false},
	}
	for _, tt := range tests {
		h := http.Header{}
		if tt.after != "" {
			h.Set("Retry-After", tt.after)
		}
		if tt.date != "" {
			h.Set("Date", tt.date)
		}
		got, ok := provider.ParseRetryAfter(h, now)
		if got != tt.want || ok != tt.ok {
			t.Errorf("%s: ParseRetryAfter = %v, %v, want %v, %v", tt.name, got, ok, tt.want, tt.ok)
		}
	}
}

// The mock writes its own Date header, so this holds whatever the two clocks say.
func TestHonoursRetryAfterAsADate(t *testing.T) {
	s, url := mock(t)
	s.Script("sms", "429date:2")
	got := send(url, sms)
	if !got.HasRetryAfter || got.RetryAfter < 2*time.Second || got.RetryAfter > 3*time.Second {
		t.Errorf("Send = %+v, want 2 to 3 seconds", got)
	}
}
