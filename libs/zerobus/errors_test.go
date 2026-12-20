package zerobus

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestDescribeStatusExitCodeAndOutcome(t *testing.T) {
	for code, want := range map[codes.Code]struct {
		exit    int
		outcome BatchOutcome
	}{
		codes.InvalidArgument: {
			exit:    15,
			outcome: BatchRejected,
		},
		codes.OutOfRange: {
			exit:    15,
			outcome: BatchRejected,
		},
		codes.FailedPrecondition: {
			exit:    15,
			outcome: BatchRejected,
		},
		codes.NotFound: {
			exit:    14,
			outcome: BatchRejected,
		},
		codes.PermissionDenied: {
			exit:    13,
			outcome: BatchRejected,
		},
		codes.Unauthenticated: {
			exit:    13,
			outcome: BatchRejected,
		},
		codes.Unimplemented: {
			exit:    1,
			outcome: BatchRejected,
		},
		codes.Unavailable: {
			exit:    17,
			outcome: BatchUnknown,
		},
		codes.ResourceExhausted: {
			exit:    17,
			outcome: BatchUnknown,
		},
		codes.DeadlineExceeded: {
			exit:    17,
			outcome: BatchUnknown,
		},
		// The SDK retries Internal and Aborted (they are not terminal statuses).
		codes.Internal: {
			exit:    17,
			outcome: BatchUnknown,
		},
		codes.Aborted: {
			exit:    17,
			outcome: BatchUnknown,
		},
	} {
		err := fmt.Errorf("zerobus: IngestRecords: %w", status.Error(code, "x"))
		f := describeStatus(err, "profile P", "c.s.t", "https://1.zerobus.test")
		assert.Equal(t, want.exit, f.code, code.String())
		assert.Equal(t, want.outcome, f.outcome, code.String())
		assert.NotContains(t, f.cause, "rpc error", code.String())
		assert.NotContains(t, f.cause, "IngestRecords", code.String())
	}
}

type retryableTestError struct{}

func (retryableTestError) Error() string     { return "retryable" }
func (retryableTestError) IsRetryable() bool { return true }

func TestDescribeStatusTimeoutAndRetryable(t *testing.T) {
	for _, err := range []error{
		fmt.Errorf("attempt: %w", context.DeadlineExceeded),
		fmt.Errorf("attempt: %w", retryableTestError{}),
	} {
		f := describeStatus(err, "profile P", "c.s.t", "https://1.zerobus.test")
		assert.Equal(t, ExitUnavailable, f.code)
		assert.Equal(t, BatchUnknown, f.outcome)
	}
	// The SDK treats an unclassified error as transient; a canceled context is final.
	f := describeStatus(fmt.Errorf("attempt: %w", context.Canceled), "profile P", "c.s.t", "https://1.zerobus.test")
	assert.Equal(t, 1, f.code)
	assert.Equal(t, "the Zerobus client failed", f.cause)
}

func TestDescribeStatusQuotesServerMessage(t *testing.T) {
	err := status.Error(codes.InvalidArgument, "Record decoder/encoder error: invalid digit found in string.")
	f := describeStatus(err, "profile P", "c.s.t", "https://1.zerobus.test")
	assert.Equal(t, `the server rejected the records (server message: "Record decoder/encoder error: invalid digit found in string.")`, f.cause)
}

func TestServerMessageIsCut(t *testing.T) {
	for _, tc := range []struct {
		name string
		msg  string
		want string
	}{
		{
			name: "299 bytes are kept",
			msg:  strings.Repeat("a", 299),
			want: strings.Repeat("a", 299),
		},
		{
			name: "300 bytes are kept",
			msg:  strings.Repeat("a", 300),
			want: strings.Repeat("a", 300),
		},
		{
			name: "301 bytes are cut to 300",
			msg:  strings.Repeat("a", 301),
			want: strings.Repeat("a", 300) + "...",
		},
		{
			// The 2-byte character takes bytes 300 and 301, so its first byte is dropped too.
			name: "a multibyte character at the cut is dropped",
			msg:  strings.Repeat("a", 299) + "éb",
			want: strings.Repeat("a", 299) + "...",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, fmt.Sprintf(" (server message: %q)", tc.want), serverMessage(status.New(codes.InvalidArgument, tc.msg)))
		})
	}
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
		f := describeFailure(t.Context(), fmt.Errorf("headers provider: %w", e), newTestTracker(true), "https://1.zerobus.test", 0, 1)
		assert.Equal(t, tc.want, f.code, "%d %s", tc.status, tc.oauth)
	}
}

func TestServerHintNotAuthorized(t *testing.T) {
	f := describeStatus(status.Error(codes.PermissionDenied, "denied"), "profile P", "c.s.t", "https://1.zerobus.test")
	assert.Equal(t, "check the table name, or ask the table owner to grant the service principal USE CATALOG, USE SCHEMA, SELECT and MODIFY", f.fix)
}

func TestTokenErrorPermanentNetworkErrors(t *testing.T) {
	notFound := &TokenError{Source: "profile P", Host: "https://h.test", Err: &net.DNSError{Err: "no such host", Name: "h.test", IsNotFound: true}}
	assert.Equal(t, ExitConfig, notFound.exitCode())
	assert.False(t, notFound.IsRetryable())
	assert.Equal(t, "the workspace host https://h.test was not found. Check the host in profile P and your network connection", notFound.Error())

	badCert := &TokenError{Source: "profile P", Host: "https://h.test", Err: &tls.CertificateVerificationError{Err: x509.UnknownAuthorityError{}}}
	assert.Equal(t, ExitConfig, badCert.exitCode())
	assert.False(t, badCert.IsRetryable())
	assert.Equal(t, "the TLS certificate of the workspace host https://h.test is not valid. Check the host in profile P and your network connection", badCert.Error())

	refused := &TokenError{Source: "profile P", Host: "https://h.test", Err: &net.OpError{Op: "dial", Err: errors.New("connection refused")}}
	assert.True(t, refused.IsRetryable())
	assert.Equal(t, ExitUnavailable, refused.exitCode())
	assert.Equal(t, "the Zerobus token request to the workspace host https://h.test failed. Check the host in profile P and your network connection", refused.Error())
}

func TestWithExit(t *testing.T) {
	exitErr, ok := errors.AsType[*ExitError](fmt.Errorf("wrapped: %w", WithExit(ExitConfig, errors.New("x"))))
	require.True(t, ok)
	assert.Equal(t, 10, exitErr.Code)
}
