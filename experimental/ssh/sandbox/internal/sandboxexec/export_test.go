package sandboxexec

import (
	"context"

	"google.golang.org/grpc/connectivity"
)

// WaitForReady connects the client's channel. Tests that follow with a short
// stream lifetime call it first, so the TLS and HTTP/2 handshake does not count
// against the first RPC's deadline.
func (c *Client) WaitForReady(ctx context.Context) error {
	c.conn.Connect()
	for {
		state := c.conn.GetState()
		if state == connectivity.Ready {
			return nil
		}
		if !c.conn.WaitForStateChange(ctx, state) {
			return ctx.Err()
		}
	}
}
