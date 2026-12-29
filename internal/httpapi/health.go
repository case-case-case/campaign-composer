package httpapi

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"campaigncomposer/internal/db"
)

const readyTimeout = 2 * time.Second

// handleHealthz says that the process is running. It must not depend on anything else.
func handleHealthz(w http.ResponseWriter, _ *http.Request) {
	w.WriteHeader(http.StatusOK)
}

// handleReadyz says that the database is reachable and migrated.
func handleReadyz(q db.Querier) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), readyTimeout)
		defer cancel()

		// send_slots exists only after the migrations have run.
		if _, err := q.Exec(ctx, "SELECT 1 FROM send_slots"); err != nil {
			slog.WarnContext(ctx, "not ready", "error", err)
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusOK)
	}
}
