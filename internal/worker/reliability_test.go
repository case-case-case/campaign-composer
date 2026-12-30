package worker

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"campaigncomposer/internal/channel"
	"campaigncomposer/internal/mockprovider"
	"campaigncomposer/internal/provider"
	"campaigncomposer/internal/queue"
	"campaigncomposer/internal/ratelimit"
	"campaigncomposer/internal/testdb"
)

// These tests are the evidence for what the README says about sending. They run
// real workers against a real Postgres and the mock provider, and compare the
// messages in the database with the provider's own log.
//
// They are strict about duplicates, limits, states and counted attempts, and
// patient about time, because the machine may be busy.

var ctx = context.Background()

const (
	patience = time.Minute
	// Docker Desktop sometimes sets the clock of its containers back a little.
	clockStep = 100 * time.Millisecond
	// onItsWay is how long after a pause began a request that had already
	// passed the last check may still arrive. 536 ms were seen on a busy machine.
	// The scripted pauses are much longer, so that most of each one is checked.
	onItsWay = time.Second
)

// stack is what the workers of one test share.
type stack struct {
	pool     *pgxpool.Pool // for the test
	workers  *pgxpool.Pool // for the workers, as large as in compose.yaml
	spy      *spy
	provider *mockprovider.Server
	url      string
	log      *slog.Logger
}

func newStack(t *testing.T, config mockprovider.Config) *stack {
	t.Helper()
	s := &stack{pool: testdb.New(t), spy: &spy{}, provider: mockprovider.New(config)}

	poolConfig := s.pool.Config()
	poolConfig.MaxConns = 20
	poolConfig.ConnConfig.RuntimeParams["application_name"] = "worker"
	poolConfig.ConnConfig.Tracer = s.spy
	workers, err := pgxpool.NewWithConfig(ctx, poolConfig)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(workers.Close)
	s.workers = workers

	server := httptest.NewServer(s.provider)
	t.Cleanup(server.Close)
	s.url = server.URL

	// In every test, whatever happens in it, the log must not say who gets a
	// message or what it says. The words are from testdb.Campaign.
	var logged bytes.Buffer
	s.log = slog.New(slog.NewTextHandler(&logged, &slog.HandlerOptions{Level: slog.LevelDebug}))
	t.Cleanup(func() { // after the workers have stopped
		for _, private := range []string{"900009", "example.com", "Merhaba", "Test"} {
			if strings.Contains(logged.String(), private) {
				t.Errorf("the log contains %q", private)
			}
		}
		if t.Failed() {
			lines := strings.SplitAfter(logged.String(), "\n")
			t.Logf("end of the worker log:\n%s", strings.Join(lines[max(0, len(lines)-60):], ""))
		}
	})
	return s
}

// worker returns a worker that waits less after a failure than a real one.
func (s *stack) worker() *Worker {
	w := New(queue.New(s.workers), ratelimit.New(s.workers), provider.New(s.url, 5*time.Second), s.log)
	w.BackoffBase = 10 * time.Millisecond
	w.OutagePause = 200 * time.Millisecond
	return w
}

// start runs a worker until stop is called or the test ends.
func start(t *testing.T, w *Worker, ch channel.Channel) (stop func()) {
	t.Helper()
	running, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- w.Run(running, ch) }()
	stop = sync.OnceFunc(func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("Run returned %v", err)
		}
	})
	t.Cleanup(stop)
	return stop
}

func eventually(t *testing.T, limit time.Duration, what string, done func() bool) {
	t.Helper()
	for deadline := time.Now().Add(limit); !done(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("waited %s for %s", limit, what)
		}
	}
}

// finish waits until every message has a final state.
func (s *stack) finish(t *testing.T) {
	t.Helper()
	eventually(t, patience, "every message to end", func() bool {
		return s.count(t, `state IN ('pending', 'sending')`) == 0
	})
}

func (s *stack) count(t *testing.T, where string) (n int) {
	t.Helper()
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM messages WHERE `+where).Scan(&n); err != nil {
		t.Fatalf("count messages: %v", err)
	}
	return n
}

func (s *stack) exec(t *testing.T, sql string, args ...any) {
	t.Helper()
	if _, err := s.pool.Exec(ctx, sql, args...); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
}

type message struct {
	ID, Channel, State, Reason string
	Attempts, Rejections       int
}

func (s *stack) messages(t *testing.T) []message {
	t.Helper()
	rows, err := s.pool.Query(ctx, `SELECT id, channel, state, COALESCE(last_error, '') AS reason, attempts, rejections FROM messages`)
	if err != nil {
		t.Fatal(err)
	}
	messages, err := pgx.CollectRows(rows, pgx.RowToStructByName[message])
	if err != nil {
		t.Fatal(err)
	}
	return messages
}

// only returns the message of a test that has one.
func (s *stack) only(t *testing.T) message {
	t.Helper()
	messages := s.messages(t)
	if len(messages) != 1 {
		t.Fatalf("%d messages, want 1", len(messages))
	}
	return messages[0]
}

func (s *stack) requests(ch channel.Channel) []mockprovider.Entry {
	var entries []mockprovider.Entry
	for _, e := range s.provider.Log() {
		if e.Channel == string(ch) {
			entries = append(entries, e)
		}
	}
	return entries
}

// audit compares every message with the provider's log. An attempt is counted
// exactly when a request was made, a message was delivered at most once, and it
// is "sent" exactly when it was delivered.
func (s *stack) audit(t *testing.T) {
	t.Helper()
	requests, deliveries := map[string]int{}, map[string]int{}
	for _, e := range s.provider.Log() {
		requests[e.Key]++
		if e.Delivered {
			deliveries[e.Key]++
		}
	}
	for _, m := range s.messages(t) {
		if m.Attempts != requests[m.ID] {
			t.Errorf("message %s (%s): %d attempts counted, %d requests made", m.ID, m.State, m.Attempts, requests[m.ID])
		}
		if want := map[bool]int{true: 1}[m.State == "sent"]; deliveries[m.ID] != want {
			t.Errorf("message %s (%s): delivered %d times, want %d", m.ID, m.State, deliveries[m.ID], want)
		}
		delete(requests, m.ID)
	}
	if len(requests) != 0 {
		t.Errorf("%d keys at the provider belong to no message", len(requests))
	}
}

// allSent also says that nothing was left out.
func (s *stack) allSent(t *testing.T, n int) {
	t.Helper()
	if sent := s.count(t, `state = 'sent'`); sent != n {
		t.Errorf("%d messages are sent, want %d", sent, n)
	}
	delivered := 0
	for _, e := range s.provider.Log() {
		if e.Delivered {
			delivered++
		}
	}
	if delivered != n {
		t.Errorf("%d deliveries, want %d", delivered, n)
	}
}

// spy sees the statements of the workers just before they run.
type spy struct {
	mu         sync.Mutex
	statements []statement
	// beginAttempt may return a cancelled context, and BeginAttempt fails then.
	beginAttempt func(context.Context, *pgx.Batch) context.Context
}

type statement struct {
	at  time.Time
	sql string
}

// Parts of the statements of the queue and the limiter that no other one has.
const (
	claimSQL = "SKIP LOCKED"
	busySQL  = "FROM send_slots WHERE channel" // looks whether a channel has slots
	undoSQL  = "SET attempts = GREATEST"
	sentSQL  = "state = 'sent'"
)

func (s *spy) TraceQueryStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	s.mu.Lock()
	s.statements = append(s.statements, statement{time.Now(), data.SQL})
	s.mu.Unlock()
	return ctx
}

func (s *spy) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

// BeginAttempt is the only batch that the workers send.
func (s *spy) TraceBatchStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceBatchStartData) context.Context {
	if s.beginAttempt != nil {
		return s.beginAttempt(ctx, data.Batch)
	}
	return ctx
}

func (s *spy) TraceBatchQuery(context.Context, *pgx.Conn, pgx.TraceBatchQueryData) {}
func (s *spy) TraceBatchEnd(context.Context, *pgx.Conn, pgx.TraceBatchEndData)     {}

func (s *spy) count(part string, from, until time.Time) (n int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, st := range s.statements {
		if strings.Contains(st.sql, part) && st.at.After(from) && st.at.Before(until) {
			n++
		}
	}
	return n
}

// Claim: with four workers and a provider that drops connections and fails, no
// message is delivered twice and none is lost, and the retries stay within the
// limit too.
func TestNoDuplicatesUnderFaults(t *testing.T) {
	t.Parallel()
	const messages = 300
	s := newStack(t, mockprovider.Config{MaxDelay: 50 * time.Millisecond, DropRate: 0.05, ErrorRate: 0.05, Limit: 1000, Seed: 1})
	// So many at once that retries without a slot of their own would break the limit.
	s.provider.Script("sms", times("500", 40)...)
	testdb.Campaign(t, s.pool, channel.SMS, messages)
	for range 4 {
		start(t, s.worker(), channel.SMS)
	}
	s.finish(t)

	s.allSent(t, messages)
	s.audit(t)
	log := s.requests(channel.SMS)
	acceptedAndDropped := 0
	for _, e := range log {
		if e.Delivered && e.Status == 0 {
			acceptedAndDropped++
		}
	}
	if acceptedAndDropped == 0 {
		t.Error("the provider never accepted a message and dropped the connection, so this proves nothing")
	}
	if most := busiestSecond(log); most > 100 {
		t.Errorf("%d requests within one second, want at most 100", most)
	}
}

// Claim: four workers together never make more than 100 requests in any one
// second, and still use most of what the limit allows.
func TestRateLimitAcrossWorkers(t *testing.T) {
	// Not parallel: this is the only test that measures speed.
	const messages = 500
	// The mock allows far more, so that breaking the limit has no consequence
	// that would slow the workers down and hide it.
	s := newStack(t, mockprovider.Config{MinDelay: 20 * time.Millisecond, MaxDelay: 150 * time.Millisecond, Limit: 100_000})
	testdb.Campaign(t, s.pool, channel.SMS, messages)
	began := time.Now()
	for range 4 {
		start(t, s.worker(), channel.SMS)
	}
	s.finish(t)
	if took := time.Since(began); took > 12*time.Second {
		t.Errorf("took %s, want at most 12s", took)
	}

	s.allSent(t, messages)
	s.audit(t)
	log := s.requests(channel.SMS)
	if len(log) != messages {
		t.Errorf("the log has %d requests, want %d", len(log), messages)
	}
	most := busiestSecond(log)
	if most > 100 {
		t.Errorf("%d requests within one second, want at most 100", most)
	}
	t.Logf("%d requests in %s, at most %d in one second", len(log), log[len(log)-1].At.Sub(log[0].At), most)
}

// busiestSecond is the largest number of requests in a second that starts with
// one of them.
func busiestSecond(log []mockprovider.Entry) (most int) {
	end := 0
	for i, first := range log {
		for end < len(log) && log[end].At.Sub(first.At) < time.Second {
			end++
		}
		most = max(most, end-i)
	}
	return most
}

// Claim: a worker that is too late for its slot doesn't send. It takes a new
// slot, and the attempt that it didn't make isn't counted.
func TestLateWorkerTakesNewSlot(t *testing.T) {
	t.Parallel()
	s := newStack(t, mockprovider.Config{Limit: 1000})
	testdb.Campaign(t, s.pool, channel.SMS, 1)
	w := s.worker()
	var slots atomic.Int32
	w.beforeSend = func() {
		if slots.Add(1) == 1 {
			time.Sleep(200 * time.Millisecond)
		}
	}
	start(t, w, channel.SMS)
	s.finish(t)

	if m := s.only(t); m.State != "sent" || m.Attempts != 1 {
		t.Errorf("%s after %d attempts, want sent after 1", m.State, m.Attempts)
	}
	if slots.Load() < 2 {
		t.Error("sent on the slot that had expired")
	}
	s.audit(t)
}

// Claim: a worker that was frozen doesn't send everything it missed at once,
// which would break the limit.
func TestStalledWorkerDoesNotBurst(t *testing.T) {
	t.Parallel()
	const messages = 150
	s := newStack(t, mockprovider.Config{Limit: 100_000})
	testdb.Campaign(t, s.pool, channel.SMS, messages)
	w := s.worker()
	w.Batch, w.MaxInFlight = messages, messages
	var stalled atomic.Int32
	thaw := make(chan struct{})
	w.beforeSend = func() {
		switch n := stalled.Add(1); {
		case n < messages:
			<-thaw
		case n == messages:
			time.Sleep(200 * time.Millisecond) // the last slot has to expire too
			close(thaw)
		}
	}
	start(t, w, channel.SMS)
	s.finish(t)

	s.allSent(t, messages)
	s.audit(t)
	if most := busiestSecond(s.requests(channel.SMS)); most > 100 {
		t.Errorf("%d requests within one second, want at most 100", most)
	}
}

// Claim: when the provider says 429, every worker leaves that channel alone for
// as long as it asked, and the other channel isn't paused with it.
func TestThrottlePausesChannel(t *testing.T) {
	t.Parallel()
	const each = 150
	const pause = 3 * time.Second // less than MaxWait, so the workers wait with slots
	s := newStack(t, mockprovider.Config{Limit: 1000})
	testdb.Campaign(t, s.pool, channel.SMS, each)
	testdb.Campaign(t, s.pool, channel.Email, each)
	s.provider.Script("sms", append(times("ok", 20), throttle(pause))...)
	for range 4 {
		w := s.worker()
		start(t, w, channel.SMS)
		start(t, w, channel.Email)
	}
	s.finish(t)

	s.allSent(t, 2*each)
	s.audit(t)
	refused, until := s.pauseAfter429(t)
	if lasted := until.Sub(refused.At); lasted < pause-clockStep {
		t.Errorf("the pause ended %s after the 429, want at least %s", lasted, pause)
	}
	from := refused.At.Add(onItsWay)
	if n := between(s.requests(channel.SMS), from, until.Add(-clockStep)); n != 0 {
		t.Errorf("%d requests during the pause", n)
	}
	var otherPaused bool
	err := s.pool.QueryRow(ctx, `SELECT pause_reason IS NOT NULL FROM send_slots WHERE channel = 'email'`).Scan(&otherPaused)
	if err != nil {
		t.Fatal(err)
	}
	resumed := s.firstAfter(t, channel.SMS, from)
	if otherPaused || between(s.requests(channel.Email), refused.At, resumed) == 0 {
		t.Error("the other channel stopped too")
	}
	for _, m := range s.messages(t) {
		if m.ID == refused.Key && (m.Attempts != 2 || m.Rejections != 1) {
			t.Errorf("the refused message has %d attempts and %d rejections, want 2 and 1", m.Attempts, m.Rejections)
		}
	}
}

// Claim: a channel that can't send doesn't hold up the other one.
func TestChannelsAreIndependent(t *testing.T) {
	t.Parallel()
	const each = 30
	s := newStack(t, mockprovider.Config{Limit: 1000})
	s.exec(t, `UPDATE send_slots SET paused_until = now() + interval '1 hour' WHERE channel = 'sms'`)
	testdb.Campaign(t, s.pool, channel.SMS, each)
	testdb.Campaign(t, s.pool, channel.Email, each)
	w := s.worker()
	stops := []func(){start(t, w, channel.SMS), start(t, w, channel.Email)}
	eventually(t, patience, "every email to be sent", func() bool {
		return s.count(t, `channel = 'email' AND state = 'sent'`) == each
	})
	for _, stop := range stops {
		stop()
	}

	if n := len(s.requests(channel.SMS)); n != 0 {
		t.Errorf("%d requests on the paused channel", n)
	}
	if n := s.count(t, `channel = 'sms' AND state = 'pending' AND attempts = 0`); n != each {
		t.Errorf("%d messages of the paused channel are waiting, want %d", n, each)
	}
	s.audit(t)
}

func times(fault string, n int) []string {
	return strings.Split(strings.Repeat(fault+" ", n-1)+fault, " ")
}

// throttle is the fault of a 429 that asks for a pause of whole seconds.
func throttle(pause time.Duration) string {
	return fmt.Sprintf("429:%d", pause/time.Second)
}

func between(log []mockprovider.Entry, from, until time.Time) (n int) {
	for _, e := range log {
		if e.At.After(from) && e.At.Before(until) {
			n++
		}
	}
	return n
}

func (s *stack) firstAfter(t *testing.T, ch channel.Channel, from time.Time) time.Time {
	t.Helper()
	for _, e := range s.requests(ch) {
		if e.At.After(from) {
			return e.At
		}
	}
	t.Fatalf("no %s request after the pause", ch)
	return time.Time{}
}

// pauseAfter429 returns the only 429 on the SMS channel and the end of the
// pause that followed.
func (s *stack) pauseAfter429(t *testing.T) (refused mockprovider.Entry, until time.Time) {
	t.Helper()
	n := 0
	for _, e := range s.requests(channel.SMS) {
		if e.Status == http.StatusTooManyRequests {
			refused = e
			n++
		}
	}
	if n != 1 {
		t.Fatalf("%d requests got a 429, want 1", n)
	}
	var reason string
	err := s.pool.QueryRow(ctx, `SELECT paused_until, COALESCE(pause_reason, '') FROM send_slots WHERE channel = 'sms'`).
		Scan(&until, &reason)
	if err != nil {
		t.Fatal(err)
	}
	if reason != ratelimit.ReasonThrottled {
		t.Errorf("the reason of the pause is %q, want %q", reason, ratelimit.ReasonThrottled)
	}
	return refused, until
}

// Claim: after a pause that is too long to wait for with reserved slots, all
// workers go on, and meanwhile they don't keep claiming and returning messages.
func TestLongPauseRecovers(t *testing.T) {
	t.Parallel()
	const messages, workers = 150, 4
	// Sending takes two quick answers of the database, so a busy machine can need
	// seconds to resume. Waiting for a second pause would still be too late.
	const pause, resume = 6 * time.Second, 5 * time.Second
	s := newStack(t, mockprovider.Config{Limit: 1000})
	testdb.Campaign(t, s.pool, channel.SMS, messages)
	s.provider.Script("sms", append(times("ok", 20), throttle(pause))...)
	for range workers {
		w := s.worker()
		w.Limiter.MaxWait = 200 * time.Millisecond
		start(t, w, channel.SMS)
	}
	s.finish(t)

	s.allSent(t, messages)
	s.audit(t)
	refused, until := s.pauseAfter429(t)
	from := refused.At.Add(onItsWay)
	if n := between(s.requests(channel.SMS), from, until.Add(-clockStep)); n != 0 {
		t.Errorf("%d requests during the pause", n)
	}
	if after := s.firstAfter(t, channel.SMS, from).Sub(refused.At); after > pause+resume {
		t.Errorf("sending resumed %s after the pause of %s began, want at most %s", after, pause, pause+resume)
	}
	// Each worker may find out once or twice that the channel is paused.
	if n := s.spy.count(claimSQL, from, until); n > 3*workers {
		t.Errorf("%d claims during the pause, want at most %d", n, 3*workers)
	}
}

// Claim: the message waits for the longer of the backoff and what the provider
// asked. The channel waits for what the provider asked, and for the backoff only
// if it didn't say. A 500 doesn't stop the channel.
func TestWaitsAfterAFailure(t *testing.T) {
	t.Parallel()
	type span [2]time.Duration // the shortest and the longest wait
	const s = time.Second
	tests := []struct {
		name, fault    string
		attempts       int // before this one
		base           time.Duration
		message, pause span
	}{
		{"asked for more than the backoff", "429:30", 0, 10 * time.Millisecond, span{30 * s, 30 * s}, span{30 * s, 30 * s}},
		{"asked for less than the backoff", "429:1", 0, 30 * s, span{30 * s, 45 * s}, span{1 * s, 1 * s}},
		{"asked for nothing", "429none", 0, 30 * s, span{30 * s, 45 * s}, span{30 * s, 45 * s}},
		{"asked for zero seconds", "429:0", 0, 30 * s, span{30 * s, 45 * s}, span{30 * s, 45 * s}},
		{"fourth attempt fails", "500", 3, 5 * s, span{40 * s, 60 * s}, span{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			s := newStack(t, mockprovider.Config{Limit: 1000})
			testdb.Campaign(t, s.pool, channel.SMS, 1)
			s.exec(t, `UPDATE messages SET attempts = $1`, tt.attempts)
			s.provider.Script("sms", tt.fault)
			w := s.worker()
			w.BackoffBase = tt.base

			var before, after, message, pause time.Time
			clock := func(to *time.Time) {
				if err := s.pool.QueryRow(ctx, `SELECT clock_timestamp()`).Scan(to); err != nil {
					t.Fatal(err)
				}
			}
			clock(&before)
			stop := start(t, w, channel.SMS)
			eventually(t, patience, "the failure to be recorded", func() bool {
				return s.count(t, `state = 'pending' AND last_error IS NOT NULL`) == 1
			})
			clock(&after)
			stop()
			err := s.pool.QueryRow(ctx, `SELECT next_attempt_at, paused_until FROM messages JOIN send_slots USING (channel)`).
				Scan(&message, &pause)
			if err != nil {
				t.Fatal(err)
			}
			check := func(what string, got time.Time, want span) {
				if got.Before(before.Add(want[0]-clockStep)) || got.After(after.Add(want[1]+clockStep)) {
					t.Errorf("%s waits for %s, want between %s and %s", what, got.Sub(after), want[0], want[1])
				}
			}
			check("the message", message, tt.message)
			if tt.pause != (span{}) {
				check("the channel", pause, tt.pause)
			} else if pause.After(before) {
				t.Error("the channel was paused")
			}
		})
	}
}

// Claim: a worker claims nothing while the channel is paused for long, and
// notices within seconds when the pause is lifted.
func TestNoticesThatAPauseWasLifted(t *testing.T) {
	t.Parallel()
	s := newStack(t, mockprovider.Config{Limit: 1000})
	const setPause = `UPDATE send_slots SET paused_until = now() + $1::interval WHERE channel = 'sms'`
	s.exec(t, setPause, time.Hour)
	testdb.Campaign(t, s.pool, channel.SMS, 1)
	start(t, s.worker(), channel.SMS)
	eventually(t, patience, "the message to be given back", func() bool {
		return s.count(t, `state = 'pending' AND next_attempt_at > now() + interval '50 minutes'`) == 1
	})
	givenBack := time.Now()
	time.Sleep(2 * time.Second) // longer than one step of the wait
	if n := s.spy.count(claimSQL, givenBack, time.Now()); n != 0 {
		t.Errorf("%d claims during the pause", n)
	}
	s.exec(t, setPause, -time.Second)
	s.exec(t, `UPDATE messages SET next_attempt_at = now() - interval '1 second'`)
	lifted := time.Now()
	s.finish(t)
	if took := time.Since(lifted); took > 10*time.Second {
		t.Errorf("noticed after %s", took)
	}
	s.allSent(t, 1)
}

// Claim: a worker that was refused goes on as soon as the channel would give it
// slots again, also while other workers keep reserving. If it waited until
// nothing is reserved, the others would do all the work.
func TestRefusedWorkerGetsItsShare(t *testing.T) {
	t.Parallel()
	s := newStack(t, mockprovider.Config{Limit: 1000})
	testdb.Campaign(t, s.pool, channel.SMS, 1)
	w := s.worker()
	w.Limiter.MaxWait = 2 * time.Second
	// As other workers do, but never less than this far ahead.
	reservedFor := func(d time.Duration) {
		s.exec(t, `UPDATE send_slots SET next_slot_at = GREATEST(next_slot_at, clock_timestamp() + $1::interval)
			WHERE channel = 'sms'`, d)
	}
	reservedFor(3 * time.Second)
	start(t, w, channel.SMS)
	eventually(t, patience, "the message to be given back", func() bool {
		return s.count(t, `state = 'pending' AND next_attempt_at > now()`) == 1
	})
	s.exec(t, `UPDATE messages SET next_attempt_at = now() - interval '1 second'`)
	eventually(t, 20*time.Second, "the refused worker to send", func() bool {
		reservedFor(time.Second)
		return s.count(t, `state = 'sent'`) == 1
	})
}

// Claim: when the provider takes a message and the answer is lost, the retry
// uses the same key, so there is one delivery and the message ends as sent.
func TestAcceptThenDrop(t *testing.T) {
	t.Parallel()
	s := newStack(t, mockprovider.Config{Limit: 1000})
	testdb.Campaign(t, s.pool, channel.SMS, 1)
	s.provider.Script("sms", "drop")
	start(t, s.worker(), channel.SMS)
	s.finish(t)

	if m := s.only(t); m.State != "sent" || m.Attempts != 2 || m.Rejections != 0 {
		t.Errorf("%s after %d attempts with %d rejections, want sent, 2 and 0", m.State, m.Attempts, m.Rejections)
	}
	s.allSent(t, 1)
	s.audit(t)
}

// Claim: a clear refusal doesn't hide that an earlier attempt may have arrived.
func TestTimeoutThen400(t *testing.T) {
	t.Parallel()
	s := newStack(t, mockprovider.Config{Limit: 1000})
	testdb.Campaign(t, s.pool, channel.SMS, 1)
	s.provider.Script("sms", "slow:1h", "400")
	w := s.worker()
	w.Provider = provider.New(s.url, 2*time.Second)
	start(t, w, channel.SMS)
	s.finish(t)

	if m := s.only(t); m.State != "unknown" || m.Attempts != 2 || m.Rejections != 1 || m.Reason != "http_400" {
		t.Errorf("got %+v, want unknown after 2 attempts, 1 rejection and http_400", m)
	}
}

// Claim: while the provider can't be reached, messages wait. Failed connections
// use up no attempts, and the channel is marked as unreachable.
func TestOutageUsesNoAttempts(t *testing.T) {
	t.Parallel()
	const messages = 50
	s := newStack(t, mockprovider.Config{Limit: 1000})
	testdb.Campaign(t, s.pool, channel.SMS, messages)
	address, open := reservedPort(t, 0)
	for range 2 {
		w := s.worker()
		w.Provider = provider.New("http://"+address, 5*time.Second)
		start(t, w, channel.SMS)
	}

	down := time.Now()
	// On macOS the attempts to connect are not refused, but time out after 2 s.
	eventually(t, patience, "the channel to be marked as unreachable", func() (marked bool) {
		err := s.pool.QueryRow(ctx, `SELECT COALESCE(pause_reason = $1, false) FROM send_slots WHERE channel = 'sms'`,
			ratelimit.ReasonUnreachable).Scan(&marked)
		if err != nil {
			t.Fatal(err)
		}
		return marked
	})
	time.Sleep(time.Until(down.Add(2 * time.Second)))
	server := &http.Server{Handler: s.provider}
	t.Cleanup(func() { server.Close() })
	go server.Serve(open())
	s.finish(t)

	s.allSent(t, messages)
	s.audit(t)
	if n := s.count(t, `attempts <> 1`); n != 0 {
		t.Errorf("%d messages don't have exactly 1 attempt", n)
	}
}

// Claim: when the provider stops in the middle of a campaign and comes back, every
// message ends as sent and none is delivered twice, although some answers were
// lost. The provider still knows the keys that it had accepted.
func TestProviderRestarts(t *testing.T) {
	t.Parallel()
	const messages = 300
	// So slow that many requests are waiting for their answer at any moment.
	s := newStack(t, mockprovider.Config{MinDelay: 500 * time.Millisecond, MaxDelay: 500 * time.Millisecond, Limit: 1000})
	testdb.Campaign(t, s.pool, channel.SMS, messages)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: s.provider}
	t.Cleanup(func() { server.Close() })
	go server.Serve(listener)
	for range 2 {
		w := s.worker()
		w.Provider = provider.New("http://"+listener.Addr().String(), 5*time.Second)
		start(t, w, channel.SMS)
	}

	eventually(t, patience, "the middle of the campaign", func() bool { return s.count(t, `state = 'sent'`) >= 50 })
	server.Close() // cuts the connections too
	_, open := reservedPort(t, listener.Addr().(*net.TCPAddr).Port)
	eventually(t, patience, "the workers to notice", func() bool {
		return s.count(t, `EXISTS (SELECT FROM send_slots WHERE channel = 'sms' AND pause_reason = 'unreachable')`) > 0
	})
	if sent := s.count(t, `state = 'sent'`); sent == messages {
		t.Fatal("everything was sent before the provider stopped")
	}
	again := &http.Server{Handler: s.provider}
	t.Cleanup(func() { again.Close() })
	go again.Serve(open())
	s.finish(t)

	s.allSent(t, messages)
	// Not audit: a request that meets the closing connection is counted, because it
	// may have arrived, and the provider never sees it.
	requests, deliveries, repeated := map[string]int{}, map[string]int{}, 0
	for _, e := range s.requests(channel.SMS) {
		if requests[e.Key]++; e.Delivered {
			deliveries[e.Key]++
		} else if deliveries[e.Key] > 0 {
			repeated++
		}
	}
	for _, m := range s.messages(t) {
		if deliveries[m.ID] != 1 || m.Attempts < requests[m.ID] {
			t.Errorf("message %s: delivered %d times, %d attempts counted, %d requests made", m.ID, deliveries[m.ID], m.Attempts, requests[m.ID])
		}
	}
	if repeated == 0 {
		t.Error("no message was sent again after its answer was lost, so this proves nothing about duplicates")
	}
}

// reservedPort returns an address that refuses connections until open is called.
// The port stays reserved meanwhile, so that no parallel test can get it. It is a
// free one if port is 0, or else one that a server of this test has just left.
func reservedPort(t *testing.T, port int) (address string, open func() net.Listener) {
	t.Helper()
	fatal := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	socket, err := syscall.Socket(syscall.AF_INET, syscall.SOCK_STREAM, 0)
	fatal(err)
	file := os.NewFile(uintptr(socket), "reserved port")
	t.Cleanup(func() { file.Close() })
	if port != 0 { // the old connections may still hold it for a while
		fatal(syscall.SetsockoptInt(socket, syscall.SOL_SOCKET, syscall.SO_REUSEADDR, 1))
	}
	fatal(syscall.Bind(socket, &syscall.SockaddrInet4{Addr: [4]byte{127, 0, 0, 1}, Port: port}))
	bound, err := syscall.Getsockname(socket)
	fatal(err)
	address = (&net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: bound.(*syscall.SockaddrInet4).Port}).String()
	return address, func() net.Listener {
		fatal(syscall.Listen(socket, 128))
		listener, err := net.FileListener(file)
		fatal(err)
		return listener
	}
}

// Claim: when a worker dies in the middle of an attempt, another one finishes
// the message after the lease has run out, and there is one delivery.
func TestCrashRecovery(t *testing.T) {
	t.Parallel()
	for name, requestLeft := range map[string]bool{"after the request": true, "before the request": false} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := newStack(t, mockprovider.Config{Limit: 1000})
			testdb.Campaign(t, s.pool, channel.SMS, 1)

			// The worker that dies.
			q := queue.New(s.pool)
			q.Lease = time.Second
			claimed, err := q.Claim(ctx, channel.SMS, 1)
			if err != nil || len(claimed) != 1 {
				t.Fatalf("Claim returned %d messages, error %v", len(claimed), err)
			}
			m := claimed[0]
			if gate, err := q.BeginAttempt(ctx, m); gate != queue.Go || err != nil {
				t.Fatalf("BeginAttempt = %q, %v", gate, err)
			}
			requests := 1
			if requestLeft {
				requests = 2
				result := provider.New(s.url, 5*time.Second).Send(ctx, provider.Request{
					ID: m.ID, Channel: string(m.Channel), Recipient: m.Recipient, Subject: m.Subject, Body: m.Body})
				if result.Outcome != provider.Accepted {
					t.Fatalf("Send = %+v", result)
				}
			}

			w := s.worker()
			w.Queue.Lease = time.Second
			start(t, w, channel.SMS)
			s.finish(t)

			// The attempt of the dead worker counts either way: nobody can know
			// whether its request left.
			if m := s.only(t); m.State != "sent" || m.Attempts != 2 {
				t.Errorf("%s after %d attempts, want sent after 2", m.State, m.Attempts)
			}
			s.allSent(t, 1)
			if n := len(s.requests(channel.SMS)); n != requests {
				t.Errorf("%d requests, want %d", n, requests)
			}
		})
	}
}

// Claim: when a lease ends during a slow request and a second worker sends the
// message too, both use the same key, and the late result of the first worker
// changes nothing.
func TestLeaseEndsDuringTheRequest(t *testing.T) {
	t.Parallel()
	s := newStack(t, mockprovider.Config{Limit: 1000})
	testdb.Campaign(t, s.pool, channel.SMS, 1)
	s.provider.Script("sms", "slow:3s", "ok")
	var results atomic.Int32
	var stops []func()
	for range 2 {
		w := s.worker()
		w.Queue.Lease = time.Second
		w.OnResult = func(channel.Channel, provider.Outcome, time.Duration) { results.Add(1) }
		stops = append(stops, start(t, w, channel.SMS))
	}
	s.finish(t)
	row := func() (text string) {
		if err := s.pool.QueryRow(ctx, `SELECT to_jsonb(m)::text FROM messages m`).Scan(&text); err != nil {
			t.Fatal(err)
		}
		return text
	}
	before := row()
	if results.Load() != 1 {
		t.Fatal("the slow request ended first, so this proves nothing")
	}
	eventually(t, patience, "the slow answer", func() bool { return results.Load() == 2 })
	for _, stop := range stops {
		stop() // waits until the late result has been dealt with
	}
	if after := row(); after != before {
		t.Errorf("the late result changed the message from %s to %s", before, after)
	}
	s.allSent(t, 1)
	s.audit(t)
}

// Claim: a worker drops a message at once when it learns that somebody else has
// it now. It doesn't keep trying to record its result.
func TestLostLeaseEndsTheWork(t *testing.T) {
	t.Parallel()
	s := newStack(t, mockprovider.Config{Limit: 1000})
	testdb.Campaign(t, s.pool, channel.SMS, 1)
	s.provider.Script("sms", "slow:1s")
	stop := start(t, s.worker(), channel.SMS)
	eventually(t, patience, "the request", func() bool { return len(s.provider.Log()) == 1 })
	s.exec(t, `UPDATE messages SET lease_token = gen_random_uuid()`)

	requested := time.Now()
	stop()
	if took := time.Since(requested); took > 5*time.Second {
		t.Errorf("Run returned after %s, want soon after the answer", took)
	}
	if m := s.only(t); m.State != "sending" {
		t.Errorf("the message is %s, want sending, as its new owner left it", m.State)
	}
}

// Claim: nobody who has withdrawn consent gets another request, not even a
// retry, and the final state still says whether they may have got the message.
func TestConsentWithdrawn(t *testing.T) {
	t.Parallel()
	const withdraw = `UPDATE consents SET granted = false`
	tests := []struct {
		name, fault, state string
		requests           int
	}{
		{"before sending", "", "skipped", 0},
		{"after a 429", "429none", "skipped", 1},
		{"after a drop", "drop", "unknown", 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			s := newStack(t, mockprovider.Config{Limit: 1000})
			testdb.Campaign(t, s.pool, channel.SMS, 1)
			w := s.worker()
			if tt.fault == "" {
				s.exec(t, withdraw)
			} else {
				s.provider.Script("sms", tt.fault)
				// Between the answer and its recording, so before any retry.
				w.OnResult = func(channel.Channel, provider.Outcome, time.Duration) {
					if _, err := s.pool.Exec(ctx, withdraw); err != nil {
						t.Error(err)
					}
				}
			}
			start(t, w, channel.SMS)
			s.finish(t)

			if m := s.only(t); m.State != tt.state || m.Attempts != tt.requests || m.Reason != "consent_withdrawn" {
				t.Errorf("got %+v, want %s after %d attempts and consent_withdrawn", m, tt.state, tt.requests)
			}
			if n := len(s.requests(channel.SMS)); n != tt.requests {
				t.Errorf("%d requests, want %d", n, tt.requests)
			}
		})
	}
}

// Claim: when every database connection is cut, again and again, the workers
// go on by themselves, and nothing is lost, repeated or counted wrongly.
func TestDatabaseConnectionsDrop(t *testing.T) {
	t.Parallel()
	const messages = 400
	s := newStack(t, mockprovider.Config{MinDelay: 20 * time.Millisecond, MaxDelay: 100 * time.Millisecond, Limit: 1000})
	testdb.Campaign(t, s.pool, channel.SMS, messages)
	for range 4 {
		start(t, s.worker(), channel.SMS)
	}
	for sent := range 5 {
		// Some progress first, so that each cut meets working workers.
		eventually(t, patience, "the workers to go on", func() bool {
			return s.count(t, `state = 'sent'`) > sent*50
		})
		var cut int
		err := s.pool.QueryRow(ctx, `SELECT count(pg_terminate_backend(pid)) FROM pg_stat_activity
			WHERE datname = current_database() AND application_name = 'worker'`).Scan(&cut)
		if err != nil || cut == 0 {
			t.Fatalf("cut %d connections, error %v", cut, err)
		}
		if s.count(t, `state IN ('pending', 'sending')`) == 0 {
			t.Fatal("the workers had already finished")
		}
	}
	s.finish(t)

	s.allSent(t, messages)
	s.audit(t)
}

// Claim: without a clear permission from the database there is no request, and
// an attempt that was counted just before the answer got lost is taken back.
func TestNoRequestWithoutPermission(t *testing.T) {
	t.Parallel()
	for name, counted := range map[string]bool{"the database did nothing": false, "only the answer was lost": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := newStack(t, mockprovider.Config{Limit: 1000})
			testdb.Campaign(t, s.pool, channel.SMS, 1)
			var calls atomic.Int32
			s.spy.beginAttempt = func(ctx context.Context, batch *pgx.Batch) context.Context {
				if calls.Add(1) > 1 {
					return ctx
				}
				if counted {
					id := batch.QueuedQueries[0].Arguments[0]
					if _, err := s.pool.Exec(ctx, `UPDATE messages SET attempts = attempts + 1 WHERE id = $1`, id); err != nil {
						t.Error(err)
					}
				}
				cancelled, cancel := context.WithCancel(ctx)
				cancel()
				return cancelled
			}
			start(t, s.worker(), channel.SMS)
			s.finish(t)

			// On a slow machine the slot of the second attempt can expire too.
			if calls.Load() < 2 {
				t.Error("BeginAttempt was called only once: sent without permission")
			}
			s.allSent(t, 1)
			s.audit(t) // one attempt counted, one request made
		})
	}
}

// Claim: a database that hangs doesn't hang the worker. Each call has a limit,
// the worker tries again, and in the end every request is still counted once.
func TestDatabaseHangs(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, table string
		when        string // the lock is taken
		part        string // of the statement that shows that the worker went on
		times       int
	}{
		{"during a claim", "messages", "before the start", claimSQL, 2},
		{"during a reservation", "send_slots", "before the start", busySQL, 2},
		{"during the last check", "messages", "before the last check", undoSQL, 1},
		{"while recording", "messages", "after the request", sentSQL, 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			s := newStack(t, mockprovider.Config{Limit: 1000})
			testdb.Campaign(t, s.pool, channel.SMS, 1)
			w := s.worker()
			w.queryLimit = 300 * time.Millisecond
			// A claim can still succeed at the moment when it is given up.
			w.Queue.Lease = 10 * time.Second

			tx, err := s.pool.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer tx.Rollback(ctx)
			locked := make(chan struct{})
			lock := sync.OnceFunc(func() {
				if _, err := tx.Exec(ctx, `LOCK TABLE `+tt.table); err != nil {
					t.Error(err)
				}
				close(locked)
			})
			switch tt.when {
			case "before the start":
				lock()
			case "before the last check":
				s.spy.beginAttempt = func(ctx context.Context, _ *pgx.Batch) context.Context {
					lock()
					return ctx
				}
			case "after the request":
				w.OnResult = func(channel.Channel, provider.Outcome, time.Duration) { lock() }
			}
			began := time.Now()
			start(t, w, channel.SMS)
			<-locked
			eventually(t, 20*time.Second, "the worker to give up a call", func() bool {
				return s.spy.count(tt.part, began, time.Now()) >= tt.times
			})
			if err := tx.Rollback(ctx); err != nil {
				t.Fatal(err)
			}
			s.finish(t)
			s.allSent(t, 1)
			s.audit(t)
		})
	}
}

// Claim: a stop request loses nothing. Requests that have started are finished
// and recorded, everything else is free for other workers at once.
func TestShutdown(t *testing.T) {
	t.Parallel()
	t.Run("in the middle of a campaign", func(t *testing.T) {
		t.Parallel()
		const messages = 200
		s := newStack(t, mockprovider.Config{MinDelay: 500 * time.Millisecond, MaxDelay: 500 * time.Millisecond, Limit: 1000})
		testdb.Campaign(t, s.pool, channel.SMS, messages)
		stop := start(t, s.worker(), channel.SMS)
		eventually(t, patience, "some answers", func() bool { return s.count(t, `state = 'sent'`) >= 20 })
		requested := time.Now()
		stop()
		if took := time.Since(requested); took > 10*time.Second {
			t.Errorf("Run returned after %s, want at most 10s", took)
		}

		s.audit(t) // every request has its result
		if n := s.count(t, `state = 'sending'`); n != 0 {
			t.Errorf("%d messages are still leased", n)
		}
		waiting := s.count(t, `state = 'pending' AND attempts = 0 AND next_attempt_at <= now() + interval '100 milliseconds'`)
		if sent := s.count(t, `state = 'sent'`); waiting == 0 || sent+waiting != messages {
			t.Errorf("%d messages are sent and %d are due, want %d together and some of each", sent, waiting, messages)
		}

		start(t, s.worker(), channel.SMS)
		s.finish(t)
		s.allSent(t, messages)
		s.audit(t)
	})
	// Waiting for a slot that has already started doesn't notice the stop.
	t.Run("when a slot has started", func(t *testing.T) {
		t.Parallel()
		s := newStack(t, mockprovider.Config{Limit: 1000})
		testdb.Campaign(t, s.pool, channel.SMS, 1)
		w := s.worker()
		w.Limiter.Grace = time.Hour
		stopping, cancel := context.WithCancel(ctx)
		r := w.newRun(stopping, ctx, channel.SMS)
		jobs := r.next()
		if len(jobs) != 1 {
			t.Fatalf("got %d messages, want 1", len(jobs))
		}
		if err := jobs[0].slot.Wait(ctx); err != nil {
			t.Fatal(err)
		}
		cancel()
		r.handle(jobs[0])
		if m := s.only(t); m.State != "pending" || m.Attempts != 0 || len(s.provider.Log()) != 0 {
			t.Errorf("%s with %d attempts and %d requests, want pending with none", m.State, m.Attempts, len(s.provider.Log()))
		}
	})
	// If the worker stopped waiting for the answer, the messages could be claimed
	// all the same: Postgres may be done before it hears that it should stop.
	t.Run("during a claim", func(t *testing.T) {
		t.Parallel()
		s := newStack(t, mockprovider.Config{Limit: 1000})
		testdb.Campaign(t, s.pool, channel.SMS, 1)
		s.exec(t, `CREATE FUNCTION slow() RETURNS trigger LANGUAGE plpgsql AS
			$$ BEGIN PERFORM pg_sleep(1); RETURN NEW; EXCEPTION WHEN query_canceled THEN RETURN NEW; END $$`)
		s.exec(t, `CREATE TRIGGER slow BEFORE UPDATE ON messages FOR EACH ROW
			WHEN (OLD.state = 'pending' AND NEW.state = 'sending') EXECUTE FUNCTION slow()`)
		stop := start(t, s.worker(), channel.SMS)
		asleep := func() (yes bool) {
			err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT FROM pg_stat_activity
				WHERE datname = current_database() AND wait_event = 'PgSleep')`).Scan(&yes)
			if err != nil {
				t.Fatal(err)
			}
			return yes
		}
		eventually(t, patience, "the claim to begin", asleep)
		stop()
		eventually(t, patience, "Postgres to finish the claim", func() bool { return !asleep() })
		if m := s.only(t); m.State != "pending" || m.Attempts != 0 {
			t.Errorf("%s with %d attempts, want pending with 0", m.State, m.Attempts)
		}
	})
	// Then the results can't be recorded, and the leases have to run out.
	t.Run("while the database hangs", func(t *testing.T) {
		t.Parallel()
		s := newStack(t, mockprovider.Config{MinDelay: 500 * time.Millisecond, MaxDelay: 500 * time.Millisecond, Limit: 1000})
		testdb.Campaign(t, s.pool, channel.SMS, 100)
		stop := start(t, s.worker(), channel.SMS)
		eventually(t, patience, "some answers", func() bool { return s.count(t, `state = 'sent'`) > 0 })
		tx, err := s.pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback(ctx)
		if _, err := tx.Exec(ctx, `LOCK TABLE messages`); err != nil {
			t.Fatal(err)
		}
		requested := time.Now()
		stop()
		if took := time.Since(requested); took > 10*time.Second {
			t.Errorf("Run returned after %s, want at most 10s", took)
		}
	})
}
