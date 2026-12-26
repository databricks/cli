package httptransport

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"syscall"
	"testing"

	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/retry"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRepeatWithTokenRepeatsAnUncertainWriteWithTheCallersContext(t *testing.T) {
	ctx := env.Set(t.Context(), retry.IntervalMsVariable, "1")
	attempts := 0
	got, err := RepeatWithToken(ctx, func(writeCtx context.Context) (string, error) {
		attempts++
		// A waiter the write returns keeps this context for its polls, so it must not carry
		// retry.With's mark, which turns off the transport's read retries.
		assert.False(t, retry.RetriedByCaller(writeCtx))
		if attempts == 1 {
			return "", &apierr.APIError{StatusCode: 500, ErrorCode: "INTERNAL_ERROR"}
		}
		return "run", nil
	})
	require.NoError(t, err)
	assert.Equal(t, "run", got)
	assert.Equal(t, 2, attempts)
}

func TestRepeatWithTokenDoesNotRepeatARejectedWrite(t *testing.T) {
	attempts := 0
	_, err := RepeatWithToken(t.Context(), func(context.Context) (string, error) {
		attempts++
		return "", &apierr.APIError{StatusCode: 400, ErrorCode: "INVALID_PARAMETER_VALUE"}
	})
	require.Error(t, err)
	assert.Equal(t, 1, attempts)
}

func TestIsUncertainWrite(t *testing.T) {
	ctx := t.Context()
	for _, tc := range []struct {
		name string
		err  error
		want bool
	}{
		{"504", &apierr.APIError{StatusCode: 504, ErrorCode: "DEADLINE_EXCEEDED", Message: "Storage timeout"}, true},
		{"499", &apierr.APIError{StatusCode: 499, ErrorCode: "CANCELLED"}, true},
		{
			name: "cut response body",
			err:  fmt.Errorf("response body: %w", io.ErrUnexpectedEOF),
			want: true,
		},
		{"stream reset", fmt.Errorf("response body: %w", errors.New("stream error: stream ID 5; INTERNAL_ERROR; received from peer")), true},
		{
			name: "stream reset before any response",
			err:  &url.Error{Op: "Post", URL: "https://example.test/api/2.0/x", Err: errors.New("stream error: stream ID 5; INTERNAL_ERROR; received from peer")},
			want: true,
		},
		{
			// Over HTTP/2 the TLS handshake failed and the request was never sent; over HTTP/1.1
			// the server may have applied it. Recovery looks the resource up before repeating.
			name: "connection closed before any response",
			err:  &url.Error{Op: "Post", URL: "https://example.test/api/2.2/jobs/create", Err: io.EOF},
			want: true,
		},
		{
			name: "Windows connection reset",
			err:  &url.Error{Op: "Post", URL: "https://example.test/api/2.2/jobs/create", Err: &net.OpError{Op: "read", Net: "tcp", Err: os.NewSyscallError("wsarecv", syscall.Errno(10054))}},
			want: true,
		},
		{"499 with mapped code", &apierr.APIError{StatusCode: 499, ErrorCode: "UNKNOWN"}, true},
		{"API error quoting a stream error", &apierr.APIError{StatusCode: 400, ErrorCode: "INVALID_PARAMETER_VALUE", Message: "upstream: stream error: stream ID 1; PROTOCOL_ERROR"}, false},
		{"400", &apierr.APIError{StatusCode: 400, ErrorCode: "INVALID_PARAMETER_VALUE"}, false},
		{"409", &apierr.APIError{StatusCode: 409, ErrorCode: "ALREADY_EXISTS"}, false},
		{"other", errors.New("boom"), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, IsUncertainWrite(ctx, tc.err))
		})
	}
}
