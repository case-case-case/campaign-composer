package worker

import (
	"context"
	"errors"
	"math/rand/v2"
	"time"

	"campaigncomposer/internal/provider"
	"campaigncomposer/internal/queue"
	"campaigncomposer/internal/ratelimit"
)

// handle brings one message from its slot to a recorded result, or gives it
// back.
//
// The grace of the slot covers two answers of the database, the one to Reserve
// and the one to BeginAttempt. If each takes 25 ms or more, nearly every slot
// expires, and the channel stands still until the database is faster.
func (r *run) handle(j job) {
	for {
		// Wait doesn't notice a shutdown when the slot has already started. An
		// attempt that is counted but not made would look like a possible
		// delivery, so this is the last moment to stop.
		if err := j.slot.Wait(r.stopping); err != nil || r.stopping.Err() != nil {
			r.release(j, 0)
			return
		}
		// A slot that is over already isn't worth asking the database: it would
		// count an attempt only to take it back.
		if !j.slot.Expired() {
			if !r.mayStart(&j) {
				return
			}
			if r.beforeSend != nil {
				r.beforeSend()
			}
			// Nothing may come between this check and the request.
			if !j.slot.Expired() {
				r.send(j)
				return
			}
			if !r.undo(j) {
				return
			}
		}
		r.countLate(1)
		slots, after, _ := r.reserve(1)
		if slots == nil {
			r.release(j, after)
			return
		}
		j.slot = slots[0]
	}
}

// mayStart asks the database for permission to send, which also counts the
// attempt. Without it, mayStart has already dealt with the message.
func (r *run) mayStart(j *job) bool {
	asked := time.Now()
	ctx, cancel := context.WithTimeout(r.work, r.queryLimit)
	gate, err := r.Queue.BeginAttempt(ctx, j.Message)
	cancel()
	if err != nil {
		// The attempt may have been counted all the same, but none was made.
		r.log.Error("can't begin an attempt", "message", j.ID, "error", err)
		if r.undo(*j) {
			r.release(*j, errorWait)
		}
		return false
	}
	switch gate {
	case queue.Go:
		j.leaseEnds = asked.Add(r.Queue.Lease)
		return true
	case queue.Paused:
		// Whoever claims it next gets a slot after the pause, or none.
		r.release(*j, idleWait)
	case queue.NoConsent:
		r.log.Info("consent is withdrawn", "message", j.ID)
		r.write(*j, func(ctx context.Context) error { return r.Queue.Skip(ctx, j.Message) })
	default: // queue.LeaseLost
		r.log.Warn("lost the lease before sending", "message", j.ID)
	}
	return false
}

// send makes the request and records what became of it.
func (r *run) send(j job) {
	began := time.Now()
	// work and not stopping: a request that was cut off would be uncertain.
	result := r.Provider.Send(r.work, provider.Request{
		ID: j.ID, Channel: string(j.Channel), Recipient: j.Recipient, Subject: j.Subject, Body: j.Body,
	})
	if r.OnResult != nil {
		r.OnResult(r.ch, result.Outcome, time.Since(began))
	}
	// j.Attempts is from before this attempt.
	attempt := j.Attempts + 1
	if result.Outcome == provider.Accepted {
		r.log.Debug("message sent", "message", j.ID, "attempt", attempt)
	} else {
		r.log.Info("attempt failed", "message", j.ID, "attempt", attempt,
			"outcome", result.Outcome.String(), "reason", result.Reason)
	}

	backoff := Backoff(r.BackoffBase, attempt, rand.Float64())
	switch result.Outcome {
	case provider.Accepted:
		r.write(j, func(ctx context.Context) error { return r.Queue.Sent(ctx, j.Message, result.ProviderID) })
	case provider.Refused:
		r.write(j, func(ctx context.Context) error { return r.Queue.Refused(ctx, j.Message, result.Reason) })
	case provider.Throttled:
		pause := result.RetryAfter
		if pause <= 0 { // no header, one that can't be read, or "now"
			pause = backoff
		}
		r.pause(j, pause, ratelimit.ReasonThrottled)
		r.retry(j, max(backoff, result.RetryAfter), true, result.Reason)
	case provider.NotSent:
		if !r.undo(j) {
			return
		}
		r.pause(j, r.OutagePause, ratelimit.ReasonUnreachable)
		r.release(j, r.OutagePause)
	default: // provider.Uncertain
		r.retry(j, backoff, false, result.Reason)
	}
}

func (r *run) retry(j job, after time.Duration, rejected bool, reason string) {
	r.write(j, func(ctx context.Context) error {
		return r.Queue.Retry(ctx, j.Message, after, rejected, reason)
	})
}

func (r *run) release(j job, after time.Duration) {
	r.write(j, func(ctx context.Context) error { return r.Queue.Release(ctx, j.Message, after) })
}

func (r *run) undo(j job) bool {
	return r.write(j, func(ctx context.Context) error { return r.Queue.UndoAttempt(ctx, j.Message) })
}

func (r *run) pause(j job, d time.Duration, reason string) {
	r.write(j, func(ctx context.Context) error { return r.Limiter.Pause(ctx, r.ch, d, reason) })
}

// write makes a change in the database and says whether it was made. A result
// that isn't recorded makes another worker send again, so after an error it
// keeps trying until the lease of the message ends. All the changes can be
// repeated safely if only the answer was lost.
func (r *run) write(j job, change func(context.Context) error) bool {
	for failed := false; ; failed = true {
		ctx, cancel := context.WithTimeout(r.work, r.queryLimit)
		err := change(ctx)
		cancel()
		switch {
		case err == nil:
			return true
		case errors.Is(err, queue.ErrLeaseLost):
			// After an error, the change may have been made the first time.
			r.log.Warn("the lease is lost", "message", j.ID, "after_error", failed)
			return false
		case !failed:
			r.log.Error("database error, trying again", "message", j.ID, "error", err)
		}
		if time.Now().After(j.leaseEnds) || !sleep(r.work, retryWait) {
			r.log.Error("gave up, the message is free when its lease ends", "message", j.ID, "error", err)
			return false
		}
	}
}
