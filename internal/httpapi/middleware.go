package httpapi

import (
	"context"
	"log/slog"
	"net/http"
	"net/url"
	"runtime/debug"
	"slices"
	"strings"
	"time"
)

// contentPolicy lets the page load our own files and nothing else. It has no
// exception for inline scripts, so text that got into a page can't run.
const contentPolicy = "default-src 'self'; object-src 'none'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'"

// localHosts are the names that no other website can have.
var localHosts = []string{"localhost", "127.0.0.1", "::1"}

// secure keeps other websites out. There is no login, so any page that is open
// in the same browser could otherwise send requests here in the marketer's place.
// hosts are the names that the api has besides those of this computer.
func secure(hosts []string, next http.Handler) http.Handler {
	protection := http.NewCrossOriginProtection()
	protection.SetDenyHandler(handler(func(http.ResponseWriter, *http.Request) error {
		return &apiError{status: http.StatusForbidden, Code: "cross_site",
			Message: "İstek başka bir siteden geldiği için reddedildi."}
	}))
	protected := protection.Handler(next)
	unknownHost := handler(func(http.ResponseWriter, *http.Request) error {
		return &apiError{status: http.StatusMisdirectedRequest, Code: "unknown_host",
			Message: "Uygulama bu adresle açılamaz. localhost adresini kullanın."}
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", contentPolicy)
		// A website can make its own name point to this computer. For the browser
		// it is then the same site as the api, so the check for other sites passes
		// it, and only the name gives it away.
		host := strings.ToLower((&url.URL{Host: r.Host}).Hostname())
		if !slices.Contains(localHosts, host) && !slices.Contains(hosts, host) {
			unknownHost.ServeHTTP(w, r)
			return
		}
		protected.ServeHTTP(w, r)
	})
}

// logRequests writes one line for each request, also if its handler panics. It
// logs the route and never the address, which can hold an ID or a query. Health
// checks and scrapes that went well are left out: they come every few seconds.
func logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started := time.Now()
		recorder := &statusRecorder{ResponseWriter: w}
		defer func() {
			broken := false
			if recover() != nil {
				logPanic(r)
				if broken = recorder.status != 0; !broken {
					writeError(recorder, internalError())
				}
			}
			status := recorder.status
			if status == 0 {
				status = http.StatusOK // the server sends it for an empty answer
			}
			route := routeOf(r)
			if status != http.StatusOK || !slices.Contains([]string{"/healthz", "/readyz", "/metrics"}, route) {
				slog.InfoContext(r.Context(), "request", "method", r.Method, "route", route,
					"status", status, "duration", time.Since(started))
			}
			if broken {
				// Closes the connection, so that half an answer can't pass for a
				// whole one. The server doesn't log this value.
				panic(http.ErrAbortHandler)
			}
		}()
		next.ServeHTTP(recorder, r)
	})
}

// logPanic says where a handler broke. It has to be called while the stack is
// still there, so from the deferred function that recovers. The value of the
// panic stays out of the log, because it can hold anything.
func logPanic(r *http.Request) {
	slog.ErrorContext(context.WithoutCancel(r.Context()), "panic in a handler", "route", routeOf(r), "stack", string(debug.Stack()))
}

// routeOf is the path of the route that the mux has chosen, as it is written in
// handler. It is empty if the request didn't get that far.
func routeOf(r *http.Request) string {
	_, path, found := strings.Cut(r.Pattern, "/")
	if !found {
		return ""
	}
	return "/" + path
}

// statusRecorder remembers the status of an answer. 0 means that nothing has been
// written.
type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (s *statusRecorder) WriteHeader(status int) {
	if s.status == 0 {
		s.status = status
	}
	s.ResponseWriter.WriteHeader(status)
}

func (s *statusRecorder) Write(p []byte) (int, error) {
	if s.status == 0 {
		s.status = http.StatusOK
	}
	return s.ResponseWriter.Write(p)
}

// Unwrap lets a stream flush and set deadlines.
func (s *statusRecorder) Unwrap() http.ResponseWriter { return s.ResponseWriter }
