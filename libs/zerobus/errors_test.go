package zerobus

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestIngestExitCode(t *testing.T) {
	for code, want := range map[codes.Code]int{
		codes.InvalidArgument:    15,
		codes.OutOfRange:         15,
		codes.FailedPrecondition: 15,
		codes.NotFound:           14,
		codes.PermissionDenied:   13,
		codes.Unauthenticated:    13,
		codes.Unavailable:        17,
		codes.ResourceExhausted:  17,
		codes.Internal:           17,
		codes.Canceled:           17,
	} {
		err := fmt.Errorf("zerobus: IngestRecords: %w", status.Error(code, "x"))
		assert.Equal(t, want, ingestExitCode(err), code.String())
	}
}

type retryableTestError struct{}

func (retryableTestError) Error() string     { return "retryable" }
func (retryableTestError) IsRetryable() bool { return true }

func TestIngestExitCodeTimeoutAndRetryable(t *testing.T) {
	assert.Equal(t, ExitUnavailable, ingestExitCode(fmt.Errorf("attempt: %w", context.DeadlineExceeded)))
	assert.Equal(t, ExitUnavailable, ingestExitCode(fmt.Errorf("attempt: %w", retryableTestError{})))
}

func TestTokenErrorClassification(t *testing.T) {
	for _, tc := range []struct {
		status int
		oauth  string
		want   int
	}{
		{
			status: 400,
			oauth:  "invalid_client",
			want:   12,
		},
		{
			status: 400,
			oauth:  "invalid_grant",
			want:   12,
		},
		{
			status: 400,
			oauth:  "access_denied",
			want:   13,
		},
		{
			status: 400,
			oauth:  "invalid_authorization_details",
			want:   13,
		},
		// The token endpoint answers a table that the service principal may not
		// use with 401 and invalid_authorization_details.
		{
			status: 401,
			oauth:  "invalid_authorization_details",
			want:   13,
		},
		{
			status: 401,
			oauth:  "access_denied",
			want:   13,
		},
		{
			status: 401,
			oauth:  "invalid_client",
			want:   12,
		},
		{
			status: 401,
			want:   12,
		},
		{
			status: 403,
			want:   13,
		},
		{
			status: 429,
			want:   17,
		},
		{
			status: 503,
			want:   17,
		},
		// An unknown OAuth error on a 400 is not a credentials problem.
		{
			status: 400,
			oauth:  "server_error",
			want:   1,
		},
		{
			status: 400,
			want:   1,
		},
	} {
		e := &TokenError{Source: "profile SERVICE_PRINCIPAL", Table: "c.s.t", StatusCode: tc.status}
		_ = json.Unmarshal([]byte(`{"error":"`+tc.oauth+`"}`), &e.oauth)
		assert.Equal(t, tc.want, ingestExitCode(fmt.Errorf("headers provider: %w", e)), "%d %s", tc.status, tc.oauth)
	}
}

func TestServerHintNotAuthorized(t *testing.T) {
	assert.Equal(t, "Check the table name, or ask the table owner to grant the service principal USE CATALOG, USE SCHEMA, SELECT and MODIFY", serverHint(ExitNotAuthorized))
}

func TestWithExit(t *testing.T) {
	exitErr, ok := errors.AsType[*ExitError](fmt.Errorf("wrapped: %w", WithExit(ExitConfig, errors.New("x"))))
	require.True(t, ok)
	assert.Equal(t, 10, exitErr.Code)
}

func TestWithHintKeepsExitCode(t *testing.T) {
	err := WithHint(WithExit(ExitUnavailable, errors.New("unreachable")), "set zerobus_endpoint in the profile")
	assert.EqualError(t, err, "unreachable. set zerobus_endpoint in the profile")
	var exit *ExitError
	require.ErrorAs(t, err, &exit)
	assert.Equal(t, 17, exit.Code)
}

func TestIsEndpointUnreachable(t *testing.T) {
	assert.True(t, IsEndpointUnreachable(WithExit(ExitUnavailable, status.Error(codes.Unavailable, "x"))))
	assert.True(t, IsEndpointUnreachable(WithExit(1, &net.DNSError{Err: "no such host", Name: "x"})))
	assert.True(t, IsEndpointUnreachable(&net.OpError{Op: "dial", Err: errors.New("connection failed")}))
	assert.False(t, IsEndpointUnreachable(&net.OpError{Op: "read", Err: errors.New("connection failed")}))
	assert.False(t, IsEndpointUnreachable(WithExit(ExitUnavailable, status.Error(codes.ResourceExhausted, "x"))))
	assert.False(t, IsEndpointUnreachable(&TokenError{Err: &net.DNSError{Err: "no such host", Name: "x"}}))
	assert.False(t, IsEndpointUnreachable(nil))
}
