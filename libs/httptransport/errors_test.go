package httptransport

import (
	"errors"
	"fmt"
	"io"
	"net"
	"syscall"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestIsClosedConnection(t *testing.T) {
	for _, tt := range []struct {
		name   string
		err    error
		closed bool
	}{
		{
			name:   "closed before a response",
			err:    fmt.Errorf("Get \"https://example.test\": %w", io.EOF),
			closed: true,
		},
		{
			name:   "closed mid-body",
			err:    fmt.Errorf("response body: %w", io.ErrUnexpectedEOF),
			closed: true,
		},
		{
			name:   "stream reset",
			err:    fmt.Errorf("response body: %w", errors.New("stream error: stream ID 3; INTERNAL_ERROR; received from peer")),
			closed: true,
		},
		{
			name:   "reset while reading",
			err:    fmt.Errorf("response body: %w", &net.OpError{Op: "read", Net: "tcp", Err: syscall.ECONNRESET}),
			closed: true,
		},
		{
			name: "failed to connect",
			err:  &net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNREFUSED},
		},
		{
			name: "any other error",
			err:  errors.New("boom"),
		},
		{
			name: "no error",
		},
	} {
		assert.Equal(t, tt.closed, IsClosedConnection(tt.err), tt.name)
	}
}
