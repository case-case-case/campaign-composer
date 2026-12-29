// Package ratelimit shares one sending limit per channel between all worker
// processes, through a row in the database.
package ratelimit

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"campaigncomposer/internal/channel"
)

// Reasons for a pause, as the table allows them.
const (
	ReasonThrottled   = "throttled"   // the provider asked us to slow down
	ReasonUnreachable = "unreachable" // we couldn't connect to the provider
)

// Limiter hands out send slots. It remembers nothing between calls, so any
// number of processes can share a channel if they use the same settings.
type Limiter struct {
	Pool    *pgxpool.Pool
	Gap     time.Duration // time between two slots
	MaxWait time.Duration // how far away the first slot of a batch may be
	Grace   time.Duration // how late a slot may still be used
}

// New returns a Limiter that keeps a channel under 100 requests per second.
// DECISIONS.md has the calculation.
func New(pool *pgxpool.Pool) *Limiter {
	return &Limiter{Pool: pool, Gap: 12 * time.Millisecond, MaxWait: 5 * time.Second, Grace: 50 * time.Millisecond}
}

// BusyError says that the channel is paused or fully reserved for longer than
// MaxWait. No slots were taken. Wait is the time until it is free.
type BusyError struct {
	Wait time.Duration
}

func (e *BusyError) Error() string {
	return fmt.Sprintf("channel is busy for another %s", e.Wait)
}

// Reserve takes n slots in a row, one for each message. It returns a
// *BusyError if the first one would be more than MaxWait away. MaxWait limits
// where the batch starts, not how long it is, which is n times Gap.
func (l *Limiter) Reserve(ctx context.Context, ch channel.Channel, n int) ([]Slot, error) {
	if n < 1 {
		return nil, fmt.Errorf("reserve slots: asked for %d, need at least 1", n)
	}
	// One UPDATE, so that Postgres looks at the row again after waiting for
	// another worker's lock on it.
	var wait time.Duration
	asked := time.Now()
	err := l.Pool.QueryRow(ctx, `UPDATE send_slots
		SET next_slot_at = GREATEST(next_slot_at, paused_until, clock_timestamp()) + $2::int * $3::interval
		WHERE channel = $1
		  AND GREATEST(next_slot_at, paused_until) <= clock_timestamp() + $4::interval
		RETURNING next_slot_at - $2::int * $3::interval - clock_timestamp() AS wait`,
		ch, n, l.Gap, l.MaxWait).Scan(&wait)
	answered := time.Now()
	if errors.Is(err, pgx.ErrNoRows) {
		wait, err := l.BusyFor(ctx, ch)
		if err != nil {
			return nil, fmt.Errorf("reserve slots: %w", err)
		}
		return nil, &BusyError{Wait: wait}
	}
	if err != nil {
		return nil, fmt.Errorf("reserve slots: %w", err)
	}

	// The database worked out wait at some moment between asked and answered.
	// Counting the start from the later one never starts early, and counting
	// the end from the earlier one makes a slow reply use up the grace.
	slots := make([]Slot, n)
	for i := range slots {
		after := wait + time.Duration(i)*l.Gap
		slots[i] = Slot{start: answered.Add(after), expires: asked.Add(after + l.Grace)}
	}
	return slots, nil
}

// BusyFor returns how long the channel is still paused or fully reserved, and
// zero if it is free. It takes no slots.
func (l *Limiter) BusyFor(ctx context.Context, ch channel.Channel) (time.Duration, error) {
	var wait time.Duration
	err := l.Pool.QueryRow(ctx, `SELECT GREATEST(GREATEST(next_slot_at, paused_until) - clock_timestamp(), interval '0')
		FROM send_slots WHERE channel = $1`, ch).Scan(&wait)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, fmt.Errorf("unknown channel %q", ch)
	}
	if err != nil {
		return 0, fmt.Errorf("read how long the channel is busy: %w", err)
	}
	return wait, nil
}

// Pause stops new slots on a channel for d from now. A pause that already lasts
// longer stays as it is, with its own reason. Slots reserved earlier are not
// taken back, so a worker has to look for a pause again just before it sends.
func (l *Limiter) Pause(ctx context.Context, ch channel.Channel, d time.Duration, reason string) error {
	if d <= 0 {
		return nil
	}
	// The new end is worked out once, so that both columns follow from the same
	// comparison.
	tag, err := l.Pool.Exec(ctx, `UPDATE send_slots
		SET paused_until = GREATEST(paused_until, pause.ends_at),
		    pause_reason = CASE WHEN pause.ends_at > paused_until THEN $3 ELSE pause_reason END
		FROM (SELECT clock_timestamp() + $2::interval AS ends_at) pause
		WHERE channel = $1`, ch, d, reason)
	if err != nil {
		return fmt.Errorf("pause channel: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("pause channel: unknown channel %q", ch)
	}
	return nil
}

// Slot allows one request, from its start until it expires. Both times are on
// the monotonic clock of this process and mean nothing outside it.
type Slot struct {
	start, expires time.Time
}

// Wait returns when the slot starts, or at once if it already has. If ctx is
// cancelled before that, it returns the error of ctx.
func (s Slot) Wait(ctx context.Context) error {
	left := time.Until(s.start)
	if left <= 0 {
		return nil
	}
	timer := time.NewTimer(left)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Expired says that it is too late to use the slot. Check it immediately before
// the request: many late requests sent together would break the limit.
func (s Slot) Expired() bool {
	return !time.Now().Before(s.expires)
}
