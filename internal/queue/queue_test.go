package queue_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"campaigncomposer/internal/channel"
	"campaigncomposer/internal/queue"
	"campaigncomposer/internal/testdb"
)

// Times in the database are compared with the database clock only, read before
// and after the call, so a slow machine can't make a test fail.
//
// Docker Desktop sets that clock back by up to a few milliseconds about once a
// minute. So whatever has to be over by now ended a second ago, and comparisons
// allow for clockStep.

const (
	atOnce    = -time.Second
	clockStep = 100 * time.Millisecond
)

var ctx = context.Background()

func setup(t *testing.T, messages int) (*queue.Queue, *pgxpool.Pool) {
	t.Helper()
	pool := testdb.New(t)
	testdb.Campaign(t, pool, channel.SMS, messages)
	return queue.New(pool), pool
}

func exec(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) {
	t.Helper()
	if _, err := pool.Exec(ctx, sql, args...); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
}

func dbNow(t *testing.T, pool *pgxpool.Pool) time.Time {
	t.Helper()
	var now time.Time
	if err := pool.QueryRow(ctx, `SELECT clock_timestamp()`).Scan(&now); err != nil {
		t.Fatalf("read the database clock: %v", err)
	}
	return now
}

// between says that a time was set d ahead of a moment after before.
func between(t *testing.T, pool *pgxpool.Pool, got *time.Time, before time.Time, d time.Duration) bool {
	t.Helper()
	return got != nil && !got.Before(before.Add(d-clockStep)) && !got.After(dbNow(t, pool).Add(d+clockStep))
}

// row is what the queue changes in a message. An empty string is NULL.
type row struct {
	state                string
	attempts, rejections int
	due                  time.Time
	token                string
	leaseUntil, sentAt   *time.Time
	providerID, reason   string
}

func read(t *testing.T, pool *pgxpool.Pool, id string) row {
	t.Helper()
	var r row
	err := pool.QueryRow(ctx, `SELECT state, attempts, rejections, next_attempt_at, COALESCE(lease_token::text, ''),
			lease_until, sent_at, COALESCE(provider_message_id, ''), COALESCE(last_error, '')
		FROM messages WHERE id = $1`, id).
		Scan(&r.state, &r.attempts, &r.rejections, &r.due, &r.token, &r.leaseUntil, &r.sentAt, &r.providerID, &r.reason)
	if err != nil {
		t.Fatalf("read message: %v", err)
	}
	return r
}

// whole is every column of a message, to see that nothing at all has changed.
func whole(t *testing.T, pool *pgxpool.Pool, id string) string {
	t.Helper()
	var s string
	if err := pool.QueryRow(ctx, `SELECT to_jsonb(m)::text FROM messages m WHERE id = $1`, id).Scan(&s); err != nil {
		t.Fatalf("read message: %v", err)
	}
	return s
}

func claim(t *testing.T, q *queue.Queue, n int) []queue.Message {
	t.Helper()
	messages, err := q.Claim(ctx, channel.SMS, n)
	if err != nil {
		t.Fatalf("Claim: %v", err)
	}
	return messages
}

func claimOne(t *testing.T, q *queue.Queue) queue.Message {
	t.Helper()
	messages := claim(t, q, 1)
	if len(messages) != 1 {
		t.Fatalf("Claim returned %d messages, want 1", len(messages))
	}
	return messages[0]
}

func begin(t *testing.T, q *queue.Queue, m queue.Message, want queue.Gate) {
	t.Helper()
	got, err := q.BeginAttempt(ctx, m)
	if err != nil {
		t.Fatalf("BeginAttempt: %v", err)
	}
	if got != want {
		t.Fatalf("BeginAttempt = %q, want %q", got, want)
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func expireLease(t *testing.T, pool *pgxpool.Pool, m queue.Message) {
	t.Helper()
	exec(t, pool, `UPDATE messages SET lease_until = clock_timestamp() - interval '1 second' WHERE id = $1`, m.ID)
}

func makeDue(t *testing.T, pool *pgxpool.Pool, m queue.Message) {
	t.Helper()
	exec(t, pool, `UPDATE messages SET next_attempt_at = now() - interval '1 second' WHERE id = $1`, m.ID)
}

func withdrawConsent(t *testing.T, pool *pgxpool.Pool, m queue.Message) {
	t.Helper()
	exec(t, pool, `UPDATE consents SET granted = false
		WHERE (user_id, channel) = (SELECT user_id, channel FROM messages WHERE id = $1)`, m.ID)
}

func pauseSMS(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	exec(t, pool, `UPDATE send_slots SET paused_until = clock_timestamp() + interval '1 hour', pause_reason = 'throttled'
		WHERE channel = 'sms'`)
}

func TestClaimIsExclusive(t *testing.T) {
	const total, workers = 200, 8
	q, pool := setup(t, total)
	// Half of them wait, and half were lost by a worker that crashed.
	claim(t, q, total/2)
	exec(t, pool, `UPDATE messages SET lease_until = clock_timestamp() - interval '1 second' WHERE state = 'sending'`)

	var mu sync.Mutex
	claimed := map[string]string{} // token by message ID
	tokens := map[string]bool{}
	start := make(chan struct{})
	var wg sync.WaitGroup
	for range workers {
		wg.Go(func() {
			<-start
			for {
				messages, err := q.Claim(ctx, channel.SMS, 7)
				if err != nil {
					t.Errorf("Claim: %v", err)
					return
				}
				if len(messages) == 0 {
					return
				}
				mu.Lock()
				again := false
				for _, m := range messages {
					again = again || claimed[m.ID] != ""
					claimed[m.ID] = m.LeaseToken
					tokens[m.LeaseToken] = true
				}
				mu.Unlock()
				if again {
					t.Error("a message was claimed twice")
					return
				}
			}
		})
	}
	close(start)
	wg.Wait()

	if len(claimed) != total || len(tokens) != total {
		t.Fatalf("claimed %d messages with %d tokens, want %d of each", len(claimed), len(tokens), total)
	}
	for id, token := range claimed {
		if r := read(t, pool, id); r.state != "sending" || r.token != token {
			t.Fatalf("message is %q with token %q, want sending with %q", r.state, r.token, token)
		}
	}
}

func TestClaimReturnsTheMessage(t *testing.T) {
	pool := testdb.New(t)
	q := queue.New(pool)
	campaigns := map[channel.Channel]string{
		channel.SMS:   testdb.Campaign(t, pool, channel.SMS, 1),
		channel.Email: testdb.Campaign(t, pool, channel.Email, 1),
	}
	exec(t, pool, `UPDATE messages SET attempts = 3, rejections = 2`)

	for ch, campaign := range campaigns {
		before := dbNow(t, pool)
		// More than there are, so a message of the other channel would show.
		messages, err := q.Claim(ctx, ch, 5)
		if err != nil || len(messages) != 1 {
			t.Fatalf("Claim(%s) = %d messages, %v; want 1", ch, len(messages), err)
		}
		got := messages[0]
		want := queue.Message{ID: got.ID, LeaseToken: got.LeaseToken, Channel: ch, Attempts: 3}
		if err := pool.QueryRow(ctx, `SELECT recipient, subject, body FROM messages WHERE campaign_id = $1`, campaign).
			Scan(&want.Recipient, &want.Subject, &want.Body); err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Errorf("Claim(%s) = %+v, want %+v", ch, got, want)
		}
		if (want.Subject != "") != (ch == channel.Email) {
			t.Errorf("subject on %s is %q", ch, want.Subject)
		}
		r := read(t, pool, got.ID)
		if r.token != got.LeaseToken || !between(t, pool, r.leaseUntil, before, q.Lease) {
			t.Errorf("lease is %q until %v, want %q for %s", r.token, r.leaseUntil, got.LeaseToken, q.Lease)
		}
	}
}

func TestClaimLeavesExpiredLeasesOfTheOtherChannel(t *testing.T) {
	pool := testdb.New(t)
	q := queue.New(pool)
	other := map[channel.Channel]channel.Channel{channel.SMS: channel.Email, channel.Email: channel.SMS}
	for ch, wrong := range other {
		testdb.Campaign(t, pool, ch, 1)
		first, err := q.Claim(ctx, ch, 1)
		if err != nil || len(first) != 1 {
			t.Fatalf("Claim(%s) = %d messages, %v; want 1", ch, len(first), err)
		}
		expireLease(t, pool, first[0])

		if messages, err := q.Claim(ctx, wrong, 5); err != nil || len(messages) != 0 {
			t.Errorf("Claim(%s) = %d messages, %v; the only one is for %s", wrong, len(messages), err, ch)
		}
		// Its own channel gets it, so it really was free. It stays leased.
		if messages, err := q.Claim(ctx, ch, 5); err != nil || len(messages) != 1 {
			t.Errorf("Claim(%s) = %d messages, %v; want the one with the expired lease", ch, len(messages), err)
		}
	}
}

// Claim: expired leases come first, however long the others have been due. The
// oldest of each kind comes first, and the limit counts both kinds together.
func TestClaimTakesExpiredLeasesFirst(t *testing.T) {
	const backlog = 30
	q, pool := setup(t, backlog+4)
	q.Lease = time.Hour // whatever is claimed here stays leased
	leased := claim(t, q, 3)
	rows, err := pool.Query(ctx, `SELECT id::text FROM messages WHERE state = 'pending'`)
	must(t, err)
	waiting, err := pgx.CollectRows(rows, pgx.RowTo[string])
	must(t, err)

	set := func(id, column, age string) {
		exec(t, pool, `UPDATE messages SET `+column+` = now() - $2::text::interval WHERE id = $1`, id, age)
	}
	for i := range backlog { // the first one has waited longest
		set(waiting[i], "next_attempt_at", fmt.Sprintf("%d minutes", 100-i))
	}
	set(waiting[backlog], "next_attempt_at", "-1 hour") // not due yet
	set(leased[0].ID, "lease_until", "1 minute")
	set(leased[1].ID, "lease_until", "5 minutes")
	// leased[2] still has its lease, however long ago it became due.
	set(leased[2].ID, "next_attempt_at", "1 day")

	for _, step := range []struct {
		n    int
		want []string
	}{
		{1, []string{leased[1].ID}},
		{4, append([]string{leased[0].ID}, waiting[:3]...)},
		{100, waiting[3:backlog]},
		{100, nil},
	} {
		var got []string
		for _, m := range claim(t, q, step.n) {
			got = append(got, m.ID)
		}
		if !slices.Equal(got, step.want) {
			t.Errorf("Claim(%d) returned %v, want %v", step.n, got, step.want)
		}
	}
}

// Claim: a message that crashes every worker comes back before the others each
// time, but only until its attempts are used up.
func TestMessageThatCrashesEveryWorkerEnds(t *testing.T) {
	q, pool := setup(t, 2)
	bad := claimOne(t, q)
	for attempt := 1; ; attempt++ {
		begin(t, q, bad, queue.Go)
		expireLease(t, pool, bad)
		if attempt == q.MaxAttempts {
			break
		}
		again := claimOne(t, q)
		if again.ID != bad.ID {
			t.Fatalf("after %d crashes, the message that waits came first", attempt)
		}
		bad = again
	}

	if messages := claim(t, q, 1); len(messages) != 0 {
		t.Errorf("claimed a message with %d attempts", messages[0].Attempts)
	}
	if r := read(t, pool, bad.ID); r.state != "unknown" || r.reason != "attempts_used_up" {
		t.Errorf("after %d crashes: %q because of %q, want unknown and attempts_used_up", q.MaxAttempts, r.state, r.reason)
	}
	if next := claimOne(t, q); next.ID == bad.ID {
		t.Error("the message that has ended was claimed again")
	}
}

func TestClaimSkipsLockedMessages(t *testing.T) {
	q, pool := setup(t, 4)
	expired := claim(t, q, 2)
	for _, m := range expired {
		expireLease(t, pool, m)
	}
	tx, err := pool.Begin(ctx)
	must(t, err)
	defer tx.Rollback(ctx)
	var waiting string
	must(t, tx.QueryRow(ctx, `SELECT id::text FROM messages WHERE state = 'pending' LIMIT 1 FOR UPDATE`).Scan(&waiting))
	if _, err := tx.Exec(ctx, `SELECT FROM messages WHERE id = $1 FOR UPDATE`, expired[0].ID); err != nil {
		t.Fatal(err)
	}

	limited, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	messages, err := q.Claim(limited, channel.SMS, 4)
	if err != nil {
		t.Fatalf("Claim next to locked messages: %v", err)
	}
	if len(messages) != 2 {
		t.Errorf("claimed %d messages, want the 2 that aren't locked", len(messages))
	}
	for _, m := range messages {
		if m.ID == waiting || m.ID == expired[0].ID {
			t.Error("claimed a locked message")
		}
	}
}

func TestLeaseExpires(t *testing.T) {
	q, pool := setup(t, 1)
	old := claimOne(t, q)
	begin(t, q, old, queue.Go)
	if again := claim(t, q, 1); len(again) != 0 {
		t.Fatal("a leased message was claimed again")
	}

	expireLease(t, pool, old)
	current := claimOne(t, q)
	if current.ID != old.ID || current.LeaseToken == old.LeaseToken {
		t.Fatalf("second claim has message %s and token %s, want the same message and a new token", current.ID, current.LeaseToken)
	}
	if current.Attempts != 1 {
		t.Errorf("Attempts = %d, want 1: the lost attempt still counts", current.Attempts)
	}

	before := whole(t, pool, old.ID)
	if err := q.Sent(ctx, old, "late"); !errors.Is(err, queue.ErrLeaseLost) {
		t.Errorf("Sent with the old token = %v, want ErrLeaseLost", err)
	}
	begin(t, q, old, queue.LeaseLost)
	if after := whole(t, pool, old.ID); after != before {
		t.Errorf("the old token changed the message\nfrom %s\nto   %s", before, after)
	}

	begin(t, q, current, queue.Go)
	must(t, q.Sent(ctx, current, "id"))
}

// A result is still true when it comes late, so it counts as long as nobody
// else has taken the message.
func TestLateResultIsRecorded(t *testing.T) {
	q, pool := setup(t, 1)
	m := claimOne(t, q)
	begin(t, q, m, queue.Go)
	expireLease(t, pool, m)
	must(t, q.Sent(ctx, m, "id"))
	if r := read(t, pool, m.ID); r.state != "sent" {
		t.Errorf("state = %q, want sent", r.state)
	}
	if again := claim(t, q, 1); len(again) != 0 {
		t.Error("a sent message was claimed")
	}
}

func TestBeginAttempt(t *testing.T) {
	tests := []struct {
		name  string
		setup func(*testing.T, *pgxpool.Pool, queue.Message)
		want  queue.Gate
	}{
		{"granted", func(*testing.T, *pgxpool.Pool, queue.Message) {}, queue.Go},
		{"withdrawn", withdrawConsent, queue.NoConsent},
		{"no consent row", func(t *testing.T, pool *pgxpool.Pool, m queue.Message) {
			exec(t, pool, `DELETE FROM consents`)
		}, queue.NoConsent},
		{"consent for the other channel only", func(t *testing.T, pool *pgxpool.Pool, m queue.Message) {
			exec(t, pool, `UPDATE consents SET channel = 'email'`)
		}, queue.NoConsent},
		{"paused", func(t *testing.T, pool *pgxpool.Pool, m queue.Message) { pauseSMS(t, pool) }, queue.Paused},
		{"other channel paused", func(t *testing.T, pool *pgxpool.Pool, m queue.Message) {
			exec(t, pool, `UPDATE send_slots SET paused_until = clock_timestamp() + interval '1 hour' WHERE channel = 'email'`)
		}, queue.Go},
		{"withdrawn and paused", func(t *testing.T, pool *pgxpool.Pool, m queue.Message) {
			withdrawConsent(t, pool, m)
			pauseSMS(t, pool)
		}, queue.NoConsent},
		{"lease expired", expireLease, queue.LeaseLost},
		{"lease expired, withdrawn and paused", func(t *testing.T, pool *pgxpool.Pool, m queue.Message) {
			expireLease(t, pool, m)
			withdrawConsent(t, pool, m)
			pauseSMS(t, pool)
		}, queue.LeaseLost},
		{"another token", func(t *testing.T, pool *pgxpool.Pool, m queue.Message) {
			exec(t, pool, `UPDATE messages SET lease_token = gen_random_uuid()`)
		}, queue.LeaseLost},
		{"back in the queue", func(t *testing.T, pool *pgxpool.Pool, m queue.Message) {
			exec(t, pool, `UPDATE messages SET state = 'pending', lease_token = NULL, lease_until = NULL`)
		}, queue.LeaseLost},
		// No path leads here. It shows that the state is checked too.
		{"finished with its lease", func(t *testing.T, pool *pgxpool.Pool, m queue.Message) {
			exec(t, pool, `UPDATE messages SET state = 'unknown'`)
		}, queue.LeaseLost},
		{"message is gone", func(t *testing.T, pool *pgxpool.Pool, m queue.Message) {
			exec(t, pool, `DELETE FROM messages`)
		}, queue.LeaseLost},
	}
	pool := testdb.New(t)
	q := queue.New(pool)
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			exec(t, pool, `TRUNCATE users, campaigns CASCADE`)
			exec(t, pool, `UPDATE send_slots SET paused_until = now() - interval '1 second'`)
			testdb.Campaign(t, pool, channel.SMS, 1)
			m := claimOne(t, q)
			test.setup(t, pool, m)

			begin(t, q, m, test.want)

			var attempts int
			err := pool.QueryRow(ctx, `SELECT attempts FROM messages`).Scan(&attempts)
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				t.Fatal(err)
			}
			if granted := test.want == queue.Go; granted != (attempts == 1) {
				t.Errorf("attempts = %d after %q", attempts, test.want)
			}
		})
	}
}

func TestBeginAttemptRenewsLease(t *testing.T) {
	q, pool := setup(t, 1)
	m := claimOne(t, q)
	exec(t, pool, `UPDATE messages SET lease_until = clock_timestamp() + interval '10 seconds'`)

	before := dbNow(t, pool)
	begin(t, q, m, queue.Go)
	r := read(t, pool, m.ID)
	if !between(t, pool, r.leaseUntil, before, q.Lease) {
		t.Errorf("lease ends %s after BeginAttempt was called, want %s", r.leaseUntil.Sub(before), q.Lease)
	}
	if r.token != m.LeaseToken {
		t.Error("BeginAttempt changed the lease token")
	}
}

// Everything BeginAttempt checks can change while it waits for the row. The
// other transaction only locks the row, so Postgres doesn't look at it again.
func TestBeginAttemptAfterWaiting(t *testing.T) {
	tests := []struct {
		name   string
		change func(*testing.T, *pgxpool.Pool, queue.Message)
		want   queue.Gate
	}{
		{"nothing changed", func(*testing.T, *pgxpool.Pool, queue.Message) { time.Sleep(3 * clockStep) }, queue.Go},
		{"consent withdrawn", withdrawConsent, queue.NoConsent},
		{"channel paused", func(t *testing.T, pool *pgxpool.Pool, _ queue.Message) { pauseSMS(t, pool) }, queue.Paused},
		{"lease expired", func(t *testing.T, pool *pgxpool.Pool, m queue.Message) {
			until := *read(t, pool, m.ID).leaseUntil
			for !dbNow(t, pool).After(until.Add(clockStep)) {
				time.Sleep(10 * time.Millisecond)
			}
		}, queue.LeaseLost},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			q, pool := setup(t, 1)
			q.Lease = time.Minute
			if test.want == queue.LeaseLost {
				q.Lease = time.Second
			}
			m := claimOne(t, q)
			tx, err := pool.Begin(ctx)
			must(t, err)
			defer tx.Rollback(ctx)
			if _, err := tx.Exec(ctx, `SELECT FROM messages FOR UPDATE`); err != nil {
				t.Fatal(err)
			}

			var got queue.Gate
			var beginErr error
			done := make(chan struct{})
			go func() {
				defer close(done)
				got, beginErr = q.BeginAttempt(ctx, m)
			}()
			for waiting := false; !waiting; time.Sleep(time.Millisecond) {
				select {
				case <-done:
					t.Fatalf("BeginAttempt = %q, %v without waiting for the row", got, beginErr)
				default:
				}
				must(t, pool.QueryRow(ctx, `SELECT EXISTS (SELECT FROM pg_stat_activity
					WHERE datname = current_database() AND wait_event_type = 'Lock')`).Scan(&waiting))
			}
			test.change(t, pool, m)
			released := dbNow(t, pool)
			must(t, tx.Rollback(ctx))
			<-done

			if beginErr != nil || got != test.want {
				t.Fatalf("BeginAttempt = %q, %v; want %q", got, beginErr, test.want)
			}
			r := read(t, pool, m.ID)
			if got == queue.Go && !between(t, pool, r.leaseUntil, released, q.Lease) {
				t.Errorf("the time spent waiting was taken off the lease: it ends %s after the wait", r.leaseUntil.Sub(released))
			}
			if got != queue.Go && r.attempts != 0 {
				t.Errorf("attempts = %d after %q", r.attempts, got)
			}
		})
	}
}

// beforeQuery runs once, just before the next single query of its pool. A batch
// doesn't count.
type beforeQuery struct {
	once sync.Once
	do   func()
}

func (b *beforeQuery) TraceQueryStart(ctx context.Context, _ *pgx.Conn, _ pgx.TraceQueryStartData) context.Context {
	b.once.Do(b.do)
	return ctx
}

func (b *beforeQuery) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

// BeginAttempt is refused, and the reason is gone when it looks for it. That
// must not look like permission, because no attempt was counted.
func TestBeginAttemptWhenTheReasonIsGone(t *testing.T) {
	reasons := map[string]struct {
		set   func(*testing.T, *pgxpool.Pool, queue.Message)
		unset string
	}{
		"pause":   {func(t *testing.T, pool *pgxpool.Pool, _ queue.Message) { pauseSMS(t, pool) }, `UPDATE send_slots SET paused_until = now() - interval '1 second'`},
		"consent": {withdrawConsent, `UPDATE consents SET granted = true`},
		// The clock of the database was set back.
		"expired lease": {expireLease, `UPDATE messages SET lease_until = clock_timestamp() + interval '1 hour'`},
	}
	for name, reason := range reasons {
		t.Run(name, func(t *testing.T) {
			q, pool := setup(t, 1)
			m := claimOne(t, q)
			reason.set(t, pool, m)

			var unsetErr error
			hook := &beforeQuery{do: func() { _, unsetErr = pool.Exec(ctx, reason.unset) }}
			config := pool.Config()
			config.ConnConfig.Tracer = hook
			hooked, err := pgxpool.NewWithConfig(ctx, config)
			must(t, err)
			defer hooked.Close()

			begin(t, queue.New(hooked), m, queue.Paused)
			must(t, unsetErr)
			if r := read(t, pool, m.ID); r.attempts != 0 {
				t.Errorf("attempts = %d after a refusal", r.attempts)
			}
			begin(t, q, m, queue.Go) // so the reason really was gone
		})
	}
}

func TestAttemptsNeverPassMaximum(t *testing.T) {
	q, pool := setup(t, 1)
	m := claimOne(t, q)

	const calls = 40
	gates := make(chan queue.Gate, calls)
	var wg sync.WaitGroup
	for range calls {
		wg.Go(func() {
			gate, err := q.BeginAttempt(ctx, m)
			if err != nil {
				t.Errorf("BeginAttempt: %v", err)
			}
			gates <- gate
		})
	}
	wg.Wait()
	close(gates)
	granted := 0
	for gate := range gates {
		switch gate {
		case queue.Go:
			granted++
		case queue.LeaseLost:
		default:
			t.Errorf("BeginAttempt = %q with no attempts left, want %q", gate, queue.LeaseLost)
		}
	}
	if r := read(t, pool, m.ID); granted != 8 || r.attempts != 8 {
		t.Errorf("%d attempts granted and %d counted, want 8", granted, r.attempts)
	}
}

func TestUndoAttempt(t *testing.T) {
	q, pool := setup(t, 1)
	m := claimOne(t, q)
	begin(t, q, m, queue.Go)
	must(t, q.Retry(ctx, m, atOnce, false, "timeout"))
	m = claimOne(t, q)

	before := read(t, pool, m.ID)
	begin(t, q, m, queue.Go)
	must(t, q.UndoAttempt(ctx, m))
	after := read(t, pool, m.ID)
	if after.attempts != 1 || after.rejections != 0 {
		t.Errorf("attempts = %d, rejections = %d after undo, want 1 and 0", after.attempts, after.rejections)
	}
	if after.state != "sending" || after.token != m.LeaseToken || after.leaseUntil == nil || after.reason != before.reason {
		t.Errorf("undo changed more than the attempts: %+v", after)
	}

	// A worker that got no reply calls it again. The attempt that timed out
	// may have been accepted and has to stay.
	must(t, q.UndoAttempt(ctx, m))
	if r := read(t, pool, m.ID); r.attempts != 1 {
		t.Errorf("attempts = %d after a second undo, want 1", r.attempts)
	}

	// The same lease can go on with a new slot.
	begin(t, q, m, queue.Go)
	if r := read(t, pool, m.ID); r.attempts != 2 {
		t.Errorf("attempts = %d after the next BeginAttempt, want 2", r.attempts)
	}

	exec(t, pool, `UPDATE messages SET attempts = 2, rejections = 2`)
	must(t, q.UndoAttempt(ctx, m))
	if r := read(t, pool, m.ID); r.attempts != 2 {
		t.Errorf("attempts = %d with 2 rejections, want 2", r.attempts)
	}
}

func TestSent(t *testing.T) {
	for _, id := range []string{"provider-1", ""} {
		q, pool := setup(t, 1)
		m := claimOne(t, q)
		begin(t, q, m, queue.Go)
		must(t, q.Retry(ctx, m, atOnce, false, "timeout"))
		m = claimOne(t, q)
		begin(t, q, m, queue.Go)

		before := dbNow(t, pool)
		must(t, q.Sent(ctx, m, id))
		r := read(t, pool, m.ID)
		if r.state != "sent" || r.token != "" || r.leaseUntil != nil || r.providerID != id || r.reason != "" {
			t.Errorf("after Sent(%q): %+v", id, r)
		}
		if !between(t, pool, r.sentAt, before, 0) {
			t.Errorf("sent_at = %v, want the time of the call", r.sentAt)
		}
		var null bool
		must(t, pool.QueryRow(ctx, `SELECT provider_message_id IS NULL AND last_error IS NULL FROM messages`).Scan(&null))
		if null != (id == "") {
			t.Errorf("Sent(%q): provider ID and last error are both NULL = %t", id, null)
		}
	}
}

func TestBackToPending(t *testing.T) {
	const after = 90 * time.Second
	tests := []struct {
		name                 string
		do                   func(*queue.Queue, queue.Message) error
		attempts, rejections int
		reason               string
	}{
		{"Retry after a refusal", func(q *queue.Queue, m queue.Message) error {
			return q.Retry(ctx, m, after, true, "http_429")
		}, 2, 1, "http_429"},
		{"Retry after an unclear result", func(q *queue.Queue, m queue.Message) error {
			return q.Retry(ctx, m, after, false, "http_503")
		}, 2, 0, "http_503"},
		{"Release", func(q *queue.Queue, m queue.Message) error {
			return q.Release(ctx, m, after)
		}, 2, 0, "timeout"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			q, pool := setup(t, 1)
			m := claimOne(t, q)
			begin(t, q, m, queue.Go)
			must(t, q.Retry(ctx, m, atOnce, false, "timeout"))
			m = claimOne(t, q)
			begin(t, q, m, queue.Go)

			before := dbNow(t, pool)
			must(t, test.do(q, m))
			r := read(t, pool, m.ID)
			if r.state != "pending" || r.token != "" || r.leaseUntil != nil {
				t.Errorf("message is %+v, want pending without a lease", r)
			}
			if r.attempts != test.attempts || r.rejections != test.rejections || r.reason != test.reason {
				t.Errorf("attempts %d, rejections %d, reason %q; want %d, %d, %q",
					r.attempts, r.rejections, r.reason, test.attempts, test.rejections, test.reason)
			}
			if !between(t, pool, &r.due, before, after) {
				t.Errorf("due %s after the call, want %s", r.due.Sub(before), after)
			}
			if again := claim(t, q, 1); len(again) != 0 {
				t.Error("claimed before it was due")
			}
			makeDue(t, pool, m)
			claimOne(t, q)
		})
	}
}

func TestFinalStates(t *testing.T) {
	type step func(*testing.T, *queue.Queue, *pgxpool.Pool)
	// attempt is a whole turn: claim, begin, and record a result that isn't final.
	attempt := func(rejected bool) step {
		return func(t *testing.T, q *queue.Queue, pool *pgxpool.Pool) {
			t.Helper()
			m := claimOne(t, q)
			begin(t, q, m, queue.Go)
			reason := "timeout"
			if rejected {
				reason = "http_429"
			}
			must(t, q.Retry(ctx, m, atOnce, rejected, reason))
		}
	}
	refused := func(t *testing.T, q *queue.Queue, _ *pgxpool.Pool) {
		m := claimOne(t, q)
		begin(t, q, m, queue.Go)
		must(t, q.Refused(ctx, m, "http_400"))
	}
	skip := func(t *testing.T, q *queue.Queue, pool *pgxpool.Pool) {
		m := claimOne(t, q)
		withdrawConsent(t, pool, m)
		begin(t, q, m, queue.NoConsent)
		must(t, q.Skip(ctx, m))
	}
	// crash is a worker that stops for good after BeginAttempt.
	crash := func(t *testing.T, q *queue.Queue, pool *pgxpool.Pool) {
		m := claimOne(t, q)
		begin(t, q, m, queue.Go)
		expireLease(t, pool, m)
	}
	undoTwiceThenSkip := func(t *testing.T, q *queue.Queue, pool *pgxpool.Pool) {
		m := claimOne(t, q)
		begin(t, q, m, queue.Go)
		must(t, q.UndoAttempt(ctx, m))
		must(t, q.UndoAttempt(ctx, m)) // the first reply was lost
		withdrawConsent(t, pool, m)
		begin(t, q, m, queue.NoConsent)
		must(t, q.Skip(ctx, m))
	}
	undoNothingThenRefused := func(t *testing.T, q *queue.Queue, _ *pgxpool.Pool) {
		m := claimOne(t, q)
		must(t, q.UndoAttempt(ctx, m)) // BeginAttempt didn't reach the database
		begin(t, q, m, queue.Go)
		must(t, q.Refused(ctx, m, "http_400"))
	}
	claimNothing := func(t *testing.T, q *queue.Queue, _ *pgxpool.Pool) {
		if messages := claim(t, q, 5); len(messages) != 0 {
			t.Errorf("Claim returned a message with %d attempts", messages[0].Attempts)
		}
	}
	times := func(n int, s step) []step { return slices.Repeat([]step{s}, n) }

	tests := []struct {
		name                 string
		steps                []step
		state, reason        string
		attempts, rejections int
	}{
		{"Refused on the first attempt", []step{refused}, "failed", "http_400", 1, 1},
		{"Refused after a rejection", []step{attempt(true), refused}, "failed", "http_400", 2, 2},
		{"Refused after an unclear result", []step{attempt(false), refused}, "unknown", "http_400", 2, 1},
		{"Refused after a crash", []step{crash, refused}, "unknown", "http_400", 2, 1},
		{"Skip with no attempts", []step{skip}, "skipped", "consent_withdrawn", 0, 0},
		{"Skip after an unclear result", []step{attempt(false), skip}, "unknown", "consent_withdrawn", 1, 0},
		{"Skip after a rejection", []step{attempt(true), skip}, "skipped", "consent_withdrawn", 1, 1},
		{"Skip after a crash", []step{crash, skip}, "unknown", "consent_withdrawn", 1, 0},
		{"Skip after an unclear result and two undos", []step{attempt(false), undoTwiceThenSkip}, "unknown", "consent_withdrawn", 1, 0},
		{"Refused after an unclear result and an undo of nothing", []step{attempt(false), undoNothingThenRefused}, "unknown", "http_400", 2, 1},
		{"Skip after a rejection and two undos", []step{attempt(true), undoTwiceThenSkip}, "skipped", "consent_withdrawn", 1, 1},
		{"Refused without an attempt", []step{func(t *testing.T, q *queue.Queue, _ *pgxpool.Pool) {
			must(t, q.Refused(ctx, claimOne(t, q), "http_400"))
		}}, "failed", "http_400", 0, 0},
		{"8 rejections", times(8, attempt(true)), "failed", "http_429", 8, 8},
		{"8 attempts, the first unclear", append([]step{attempt(false)}, times(7, attempt(true))...), "unknown", "http_429", 8, 7},
		{"8 attempts, the last unclear", append(times(7, attempt(true)), attempt(false)), "unknown", "timeout", 8, 7},
		{"crash on the last attempt", append(times(7, attempt(true)), crash, claimNothing), "unknown", "attempts_used_up", 8, 7},
	}
	pool := testdb.New(t)
	q := queue.New(pool)
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			exec(t, pool, `TRUNCATE users, campaigns CASCADE`)
			testdb.Campaign(t, pool, channel.SMS, 1)
			for _, s := range test.steps {
				s(t, q, pool)
			}

			var id string
			must(t, pool.QueryRow(ctx, `SELECT id::text FROM messages`).Scan(&id))
			r := read(t, pool, id)
			if r.state != test.state || r.reason != test.reason || r.attempts != test.attempts || r.rejections != test.rejections {
				t.Errorf("%q because of %q with %d attempts and %d rejections, want %q, %q, %d, %d", r.state, r.reason,
					r.attempts, r.rejections, test.state, test.reason, test.attempts, test.rejections)
			}
			if r.token != "" || r.leaseUntil != nil {
				t.Error("a finished message still has a lease")
			}
			exec(t, pool, `UPDATE messages SET next_attempt_at = now() - interval '1 day'`)
			claimNothing(t, q, pool)
		})
	}
}

// Without this, a message that went back to the queue with all its attempts
// used would be claimed and refused for ever.
func TestClaimEndsPendingMessageWithoutAttempts(t *testing.T) {
	for state, rejections := range map[string]int{"unknown": 7, "failed": 8} {
		q, pool := setup(t, 2)
		m := claimOne(t, q)
		exec(t, pool, `UPDATE messages SET attempts = 8, rejections = $2 WHERE id = $1`, m.ID, rejections)
		must(t, q.Release(ctx, m, atOnce))

		if messages := claim(t, q, 5); len(messages) != 1 || messages[0].ID == m.ID {
			t.Errorf("Claim returned %d messages, want only the one with attempts left", len(messages))
		}
		if r := read(t, pool, m.ID); r.state != state {
			t.Errorf("state = %q with 8 attempts and %d rejections, want %q", r.state, rejections, state)
		}
	}
}

func TestLostLeaseChangesNothing(t *testing.T) {
	updates := map[string]func(*queue.Queue, queue.Message) error{
		"Sent":        func(q *queue.Queue, m queue.Message) error { return q.Sent(ctx, m, "id") },
		"Retry":       func(q *queue.Queue, m queue.Message) error { return q.Retry(ctx, m, atOnce, true, "http_429") },
		"Refused":     func(q *queue.Queue, m queue.Message) error { return q.Refused(ctx, m, "http_400") },
		"Skip":        func(q *queue.Queue, m queue.Message) error { return q.Skip(ctx, m) },
		"Release":     func(q *queue.Queue, m queue.Message) error { return q.Release(ctx, m, atOnce) },
		"UndoAttempt": func(q *queue.Queue, m queue.Message) error { return q.UndoAttempt(ctx, m) },
	}
	// Each leaves m with a token that is no longer the one in the row.
	losses := map[string]func(*testing.T, *queue.Queue, *pgxpool.Pool, queue.Message){
		"claimed by another worker": func(t *testing.T, q *queue.Queue, pool *pgxpool.Pool, m queue.Message) {
			expireLease(t, pool, m)
			begin(t, q, claimOne(t, q), queue.Go)
		},
		"back in the queue": func(t *testing.T, q *queue.Queue, _ *pgxpool.Pool, m queue.Message) {
			must(t, q.Release(ctx, m, atOnce))
		},
		"sent": func(t *testing.T, q *queue.Queue, _ *pgxpool.Pool, m queue.Message) {
			must(t, q.Sent(ctx, m, "first"))
		},
		// No path leads here. It shows that the state is checked too.
		"finished with its token": func(t *testing.T, q *queue.Queue, pool *pgxpool.Pool, _ queue.Message) {
			exec(t, pool, `UPDATE messages SET state = 'unknown'`)
		},
	}
	pool := testdb.New(t)
	q := queue.New(pool)
	for loss, lose := range losses {
		exec(t, pool, `TRUNCATE users, campaigns CASCADE`)
		testdb.Campaign(t, pool, channel.SMS, 1)
		m := claimOne(t, q)
		begin(t, q, m, queue.Go)
		lose(t, q, pool, m)
		before := whole(t, pool, m.ID)
		for name, update := range updates {
			if err := update(q, m); !errors.Is(err, queue.ErrLeaseLost) {
				t.Errorf("%s: %s = %v, want ErrLeaseLost", loss, name, err)
			}
			if after := whole(t, pool, m.ID); after != before {
				t.Fatalf("%s: %s changed the message\nfrom %s\nto   %s", loss, name, before, after)
			}
		}
	}
}

func TestDatabaseErrorIsNotALostLease(t *testing.T) {
	q, _ := setup(t, 1)
	m := claimOne(t, q)
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if err := q.Sent(cancelled, m, "id"); err == nil || errors.Is(err, queue.ErrLeaseLost) {
		t.Errorf("Sent without a database = %v, want an error other than ErrLeaseLost", err)
	}
	if gate, err := q.BeginAttempt(cancelled, m); err == nil || gate == queue.Go {
		t.Errorf("BeginAttempt without a database = %q, %v", gate, err)
	}
}

// One worker goes on with its message at the moment the lease runs out, while
// another one claims whatever it can. Exactly one of them may get the message.
func TestExpiryRace(t *testing.T) {
	const rounds = 400
	goOn := map[string]func(*queue.Queue, queue.Message) (bool, error){
		"BeginAttempt": func(q *queue.Queue, m queue.Message) (bool, error) {
			// A refusal is Paused instead of LeaseLost if the clock is set back
			// before BeginAttempt looks for the reason.
			gate, err := q.BeginAttempt(ctx, m)
			return gate == queue.Go, err
		},
		"Sent": func(q *queue.Queue, m queue.Message) (bool, error) {
			err := q.Sent(ctx, m, "id")
			if errors.Is(err, queue.ErrLeaseLost) {
				return false, nil
			}
			return err == nil, err
		},
	}
	for name, first := range goOn {
		t.Run(name, func(t *testing.T) {
			q, pool := setup(t, 1)
			// How long the lease still lasts. It follows the results, so that
			// the rounds stay close to the moment where the winner changes.
			left := 2 * time.Millisecond
			wins := 0
			for round := range rounds {
				exec(t, pool, `UPDATE messages SET state = 'pending', attempts = 0, next_attempt_at = now() - interval '1 second',
					lease_token = NULL, lease_until = NULL`)
				m := claimOne(t, q)
				exec(t, pool, `UPDATE messages SET lease_until = clock_timestamp() + $1::interval`, left)

				var kept bool
				var keepErr error
				done := make(chan struct{})
				go func() {
					defer close(done)
					kept, keepErr = first(q, m)
				}()
				taken := 0
				for over := false; !over; {
					select {
					case <-done:
						over = true
					default:
						taken += len(claim(t, q, 1))
					}
				}
				if keepErr != nil {
					t.Fatal(keepErr)
				}
				// Claim once more after the old lease. If the first worker didn't
				// go on, the message must become free.
				time.Sleep(max(left, 0) + time.Millisecond)
				taken += len(claim(t, q, 1))
				for giveUp := time.Now().Add(10 * time.Second); !kept && taken == 0 && time.Now().Before(giveUp); {
					taken += len(claim(t, q, 1))
				}
				if kept == (taken == 1) || taken > 1 {
					t.Fatalf("round %d: the first worker went on = %t, and the message was claimed %d times", round, kept, taken)
				}
				if kept {
					wins++
				}
				move := 50 * time.Microsecond
				if wins == 0 || wins == round+1 {
					move <<= min(round, 10) // the same winner every time: look further away
				}
				if kept {
					move = -move
				}
				left += move
			}
			t.Logf("the first worker won %d of %d rounds; the lease had %s left at the end", wins, rounds, left)
			if name == "BeginAttempt" && (wins == 0 || wins == rounds) {
				t.Errorf("the first worker won %d of %d rounds, so nothing was tested", wins, rounds)
			}
		})
	}
}

func TestNew(t *testing.T) {
	q := queue.New(nil)
	if q.Lease != time.Minute || q.MaxAttempts != 8 {
		t.Errorf("New sets a lease of %s and %d attempts, want 1m0s and 8", q.Lease, q.MaxAttempts)
	}
}
