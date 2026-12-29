// Package provider sends one message to the external SMS and email service and
// says how far it can have got.
package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"campaigncomposer/internal/channel"
)

// Outcome is what is known about a message after one Send.
type Outcome int

// The zero value is not an outcome, so a Result that was never filled in can't
// pass for one.
const (
	Accepted  Outcome = iota + 1 // the provider took the message
	Throttled                    // not taken: the provider asked us to slow down
	Refused                      // not taken: the provider rejected it
	Uncertain                    // it may or may not have been taken
	NotSent                      // there was no connection, so nothing left us
)

func (o Outcome) String() string {
	switch o {
	case Accepted:
		return "accepted"
	case Throttled:
		return "throttled"
	case Refused:
		return "refused"
	case Uncertain:
		return "uncertain"
	case NotSent:
		return "not_sent"
	default:
		return "invalid"
	}
}

// Reasons besides "http_<status>". Result.Reason is stored, logged and shown, so
// it never holds text from the provider or from an error.
const (
	reasonTimeout     = "timeout"
	reasonLost        = "connection_lost"
	reasonUnreachable = "unreachable"
)

// Result describes one Send.
type Result struct {
	Outcome       Outcome
	ProviderID    string        // only when Accepted, and empty if the answer had none
	RetryAfter    time.Duration // only when HasRetryAfter
	HasRetryAfter bool          // only when Throttled
	Reason        string        // empty when Accepted
}

// Request is one message to one person.
type Request struct {
	ID      string // the same for every attempt: the provider's idempotency key
	Channel string
	// Subject is empty for SMS.
	Recipient, Subject, Body string
}

const (
	maxAnswer      = 64 << 10 // for the headers and for the body
	maxProviderID  = 200      // characters
	maxDialTimeout = 2 * time.Second
	// idlePerHost is how many requests can run at once and all reuse a
	// connection afterwards.
	idlePerHost = 64
	// Under the mock's 10 seconds, so that a request rarely meets a connection
	// the other side is just closing.
	idleTimeout = 5 * time.Second
)

// Client talks to one provider. It is safe for use by many goroutines.
type Client struct {
	base      string
	timeout   time.Duration
	transport *http.Transport
	dialer    *net.Dialer
}

// New returns a Client that gives each request timeout. It panics if timeout
// isn't positive, because a request could then wait for ever.
func New(baseURL string, timeout time.Duration) *Client {
	if timeout <= 0 {
		panic("provider: timeout must be positive")
	}
	// Shorter than the whole request: a provider that never answers a
	// connection attempt must count as NotSent, not as a request that timed out.
	dialer := &net.Dialer{Timeout: min(maxDialTimeout, timeout/2)}
	// HTTP/1.1 only: HTTP/2 has resend rules of its own.
	var protocols http.Protocols
	protocols.SetHTTP1(true)
	return &Client{
		base:    strings.TrimRight(baseURL, "/"),
		timeout: timeout,
		dialer:  dialer,
		// No Proxy, on purpose: the environment must not decide where messages
		// go, and a proxy that can't be reached wouldn't look like NotSent.
		transport: &http.Transport{
			DialContext: dialer.DialContext,
			// The transport goes on with a handshake after its request has timed
			// out. One that is never answered would keep a connection and two
			// goroutines for ever.
			TLSHandshakeTimeout:    timeout,
			Protocols:              &protocols,
			MaxIdleConnsPerHost:    idlePerHost,
			IdleConnTimeout:        idleTimeout,
			MaxResponseHeaderBytes: maxAnswer,
		},
	}
}

// Send makes at most one request. It panics on a channel that doesn't exist,
// which is a mistake in the program.
func (c *Client) Send(ctx context.Context, r Request) Result {
	if !slices.Contains(channel.All, channel.Channel(r.Channel)) {
		// The value is left out in case the fields were mixed up.
		panic("provider: unknown channel")
	}
	// Marshalling strings can't fail.
	body, _ := json.Marshal(struct {
		To      string `json:"to"`
		Subject string `json:"subject,omitempty"`
		Body    string `json:"body"`
	}{r.Recipient, r.Subject, r.Body})

	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+"/v1/"+r.Channel+"/messages", bytes.NewReader(body))
	if err != nil {
		return failure(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotency-Key", r.ID)
	// With GetBody set, the transport resends a request with an Idempotency-Key
	// by itself when a reused connection drops. That second request would get
	// past the rate limit and the attempt count.
	req.GetBody = nil

	// RoundTrip and not http.Client, which would follow a redirect with a second
	// request and fails on a Location it can't read.
	resp, err := c.transport.RoundTrip(req)
	if err != nil {
		return failure(err)
	}
	defer resp.Body.Close()
	reason := "http_" + strconv.Itoa(resp.StatusCode)
	// After a 101 the body is the connection itself, and reading it would not end
	// with the timeout.
	if resp.StatusCode < 200 {
		return Result{Outcome: Uncertain, Reason: reason}
	}
	// The status already says what happened, so a body that can't be read
	// changes nothing. Reading it to the end lets the connection be reused.
	answer, _ := io.ReadAll(io.LimitReader(resp.Body, maxAnswer))

	switch class := resp.StatusCode / 100; {
	case class == 2:
		return Result{Outcome: Accepted, ProviderID: providerID(answer)}
	case resp.StatusCode == http.StatusTooManyRequests:
		after, ok := ParseRetryAfter(resp.Header, time.Now())
		return Result{Outcome: Throttled, RetryAfter: after, HasRetryAfter: ok, Reason: reason}
	case class == 4:
		return Result{Outcome: Refused, Reason: reason}
	default:
		return Result{Outcome: Uncertain, Reason: reason}
	}
}

func providerID(answer []byte) string {
	var fields struct{ ID string }
	if json.Unmarshal(answer, &fields) != nil {
		return ""
	}
	var id strings.Builder
	kept := 0
	for _, r := range fields.ID {
		if kept < maxProviderID && unicode.IsPrint(r) {
			id.WriteRune(r)
			kept++
		}
	}
	return id.String()
}

// failure classifies a request that got no answer. Only a failed connection
// attempt, name lookup included, proves that nothing was sent.
func failure(err error) Result {
	var op *net.OpError
	if errors.As(err, &op) && op.Op == "dial" {
		return Result{Outcome: NotSent, Reason: reasonUnreachable}
	}
	var timeout net.Error
	if errors.As(err, &timeout) && timeout.Timeout() {
		return Result{Outcome: Uncertain, Reason: reasonTimeout}
	}
	return Result{Outcome: Uncertain, Reason: reasonLost}
}
