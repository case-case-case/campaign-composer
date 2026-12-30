package tracking_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"reflect"
	"runtime/pprof"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"campaigncomposer/internal/channel"
	"campaigncomposer/internal/testdb"
	"campaigncomposer/internal/tracking"
)

const (
	interval = 50 * time.Millisecond
	patience = 30 * time.Second
)

var ctx = context.Background()

func exec(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) {
	t.Helper()
	if _, err := pool.Exec(ctx, sql, args...); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
}

// counter counts the statements that a pool sends.
type counter struct{ n atomic.Int32 }

func (c *counter) TraceQueryStart(ctx context.Context, _ *pgx.Conn, _ pgx.TraceQueryStartData) context.Context {
	c.n.Add(1)
	return ctx
}
func (*counter) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

func counted(t *testing.T, pool *pgxpool.Pool) (*pgxpool.Pool, *counter) {
	t.Helper()
	queries := &counter{}
	config := pool.Config()
	config.ConnConfig.Tracer = queries
	other, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(other.Close)
	return other, queries
}

// next waits for totals. It fails if the channel is closed.
func next(t *testing.T, updates <-chan tracking.Totals) tracking.Totals {
	t.Helper()
	select {
	case totals, ok := <-updates:
		if !ok {
			t.Fatal("the updates have ended")
		}
		return totals
	case <-time.After(patience):
		t.Fatalf("no totals within %s", patience)
	}
	panic("unreachable")
}

// ended waits until the channel is closed, and returns the totals that came
// before that.
func ended(t *testing.T, updates <-chan tracking.Totals) (list []tracking.Totals) {
	t.Helper()
	limit := time.After(patience)
	for {
		select {
		case totals, ok := <-updates:
			if !ok {
				return list
			}
			list = append(list, totals)
		case <-limit:
			t.Fatalf("the updates go on after %s", patience)
		}
	}
}

func eventually(t *testing.T, what string, done func() bool) {
	t.Helper()
	for deadline := time.Now().Add(patience); !done(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("waited %s for %s", patience, what)
		}
	}
}

// goroutines counts the ones that run code of this package.
func goroutines() int {
	var all bytes.Buffer
	_ = pprof.Lookup("goroutine").WriteTo(&all, 2)
	n := 0
	for stack := range strings.SplitSeq(all.String(), "\n\n") {
		if strings.Contains(stack, "internal/tracking.(*Hub)") {
			n++
		}
	}
	return n
}

// Claim: every number means what its comment says.
func TestTotals(t *testing.T) {
	pool := testdb.New(t)
	sms := testdb.Campaign(t, pool, channel.SMS, 40)
	other := testdb.Campaign(t, pool, channel.SMS, 3) // must not be counted
	exec(t, pool, `UPDATE messages SET state = 'sent', sent_at = now() WHERE campaign_id = $1`, other)
	set := func(first, last int, values string) {
		t.Helper()
		exec(t, pool, `UPDATE messages SET `+values+` WHERE id IN (
			SELECT id FROM messages WHERE campaign_id = $1 ORDER BY user_id OFFSET $2 LIMIT $3)`, sms, first-1, last-first+1)
	}
	set(1, 10, `state = 'sent', attempts = 2, sent_at = now()`)
	set(11, 15, `state = 'sent', attempts = 1, sent_at = now() - interval '6 seconds', last_error = 'http_503'`)
	set(16, 18, `attempts = 1, last_error = 'http_500'`)
	set(19, 20, `state = 'sending', attempts = 1, last_error = 'timeout'`)
	set(21, 25, `state = 'failed', attempts = 1, rejections = 1, last_error = 'http_400'`)
	set(26, 26, `state = 'skipped', last_error = 'consent_withdrawn'`)
	set(27, 28, `state = 'unknown', attempts = 8, last_error = 'timeout'`)
	exec(t, pool, `UPDATE send_slots SET pause_reason = 'throttled',
		paused_until = now() + CASE channel WHEN 'sms' THEN interval '1 minute' ELSE interval '-1 second' END`)

	got, err := tracking.ReadTotals(ctx, pool, sms)
	if err != nil {
		t.Fatal(err)
	}
	want := tracking.Totals{
		Channels: map[channel.Channel]tracking.ChannelTotals{
			channel.SMS: {Pending: 15, Retrying: 3, Sending: 2, Sent: 15, Failed: 5, Skipped: 1, Unknown: 2,
				PerSecond: 2, PausedReason: "throttled"},
			channel.Email: {}, // the pause is over
		},
		Errors: []tracking.RecentError{
			{Channel: channel.SMS, Reason: "http_400", Count: 5},
			{Channel: channel.SMS, Reason: "timeout", Count: 4},
			{Channel: channel.SMS, Reason: "http_500", Count: 3},
			{Channel: channel.SMS, Reason: "consent_withdrawn", Count: 1},
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("totals\n%+v, want\n%+v", got, want)
	}

	// Only the largest groups are listed.
	exec(t, pool, `UPDATE messages m SET state = 'failed', last_error = 'http_' || (400 + n / 3)
		FROM (SELECT id, row_number() OVER (ORDER BY user_id) AS n FROM messages WHERE campaign_id = $1) numbered
		WHERE m.id = numbered.id`, sms)
	if got, err = tracking.ReadTotals(ctx, pool, sms); err != nil {
		t.Fatal(err)
	}
	if len(got.Errors) != 10 || got.Errors[0].Reason != "http_401" || got.Errors[9].Reason != "http_410" || !got.Completed {
		t.Errorf("many groups: %+v", got)
	}
}

// Claim: completed means approved, with nothing pending or sending.
func TestCompleted(t *testing.T) {
	pool := testdb.New(t)
	id := testdb.Campaign(t, pool, channel.Email, 2)
	for _, tt := range []struct {
		first, second, status string
		want                  bool
	}{
		{"pending", "sent", "approved", false},
		{"sending", "sent", "approved", false},
		{"unknown", "sent", "approved", true},
		{"failed", "skipped", "approved", true},
		{"sent", "sent", "draft", false},
	} {
		exec(t, pool, `UPDATE messages SET state = CASE WHEN user_id = (SELECT min(user_id) FROM messages) THEN $1 ELSE $2 END`, tt.first, tt.second)
		exec(t, pool, `UPDATE campaigns SET status = $1`, tt.status)
		totals, err := tracking.ReadTotals(ctx, pool, id)
		if err != nil {
			t.Fatal(err)
		}
		if totals.Completed != tt.want {
			t.Errorf("%s, %s and %s: completed is %v", tt.first, tt.second, tt.status, totals.Completed)
		}
	}
}

// Claim: the web app always finds both channels and a list, also when there is
// nothing in them.
func TestTotalsAsJSON(t *testing.T) {
	pool := testdb.New(t)
	totals, err := tracking.ReadTotals(ctx, pool, testdb.Campaign(t, pool, channel.SMS, 1))
	if err != nil {
		t.Fatal(err)
	}
	got, err := json.Marshal(totals)
	if err != nil {
		t.Fatal(err)
	}
	channelJSON := func(pending int) string {
		return fmt.Sprintf(`{"pending":%d,"retrying":0,"sending":0,"sent":0,"failed":0,"skipped":0,"unknown":0,"per_second":0,"paused_reason":""}`, pending)
	}
	if want := `{"completed":false,"channels":{"email":` + channelJSON(0) + `,"sms":` + channelJSON(1) + `},"errors":[]}`; string(got) != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

// Claim: 50 viewers cost as much as one, and nobody watching costs nothing.
func TestHubSharesOneQuery(t *testing.T) {
	db := testdb.New(t)
	id := testdb.Campaign(t, db, channel.SMS, 1)
	pool, queries := counted(t, db)
	hub := tracking.NewHub(pool, interval)
	watching, leave := context.WithCancel(ctx)
	defer leave()

	began := time.Now()
	var viewers sync.WaitGroup
	for range 50 {
		updates := hub.Subscribe(watching, id)
		viewers.Go(func() {
			for range 10 {
				if totals := next(t, updates); totals.Channels[channel.SMS].Pending != 1 {
					t.Errorf("totals %+v", totals)
				}
			}
		})
	}
	viewers.Wait()
	// The first query comes at once, and then one with every tick.
	n, most := queries.n.Load(), int32(time.Since(began)/interval)+1
	if n < 10 || n > most {
		t.Errorf("%d queries, want 10 to %d", n, most)
	}

	leave()
	eventually(t, "the hub to stop", func() bool { return goroutines() == 0 })
	n = queries.n.Load()
	time.Sleep(5 * interval)
	if after := queries.n.Load(); after != n {
		t.Errorf("%d queries while nobody was watching", after-n)
	}
}

// Claim: the last totals are the completed ones, the updates end after them, and
// viewers who leave take everything with them.
func TestStreamEnds(t *testing.T) {
	pool := testdb.New(t)
	id := testdb.Campaign(t, pool, channel.SMS, 1)
	hub := tracking.NewHub(pool, interval)
	first, second := hub.Subscribe(ctx, id), hub.Subscribe(ctx, id)
	if next(t, first).Completed {
		t.Error("completed too early")
	}
	exec(t, pool, `UPDATE messages SET state = 'sent', sent_at = now()`)
	for _, updates := range []<-chan tracking.Totals{first, second} {
		list := ended(t, updates)
		for i, totals := range list {
			if last := i == len(list)-1; totals.Completed != last || last && totals.Channels[channel.SMS].Sent != 1 {
				t.Errorf("totals %d of %d are %+v", i+1, len(list), totals)
			}
		}
		if len(list) == 0 {
			t.Error("no totals at the end")
		}
	}
	eventually(t, "the hub to stop", func() bool { return goroutines() == 0 })

	// Finished before anyone watched.
	late := hub.Subscribe(ctx, id)
	if !next(t, late).Completed {
		t.Error("a finished campaign isn't completed")
	}
	if more := ended(t, late); len(more) != 0 {
		t.Errorf("%d more totals", len(more))
	}

	// Many who come and go at the same time, on two campaigns.
	other := testdb.Campaign(t, pool, channel.SMS, 1)
	var viewers sync.WaitGroup
	for i := range 200 {
		viewers.Go(func() {
			watching, leave := context.WithTimeout(ctx, time.Duration(i%20)*time.Millisecond)
			defer leave()
			ended(t, hub.Subscribe(watching, []string{id, other}[i%2]))
		})
	}
	viewers.Wait()
	eventually(t, "the hub to stop", func() bool { return goroutines() == 0 })
	watching, leave := context.WithCancel(ctx)
	defer leave()
	if got := next(t, hub.Subscribe(watching, other)); got.Completed || got.Channels[channel.SMS].Pending != 1 {
		t.Errorf("after all that: %+v", got)
	}
}

// Claim: a viewer who doesn't read holds up nobody, and gets the newest totals
// when they do. So does somebody who comes later, without a wait.
func TestSlowViewer(t *testing.T) {
	pool := testdb.New(t)
	id := testdb.Campaign(t, pool, channel.SMS, 3)
	hub := tracking.NewHub(pool, interval)
	watching, leave := context.WithCancel(ctx)
	defer leave()
	slow, quick := hub.Subscribe(watching, id), hub.Subscribe(watching, id)
	for sent := range 3 {
		exec(t, pool, `UPDATE messages SET state = 'sent', sent_at = now()
			WHERE id = (SELECT id FROM messages WHERE state = 'pending' LIMIT 1) AND $1`, sent > 0)
		eventually(t, "the quick viewer to see it", func() bool { return next(t, quick).Channels[channel.SMS].Sent == sent })
	}
	next(t, quick) // by now the slow one has got them too
	if got := next(t, slow).Channels[channel.SMS].Sent; got != 2 {
		t.Errorf("the slow viewer sees %d sent, want 2", got)
	}

	patient := tracking.NewHub(pool, time.Hour)
	next(t, patient.Subscribe(watching, id))
	if got := next(t, patient.Subscribe(watching, id)).Channels[channel.SMS].Sent; got != 2 {
		t.Errorf("the late viewer sees %d sent, want 2", got)
	}
}

// Claim: a database error is logged once, and the updates go on after it.
func TestDatabaseError(t *testing.T) {
	var log bytes.Buffer
	before := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&log, nil)))
	t.Cleanup(func() { slog.SetDefault(before) })

	db := testdb.New(t)
	id := testdb.Campaign(t, db, channel.SMS, 1)
	pool, queries := counted(t, db)
	watching, leave := context.WithCancel(ctx)
	updates := tracking.NewHub(pool, interval).Subscribe(watching, id)
	next(t, updates)
	exec(t, db, `ALTER TABLE messages RENAME TO gone`)
	n := queries.n.Load()
	eventually(t, "more queries", func() bool { return queries.n.Load() > n+4 })
	exec(t, db, `ALTER TABLE gone RENAME TO messages`)
	exec(t, db, `UPDATE messages SET state = 'sending'`)
	eventually(t, "the updates to go on", func() bool { return next(t, updates).Channels[channel.SMS].Sending == 1 })

	leave()
	ended(t, updates)
	eventually(t, "the hub to stop", func() bool { return goroutines() == 0 })
	if n := strings.Count(log.String(), "level=ERROR"); n != 1 || !strings.Contains(log.String(), id) {
		t.Errorf("%d errors in the log: %s", n, log.String())
	}
}
