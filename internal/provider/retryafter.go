package provider

import (
	"net/http"
	"strconv"
	"strings"
	"time"
)

// maxRetryAfter is the longest wait that is believed: one absurd header must not
// stop a channel for good.
const maxRetryAfter = 24 * time.Hour

// ParseRetryAfter reads how long the provider asked us to wait, given as whole
// seconds or as an HTTP date in GMT. It never returns less than was asked. The
// second result is false if the header is missing, given twice, can't be read or
// asks for more than 24 hours.
func ParseRetryAfter(h http.Header, now time.Time) (time.Duration, bool) {
	values := h.Values("Retry-After")
	if len(values) != 1 {
		return 0, false
	}
	value := values[0]
	// ParseInt alone would accept a sign.
	if value != "" && strings.Trim(value, "0123456789") == "" {
		seconds, err := strconv.ParseInt(value, 10, 64)
		if err != nil || seconds > int64(maxRetryAfter/time.Second) {
			return 0, false
		}
		return time.Duration(seconds) * time.Second, true
	}
	until, ok := parseDate(value)
	if !ok {
		return 0, false
	}
	// The provider's own clock, when it says, so that a difference between the
	// two clocks doesn't matter.
	if date, ok := parseDate(h.Get("Date")); ok {
		now = date
	}
	// Sub stops at the largest Duration instead of overflowing.
	wait := max(until.Sub(now), 0)
	if wait > maxRetryAfter {
		return 0, false
	}
	return wait, true
}

// parseDate reads an HTTP date. http.ParseTime also takes other time zones in
// the form with a comma and a two-digit year, so GMT is checked here. The form
// without a comma names no zone and is GMT by definition.
func parseDate(value string) (time.Time, bool) {
	if strings.Contains(value, ",") && !strings.HasSuffix(value, " GMT") {
		return time.Time{}, false
	}
	t, err := http.ParseTime(value)
	return t, err == nil
}
