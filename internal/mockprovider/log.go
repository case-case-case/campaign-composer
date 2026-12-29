package mockprovider

import (
	"slices"
	"time"
)

// maxEntries bounds the log; the oldest entries go first.
const maxEntries = 100_000

// Entry is one request to a known channel. It never holds the recipient or the text.
type Entry struct {
	At      time.Time `json:"at"` // when the request arrived
	Channel string    `json:"channel"`
	Key     string    `json:"key"`
	// Status is the answer chosen for the request, also if the client left before
	// getting it. 0 means the connection was dropped without an answer.
	Status int `json:"status"`
	// Delivered is true only on the request that first accepted its key.
	Delivered bool `json:"delivered"`
}

// record needs s.mu.
func (s *Server) record(e Entry) {
	s.entries = append(s.entries, e)
	if len(s.entries) > maxEntries {
		s.entries = s.entries[len(s.entries)-maxEntries:]
	}
}

// Log returns a copy of the log in order of arrival.
func (s *Server) Log() []Entry {
	s.mu.Lock()
	entries := append([]Entry{}, s.entries...)
	s.mu.Unlock()
	// Entries are written when a request is decided, after its body has been read.
	slices.SortStableFunc(entries, func(a, b Entry) int { return a.At.Compare(b.At) })
	return entries
}
