package tracking

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// queryLimit keeps a database that doesn't answer from stopping the updates for
// good.
const queryLimit = 5 * time.Second

// Hub reads the totals of a campaign once per interval, however many people watch
// it, and not at all if nobody does.
type Hub struct {
	pool     *pgxpool.Pool
	interval time.Duration

	mu      sync.Mutex
	watches map[string]*watch // by campaign
}

// watch is one campaign with at least one viewer. The mutex of the hub protects
// it.
type watch struct {
	stop    context.CancelFunc
	viewers map[chan Totals]struct{}
	newest  *Totals // nil until the first query has answered
}

// NewHub returns a Hub that updates its viewers every interval.
func NewHub(pool *pgxpool.Pool, interval time.Duration) *Hub {
	return &Hub{pool: pool, interval: interval, watches: map[string]*watch{}}
}

// Subscribe returns the newest totals of a campaign, and then new ones after each
// interval. Whoever reads slowly misses the ones in between and holds up nobody.
// The channel is closed after totals that are Completed, and when ctx is
// cancelled. id has to be the ID of a campaign as the database writes it.
func (h *Hub) Subscribe(ctx context.Context, id string) <-chan Totals {
	viewer := make(chan Totals, 1)
	h.mu.Lock()
	defer h.mu.Unlock()
	w, ok := h.watches[id]
	if !ok {
		// Not the context of this viewer: others may come and stay longer.
		running, stop := context.WithCancel(context.Background())
		w = &watch{stop: stop, viewers: map[chan Totals]struct{}{}}
		h.watches[id] = w
		go h.poll(running, id, w)
	}
	w.viewers[viewer] = struct{}{}
	if w.newest != nil {
		viewer <- *w.newest
	}
	context.AfterFunc(ctx, func() { h.leave(id, w, viewer) })
	return viewer
}

// leave removes a viewer, and stops the queries after the last one.
func (h *Hub) leave(id string, w *watch, viewer chan Totals) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if _, ok := w.viewers[viewer]; !ok {
		return // closed already, because the campaign is completed
	}
	delete(w.viewers, viewer)
	close(viewer)
	if len(w.viewers) == 0 {
		h.end(id, w)
	}
}

// end needs h.mu.
func (h *Hub) end(id string, w *watch) {
	w.stop()
	delete(h.watches, id)
}

// poll reads the totals until the campaign is completed or nobody watches it.
func (h *Hub) poll(ctx context.Context, id string, w *watch) {
	ticker := time.NewTicker(h.interval)
	defer ticker.Stop()
	for failing := false; ; {
		limited, cancel := context.WithTimeout(ctx, queryLimit)
		totals, err := ReadTotals(limited, h.pool, id)
		cancel()
		switch {
		case ctx.Err() != nil:
			return
		case err == nil:
			h.publish(id, w, totals)
			if totals.Completed {
				return
			}
		case !failing: // once is enough for an outage
			slog.ErrorContext(ctx, "can't read the progress, trying again", "campaign", id, "error", err)
		}
		failing = err != nil
		select {
		case <-ticker.C:
		case <-ctx.Done():
			return
		}
	}
}

func (h *Hub) publish(id string, w *watch, totals Totals) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.watches[id] != w {
		return // the last viewer has left, and this could be somebody else's watch
	}
	w.newest = &totals
	for viewer := range w.viewers {
		// Nobody else sends, so there is room once the unread totals are out.
		select {
		case <-viewer:
		default:
		}
		viewer <- totals
		if totals.Completed {
			delete(w.viewers, viewer)
			close(viewer)
		}
	}
	if totals.Completed {
		h.end(id, w)
	}
}
