package provider

import (
	"context"
	"syscall"
	"time"
)

// StallConnects makes every new connection attempt hang, like a provider that
// never answers, without needing an unroutable address.
func (c *Client) StallConnects() {
	c.dialer.ControlContext = func(ctx context.Context, _, _ string, _ syscall.RawConn) error {
		<-ctx.Done()
		return ctx.Err()
	}
}

// DialTimeout is how long one connection attempt may take.
func (c *Client) DialTimeout() time.Duration { return c.dialer.Timeout }
