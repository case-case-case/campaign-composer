package worker

import (
	"context"
	"errors"
	"log/slog"
	"sync/atomic"
	"testing"
	"time"

	"campaigncomposer/internal/channel"
	"campaigncomposer/internal/mockprovider"
	"campaigncomposer/internal/provider"
	"campaigncomposer/internal/testdb"
)

// Claim: retries wait 1 s, then twice as long each time up to a minute, and the
// random part only ever makes the wait longer, by at most half.
func TestBackoff(t *testing.T) {
	for i, seconds := range []int{1, 2, 4, 8, 16, 32, 60, 60} {
		attempt, want := i+1, time.Duration(seconds)*time.Second
		if got := Backoff(time.Second, attempt, 0); got != want {
			t.Errorf("attempt %d without jitter: %s, want %s", attempt, got, want)
		}
		if got := Backoff(time.Second, attempt, 1); got != want*3/2 {
			t.Errorf("attempt %d with full jitter: %s, want %s", attempt, got, want*3/2)
		}
	}
	if got := Backoff(time.Second, 1_000_000, 0); got != time.Minute {
		t.Errorf("a very late attempt: %s, want 1m", got)
	}
}

// Claim: the waits and limits of the design are the defaults.
func TestDefaults(t *testing.T) {
	w := New(nil, nil, nil, nil)
	if w.Batch != 20 || w.MaxInFlight != 64 || w.BackoffBase != time.Second || w.OutagePause != 5*time.Second {
		t.Errorf("Batch %d, MaxInFlight %d, BackoffBase %s, OutagePause %s, want 20, 64, 1s and 5s",
			w.Batch, w.MaxInFlight, w.BackoffBase, w.OutagePause)
	}
}

// Claim: settings that would make the worker wait for ever are an error.
func TestRunNeedsRoomForABatch(t *testing.T) {
	for _, sizes := range [][2]int{{20, 19}, {0, 64}} {
		w := New(nil, nil, nil, nil)
		w.Batch, w.MaxInFlight = sizes[0], sizes[1]
		if err := w.Run(ctx, channel.SMS); err == nil {
			t.Errorf("Batch %d and MaxInFlight %d: no error", w.Batch, w.MaxInFlight)
		}
	}
}

// Claim: a worker never holds more messages than it has room for, so it doesn't
// take work, or send slots, that it can't use soon.
func TestHoldsAtMostMaxInFlight(t *testing.T) {
	t.Parallel()
	s := newStack(t, mockprovider.Config{MinDelay: 500 * time.Millisecond, MaxDelay: 500 * time.Millisecond, Limit: 1000})
	testdb.Campaign(t, s.pool, channel.SMS, 30)
	w := s.worker()
	w.Batch, w.MaxInFlight = 5, 12
	start(t, w, channel.SMS)

	most := 0
	eventually(t, time.Minute, "every message to end", func() bool {
		var held, open int
		err := s.pool.QueryRow(ctx, `SELECT count(*) FILTER (WHERE state = 'sending'),
			count(*) FILTER (WHERE state IN ('pending', 'sending')) FROM messages`).Scan(&held, &open)
		if err != nil {
			t.Fatal(err)
		}
		most = max(most, held)
		return open == 0
	})
	if most < 10 || most > 12 {
		t.Errorf("held up to %d messages, want two batches of 5, and never more than 12", most)
	}
}

// Claim: a worker keeps trying to record a result until the lease of the message
// ends, and not longer, because then somebody else can take the message.
func TestGivesUpWhenTheLeaseEnds(t *testing.T) {
	t.Parallel()
	limited, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	w := New(nil, nil, nil, slog.New(slog.DiscardHandler))
	r := w.newRun(limited, limited, channel.SMS)
	const lease = time.Second
	tries, began := 0, time.Now()
	recorded := r.write(job{leaseEnds: began.Add(lease)}, func(context.Context) error {
		tries++
		return errors.New("no database")
	})
	if took := time.Since(began); recorded || tries < 2 || took < lease || limited.Err() != nil {
		t.Errorf("recorded: %t, after %d tries in %s; want no, after some tries in little more than %s", recorded, tries, took, lease)
	}
}

// Claim: the last check renews the lease, so the worker has all of it for the
// request and for recording the result.
func TestLastCheckRenewsTheLease(t *testing.T) {
	t.Parallel()
	s := newStack(t, mockprovider.Config{})
	testdb.Campaign(t, s.pool, channel.SMS, 1)
	w := s.worker()
	r := w.newRun(ctx, ctx, channel.SMS)
	jobs := r.next()
	if len(jobs) != 1 {
		t.Fatalf("got %d messages, want 1", len(jobs))
	}
	j := jobs[0]
	began := time.Now()
	if !r.mayStart(&j) {
		t.Fatal("no permission to send")
	}
	if j.leaseEnds.Before(began.Add(w.Queue.Lease)) || j.leaseEnds.After(time.Now().Add(w.Queue.Lease)) {
		t.Errorf("the lease ends %s after the last check, want %s", j.leaseEnds.Sub(began), w.Queue.Lease)
	}
}

// Claim: a refused worker looks again when the first slot is close enough, and not
// when nothing is reserved any more.
func TestWaitForSlots(t *testing.T) {
	t.Parallel()
	s := newStack(t, mockprovider.Config{})
	testdb.Campaign(t, s.pool, channel.SMS, 1)
	w := s.worker()
	r := w.newRun(ctx, ctx, channel.SMS)
	for _, tt := range []struct{ tooFar, lessThan time.Duration }{
		{100 * time.Millisecond, longWait},
		{longWait + 100*time.Millisecond, 2 * longWait},
	} {
		// A busy machine only makes it slower, so the best of a few runs counts.
		best := time.Hour
		for range 10 {
			began := time.Now()
			s.exec(t, `UPDATE messages SET next_attempt_at = now() - interval '1 second'`)
			s.exec(t, `UPDATE send_slots SET next_slot_at = clock_timestamp() + $1::interval WHERE channel = 'sms'`, w.Limiter.MaxWait+tt.tooFar)
			jobs := r.next()
			for _, j := range jobs { // so slow that the slot isn't too far away any more
				r.release(j, 0)
			}
			if len(jobs) == 0 {
				best = min(best, time.Since(began))
			}
			if best < tt.lessThan {
				break
			}
		}
		// Never before the channel would give it slots.
		if best < tt.tooFar-clockStep || best >= tt.lessThan {
			t.Errorf("came back after %s when the first slot is %s too far away, want less than %s", best, tt.tooFar, tt.lessThan)
		}
	}

	s.exec(t, `DELETE FROM send_slots`)
	if _, after, again := r.reserve(1); after != errorWait || again != errorWait {
		t.Errorf("after an error: waits %s and %s, want %s for both", after, again, errorWait)
	}
}

// Claim: a Worker that wasn't made by New has a limit for its queries too, and
// one that isn't over at once.
func TestDefaultQueryLimit(t *testing.T) {
	r := (&Worker{Log: slog.New(slog.DiscardHandler)}).newRun(ctx, ctx, channel.SMS)
	if r.queryLimit != 5*time.Second {
		t.Errorf("the limit is %s, want 5s", r.queryLimit)
	}
}

// Claim: metrics see every request, with its channel, outcome and duration.
func TestOnResult(t *testing.T) {
	t.Parallel()
	s := newStack(t, mockprovider.Config{MinDelay: 20 * time.Millisecond, MaxDelay: 20 * time.Millisecond, Limit: 1000})
	testdb.Campaign(t, s.pool, channel.Email, 1)
	s.provider.Script("email", "500")
	w := s.worker()
	var accepted, uncertain, other atomic.Int32
	w.OnResult = func(ch channel.Channel, outcome provider.Outcome, took time.Duration) {
		switch {
		case ch != channel.Email || took < 20*time.Millisecond || took > time.Minute:
			other.Add(1)
		case outcome == provider.Accepted:
			accepted.Add(1)
		case outcome == provider.Uncertain:
			uncertain.Add(1)
		default:
			other.Add(1)
		}
	}
	start(t, w, channel.Email)
	s.finish(t)
	if accepted.Load() != 1 || uncertain.Load() != 1 || other.Load() != 0 {
		t.Errorf("OnResult saw %d accepted, %d uncertain and %d other results, want 1, 1 and 0",
			accepted.Load(), uncertain.Load(), other.Load())
	}
}

// Claim: expired slots are reported as a total, at most every 10 seconds, and
// none of them is left out.
func TestLateSlotsAreReportedAsATotal(t *testing.T) {
	var late lateSlots
	began := time.Now()
	steps := []struct {
		after     time.Duration
		add, want int
	}{
		{0, 0, 0},
		{0, 1, 1},
		{time.Second, 1, 0},
		{9 * time.Second, 30, 0},
		{10 * time.Second, 0, 31},
		{time.Minute, 0, 0},
		{time.Minute, 2, 2},
	}
	for _, step := range steps {
		if got := late.add(step.add, began.Add(step.after)); got != step.want {
			t.Errorf("%d more after %s: reported %d, want %d", step.add, step.after, got, step.want)
		}
	}
}
