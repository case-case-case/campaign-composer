// Package worker sends the messages of the queue through the provider, within
// the limit that all workers share.
package worker

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"campaigncomposer/internal/channel"
	"campaigncomposer/internal/provider"
	"campaigncomposer/internal/queue"
	"campaigncomposer/internal/ratelimit"
)

const (
	idleWait  = 250 * time.Millisecond // before looking at the queue or a busy channel again
	longWait  = time.Second            // longer waits for a channel are split, to notice if it has slots earlier
	errorWait = time.Second            // after a database error
	retryWait = 250 * time.Millisecond // before trying again to record a result

	defaultQueryLimit = 5 * time.Second // for one call to the database

	// shutdownLimit is for the requests that have started when Run is
	// cancelled, and for their results. Run promises 10 seconds.
	shutdownLimit = 9 * time.Second

	// lateInterval is the shortest time between two reports of expired slots.
	lateInterval = 10 * time.Second
)

// Worker sends messages. Nothing in it changes while it runs, so one Worker can
// run on several channels at once.
type Worker struct {
	Queue    *queue.Queue
	Limiter  *ratelimit.Limiter
	Provider *provider.Client
	Log      *slog.Logger

	Batch       int           // how many messages to claim at once
	MaxInFlight int           // how many messages one Run holds at most
	BackoffBase time.Duration // the wait after a first failed attempt
	OutagePause time.Duration // how long to leave a provider alone that can't be reached

	// OnResult, if set, is told the outcome and the duration of every request,
	// before the result is recorded. It is called from many goroutines.
	OnResult func(channel.Channel, provider.Outcome, time.Duration)

	queryLimit time.Duration // for one call to the database, or 0 for the default

	// beforeSend lets a test delay a message between the last check in the
	// database and the check of its slot.
	beforeSend func()
}

// New returns a Worker with the settings of the design.
func New(q *queue.Queue, l *ratelimit.Limiter, p *provider.Client, log *slog.Logger) *Worker {
	return &Worker{
		Queue: q, Limiter: l, Provider: p, Log: log,
		Batch: 20, MaxInFlight: 64, BackoffBase: time.Second, OutagePause: 5 * time.Second,
	}
}

// Run sends the messages of one channel until ctx is cancelled. Then it stops
// claiming, gives back what it hasn't started, finishes the requests that are
// on their way and returns nil within 10 seconds. It returns an error only for
// settings that can't work.
func (w *Worker) Run(ctx context.Context, ch channel.Channel) error {
	if w.Batch < 1 || w.MaxInFlight < w.Batch {
		return fmt.Errorf("worker: Batch is %d and MaxInFlight is %d, want at least 1 and at least Batch", w.Batch, w.MaxInFlight)
	}
	work, stop := context.WithCancel(context.WithoutCancel(ctx))
	defer stop()
	defer context.AfterFunc(ctx, func() { time.AfterFunc(shutdownLimit, stop) })()

	r := w.newRun(ctx, work, ch)
	var sending sync.WaitGroup
	defer sending.Wait()
	// Room first: a message that is claimed without room to send it would keep
	// others from sending it, and would hold a slot that it can't use in time.
	for r.takeRoom() {
		jobs := r.next()
		for _, j := range jobs {
			sending.Go(func() {
				defer r.giveRoom(1)
				r.handle(j)
			})
		}
		r.giveRoom(r.Batch - len(jobs))
	}
	return nil
}

// run is one call of Run.
type run struct {
	*Worker
	ch  channel.Channel
	log *slog.Logger

	// stopping is cancelled when Run has to stop: no new work after that. work
	// lasts shutdownLimit longer. It is for everything that must not be cut off
	// halfway, because then nobody would know whether it happened.
	stopping, work context.Context

	queryLimit time.Duration // the one of the Worker, or the default

	room chan struct{} // one element for each message in hand
	late lateSlots
}

func (w *Worker) newRun(stopping, work context.Context, ch channel.Channel) *run {
	return &run{
		Worker: w, ch: ch, log: w.Log.With("channel", string(ch)),
		stopping: stopping, work: work,
		queryLimit: cmp.Or(w.queryLimit, defaultQueryLimit),
		room:       make(chan struct{}, w.MaxInFlight),
	}
}

// takeRoom waits for room for a batch. It says no when Run has to stop.
func (r *run) takeRoom() bool {
	for range r.Batch {
		select {
		case r.room <- struct{}{}:
		case <-r.stopping.Done():
			return false
		}
	}
	return r.stopping.Err() == nil
}

func (r *run) giveRoom(n int) {
	for range n {
		<-r.room
	}
}

// job is a claimed message with a slot to send it in.
type job struct {
	queue.Message
	slot ratelimit.Slot
	// leaseEnds is a moment on our own clock when the message is certainly
	// still ours, and soon may not be.
	leaseEnds time.Time
}

// next claims messages and reserves a slot for each. If there is nothing to
// send, it returns nothing after a wait.
func (r *run) next() []job {
	r.countLate(0)
	leaseEnds := time.Now().Add(r.Queue.Lease)
	// Not cancelled by a shutdown: the messages could be claimed already, and
	// nobody would know their leases to give them back.
	ctx, cancel := context.WithTimeout(r.work, r.queryLimit)
	messages, err := r.Queue.Claim(ctx, r.ch, r.Batch)
	cancel()
	if err != nil {
		r.log.Error("can't claim messages", "error", err)
		sleep(r.stopping, errorWait)
		return nil
	}
	if len(messages) == 0 {
		sleep(r.stopping, idleWait)
		return nil
	}

	jobs := make([]job, len(messages))
	for i, m := range messages {
		jobs[i] = job{Message: m, leaseEnds: leaseEnds}
	}
	slots, after, again := r.reserve(len(jobs))
	if slots == nil {
		for _, j := range jobs {
			r.release(j, after)
		}
		r.waitForSlots(again)
		return nil
	}
	for i := range jobs {
		jobs[i].slot = slots[i]
	}
	return jobs
}

// reserve takes n slots. If it can't, it says after which time the messages
// should be due again, and after which time to look at the channel again.
func (r *run) reserve(n int) (slots []ratelimit.Slot, after, again time.Duration) {
	ctx, cancel := context.WithTimeout(r.stopping, r.queryLimit)
	defer cancel()
	slots, err := r.Limiter.Reserve(ctx, r.ch, n)
	if err == nil {
		return slots, 0, 0
	}
	if busy, ok := errors.AsType[*ratelimit.BusyError](err); ok {
		return nil, max(busy.Wait, idleWait), r.untilSlots(busy.Wait)
	}
	if r.stopping.Err() != nil {
		return nil, 0, 0
	}
	r.log.Error("can't reserve slots", "error", err)
	return nil, errorWait, errorWait
}

// untilSlots is how long to wait before looking again at a channel that is busy
// for the given time. It gives slots again as soon as that is MaxWait or less.
func (r *run) untilSlots(busy time.Duration) time.Duration {
	return min(max(busy-r.Limiter.MaxWait, idleWait), longWait)
}

// waitForSlots waits after a refusal, as long as the channel would refuse again.
// It doesn't wait until nothing is reserved: that may not happen while other
// workers are busy, and they would send everything. It looks again on the way,
// because a pause can be lifted, or a new one can begin.
func (r *run) waitForSlots(wait time.Duration) {
	for sleep(r.stopping, wait) {
		ctx, cancel := context.WithTimeout(r.stopping, r.queryLimit)
		busy, err := r.Limiter.BusyFor(ctx, r.ch)
		cancel()
		switch {
		case err == nil && busy <= r.Limiter.MaxWait:
			return
		case err == nil:
			wait = r.untilSlots(busy)
		default:
			if r.stopping.Err() == nil {
				r.log.Error("can't see whether the channel has slots", "error", err)
			}
			wait = errorWait
		}
	}
}

// sleep says whether the whole time has passed. It has not if ctx was cancelled.
func sleep(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
		return true
	case <-ctx.Done():
		return false
	}
}

// countLate counts n slots that expired before their request could start, and
// logs the total now and then. A few are normal. Many mean that the database or
// this machine is too slow, and the channel is hardly sending.
func (r *run) countLate(n int) {
	if total := r.late.add(n, time.Now()); total > 0 {
		r.log.Warn("send slots expired unused", "count", total)
	}
}

type lateSlots struct {
	mu       sync.Mutex
	count    int
	reported time.Time
}

// add returns the total to report, or 0 if there is nothing to report yet.
func (l *lateSlots) add(n int, now time.Time) (total int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.count += n
	if l.count == 0 || now.Sub(l.reported) < lateInterval {
		return 0
	}
	total = l.count
	l.count, l.reported = 0, now
	return total
}
