package provider

import (
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// ParseRetryAfter reads how long the provider asked us to wait, given as whole
// seconds or as an HTTP date. It never returns less than was asked, except that
// a Duration can't hold more than about 292 years. The second result is false if
// the header is missing or can't be read.
func ParseRetryAfter(h http.Header, now time.Time) (time.Duration, bool) {
	value := h.Get("Retry-After")
	// ParseInt alone would accept a sign.
	if value != "" && strings.Trim(value, "0123456789") == "" {
		seconds, err := strconv.ParseInt(value, 10, 64)
		if err != nil {
			return 0, false
		}
		if seconds > int64(math.MaxInt64/time.Second) {
			return math.MaxInt64, true
		}
		return time.Duration(seconds) * time.Second, true
	}
	until, err := http.ParseTime(value)
	if err != nil {
		return 0, false
	}
	// The provider's own clock, when it says, so that a difference between the
	// two clocks doesn't matter.
	if date, err := http.ParseTime(h.Get("Date")); err == nil {
		now = date
	}
	// Sub stops at the largest Duration instead of overflowing.
	return max(until.Sub(now), 0), true
}
