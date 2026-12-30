package httpapi_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"
	"unicode"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"campaigncomposer/internal/channel"
	"campaigncomposer/internal/generate"
	"campaigncomposer/internal/httpapi"
	"campaigncomposer/internal/llm"
	"campaigncomposer/internal/mockprovider"
	"campaigncomposer/internal/provider"
	"campaigncomposer/internal/queue"
	"campaigncomposer/internal/ratelimit"
	"campaigncomposer/internal/seed"
	"campaigncomposer/internal/testdb"
	"campaigncomposer/internal/worker"
)

const (
	sampleBrief = "Son 30 günde sepetine ürün ekleyip satın almayan İstanbul'daki kullanıcılara %30 indirim hatırlatması gönder. Samimi ve kısa olsun."

	istanbul  = `{"conditions":[{"kind":"city","op":"in","values":["İstanbul"]}]}`
	unknownID = "00000000-0000-4000-8000-000000000000"
	patience  = time.Minute
)

var (
	ctx = context.Background()
	// A stream that never says anything fails its test after a while.
	client = &http.Client{Timeout: patience}
)

// app is the whole API behind a real HTTP server, with a real database.
type app struct {
	t    *testing.T
	pool *pgxpool.Pool
	url  string
}

func newApp(t *testing.T) *app {
	t.Helper()
	pool := testdb.New(t)
	return serve(t, pool, httpapi.New(httpapi.Deps{Pool: pool, LLM: &llm.Mock{}}))
}

func serve(t *testing.T, pool *pgxpool.Pool, handler http.Handler) *app {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	return &app{t: t, pool: pool, url: server.URL}
}

// answer is a complete response.
type answer struct {
	t      *testing.T
	status int
	header http.Header
	body   string
}

func (a *app) request(method, path, body string, headers ...string) *http.Response {
	a.t.Helper()
	r, err := http.NewRequest(method, a.url+path, strings.NewReader(body))
	if err != nil {
		a.t.Fatal(err)
	}
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	for i := 0; i < len(headers); i += 2 {
		r.Header.Set(headers[i], headers[i+1])
	}
	res, err := client.Do(r)
	if err != nil {
		a.t.Fatalf("%s %s: %v", method, path, err)
	}
	a.t.Cleanup(func() { res.Body.Close() })
	return res
}

func (a *app) call(method, path, body string, headers ...string) answer {
	a.t.Helper()
	res := a.request(method, path, body, headers...)
	data, err := io.ReadAll(res.Body)
	if err != nil {
		a.t.Fatalf("%s %s: read the answer: %v", method, path, err)
	}
	return answer{a.t, res.StatusCode, res.Header, string(data)}
}

// want checks the status and reads the JSON body into into.
func (r answer) want(status int, into any) {
	r.t.Helper()
	if r.status != status {
		r.t.Fatalf("status %d, want %d: %s", r.status, status, r.body)
	}
	if got := r.header.Get("Content-Type"); got != "application/json" {
		r.t.Errorf("Content-Type %q", got)
	}
	if err := json.Unmarshal([]byte(r.body), into); err != nil {
		r.t.Fatalf("%v in %s", err, r.body)
	}
}

// failure is the body of every error.
type failure struct {
	Error struct {
		Code, Message string
		Problems      []struct{ Field, Code, Message string }
		Missing       []struct{ Key, Message string } `json:"missing_confirmations"`
	}
}

// wantError checks the status and the code. It returns the problems as
// "field code" and the keys of the missing confirmations.
func (r answer) wantError(status int, code string) (problems, missing []string) {
	r.t.Helper()
	var f failure
	r.want(status, &f)
	if f.Error.Code != code || f.Error.Message == "" {
		r.t.Errorf("error %q with the message %q, want %q", f.Error.Code, f.Error.Message, code)
	}
	for _, list := range []string{`"problems":[`, `"missing_confirmations":[`} {
		if !strings.Contains(r.body, list) {
			r.t.Errorf("no list %s in %s", list, r.body)
		}
	}
	for _, p := range f.Error.Problems {
		problems = append(problems, p.Field+" "+p.Code)
		if p.Message == "" {
			r.t.Errorf("no message for %s %s", p.Field, p.Code)
		}
	}
	for _, m := range f.Error.Missing {
		missing = append(missing, m.Key)
	}
	return problems, missing
}

// state is what every read and every write of a campaign returns.
type state struct {
	Campaign struct {
		ID, Brief, Status string
		Rule              json.RawMessage
		Channels          []string
		Draft             map[string]string
		Revision          int
	}
	Review struct {
		Counts        map[string]int
		Description   []string
		Problems      []struct{ Field, Code string }
		Confirmations []struct{ Key string }
	}
	Approval map[string]int
}

func (a *app) create(brief string) state {
	a.t.Helper()
	body, _ := json.Marshal(map[string]string{"brief": brief})
	var s state
	a.call("POST", "/api/campaigns", string(body)).want(http.StatusCreated, &s)
	return s
}

func (a *app) get(id string) state {
	a.t.Helper()
	var s state
	a.call("GET", "/api/campaigns/"+id, "").want(http.StatusOK, &s)
	return s
}

func (a *app) patch(id, body string) state {
	a.t.Helper()
	var s state
	a.call("PATCH", "/api/campaigns/"+id, body).want(http.StatusOK, &s)
	return s
}

// ready is a draft for İstanbul that can be approved.
func (a *app) ready() state {
	a.t.Helper()
	s := a.create("Test")
	return a.patch(s.Campaign.ID, `{"revision":1,"rule":`+istanbul+`,
		"sms_body":"Merhaba {{first_name}}","email_subject":"Konu","email_body":"Metin"}`)
}

// person adds a user who accepts the given channels.
func (a *app) person(name, city string, accepts ...channel.Channel) (id int64) {
	a.t.Helper()
	err := a.pool.QueryRow(ctx, `WITH person AS (
			INSERT INTO users (first_name, last_name, email, phone, city, signed_up_at)
			VALUES ($1, 'Yılmaz', gen_random_uuid() || '@example.com', '+90000' || gen_random_uuid(), $2, now()) RETURNING id
		), agreed AS (INSERT INTO consents (user_id, channel, granted) SELECT id, unnest($3::text[]), true FROM person)
		SELECT id FROM person`, name, city, accepts).Scan(&id)
	if err != nil {
		a.t.Fatal(err)
	}
	return id
}

// people adds two recipients in İstanbul, and enough others that İstanbul isn't
// half of all users.
func (a *app) people() {
	a.t.Helper()
	a.person("Ayşe", "İstanbul", channel.All...)
	a.person("Efe", "İstanbul", channel.Email)
	for range 5 {
		a.person("Can", "Konya")
	}
}

// work runs a worker on both channels until the test ends.
func (a *app) work(config mockprovider.Config) *mockprovider.Server {
	a.t.Helper()
	fake := mockprovider.New(config)
	server := httptest.NewServer(fake)
	a.t.Cleanup(server.Close)
	w := worker.New(queue.New(a.pool), ratelimit.New(a.pool), provider.New(server.URL, 5*time.Second), slog.Default())
	running, stop := context.WithCancel(ctx)
	var channels sync.WaitGroup
	for _, ch := range channel.All {
		channels.Go(func() { _ = w.Run(running, ch) })
	}
	a.t.Cleanup(func() { stop(); channels.Wait() })
	return fake
}

// event is a server-sent event.
type event struct{ name, data string }

// events reads a stream as a browser does. A comment is an event without a name.
type events struct {
	t    *testing.T
	scan *bufio.Scanner
}

func newEvents(t *testing.T, body io.Reader) *events {
	return &events{t, bufio.NewScanner(body)}
}

// next returns the next event or comment, and false at the end of the stream.
func (e *events) next() (event, bool) {
	e.t.Helper()
	var got event
	for lines := 0; e.scan.Scan(); lines++ {
		line := e.scan.Text()
		name, value, _ := strings.Cut(line, ":")
		switch {
		case line == "":
			return got, true
		case name == "event" && lines == 0:
			got.name = strings.TrimPrefix(value, " ")
		case name == "data" && lines == 1:
			got.data = strings.TrimPrefix(value, " ")
			if !json.Valid([]byte(got.data)) {
				e.t.Errorf("the data isn't JSON: %s", got.data)
			}
		case name == "" && lines == 0: // a comment
		default:
			e.t.Errorf("line %d of an event is %q", lines+1, line)
		}
	}
	if err := e.scan.Err(); err != nil {
		e.t.Errorf("the stream broke off: %v", err)
	}
	return event{}, false
}

// rest reads to the end and leaves out the comments.
func (e *events) rest() []event {
	e.t.Helper()
	var list []event
	for {
		got, ok := e.next()
		if !ok {
			return list
		}
		if got.name != "" {
			list = append(list, got)
		}
	}
}

// names lists events, with repeated ones as one.
func names(list []event) string {
	var out []string
	for _, e := range list {
		if len(out) == 0 || out[len(out)-1] != e.name {
			out = append(out, e.name)
		}
	}
	return strings.Join(out, " ")
}

func (a *app) generate(id string, revision int, part string) *http.Response {
	a.t.Helper()
	res := a.request("POST", "/api/campaigns/"+id+"/generate", fmt.Sprintf(`{"revision":%d,"part":%q}`, revision, part))
	if res.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(res.Body)
		a.t.Fatalf("generate: status %d: %s", res.StatusCode, body)
	}
	return res
}

// captureLog collects what is logged until the test ends. Such a test can't run
// in parallel with others.
func captureLog(t *testing.T) *safeBuffer {
	log := &safeBuffer{}
	before := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(log, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(before) })
	return log
}

type safeBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *safeBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *safeBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func eventually(t *testing.T, what string, done func() bool) {
	t.Helper()
	for deadline := time.Now().Add(patience); !done(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("waited %s for %s", patience, what)
		}
	}
}

// Claim: every error has the status, the code and the lists that the web app
// needs, and nothing is saved.
func TestErrors(t *testing.T) {
	a := newApp(t)
	a.people()
	draft := a.ready()
	id := draft.Campaign.ID
	everyone := a.create("Herkese")
	everyone = a.patch(everyone.Campaign.ID, `{"revision":1,"rule":{"conditions":[]},"channels":["sms"],"sms_body":"Bak: evil.example.org"}`)
	empty := a.create("Boş").Campaign.ID
	text := func(name string, length int) string { return `"` + name + `":"` + strings.Repeat("ş", length) + `"` }

	for _, tt := range []struct {
		name, method, path, body string
		status                   int
		code                     string
		problems, missing        []string
	}{
		{"blank brief", "POST", "", `{"brief":" \u200b "}`, 400, "bad_input", []string{"brief empty"}, nil},
		{"brief of 2,001 characters", "POST", "", "{" + text("brief", 2001) + "}", 400, "bad_input", []string{"brief too_long"}, nil},
		{"no brief", "POST", "", `{}`, 400, "bad_input", []string{"brief missing"}, nil},
		{"unknown campaign", "GET", "/" + unknownID, "", 404, "not_found", nil, nil},
		{"malformed ID", "GET", "/1", "", 404, "not_found", nil, nil},

		{"edit an unknown campaign", "PATCH", "/" + unknownID, `{"revision":1,"sms_body":"x"}`, 404, "not_found", nil, nil},
		{"edit with an old revision", "PATCH", "/" + id, `{"revision":1,"sms_body":"x"}`, 409, "conflict", nil, nil},
		{"edit nothing", "PATCH", "/" + id, `{"revision":2}`, 400, "bad_input", []string{" no_change"}, nil},
		{"unknown kind of condition", "PATCH", "/" + id, `{"revision":2,"rule":{"conditions":[{"kind":"x"}]}}`, 400, "bad_input", []string{"audience invalid_rule"}, nil},
		{"two mistakes in an edit", "PATCH", "/" + id, `{"revision":2,"channels":[],` + text("sms_body", 10_001) + `}`, 400, "bad_input", []string{"channels no_channels", "sms_body too_long"}, nil},
		{"brief with other changes", "PATCH", "/" + id, `{"revision":2,"brief":"Yeni","sms_body":"x"}`, 400, "bad_input", []string{"brief not_alone"}, nil},

		{"approve an unknown campaign", "POST", "/" + unknownID + "/approve", `{"revision":1}`, 404, "not_found", nil, nil},
		{"approve an old revision", "POST", "/" + id + "/approve", `{"revision":1,"confirmed":[]}`, 409, "conflict", nil, nil},
		{"approve without an audience", "POST", "/" + empty + "/approve", `{"revision":1}`, 422, "invalid", []string{"audience no_audience"}, nil},
		{"approve without confirming", "POST", "/" + everyone.Campaign.ID + "/approve", `{"revision":2,"confirmed":["foreign_urls"]}`, 422, "invalid", nil, []string{"targets_everyone"}},

		{"generate an unknown part", "POST", "/" + id + "/generate", `{"revision":2,"part":"segment"}`, 400, "bad_input", []string{"part invalid"}, nil},
		{"generate without a part", "POST", "/" + id + "/generate", `{"revision":2}`, 400, "bad_input", []string{"part missing"}, nil},
		{"generate for an unknown campaign", "POST", "/" + unknownID + "/generate", `{"revision":1,"part":"all"}`, 404, "not_found", nil, nil},
		{"generate for a malformed ID", "POST", "/x/generate", `{"revision":1,"part":"all"}`, 404, "not_found", nil, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			answer := a.call(tt.method, "/api/campaigns"+tt.path, tt.body)
			answer.t = t
			problems, missing := answer.wantError(tt.status, tt.code)
			if !slices.Equal(problems, tt.problems) || !slices.Equal(missing, tt.missing) {
				t.Errorf("problems %q and missing confirmations %q, want %q and %q", problems, missing, tt.problems, tt.missing)
			}
		})
	}
	if now := a.get(id); now.Campaign.Revision != draft.Campaign.Revision || now.Campaign.Status != "draft" {
		t.Errorf("the campaign has changed: %+v", now.Campaign)
	}
}

// Claim: our own failure is a general message, and only the log says more.
func TestInternalError(t *testing.T) {
	log := captureLog(t)
	a := newApp(t)
	id := a.create("Test").Campaign.ID
	if _, err := a.pool.Exec(ctx, `ALTER TABLE campaigns RENAME TO gone`); err != nil {
		t.Fatal(err)
	}
	answer := a.call("GET", "/api/campaigns/"+id, "")
	answer.wantError(500, "internal")
	if strings.Contains(answer.body, "relation") || !strings.Contains(log.String(), `relation \"campaigns\" does not exist`) {
		t.Errorf("answered %s and logged %s", answer.body, log)
	}
}

// Claim: a body is read by exact names, and nothing doubtful is taken for "no
// rule", for "everyone" or for a revision.
func TestStrictBodies(t *testing.T) {
	a := newApp(t)
	a.people()
	draft := a.ready()
	base := "/api/campaigns/" + draft.Campaign.ID
	user := a.person("Ece", "Bursa", channel.SMS)
	consent := fmt.Sprintf("/api/users/%d/consents/sms", user)
	const good = `{"revision":2,"sms_body":"x"}`
	atLimit := good + strings.Repeat(" ", 256<<10-len(good))

	for _, tt := range []struct{ name, method, path, body, contentType string }{
		{"no revision", "PATCH", base, `{"sms_body":"x"}`, ""},
		{"revision in capitals", "PATCH", base, `{"Revision":2,"sms_body":"x"}`, ""},
		{"revision null", "PATCH", base, `{"revision":null,"sms_body":"x"}`, ""},
		{"revision as text", "PATCH", base, `{"revision":"2","sms_body":"x"}`, ""},
		{"revision with a fraction", "PATCH", base, `{"revision":2.5,"sms_body":"x"}`, ""},
		{"revision too large", "PATCH", base, `{"revision":99999999999999999999,"sms_body":"x"}`, ""},
		{"rule null", "PATCH", base, `{"revision":2,"rule":null}`, ""},
		{"rule without conditions", "PATCH", base, `{"revision":2,"rule":{}}`, ""},
		{"conditions null", "PATCH", base, `{"revision":2,"rule":{"conditions":null}}`, ""},
		{"conditions twice", "PATCH", base, `{"revision":2,"rule":{"conditions":[{"kind":"x"}],"conditions":[]}}`, ""},
		{"rule twice", "PATCH", base, `{"revision":2,"rule":` + istanbul + `,"rule":{"conditions":[]}}`, ""},
		{"rule twice in other letters", "PATCH", base, `{"revision":2,"rule":` + istanbul + `,"RULE":{"conditions":[]}}`, ""},
		{"text null", "PATCH", base, `{"revision":2,"sms_body":null}`, ""},
		{"channels null", "PATCH", base, `{"revision":2,"channels":null}`, ""},
		{"unknown name", "PATCH", base, `{"revision":2,"status":"approved"}`, ""},
		{"list", "PATCH", base, `[{"revision":2,"sms_body":"x"}]`, ""},
		{"null", "PATCH", base, `null`, ""},
		{"two objects", "PATCH", base, `{"revision":2,"sms_body":"x"}{}`, ""},
		{"cut off", "PATCH", base, `{"revision":2,"sms_body":"x"`, ""},
		{"one byte too long", "PATCH", base, atLimit + " ", ""},
		{"form", "PATCH", base, `{"revision":2,"sms_body":"x"}`, "text/plain"},
		{"no type", "PATCH", base, `{"revision":2,"sms_body":"x"}`, "-"},
		{"approve without a revision", "POST", base + "/approve", `{"confirmed":[]}`, ""},
		{"approve with null", "POST", base + "/approve", `{"revision":2,"confirmed":null}`, ""},
		{"approve with an unknown name", "POST", base + "/approve", `{"revision":2,"force":true}`, ""},
		{"approve as text", "POST", base + "/approve", `{"revision":2,"confirmed":[]}`, "text/plain"},
		{"consent without a value", "PUT", consent, `{}`, ""},
		{"consent null", "PUT", consent, `{"granted":null}`, ""},
		{"consent as text", "PUT", consent, `{"granted":"false"}`, ""},
		{"consent in capitals", "PUT", consent, `{"Granted":false}`, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var headers []string
			switch tt.contentType {
			case "":
			case "-":
				headers = []string{"Content-Type", ""}
			default:
				headers = []string{"Content-Type", tt.contentType}
			}
			answer := a.call(tt.method, tt.path, tt.body, headers...)
			answer.t = t
			answer.wantError(400, "bad_input")
		})
	}
	now := a.get(draft.Campaign.ID)
	if now.Campaign.Revision != 2 || now.Campaign.Status != "draft" || string(now.Campaign.Rule) != string(draft.Campaign.Rule) {
		t.Errorf("the campaign has changed: %+v", now.Campaign)
	}
	if !a.consents(user, "sms") {
		t.Error("the consent has changed")
	}

	a.call("PATCH", base, atLimit, "Content-Type", "application/json; charset=utf-8").want(200, &now)
}

func (a *app) consents(user int64, ch string) (granted bool) {
	a.t.Helper()
	if err := a.pool.QueryRow(ctx, `SELECT EXISTS (SELECT FROM consents
		WHERE user_id = $1 AND channel = $2 AND granted)`, user, ch).Scan(&granted); err != nil {
		a.t.Fatal(err)
	}
	return granted
}

// Claim: a second click changes nothing and gets the same answer.
func TestApproveTwiceOverHTTP(t *testing.T) {
	a := newApp(t)
	a.people()
	id := a.ready().Campaign.ID
	first := a.call("POST", "/api/campaigns/"+id+"/approve", `{"revision":2,"confirmed":[]}`)
	second := a.call("POST", "/api/campaigns/"+id+"/approve", `{"revision":2,"confirmed":[]}`)
	var s state
	first.want(200, &s)
	if s.Approval["sms"] != 1 || s.Approval["email"] != 2 || s.Campaign.Status != "approved" || s.Review.Counts["matching"] != 2 {
		t.Errorf("approved: %s", first.body)
	}
	if second.status != 200 || second.body != first.body {
		t.Errorf("the second answer is %d %s, want %s", second.status, second.body, first.body)
	}
	a.call("PATCH", "/api/campaigns/"+id, `{"revision":2,"sms_body":"x"}`).wantError(409, "conflict")
}

// Claim: the list has the newest campaign first, and only what a list needs.
func TestList(t *testing.T) {
	a := newApp(t)
	if body := a.call("GET", "/api/campaigns", "").body; strings.TrimSpace(body) != `{"campaigns":[]}` {
		t.Errorf("an empty list is %s", body)
	}
	a.create("Birinci")
	a.create("İkinci")
	var list struct{ Campaigns []map[string]any }
	a.call("GET", "/api/campaigns", "").want(200, &list)
	if len(list.Campaigns) != 2 || list.Campaigns[0]["brief"] != "İkinci" {
		t.Fatalf("list %v", list.Campaigns)
	}
	// A rule of null would look like a campaign without an audience.
	for _, name := range []string{"rule", "draft"} {
		if _, ok := list.Campaigns[0][name]; ok {
			t.Errorf("the list has %q", name)
		}
	}
}

func TestMeta(t *testing.T) {
	a := newApp(t)
	var meta struct {
		LLM    string
		Cities []string
		Limits map[string]int
	}
	a.call("GET", "/api/meta", "").want(200, &meta)
	if meta.LLM != "mock" || len(meta.Cities) != 15 || meta.Cities[0] != "İstanbul" {
		t.Errorf("meta %+v", meta)
	}
	want := map[string]int{"brief": 2000, "sms": 160, "subject": 80, "email_body": 5000}
	if fmt.Sprint(meta.Limits) != fmt.Sprint(want) {
		t.Errorf("limits %v, want %v", meta.Limits, want)
	}
}

// Claim: the progress of a generation arrives as events, and what it ends with is
// saved.
func TestGenerate(t *testing.T) {
	a := newApp(t)
	a.people()
	c := a.create("İstanbul'daki müşterilere %20 indirim duyur").Campaign
	res := a.generate(c.ID, 1, "all")
	for name, want := range map[string]string{"Content-Type": "text/event-stream", "Cache-Control": "no-store"} {
		if got := res.Header.Get(name); got != want {
			t.Errorf("%s is %q, want %q", name, got, want)
		}
	}
	list := newEvents(t, res.Body).rest()
	if got := names(list); got != "segment audience content_delta content_final" {
		t.Fatalf("events %q", got)
	}
	if want := `{"matching":2,"sms":1,"email":2}`; list[1].data != want {
		t.Errorf("audience %s, want %s", list[1].data, want)
	}
	now := a.get(c.ID)
	if last := list[len(list)-1].data; last != fmt.Sprintf(`{"revision":%d}`, now.Campaign.Revision) || now.Campaign.Revision != 3 {
		t.Errorf("the last event says %s, the campaign has revision %d", last, now.Campaign.Revision)
	}
	if len(now.Review.Problems) != 0 || now.Campaign.Draft["sms_body"] == "" {
		t.Errorf("saved %+v with the problems %v", now.Campaign.Draft, now.Review.Problems)
	}

	// After the stream has started, a failure is an event.
	list = newEvents(t, a.generate(c.ID, 1, "messages").Body).rest()
	if names(list) != "error" || !strings.Contains(list[0].data, `"code":"conflict"`) {
		t.Errorf("an old revision gives %v", list)
	}
}

// slowModel answers when the test lets it, or stops with its context.
type slowModel struct {
	llm.Mock
	started  chan struct{} // closed when the model is called
	released chan struct{}
	stopped  chan struct{} // closed when the context of the call is cancelled
	// release lets the model answer. A test has to call it even if it fails,
	// because the server waits for the model before it closes.
	release func()
}

func (m *slowModel) ProposeSegment(ctx context.Context, r llm.SegmentRequest) ([]byte, error) {
	close(m.started)
	select {
	case <-m.released:
		return m.Mock.ProposeSegment(ctx, r)
	case <-ctx.Done():
		close(m.stopped)
		return nil, ctx.Err()
	}
}

func newSlowModel() *slowModel {
	m := &slowModel{started: make(chan struct{}), released: make(chan struct{}), stopped: make(chan struct{})}
	m.release = sync.OnceFunc(func() { close(m.released) })
	return m
}

func wait(t *testing.T, what string, done <-chan struct{}) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(patience):
		t.Fatalf("waited %s for %s", patience, what)
	}
}

// Claim: the browser hears from us before the model has said anything, and again
// and again while it waits.
func TestStreamStaysOpen(t *testing.T) {
	pool := testdb.New(t)
	model := newSlowModel()
	defer model.release()
	a := serve(t, pool, httpapi.NewWithTimes(httpapi.Deps{Pool: pool, LLM: model}, 20*time.Millisecond, time.Second))
	stream := newEvents(t, a.generate(a.create("Ankara'ya indirim").Campaign.ID, 1, "all").Body)
	for i := range 4 {
		if got, ok := stream.next(); !ok || got != (event{}) {
			t.Fatalf("item %d of the stream is %v, want a comment", i+1, got)
		}
	}
	model.release()
	if list := stream.rest(); names(list) != "segment audience content_delta content_final" {
		t.Errorf("events %v", list)
	}
}

// Claim: a browser that leaves stops the model.
func TestBrowserLeaves(t *testing.T) {
	pool := testdb.New(t)
	model := newSlowModel()
	defer model.release()
	// Nothing is written meanwhile, so it isn't a failed write that stops it.
	a := serve(t, pool, httpapi.NewWithTimes(httpapi.Deps{Pool: pool, LLM: model}, time.Hour, time.Second))
	res := a.generate(a.create("Ankara'ya indirim").Campaign.ID, 1, "all")
	wait(t, "the model to be called", model.started)
	res.Body.Close()
	wait(t, "the model to stop", model.stopped)
}

// Claim: PUT writes the consent whether or not there was a row, and a message
// that is waiting for a person who withdraws it ends as skipped.
func TestConsentEndpoint(t *testing.T) {
	a := newApp(t)
	testdb.Campaign(t, a.pool, channel.SMS, 1)
	var user int64
	if err := a.pool.QueryRow(ctx, `SELECT user_id FROM messages`).Scan(&user); err != nil {
		t.Fatal(err)
	}
	put := func(user any, ch, body string) answer {
		return a.call("PUT", fmt.Sprintf("/api/users/%v/consents/%s", user, ch), body)
	}
	if got := put(user, "sms", `{"granted":false}`); got.status != 200 || strings.TrimSpace(got.body) != `{"granted":false}` {
		t.Errorf("answered %d %s", got.status, got.body)
	}
	a.work(mockprovider.Config{Limit: 1000})
	eventually(t, "the message to be skipped", func() bool {
		var state string
		if err := a.pool.QueryRow(ctx, `SELECT state FROM messages`).Scan(&state); err != nil {
			t.Fatal(err)
		}
		return state == "skipped"
	})

	// This person has no row for email yet.
	for _, granted := range []bool{true, false, true} {
		if got := put(user, "email", fmt.Sprintf(`{"granted":%v}`, granted)); got.status != 200 || a.consents(user, "email") != granted {
			t.Errorf("granted %v: answered %d %s, the database says %v", granted, got.status, got.body, !granted)
		}
	}
	if a.consents(user, "sms") {
		t.Error("the other channel has changed")
	}
	for _, target := range [][2]any{{user + 1, "sms"}, {"x", "sms"}, {"-1", "sms"}, {"+" + strconv.FormatInt(user, 10), "sms"},
		{"99999999999999999999", "sms"}, {user, "push"}, {user, "SMS"}} {
		answer := put(target[0], target[1].(string), `{"granted":true}`)
		answer.wantError(404, "not_found")
	}
}

// Claim: another website that is open in the same browser can't change anything.
func TestCrossSiteRequests(t *testing.T) {
	a := newApp(t)
	a.people()
	id := a.ready().Campaign.ID
	user := a.person("Ece", "Bursa", channel.SMS)
	writes := [][3]string{
		{"POST", "/api/campaigns", `{"brief":"x"}`},
		{"PATCH", "/api/campaigns/" + id, `{"revision":2,"sms_body":"x"}`},
		{"POST", "/api/campaigns/" + id + "/generate", `{"revision":2,"part":"all"}`},
		{"POST", "/api/campaigns/" + id + "/approve", `{"revision":2}`},
		{"PUT", fmt.Sprintf("/api/users/%d/consents/sms", user), `{"granted":false}`},
	}
	for _, w := range writes {
		for _, headers := range [][]string{
			{"Sec-Fetch-Site", "cross-site", "Origin", "https://evil.example"},
			{"Sec-Fetch-Site", "same-site", "Origin", "http://localhost:3000"},
			{"Origin", "https://evil.example"}, // an old browser
			{"Origin", "null"},
		} {
			answer := a.call(w[0], w[1], w[2], headers...)
			answer.wantError(403, "cross_site")
		}
	}
	now := a.get(id)
	var list struct{ Campaigns []any }
	a.call("GET", "/api/campaigns", "").want(200, &list)
	if now.Campaign.Revision != 2 || now.Campaign.Status != "draft" || len(list.Campaigns) != 1 || !a.consents(user, "sms") {
		t.Errorf("something has changed: %+v, %d campaigns", now.Campaign, len(list.Campaigns))
	}
	// Our own page, and a tool such as curl, which sends neither header.
	a.call("PATCH", "/api/campaigns/"+id, `{"revision":2,"sms_body":"x"}`, "Sec-Fetch-Site", "same-origin", "Origin", a.url).want(200, &now)
	a.call("PATCH", "/api/campaigns/"+id, `{"revision":3,"sms_body":"y"}`).want(200, &now)
}

// Claim: every answer has the headers that keep foreign content and frames out.
func TestSecurityHeaders(t *testing.T) {
	a := newApp(t)
	for _, target := range [][]string{{"GET", "/"}, {"GET", "/api/meta"}, {"GET", "/api/nothing"}, {"GET", "/healthz"},
		{"POST", "/api/campaigns", "Origin", "https://evil.example"}} {
		header := a.call(target[0], target[1], "", target[2:]...).header
		if got := header.Get("X-Content-Type-Options"); got != "nosniff" {
			t.Errorf("%s: X-Content-Type-Options is %q", target, got)
		}
		policy := strings.Split(header.Get("Content-Security-Policy"), "; ")
		for _, want := range []string{"default-src 'self'", "frame-ancestors 'none'"} {
			if !slices.Contains(policy, want) {
				t.Errorf("%s: the policy is %q, want %s in it", target, policy, want)
			}
		}
		if strings.Contains(header.Get("Content-Security-Policy"), "unsafe") {
			t.Errorf("%s: the policy is %q", target, policy)
		}
	}
}

// Claim: paths of the web app give its page, and paths of the API never do.
func TestStaticFiles(t *testing.T) {
	file := func(text string) *fstest.MapFile { return &fstest.MapFile{Data: []byte(text)} }
	web := fstest.MapFS{
		"index.html":                file("<!doctype html><title>app</title>"),
		"favicon.svg":               file("<svg/>"),
		".gitkeep":                  file("hidden"),
		"assets/index-DiwrgTda.js":  file("code()"),
		"assets/index-B_x-9Zq1.css": file("a{}"),
		"assets/logo.svg":           file("<svg/>"),
		// As long as a hash, and none.
		"assets/my-document.svg":     file("<svg/>"),
		"assets/report-20261230.svg": file("<svg/>"),
	}
	pool := testdb.New(t)
	a := serve(t, pool, httpapi.New(httpapi.Deps{Pool: pool, LLM: &llm.Mock{}, Web: web}))
	const forever, never = "public, max-age=31536000, immutable", "no-store"
	page := string(web["index.html"].Data)
	for _, tt := range []struct{ path, body, contentType, cache string }{
		{"/", page, "text/html; charset=utf-8", never},
		{"/index.html", page, "text/html; charset=utf-8", never},
		{"/campaigns/x", page, "text/html; charset=utf-8", never},
		{"/campaigns/" + unknownID + "/tracking?x=1", page, "text/html; charset=utf-8", never},
		{"/apix", page, "text/html; charset=utf-8", never},
		{"/assets", page, "text/html; charset=utf-8", never}, // no list of files
		{"/assets/", page, "text/html; charset=utf-8", never},
		{"/.gitkeep", page, "text/html; charset=utf-8", never},
		{"/assets/index-DiwrgTda.js", "code()", "text/javascript; charset=utf-8", forever},
		{"/assets/index-B_x-9Zq1.css", "a{}", "text/css; charset=utf-8", forever},
		{"/assets/logo.svg", "<svg/>", "image/svg+xml", never},
		{"/assets/my-document.svg", "<svg/>", "image/svg+xml", never},
		{"/assets/report-20261230.svg", "<svg/>", "image/svg+xml", never},
		{"/favicon.svg", "<svg/>", "image/svg+xml", never},
	} {
		got := a.call("GET", tt.path, "")
		if got.status != 200 || got.body != tt.body || got.header.Get("Content-Type") != tt.contentType || got.header.Get("Cache-Control") != tt.cache {
			t.Errorf("%s: %d %q %v", tt.path, got.status, got.body, got.header)
		}
	}
	for _, target := range [][2]string{{"GET", "/api/nothing"}, {"GET", "/api/"}, {"GET", "/api"}, {"GET", "/api/campaigns/"},
		{"DELETE", "/api/campaigns"}, {"POST", "/api/meta"}, {"GET", "/api/campaigns/" + unknownID + "/x"}, {"POST", "/campaigns"}} {
		answer := a.call(target[0], target[1], "")
		answer.wantError(404, "not_found")
	}
}

// Claim: as long as no frontend is built, the front page says so.
func TestNoFrontend(t *testing.T) {
	pool := testdb.New(t)
	for name, web := range map[string]fstest.MapFS{"none": nil, "only .gitkeep": {".gitkeep": {}}} {
		a := serve(t, pool, httpapi.New(httpapi.Deps{Pool: pool, Web: web}))
		got := a.call("GET", "/", "")
		if got.status != 200 || got.header.Get("Content-Type") != "text/plain; charset=utf-8" || !strings.Contains(got.body, "/api") {
			t.Errorf("%s: %d %v %q", name, got.status, got.header, got.body)
		}
	}
}

// Claim: the request log says which route was called, how it ended and how long it
// took, and nothing that the caller wrote.
func TestRequestLog(t *testing.T) {
	log := captureLog(t)
	a := newApp(t)
	id := a.create("GizliMetin").Campaign.ID
	a.call("GET", "/api/campaigns/"+id+"?token=GizliSoru", "")
	a.call("PATCH", "/api/campaigns/"+id, `{"revision":9,"sms_body":"GizliMetin"}`)
	a.call("GET", "/api/GizliYol", "")
	a.call("GET", "/GizliYol", "")
	a.call("POST", "/api/campaigns", `{"brief":"GizliMetin"}`, "Origin", "https://gizli.example")
	a.call("GET", "/readyz", "")
	a.call("GET", "/metrics", "")

	want := []string{
		"POST /api/campaigns 201", "GET /api/campaigns/{id} 200", "PATCH /api/campaigns/{id} 409",
		"GET /api/ 404", "GET / 200", "POST  403",
	}
	var got []string
	for line := range strings.Lines(log.String()) {
		var fields map[string]any
		if err := json.Unmarshal([]byte(line), &fields); err != nil {
			t.Fatal(err)
		}
		if took, ok := fields["duration"].(float64); fields["msg"] != "request" || !ok || took <= 0 {
			t.Errorf("logged %s", line)
		}
		got = append(got, fmt.Sprintf("%v %v %v", fields["method"], fields["route"], fields["status"]))
	}
	if !slices.Equal(got, want) {
		t.Errorf("logged %q, want %q", got, want)
	}
	for _, private := range []string{"Gizli", "gizli", id, "token"} {
		if strings.Contains(log.String(), private) {
			t.Errorf("the log has %q: %s", private, log)
		}
	}
}

// Claim: the whole way from a brief to an approved campaign works over HTTP.
func TestWholeFlowOverHTTP(t *testing.T) {
	a := newApp(t)
	if err := seed.Run(ctx, a.pool, time.Now()); err != nil {
		t.Fatal(err)
	}
	id := a.create(sampleBrief).Campaign.ID
	list := newEvents(t, a.generate(id, 1, "all").Body).rest()
	if got := names(list); got != "segment audience content_delta content_final" {
		t.Fatalf("events %q", got)
	}
	draft := a.get(id)
	draft = a.patch(id, fmt.Sprintf(`{"revision":%d,"sms_body":"Merhaba {{first_name}}, sepetin seni bekliyor!"}`, draft.Campaign.Revision))
	if len(draft.Review.Problems)+len(draft.Review.Confirmations) != 0 {
		t.Fatalf("review %+v", draft.Review)
	}
	var approved state
	a.call("POST", "/api/campaigns/"+id+"/approve", fmt.Sprintf(`{"revision":%d,"confirmed":[]}`, draft.Campaign.Revision)).want(200, &approved)
	for _, ch := range []string{"sms", "email"} {
		if n := approved.Approval[ch]; n < 100 || n != draft.Review.Counts[ch] {
			t.Errorf("%d messages by %s, the review said %d", n, ch, draft.Review.Counts[ch])
		}
	}

	fake := a.work(mockprovider.Config{MaxDelay: 20 * time.Millisecond, Limit: 100})
	fake.Script("sms", "400", "500", "drop")
	progress := newEvents(t, a.request("GET", "/api/campaigns/"+id+"/events", "").Body).rest()
	if len(progress) < 2 || names(progress) != "totals" {
		t.Fatalf("progress %v", progress)
	}
	last := readTotals(t, progress[len(progress)-1])
	if !last.Completed {
		t.Errorf("the last totals are %+v", last)
	}
	fastest := 0.0
	for i, e := range progress[:len(progress)-1] {
		got := readTotals(t, e)
		if got.Completed {
			t.Errorf("totals %d of %d are completed", i+1, len(progress))
		}
		fastest = max(fastest, got.Channels["email"].PerSecond)
	}
	if fastest < 10 {
		t.Errorf("at most %v emails per second", fastest)
	}
	delivered := map[string]int{}
	for _, e := range fake.Log() {
		if e.Delivered {
			delivered[e.Channel]++
		}
	}
	for ch, want := range approved.Approval {
		c := last.Channels[ch]
		if c.PerSecond != 0 || c.PausedReason != "" {
			t.Errorf("%s: completed with %v per second and the pause %q", ch, c.PerSecond, c.PausedReason)
		}
		if c.Sent != delivered[ch] || c.Sent+c.Failed != want || c.Pending+c.Sending+c.Skipped+c.Unknown != 0 {
			t.Errorf("%s: totals %+v, %d delivered of %d approved", ch, c, delivered[ch], want)
		}
	}
	if want := []recentError{{"sms", "http_400", 1}}; !slices.Equal(last.Errors, want) {
		t.Errorf("errors %v, want %v", last.Errors, want)
	}
}

type recentError struct {
	Channel, Reason string
	Count           int
}

// totals are the data of a totals event.
type totals struct {
	Completed bool
	Channels  map[string]struct {
		Pending, Retrying, Sending, Sent, Failed, Skipped, Unknown int

		PerSecond    float64 `json:"per_second"`
		PausedReason string  `json:"paused_reason"`
	}
	Errors []recentError
}

func readTotals(t *testing.T, e event) (got totals) {
	t.Helper()
	if err := json.Unmarshal([]byte(e.data), &got); err != nil || e.name != "totals" || len(got.Channels) != 2 {
		t.Fatalf("event %v: %v", e, err)
	}
	return got
}

// Claim: the live stream says at once where a campaign stands, ends after the
// completed totals, and is an ordinary error if there is nothing to follow.
func TestEvents(t *testing.T) {
	a := newApp(t)
	a.people()
	draft := a.ready().Campaign.ID
	for path, want := range map[string]struct {
		status int
		code   string
	}{
		unknownID: {404, "not_found"}, "x": {404, "not_found"}, draft: {409, "not_approved"},
	} {
		answer := a.call("GET", "/api/campaigns/"+path+"/events", "")
		answer.wantError(want.status, want.code)
	}

	id := testdb.Campaign(t, a.pool, channel.SMS, 2)
	if _, err := a.pool.Exec(ctx, `UPDATE send_slots SET pause_reason = 'throttled', paused_until = now() + interval '1 hour'`); err != nil {
		t.Fatal(err)
	}
	// The ID may be written in capitals, and is still one campaign.
	res := a.request("GET", "/api/campaigns/"+strings.ToUpper(id)+"/events", "")
	if got := res.Header.Get("Content-Type"); res.StatusCode != 200 || got != "text/event-stream" {
		t.Fatalf("status %d, Content-Type %q", res.StatusCode, got)
	}
	stream := newEvents(t, res.Body)
	if comment, _ := stream.next(); comment != (event{}) {
		t.Errorf("starts with %v", comment)
	}
	first, _ := stream.next()
	if got := readTotals(t, first); got.Completed || got.Channels["sms"].Pending != 2 ||
		got.Channels["sms"].PausedReason != "throttled" || got.Channels["email"].PausedReason != "" {
		t.Errorf("first totals %+v", got)
	}
	if _, err := a.pool.Exec(ctx, `UPDATE messages SET state = 'sent', sent_at = now() + interval '1 hour'`); err != nil {
		t.Fatal(err)
	}
	rest := stream.rest()
	if len(rest) == 0 {
		t.Fatal("no totals after the change")
	}
	if last := readTotals(t, rest[len(rest)-1]); !last.Completed || last.Channels["sms"].PerSecond != 0 || last.Channels["sms"].PausedReason != "" {
		t.Errorf("the stream ended with %+v", last)
	}

	// Finished before anyone watched.
	late := newEvents(t, a.request("GET", "/api/campaigns/"+id+"/events", "").Body).rest()
	if len(late) != 1 || !readTotals(t, late[0]).Completed {
		t.Errorf("a finished campaign streams %v", late)
	}
}

// page is an answer of the recipient list.
type page struct {
	Messages []struct {
		ID        string
		UserID    int64  `json:"user_id"`
		FirstName string `json:"first_name"`
		Channel   string
		Recipient string
		State     string
		LastError *string    `json:"last_error"`
		SentAt    *time.Time `json:"sent_at"`
		Consent   bool
	}
	Page, Pages, Total int
}

// Claim: the recipient list comes in pages that have everybody exactly once, can
// be filtered, and says who accepts the channel now.
func TestMessages(t *testing.T) {
	a := newApp(t)
	id := testdb.Campaign(t, a.pool, channel.SMS, 101)
	testdb.Campaign(t, a.pool, channel.SMS, 3) // of another campaign
	if _, err := a.pool.Exec(ctx, `UPDATE messages SET state = 'sent', sent_at = now() WHERE id IN (
		SELECT id FROM messages WHERE campaign_id = $1 ORDER BY user_id LIMIT 50)`, id); err != nil {
		t.Fatal(err)
	}
	get := func(query string) (p page) {
		t.Helper()
		a.call("GET", "/api/campaigns/"+id+"/messages"+query, "").want(200, &p)
		return p
	}
	seen := map[string]bool{}
	for i, size := range []int{50, 50, 1, 0} {
		p := get(fmt.Sprintf("?page=%d", i+1))
		if len(p.Messages) != size || p.Page != i+1 || p.Pages != 3 || p.Total != 101 {
			t.Errorf("page %d has %d messages, says %d of %d with %d", i+1, len(p.Messages), p.Page, p.Pages, p.Total)
		}
		for _, m := range p.Messages {
			seen[m.ID] = true
		}
	}
	if len(seen) != 101 {
		t.Errorf("the pages have %d different messages, want 101", len(seen))
	}
	for query, want := range map[string][2]int{ // pages and messages in all
		"": {3, 101}, "?state=&channel=&page=": {3, 101}, "?state=sent": {1, 50}, "?state=pending&page=2": {2, 51},
		"?state=failed": {1, 0}, "?channel=sms": {3, 101}, "?channel=email": {1, 0},
	} {
		if p := get(query); p.Pages != want[0] || p.Total != want[1] {
			t.Errorf("%q: %d messages in %d pages, want %d in %d", query, p.Total, p.Pages, want[1], want[0])
		}
	}

	sent := get("?state=sent").Messages[0]
	waiting := get("?state=pending").Messages[0]
	if sent.SentAt == nil || sent.LastError != nil || waiting.SentAt != nil || !waiting.Consent ||
		!strings.HasPrefix(waiting.Recipient, "+90000") || !strings.HasPrefix(waiting.FirstName, "Test") {
		t.Errorf("sent %+v, waiting %+v", sent, waiting)
	}
	var answer map[string]bool
	a.call("PUT", fmt.Sprintf("/api/users/%d/consents/sms", waiting.UserID), `{"granted":false}`).want(200, &answer)
	if now := get("?state=pending").Messages[0]; now.ID != waiting.ID || now.Consent {
		t.Errorf("after the consent was withdrawn: %+v", now)
	}

	for _, query := range []string{"state=x", "state=Sent", "channel=push", "page=0", "page=-1", "page=x", "page=1.5", "page=99999999999"} {
		answer := a.call("GET", "/api/campaigns/"+id+"/messages?"+query, "")
		field, _, _ := strings.Cut(query, "=")
		if problems, _ := answer.wantError(400, "bad_input"); !slices.Equal(problems, []string{field + " invalid"}) {
			t.Errorf("%s: problems %q", query, problems)
		}
	}
	for query, want := range map[string]string{
		"state=sent%zz": " invalid", "state=sent;channel=sms": " invalid", "stat=sent": " unknown", "State=sent": " unknown",
		"state=sent&state=failed": "state invalid", "page=1&page=1": "page invalid",
	} {
		answer := a.call("GET", "/api/campaigns/"+id+"/messages?"+query, "")
		if problems, _ := answer.wantError(400, "bad_input"); !slices.Equal(problems, []string{want}) {
			t.Errorf("%s: problems %q, want %q", query, problems, want)
		}
	}
	answerUnknown := a.call("GET", "/api/campaigns/"+unknownID+"/messages", "")
	answerUnknown.wantError(404, "not_found")
	a.people()
	if body := a.call("GET", "/api/campaigns/"+a.ready().Campaign.ID+"/messages", "").body; strings.TrimSpace(body) !=
		`{"messages":[],"page":1,"pages":1,"total":0}` {
		t.Errorf("a draft has %s", body)
	}
}

// Claim: /metrics of the api has the messages in the database and the model
// calls, and isn't in the request log.
func TestMetricsRoute(t *testing.T) {
	a := newApp(t)
	testdb.Campaign(t, a.pool, channel.SMS, 3)
	newEvents(t, a.generate(a.create("Ankara'daki müşterilere indirim").Campaign.ID, 1, "all").Body).rest()
	got := a.call("GET", "/metrics", "")
	for _, line := range []string{`campaign_messages{channel="sms",state="pending"} 3`,
		`llm_calls_total{call="segment",result="ok"} 1`, `llm_calls_total{call="messages",result="ok"} 1`,
		`llm_calls_total{call="messages",result="cut_off"} 0`, "queue_oldest_due_seconds "} {
		if !strings.Contains(got.body, "\n"+line) {
			t.Errorf("no %s in %s", line, got.body)
		}
	}
	if n, want := strings.Count(got.body, "\nllm_calls_total{"), len(generate.Calls)*len(generate.Results); n != want {
		t.Errorf("%d numbers for the model calls, want %d", n, want)
	}
}

// Claim: a whole campaign leaves nothing in the log about who gets it or what it
// says.
func TestLogsHaveNoPersonalData(t *testing.T) {
	log := captureLog(t)
	a := newApp(t)
	if err := seed.Run(ctx, a.pool, time.Now()); err != nil {
		t.Fatal(err)
	}
	const brief = "Trabzon'daki müşterilere %35 indirim duyur"
	id := a.create(brief).Campaign.ID
	newEvents(t, a.generate(id, 1, "all").Body).rest()
	draft := a.get(id)
	a.call("POST", "/api/campaigns/"+id+"/approve", fmt.Sprintf(`{"revision":%d}`, draft.Campaign.Revision)).want(200, &draft)

	// Faults, because failures are what gets logged.
	fake := a.work(mockprovider.Config{Limit: 1000})
	fake.Script("sms", "500", "drop", "400", "429:1")
	fake.Script("email", "400", "drop")
	newEvents(t, a.request("GET", "/api/campaigns/"+id+"/events", "").Body).rest()
	a.call("GET", "/api/campaigns/"+id+"/messages?state=sent", "").want(200, new(page))

	logged := log.String()
	if !strings.Contains(logged, "attempt failed") || !strings.Contains(logged, "llm call") {
		t.Fatalf("the log misses what it should have: %s", logged)
	}
	for _, private := range []string{brief, "indirim", "+90", "90000", "example.com", draft.Campaign.Draft["sms_body"][:10], draft.Campaign.Draft["email_subject"]} {
		if strings.Contains(logged, private) {
			t.Errorf("the log has %q", private)
		}
	}
	// As whole words, because "Can" is also a name.
	words := map[string]bool{}
	for _, word := range strings.FieldsFunc(logged, func(r rune) bool { return !unicode.IsLetter(r) }) {
		words[word] = true
	}
	rows, _ := a.pool.Query(ctx, `SELECT DISTINCT unnest(string_to_array(first_name || ' ' || last_name, ' ')) FROM users`)
	parts, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil || len(parts) < 50 {
		t.Fatalf("%d parts of names: %v", len(parts), err)
	}
	for _, part := range parts {
		if words[part] {
			t.Errorf("the log has the name %q", part)
		}
	}
}
