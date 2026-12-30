package httpapi

import (
	"net/http"
	"time"
)

// NewWithTimes is New with other times for the streams, so that a test doesn't
// have to wait for the real ones.
func NewWithTimes(deps Deps, ping, writeLimit time.Duration) http.Handler {
	a := newAPI(deps)
	a.ping, a.writeLimit = ping, writeLimit
	return a.handler()
}

// LogRequests is the outer layer of New, for handlers that New doesn't have.
var LogRequests = logRequests
