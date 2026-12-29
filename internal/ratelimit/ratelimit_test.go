package ratelimit

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"campaigncomposer/internal/channel"
	"campaigncomposer/internal/testdb"
)

// Times in the database are compared with the database clock only. A check that
// something isn't early reads that clock afterwards, so a slow machine can't
// make it fail.

var ctx = context.Background()

// state is the row of one channel.
type state struct {
	next, paused time.Time
	reason       string // empty when there was never a pause
}

func read(t *testing.T, pool *pgxpool.Pool, ch channel.Channel) state {
	t.Helper()
	var s state
	err := pool.QueryRow(ctx, `SELECT next_slot_at, paused_until, COALESCE(pause_reason, '')
		FROM send_slots WHERE channel = $1`, ch).Scan(&s.next, &s.paused, &s.reason)
	if err != nil {
		t.Fatalf("read send_slots: %v", err)
	}
	return s
}

func dbNow(t *testing.T, pool *pgxpool.Pool) time.Time {
	t.Helper()
	var now time.Time
	if err := pool.QueryRow(ctx, `SELECT clock_timestamp()`).Scan(&now); err != nil {
		t.Fatalf("read the database clock: %v", err)
	}
	return now
}

// moveNextSlot puts the next slot this far from now.
func moveNextSlot(t *testing.T, pool *pgxpool.Pool, ch channel.Channel, ahead time.Duration) {
	t.Helper()
	_, err := pool.Exec(ctx, `UPDATE send_slots SET next_slot_at = clock_timestamp() + $2::interval
		WHERE channel = $1`, ch, ahead)
	if err != nil {
		t.Fatalf("move the next slot: %v", err)
	}
}

func reserve(t *testing.T, l *Limiter, ch channel.Channel, n int) []Slot {
	t.Helper()
	slots, err := l.Reserve(ctx, ch, n)
	if err != nil {
		t.Fatalf("Reserve(%s, %d): %v", ch, n, err)
	}
	if len(slots) != n {
		t.Fatalf("Reserve(%s, %d) returned %d slots", ch, n, len(slots))
	}
	return slots
}

func wait(t *testing.T, s Slot) {
	t.Helper()
	if err := s.Wait(ctx); err != nil {
		t.Fatalf("Wait: %v", err)
	}
}

func pause(t *testing.T, l *Limiter, ch channel.Channel, d time.Duration, reason string) {
	t.Helper()
	if err := l.Pause(ctx, ch, d, reason); err != nil {
		t.Fatalf("Pause(%s, %s, %s): %v", ch, d, reason, err)
	}
}

// whileLocked changes the SMS row in an open transaction, starts run, and
// commits once run has been waiting for the row lock for at least delay. With
// an empty change it only locks the row, and rolls back.
func whileLocked(t *testing.T, pool *pgxpool.Pool, change string, delay time.Duration, run func()) {
	t.Helper()
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	defer tx.Rollback(ctx)
	lock, release := `UPDATE send_slots SET `+change+` WHERE channel = 'sms'`, tx.Commit
	if change == "" {
		lock, release = `SELECT FROM send_slots WHERE channel = 'sms' FOR UPDATE`, tx.Rollback
	}
	if _, err := tx.Exec(ctx, lock); err != nil {
		t.Fatalf("lock the row: %v", err)
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		run()
	}()
	for waiting := false; !waiting; time.Sleep(time.Millisecond) {
		select {
		case <-done:
			t.Fatal("finished without waiting for the row lock")
		default:
		}
		err := pool.QueryRow(ctx, `SELECT EXISTS (SELECT FROM pg_stat_activity
			WHERE datname = current_database() AND wait_event_type = 'Lock')`).Scan(&waiting)
		if err != nil {
			t.Fatalf("look for the waiting query: %v", err)
		}
	}
	time.Sleep(delay)
	if err := release(ctx); err != nil {
		t.Fatalf("release the row: %v", err)
	}
	<-done
}

// The provider refuses the 101st request within a second. 101 requests have 100
// gaps between them, and the first may be late by the whole grace.
func TestSettingsKeepTheLimit(t *testing.T) {
	l := New(nil)
	if spare := 100*l.Gap - l.Grace - time.Second; spare < 150*time.Millisecond {
		t.Errorf("only %s left for differences in network time, want 150ms", spare)
	}
}

func TestSlotsAreSpaced(t *testing.T) {
	pool := testdb.New(t)
	// With the next slot an hour away the current time plays no part, so the
	// distance is exact, however long the calls take.
	moveNextSlot(t, pool, channel.SMS, time.Hour)
	start := read(t, pool, channel.SMS).next

	var workers sync.WaitGroup
	for range 8 {
		workers.Go(func() {
			l := New(pool)
			l.MaxWait = 2 * time.Hour
			for range 10 {
				if slots, err := l.Reserve(ctx, channel.SMS, 5); err != nil || len(slots) != 5 {
					t.Errorf("Reserve returned %d slots, error %v", len(slots), err)
				}
			}
		})
	}
	workers.Wait()

	if moved := read(t, pool, channel.SMS).next.Sub(start); moved != 400*12*time.Millisecond {
		t.Errorf("400 slots moved next_slot_at by %s, want 4.8s", moved)
	}
}

func TestCallersNeverShareASlot(t *testing.T) {
	pool := testdb.New(t)
	began := time.Now()
	moveNextSlot(t, pool, channel.SMS, time.Hour)
	// A start includes the time its reply took. With a minute between slots it
	// still rounds to the minute of its own slot.
	l := New(pool)
	l.Gap, l.MaxWait = time.Minute, 24*time.Hour

	var mu sync.Mutex
	starts := map[time.Duration]bool{}
	var callers sync.WaitGroup
	for range 8 {
		callers.Go(func() {
			for range 10 {
				slots, err := l.Reserve(ctx, channel.SMS, 5)
				if err != nil {
					t.Errorf("Reserve: %v", err)
				}
				mu.Lock()
				for _, s := range slots {
					starts[s.start.Sub(began).Round(time.Minute)] = true
				}
				mu.Unlock()
			}
		})
	}
	callers.Wait()

	if len(starts) != 400 {
		t.Errorf("400 slots start at only %d different times", len(starts))
	}
}

func TestSlotsInABatchAreSpaced(t *testing.T) {
	slots := reserve(t, New(testdb.New(t)), channel.SMS, 20)
	for i := 1; i < len(slots); i++ {
		if gap := slots[i].start.Sub(slots[i-1].start); gap != 12*time.Millisecond {
			t.Errorf("slot %d starts %s after the one before, want 12ms", i, gap)
		}
		if gap := slots[i].expires.Sub(slots[i-1].expires); gap != 12*time.Millisecond {
			t.Errorf("slot %d expires %s after the one before, want 12ms", i, gap)
		}
	}
}

func TestIdleTimeIsNotSaved(t *testing.T) {
	pool := testdb.New(t)
	l := New(pool)
	reserve(t, l, channel.SMS, 1)
	time.Sleep(time.Second)

	asked := dbNow(t, pool)
	slots := reserve(t, l, channel.SMS, 10)
	if first := read(t, pool, channel.SMS).next.Add(-10 * l.Gap); first.Before(asked) {
		t.Errorf("the first slot is %s before it was asked for", asked.Sub(first))
	}
	wait(t, slots[9])
	if took := dbNow(t, pool).Sub(asked); took < 108*time.Millisecond {
		t.Errorf("10 slots were over after %s, want at least 108ms", took)
	}
}

func TestSlotNeverStartsEarly(t *testing.T) {
	pool := testdb.New(t)
	l := New(pool)
	for range 5 {
		slots := reserve(t, l, channel.SMS, 4)
		first := read(t, pool, channel.SMS).next.Add(-4 * l.Gap)
		for i, s := range slots {
			wait(t, s)
			if early := first.Add(time.Duration(i) * l.Gap).Sub(dbNow(t, pool)); early > 0 {
				t.Errorf("slot %d started %s early", i, early)
			}
		}
	}
}

func TestSlotStartsAfterAShortPause(t *testing.T) {
	pool := testdb.New(t)
	l := New(pool)
	pause(t, l, channel.SMS, 300*time.Millisecond, ReasonThrottled)
	wait(t, reserve(t, l, channel.SMS, 1)[0])
	if early := read(t, pool, channel.SMS).paused.Sub(dbNow(t, pool)); early > 0 {
		t.Errorf("started %s before the end of the pause", early)
	}
}

func TestSlotExpires(t *testing.T) {
	l := New(testdb.New(t))
	before := time.Now()
	slot := reserve(t, l, channel.SMS, 1)[0]
	took := time.Since(before)
	// The time the reply took comes off the 50 ms, and nothing else does.
	if valid := slot.expires.Sub(slot.start); valid > 50*time.Millisecond || valid < 50*time.Millisecond-took {
		t.Errorf("valid for %s after a reply that took at most %s, want 50ms minus the reply", valid, took)
	}
	wait(t, slot)
	time.Sleep(60 * time.Millisecond)
	if !slot.Expired() {
		t.Error("not expired 60ms after its time")
	}

	// A long grace, so that a stall of this machine can't use it up.
	l.Grace = time.Minute
	slot = reserve(t, l, channel.SMS, 1)[0]
	wait(t, slot)
	if slot.Expired() {
		t.Error("expired right after Wait")
	}
}

func TestSlowReplyUsesUpTheSlot(t *testing.T) {
	for name, change := range map[string]string{
		"the other transaction moves the next slot": `next_slot_at = clock_timestamp() + interval '1 second'`,
		"the other transaction only holds the lock": "",
	} {
		t.Run(name, func(t *testing.T) {
			pool := testdb.New(t)
			l := New(pool)
			var slots []Slot
			var err error
			whileLocked(t, pool, change, 200*time.Millisecond, func() {
				slots, err = l.Reserve(ctx, channel.SMS, 1)
			})
			if err != nil {
				t.Fatalf("Reserve: %v", err)
			}
			start := read(t, pool, channel.SMS).next.Add(-l.Gap)

			wait(t, slots[0])
			if early := start.Sub(dbNow(t, pool)); early > 0 {
				t.Errorf("started %s early after a slow reply", early)
			}
			if !slots[0].Expired() {
				t.Error("still valid, although the reply took longer than the grace")
			}
		})
	}
}

func TestBusyTakesNoSlots(t *testing.T) {
	pool := testdb.New(t)
	l := New(pool)
	pausedAt := dbNow(t, pool)
	pause(t, l, channel.SMS, 30*time.Second, ReasonThrottled)
	before := read(t, pool, channel.SMS)
	if d := before.paused.Sub(pausedAt); d < 30*time.Second {
		t.Fatalf("paused for %s, want at least 30s", d)
	}

	for range 100 {
		asked := dbNow(t, pool)
		slots, err := l.Reserve(ctx, channel.SMS, 1)
		answered := dbNow(t, pool)
		var busy *BusyError
		if !errors.As(err, &busy) || slots != nil {
			t.Fatalf("Reserve returned %d slots, error %v, want a BusyError", len(slots), err)
		}
		if most, least := before.paused.Sub(asked), before.paused.Sub(answered); busy.Wait > most || busy.Wait < least {
			t.Fatalf("Wait is %s, want between %s and %s", busy.Wait, least, most)
		}
	}
	if after := read(t, pool, channel.SMS); after != before {
		t.Errorf("the row changed from %+v to %+v", before, after)
	}
}

func TestUnusedSlotsDontPileUp(t *testing.T) {
	pool := testdb.New(t)
	l := New(pool)
	refused := 0
	for range 100 {
		_, err := l.Reserve(ctx, channel.SMS, 100)
		var busy *BusyError
		if errors.As(err, &busy) {
			refused++
		} else if err != nil {
			t.Fatalf("Reserve: %v", err)
		}
	}
	if refused == 0 {
		t.Error("reserved two minutes of slots without a BusyError")
	}
	// The last batch may start 5 s ahead, and is 1.2 s long.
	if ahead := read(t, pool, channel.SMS).next.Sub(dbNow(t, pool)); ahead > 6200*time.Millisecond {
		t.Errorf("the next slot is %s away, want at most 6.2s", ahead)
	}
}

func TestBusyWaitIsNeverNegative(t *testing.T) {
	pool := testdb.New(t)
	moveNextSlot(t, pool, channel.SMS, -time.Minute)
	l := New(pool)
	// Refuses a free channel, as if it had become free just after the refusal.
	l.MaxWait = -time.Hour
	_, err := l.Reserve(ctx, channel.SMS, 1)
	var busy *BusyError
	if !errors.As(err, &busy) {
		t.Fatalf("got %v, want a BusyError", err)
	}
	if busy.Wait != 0 {
		t.Errorf("Wait is %s, want 0", busy.Wait)
	}
}

func TestBusyFor(t *testing.T) {
	pool := testdb.New(t)
	l := New(pool)
	moveNextSlot(t, pool, channel.SMS, -time.Minute)
	if wait, err := l.BusyFor(ctx, channel.SMS); wait != 0 || err != nil {
		t.Errorf("a free channel is busy for %s, error %v", wait, err)
	}

	before := read(t, pool, channel.SMS)
	pause(t, l, channel.SMS, time.Hour, ReasonThrottled)
	wait, err := l.BusyFor(ctx, channel.SMS)
	if err != nil || wait > time.Hour || wait < 59*time.Minute {
		t.Errorf("a channel paused for an hour is busy for %s, error %v", wait, err)
	}
	if after := read(t, pool, channel.SMS); after.next != before.next {
		t.Error("looking took a slot")
	}
	if _, err := l.BusyFor(ctx, "fax"); err == nil {
		t.Error("an unknown channel gave no error")
	}
}

func TestPauseStopsAWaitingReserve(t *testing.T) {
	pool := testdb.New(t)
	before := read(t, pool, channel.SMS)
	var err error
	whileLocked(t, pool, `paused_until = clock_timestamp() + interval '1 hour'`, 0, func() {
		_, err = New(pool).Reserve(ctx, channel.SMS, 1)
	})
	var busy *BusyError
	if !errors.As(err, &busy) {
		t.Errorf("got %v, want a BusyError", err)
	}
	if after := read(t, pool, channel.SMS); after.next != before.next {
		t.Error("took a slot in a paused channel")
	}
}

func TestPauseNeverShortens(t *testing.T) {
	pool := testdb.New(t)
	l := New(pool)
	asked := dbNow(t, pool)
	pause(t, l, channel.SMS, 10*time.Second, ReasonThrottled)
	before := read(t, pool, channel.SMS)
	if d := before.paused.Sub(asked); d < 10*time.Second {
		t.Errorf("paused for %s, want at least 10s", d)
	}
	pause(t, l, channel.SMS, time.Second, ReasonThrottled)
	if after := read(t, pool, channel.SMS); after != before {
		t.Errorf("a shorter pause changed the row from %+v to %+v", before, after)
	}
}

func TestReasonBelongsToTheStoredEnd(t *testing.T) {
	pool := testdb.New(t)
	l := New(pool)
	pause(t, l, channel.SMS, time.Minute, ReasonThrottled)
	first := read(t, pool, channel.SMS)
	if first.reason != "throttled" {
		t.Errorf("reason is %q, want throttled", first.reason)
	}

	pause(t, l, channel.SMS, time.Second, ReasonUnreachable)
	if got := read(t, pool, channel.SMS); got != first {
		t.Errorf("a shorter pause changed the row from %+v to %+v", first, got)
	}

	pause(t, l, channel.SMS, time.Hour, ReasonUnreachable)
	if got := read(t, pool, channel.SMS); got.reason != "unreachable" || !got.paused.After(first.paused) {
		t.Errorf("after a longer pause: %+v, want a later end and unreachable", got)
	}
}

func TestPauseKeepsALongerOneMadeMeanwhile(t *testing.T) {
	pool := testdb.New(t)
	asked := dbNow(t, pool)
	var err error
	whileLocked(t, pool, `paused_until = clock_timestamp() + interval '1 hour', pause_reason = 'unreachable'`, 0, func() {
		err = New(pool).Pause(ctx, channel.SMS, time.Second, ReasonThrottled)
	})
	if err != nil {
		t.Fatalf("Pause: %v", err)
	}
	if got := read(t, pool, channel.SMS); got.reason != "unreachable" || got.paused.Sub(asked) < time.Hour {
		t.Errorf("got %+v, want the pause of an hour", got)
	}
}

func TestPauseOfNothing(t *testing.T) {
	pool := testdb.New(t)
	before := read(t, pool, channel.SMS)
	for _, d := range []time.Duration{0, -time.Hour} {
		pause(t, New(pool), channel.SMS, d, ReasonThrottled)
	}
	if after := read(t, pool, channel.SMS); after != before {
		t.Errorf("the row changed from %+v to %+v", before, after)
	}
}

func TestChannelsAreSeparate(t *testing.T) {
	pool := testdb.New(t)
	l := New(pool)
	email := read(t, pool, channel.Email)
	reserve(t, l, channel.SMS, 5)
	pause(t, l, channel.SMS, time.Hour, ReasonUnreachable)
	if got := read(t, pool, channel.Email); got != email {
		t.Errorf("SMS changed the email row from %+v to %+v", email, got)
	}

	sms := read(t, pool, channel.SMS)
	reserve(t, l, channel.Email, 5)
	pause(t, l, channel.Email, time.Minute, ReasonThrottled)
	if got := read(t, pool, channel.SMS); got != sms {
		t.Errorf("email changed the SMS row from %+v to %+v", sms, got)
	}
}

func TestReserveNeedsAtLeastOne(t *testing.T) {
	pool := testdb.New(t)
	before := read(t, pool, channel.SMS)
	for _, n := range []int{0, -5} {
		slots, err := New(pool).Reserve(ctx, channel.SMS, n)
		var busy *BusyError
		if err == nil || errors.As(err, &busy) || slots != nil {
			t.Errorf("Reserve(%d) returned %d slots, error %v, want an ordinary error", n, len(slots), err)
		}
	}
	if after := read(t, pool, channel.SMS); after != before {
		t.Errorf("the row changed from %+v to %+v", before, after)
	}
}

func TestUnknownChannel(t *testing.T) {
	l := New(testdb.New(t))
	_, err := l.Reserve(ctx, "fax", 1)
	var busy *BusyError
	if err == nil || errors.As(err, &busy) {
		t.Errorf("Reserve returned %v, want an ordinary error", err)
	}
	if err := l.Pause(ctx, "fax", time.Second, ReasonThrottled); err == nil {
		t.Error("Pause returned no error")
	}
}

func TestWaitIsCancelled(t *testing.T) {
	pool := testdb.New(t)
	moveNextSlot(t, pool, channel.SMS, time.Hour)
	l := New(pool)
	l.MaxWait = 2 * time.Hour
	slot := reserve(t, l, channel.SMS, 1)[0]

	cancelled, cancel := context.WithCancel(ctx)
	began := time.Now()
	time.AfterFunc(20*time.Millisecond, cancel)
	if err := slot.Wait(cancelled); !errors.Is(err, context.Canceled) {
		t.Errorf("Wait returned %v, want context.Canceled", err)
	}
	if took := time.Since(began); took < 20*time.Millisecond || took > time.Minute {
		t.Errorf("Wait returned after %s, want soon after the 20ms", took)
	}
}
