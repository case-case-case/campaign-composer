package mockprovider

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Config sets how the provider misbehaves on its own.
type Config struct {
	MinDelay, MaxDelay time.Duration // every answer to a valid request waits this long
	// The rates are shares of all requests and must not add up to more than 1.
	SlowRate, ErrorRate, ThrottleRate, DropRate float64
	Limit                                       int // requests a channel takes in one second
	Seed                                        uint64
}

// DefaultConfig returns the values of the design, section 8.7.
func DefaultConfig() Config {
	return Config{
		MinDelay:     20 * time.Millisecond,
		MaxDelay:     150 * time.Millisecond,
		SlowRate:     0.01,
		ErrorRate:    0.03,
		ThrottleRate: 0.005,
		DropRate:     0.01,
		Limit:        100,
		Seed:         1,
	}
}

// retryAfter is the form of the Retry-After header on a 429.
type retryAfter int

const (
	noRetryAfter retryAfter = iota
	retrySeconds
	retryDate
	retryInvalid
)

// fault is what happens to one request. The zero value is normal processing.
type fault struct {
	status  int           // refuses with this status; 0 processes the message
	drop    bool          // process the message, then close the connection
	slow    time.Duration // replaces the normal delay
	after   retryAfter
	seconds int
}

func parseFault(name string) (fault, error) {
	kind, argument, hasArgument := strings.Cut(name, ":")
	switch {
	case name == "ok":
		return fault{}, nil
	case name == "drop":
		return fault{drop: true}, nil
	case name == "500":
		return fault{status: http.StatusInternalServerError}, nil
	case name == "400":
		return fault{status: http.StatusBadRequest}, nil
	case name == "429none":
		return fault{status: http.StatusTooManyRequests}, nil
	case name == "429bad":
		return fault{status: http.StatusTooManyRequests, after: retryInvalid}, nil
	case kind == "slow" && hasArgument:
		if d, err := time.ParseDuration(argument); err == nil && d > 0 { // 0 would mean the normal delay
			return fault{slow: d}, nil
		}
	case (kind == "429" || kind == "429date") && hasArgument:
		if seconds, err := strconv.ParseUint(argument, 10, 31); err == nil {
			after := retrySeconds
			if kind == "429date" {
				after = retryDate
			}
			return fault{status: http.StatusTooManyRequests, after: after, seconds: int(seconds)}, nil
		}
	}
	return fault{}, fmt.Errorf("unknown fault %q", name)
}

// randomFault needs s.mu. One draw decides, so each rate is the share it names.
func (s *Server) randomFault() fault {
	draw := s.rng.Float64()
	upTo := s.config.ErrorRate
	if draw < upTo {
		if s.rng.IntN(2) == 0 {
			return fault{status: http.StatusInternalServerError}
		}
		return fault{status: http.StatusServiceUnavailable}
	}
	if upTo += s.config.ThrottleRate; draw < upTo {
		after := retrySeconds
		if s.throttleWithDate {
			after = retryDate
		}
		s.throttleWithDate = !s.throttleWithDate
		return fault{status: http.StatusTooManyRequests, after: after, seconds: 1 + s.rng.IntN(3)}
	}
	if upTo += s.config.DropRate; draw < upTo {
		return fault{drop: true}
	}
	if upTo += s.config.SlowRate; draw < upTo {
		return fault{slow: time.Second + time.Duration(s.rng.Int64N(int64(2*time.Second)))}
	}
	return fault{}
}

// normalDelay needs s.mu.
func (s *Server) normalDelay() time.Duration {
	spread := max(s.config.MaxDelay-s.config.MinDelay, 0)
	return s.config.MinDelay + time.Duration(s.rng.Int64N(int64(spread)+1))
}

func setRetryAfter(h http.Header, after retryAfter, seconds int) {
	switch after {
	case retrySeconds:
		h.Set("Retry-After", strconv.Itoa(seconds))
	case retryDate:
		now := time.Now()
		until := now.Add(time.Duration(seconds) * time.Second)
		// An HTTP date has whole seconds. Round up, so the sender never returns early.
		if whole := until.Truncate(time.Second); whole.Before(until) {
			until = whole.Add(time.Second)
		}
		h.Set("Date", now.UTC().Format(http.TimeFormat))
		h.Set("Retry-After", until.UTC().Format(http.TimeFormat))
	case retryInvalid:
		h.Set("Retry-After", "soon")
	}
}
