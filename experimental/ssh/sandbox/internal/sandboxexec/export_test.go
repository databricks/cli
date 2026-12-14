package sandboxexec

import (
	"context"
	"fmt"
	"time"

	"google.golang.org/grpc/connectivity"
)

// WaitForReady connects the client's channel and blocks until it is Ready. It
// gives up after 30s, or earlier if ctx ends, and then returns an error with the
// last channel state. Tests that follow with a short stream lifetime call it
// first, so the TLS and HTTP/2 handshake does not count against the first RPC's
// deadline.
func (c *Client) WaitForReady(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	c.conn.Connect()
	for {
		state := c.conn.GetState()
		if state == connectivity.Ready {
			return nil
		}
		if !c.conn.WaitForStateChange(ctx, state) {
			return fmt.Errorf("sandbox command channel not ready (last state %s): %w", state, ctx.Err())
		}
	}
}
