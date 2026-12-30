package httpapi

import (
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"
)

// contentPolicy lets the page load our own files and nothing else. It has no
// exception for inline scripts, so text that got into a page can't run.
const contentPolicy = "default-src 'self'; object-src 'none'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'"

// secure keeps other websites out. There is no login, so any page that is open
// in the same browser could otherwise send requests here in the marketer's place.
func secure(next http.Handler) http.Handler {
	protection := http.NewCrossOriginProtection()
	protection.SetDenyHandler(handler(func(http.ResponseWriter, *http.Request) error {
		return &apiError{status: http.StatusForbidden, Code: "cross_site",
			Message: "İstek başka bir siteden geldiği için reddedildi."}
	}))
	protected := protection.Handler(next)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", contentPolicy)
		protected.ServeHTTP(w, r)
	})
}

// logRequests logs the route and never the address, which can hold an ID or a
// query. Health checks and scrapes that went well are left out: they come every
// few seconds.
func logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started := time.Now()
		recorder := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(recorder, r)

		// The mux has set the pattern on the same request. It is empty if the
		// request didn't get that far.
		_, route, _ := strings.Cut(r.Pattern, "/")
		if route = "/" + route; r.Pattern == "" {
			route = ""
		}
		if recorder.status == http.StatusOK && slices.Contains([]string{"/healthz", "/readyz", "/metrics"}, route) {
			return
		}
		slog.InfoContext(r.Context(), "request", "method", r.Method, "route", route,
			"status", recorder.status, "duration", time.Since(started))
	})
}

// statusRecorder remembers the status of an answer.
type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (s *statusRecorder) WriteHeader(status int) {
	s.status = status
	s.ResponseWriter.WriteHeader(status)
}

// Unwrap lets a stream flush and set deadlines.
func (s *statusRecorder) Unwrap() http.ResponseWriter { return s.ResponseWriter }
