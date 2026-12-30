package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"runtime/pprof"
	"strings"
	"testing"

	"campaigncomposer/internal/channel"
	"campaigncomposer/internal/httpapi"
	"campaigncomposer/internal/llm"
	"campaigncomposer/internal/testdb"
)

// Claim: the api answers only under its own names. A website can make its name
// point to this computer, and the browser would then take it for our page.
func TestHosts(t *testing.T) {
	pool := testdb.New(t)
	a := serve(t, pool, httpapi.New(httpapi.Deps{Pool: pool, LLM: &llm.Mock{}, Hosts: []string{"api", "my.example"}}))
	send := func(method, path, host, body string) answer {
		t.Helper()
		r, err := http.NewRequest(method, a.url+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		r.Host = host
		r.Header.Set("Content-Type", "application/json")
		// What the browser says about a page under such a name.
		r.Header.Set("Sec-Fetch-Site", "same-origin")
		r.Header.Set("Origin", "http://"+host)
		res, err := client.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		data, err := io.ReadAll(res.Body)
		if err != nil {
			t.Fatal(err)
		}
		return answer{t, res.StatusCode, res.Header, string(data)}
	}
	paths := []string{"/", "/healthz", "/readyz", "/metrics", "/api/meta", "/api/campaigns"}
	for _, host := range []string{"localhost", "localhost:8080", "LocalHost:1", "127.0.0.1", "127.0.0.1:18080", "[::1]", "[::1]:8080",
		"api", "API:8080", "my.example:443"} {
		for _, path := range paths {
			if got := send("GET", path, host, ""); got.status != http.StatusOK {
				t.Errorf("%s under %s: status %d", path, host, got.status)
			}
		}
	}
	for _, host := range []string{"evil.example", "evil.example:8080", "localhost.evil.example", "127.0.0.1.evil.example", "evillocalhost",
		"127.0.0.2", "0.0.0.0:8080", "[::2]:8080", "192.168.1.5:8080", "other.my.example", "localhost:x"} {
		for _, path := range paths {
			got := send("GET", path, host, "")
			got.wantError(http.StatusMisdirectedRequest, "unknown_host")
			if got.header.Get("X-Content-Type-Options") != "nosniff" {
				t.Errorf("%s under %s: headers %v", path, host, got.header)
			}
		}
		got := send("POST", "/api/campaigns", host, `{"brief":"x"}`)
		got.wantError(http.StatusMisdirectedRequest, "unknown_host")
	}
	var list struct{ Campaigns []any }
	a.call("GET", "/api/campaigns", "").want(200, &list)
	if len(list.Campaigns) != 0 {
		t.Errorf("%d campaigns were created", len(list.Campaigns))
	}
}

const secret = "GizliDeger"

// broken panics with something that must not be logged.
type broken struct{ llm.Mock }

func (*broken) Name() string { panic(secret) }

func (*broken) WriteMessages(context.Context, llm.MessagesRequest, func(field, text string)) ([]byte, error) {
	panic(secret)
}

// wantPanicLog checks that the log has one panic with its stack, one line for the
// request, and not the value of the panic.
func wantPanicLog(t *testing.T, log *safeBuffer, route, function string, status float64) {
	t.Helper()
	eventually(t, "the request to be logged", func() bool { return strings.Contains(log.String(), `"msg":"request"`) })
	panics, requests := 0, 0
	for line := range strings.Lines(log.String()) {
		var fields map[string]any
		if err := json.Unmarshal([]byte(line), &fields); err != nil {
			t.Fatal(err)
		}
		switch fields["msg"] {
		case "panic in a handler":
			panics++
			if stack, _ := fields["stack"].(string); fields["route"] != route || fields["level"] != "ERROR" || !strings.Contains(stack, function) {
				t.Errorf("logged %v, want the route %s and %s in the stack", fields, route, function)
			}
		case "request":
			requests++
			if fields["route"] != route || fields["status"] != status {
				t.Errorf("logged %v, want the route %s and the status %v", fields, route, status)
			}
		}
	}
	if panics != 1 || requests != 1 {
		t.Errorf("%d panics and %d requests in the log, want 1 and 1: %s", panics, requests, log)
	}
	if strings.Contains(log.String(), secret) {
		t.Errorf("the log has the value of the panic: %s", log)
	}
}

// Claim: a mistake in a handler is an ordinary 500 for the browser, and the log
// says where it happened.
func TestPanic(t *testing.T) {
	log := captureLog(t)
	pool := testdb.New(t)
	a := serve(t, pool, httpapi.New(httpapi.Deps{Pool: pool, LLM: &broken{}}))
	got := a.call("GET", "/api/meta", "")
	got.wantError(500, "internal")
	if strings.Contains(got.body, secret) {
		t.Errorf("answered %s", got.body)
	}
	wantPanicLog(t, log, "/api/meta", "(*broken).Name", 500)
}

// Claim: in a stream it is an event, and the stream ends properly.
func TestPanicInAStream(t *testing.T) {
	pool := testdb.New(t)
	a := serve(t, pool, httpapi.New(httpapi.Deps{Pool: pool, LLM: &broken{}}))
	id := a.create("Ankara'daki müşterilere indirim").Campaign.ID
	log := captureLog(t)
	list := newEvents(t, a.generate(id, 1, "all").Body).rest()
	if names(list) != "segment audience error" || !strings.Contains(list[len(list)-1].data, `"code":"internal"`) ||
		strings.Contains(list[len(list)-1].data, secret) {
		t.Errorf("events %v", list)
	}
	wantPanicLog(t, log, "/api/campaigns/{id}/generate", "(*broken).WriteMessages", 200)
}

// Claim: half an answer doesn't look like a whole one.
func TestPanicInTheMiddleOfAnAnswer(t *testing.T) {
	log := captureLog(t)
	server := httptest.NewServer(httpapi.LogRequests(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"half":`)
		_ = http.NewResponseController(w).Flush()
		panic(secret)
	})))
	defer server.Close()
	res, err := client.Get(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if body, err := io.ReadAll(res.Body); err == nil {
		t.Errorf("a complete answer: %s", body)
	}
	wantPanicLog(t, log, "", "TestPanicInTheMiddleOfAnAnswer", 200)
}

// Claim: HEAD on a live stream answers and is over, although the campaign isn't.
func TestHeadOnAStream(t *testing.T) {
	a := newApp(t)
	id := testdb.Campaign(t, a.pool, channel.SMS, 1)
	log := captureLog(t)
	res := a.request("HEAD", "/api/campaigns/"+id+"/events", "")
	if got := res.Header.Get("Content-Type"); res.StatusCode != 200 || got != "text/event-stream" {
		t.Errorf("status %d, Content-Type %q", res.StatusCode, got)
	}
	eventually(t, "the request to end", func() bool { return strings.Contains(log.String(), `"method":"HEAD"`) })
	var running bytes.Buffer
	_ = pprof.Lookup("goroutine").WriteTo(&running, 2)
	if strings.Contains(running.String(), "tracking.(*Hub)") {
		t.Error("the hub is running")
	}
	if res = a.request("HEAD", "/api/campaigns/"+unknownID+"/events", ""); res.StatusCode != 404 {
		t.Errorf("an unknown campaign: status %d", res.StatusCode)
	}
}
