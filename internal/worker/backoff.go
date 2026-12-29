package worker

import "time"

// maxBackoff is the longest wait before the random part is added.
const maxBackoff = time.Minute

// Backoff returns how long to wait after a failed attempt, counted from 1. The
// wait starts at base and doubles up to a minute. random, from 0 to 1, adds up
// to half of it, so that messages that failed together don't all come back
// together.
func Backoff(base time.Duration, attempt int, random float64) time.Duration {
	wait := min(base, maxBackoff)
	for i := 1; i < attempt && wait < maxBackoff; i++ {
		wait = min(2*wait, maxBackoff)
	}
	return wait + time.Duration(random*float64(wait)/2)
}
