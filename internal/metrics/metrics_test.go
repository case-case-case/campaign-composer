package metrics_test

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"campaigncomposer/internal/channel"
	"campaigncomposer/internal/metrics"
	"campaigncomposer/internal/provider"
	"campaigncomposer/internal/testdb"
)

var ctx = context.Background()

// Some of what internal/generate reports.
var (
	calls   = []string{"segment", "messages"}
	results = []string{"ok", "not_a_campaign", "unavailable"}
)

// scrape returns the numbers by name with labels.
func scrape(t *testing.T, h http.Handler) map[string]float64 {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	body, _ := io.ReadAll(rec.Body)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, body)
	}
	numbers := map[string]float64{}
	for line := range strings.Lines(string(body)) {
		if strings.HasPrefix(line, "#") {
			continue
		}
		at := strings.LastIndex(line, " ")
		n, err := strconv.ParseFloat(strings.TrimSpace(line[at:]), 64)
		if err != nil {
			t.Fatalf("%q: %v", line, err)
		}
		numbers[line[:at]] = n
	}
	return numbers
}

func exec(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) {
	t.Helper()
	if _, err := pool.Exec(ctx, sql, args...); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
}

// Claim: the metrics have the names, labels and values that docs/details.md
// promises, and a number that is still 0 is there too.
func TestMetrics(t *testing.T) {
	pool := testdb.New(t)
	m := metrics.NewAPIWithAge(pool, calls, results, 0)
	empty := scrape(t, m.Handler())
	if want := 2*6 + 1 + len(calls)*len(results); len(empty) != want {
		t.Errorf("%d numbers without any data, want %d: %q", len(empty), want, slices.Sorted(maps.Keys(empty)))
	}
	for name, n := range empty {
		if n != 0 {
			t.Errorf("%s is %v without any data", name, n)
		}
	}

	testdb.Campaign(t, pool, channel.SMS, 5)
	testdb.Campaign(t, pool, channel.Email, 2)
	exec(t, pool, `UPDATE messages SET next_attempt_at = now() + interval '1 hour'`)
	set := func(number int, values string) {
		exec(t, pool, `UPDATE messages SET `+values+` WHERE id = (
			SELECT id FROM messages WHERE channel = 'sms' ORDER BY user_id OFFSET $1 LIMIT 1)`, number)
	}
	set(0, `next_attempt_at = now() - interval '100 seconds'`)
	set(1, `next_attempt_at = now() - interval '50 seconds'`)
	set(2, `state = 'sent', next_attempt_at = now() - interval '1 day'`)
	set(3, `state = 'sending', lease_until = now() + interval '1 minute', next_attempt_at = now() - interval '1 day'`)
	m.Call("messages", "unavailable")
	m.Call("messages", "unavailable")

	got := scrape(t, m.Handler())
	for name, want := range map[string]float64{
		`campaign_messages{channel="sms",state="pending"}`:        3,
		`campaign_messages{channel="sms",state="sent"}`:           1,
		`campaign_messages{channel="sms",state="sending"}`:        1,
		`campaign_messages{channel="email",state="pending"}`:      2,
		`campaign_messages{channel="email",state="unknown"}`:      0,
		`llm_calls_total{call="messages",result="unavailable"}`:   2,
		`llm_calls_total{call="segment",result="not_a_campaign"}`: 0,
	} {
		if n, ok := got[name]; !ok || n != want {
			t.Errorf("%s is %v (there: %v), want %v", name, n, ok, want)
		}
	}
	if n := got["queue_oldest_due_seconds"]; n < 100 || n > 130 {
		t.Errorf("the oldest due message has waited %v seconds, want 100", n)
	}
	// A message that a crashed worker has left behind is due as well.
	set(3, `lease_until = now() - interval '200 seconds'`)
	if n := scrape(t, m.Handler())["queue_oldest_due_seconds"]; n < 200 || n > 230 {
		t.Errorf("with an expired lease: %v seconds, want 200", n)
	}

	w := metrics.NewWorker()
	if n, ok := scrape(t, w.Handler())[`send_attempts_total{channel="sms",outcome="not_sent"}`]; !ok || n != 0 {
		t.Errorf("before the first attempt: %v (there: %v)", n, ok)
	}
	w.Attempt(channel.SMS, provider.Accepted, 30*time.Millisecond)
	w.Attempt(channel.SMS, provider.Accepted, 2*time.Second)
	w.Attempt(channel.Email, provider.Throttled, time.Second)
	got = scrape(t, w.Handler())
	for name, want := range map[string]float64{
		`send_attempts_total{channel="sms",outcome="accepted"}`:    2,
		`send_attempts_total{channel="sms",outcome="uncertain"}`:   0,
		`send_attempts_total{channel="email",outcome="throttled"}`: 1,
		`send_duration_seconds_count{channel="sms"}`:               2,
		`send_duration_seconds_sum{channel="sms"}`:                 2.03,
		`send_duration_seconds_bucket{channel="sms",le="0.05"}`:    1,
		`send_duration_seconds_count{channel="email"}`:             1,
	} {
		if n, ok := got[name]; !ok || n != want {
			t.Errorf("%s is %v (there: %v), want %v", name, n, ok, want)
		}
	}
	for name := range got {
		if strings.Contains(name, "invalid") {
			t.Errorf("%s isn't an outcome", name)
		}
	}
}

type counter struct{ n atomic.Int32 }

func (c *counter) TraceQueryStart(ctx context.Context, _ *pgx.Conn, _ pgx.TraceQueryStartData) context.Context {
	c.n.Add(1)
	return ctx
}
func (*counter) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

// Claim: scraping often doesn't ask the database often, and a database that
// doesn't answer takes away only its own numbers.
func TestDatabaseIsAskedRarely(t *testing.T) {
	var log bytes.Buffer
	before := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&log, nil)))
	t.Cleanup(func() { slog.SetDefault(before) })

	db := testdb.New(t)
	testdb.Campaign(t, db, channel.SMS, 1)
	queries := &counter{}
	config := db.Config()
	config.ConnConfig.Tracer = queries
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()

	const maxAge = 300 * time.Millisecond
	m := metrics.NewAPIWithAge(pool, calls, results, maxAge)
	const pending = `campaign_messages{channel="sms",state="pending"}`
	scrape(t, m.Handler())
	once := queries.n.Load()
	exec(t, db, `UPDATE messages SET state = 'sent'`)
	if n := scrape(t, m.Handler())[pending]; n != 1 || queries.n.Load() != once {
		t.Errorf("a second scrape has %v and made %d more queries", n, queries.n.Load()-once)
	}
	time.Sleep(maxAge)
	if n := scrape(t, m.Handler())[pending]; n != 0 || queries.n.Load() != 2*once {
		t.Errorf("a later scrape has %v after %d queries, want %d", n, queries.n.Load(), 2*once)
	}

	exec(t, db, `ALTER TABLE messages RENAME TO gone`)
	time.Sleep(maxAge)
	got := scrape(t, m.Handler())
	_, stale := got[pending]
	_, counted := got[`llm_calls_total{call="segment",result="ok"}`]
	if stale || !counted || !strings.Contains(log.String(), "can't read the metrics") {
		t.Errorf("without the database: %v, logged %s", got, log.String())
	}
}
