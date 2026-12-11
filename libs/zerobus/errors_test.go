package zerobus

import (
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
		codes.Canceled:           1,
	} {
		err := fmt.Errorf("zerobus: IngestRecords: %w", status.Error(code, "x"))
		assert.Equal(t, want, ingestExitCode(err), code.String())
	}
}

func TestTokenErrorClassification(t *testing.T) {
	for oauthCode, want := range map[string]int{
		"invalid_client":                12,
		"invalid_grant":                 12,
		"access_denied":                 13,
		"invalid_authorization_details": 13,
		// An unknown OAuth error on a 400 is not a credentials problem.
		"server_error": 1,
		"":             1,
	} {
		e := &TokenError{Source: "profile SERVICE_PRINCIPAL", Table: "c.s.t", StatusCode: 400}
		_ = json.Unmarshal([]byte(`{"error":"`+oauthCode+`"}`), &e.oauth)
		assert.Equal(t, want, ingestExitCode(fmt.Errorf("headers provider: %w", e)), oauthCode)
	}
}

func TestWithExit(t *testing.T) {
	assert.NoError(t, WithExit(ExitConfig, nil))
	exitErr, ok := errors.AsType[*ExitError](fmt.Errorf("wrapped: %w", WithExit(ExitConfig, errors.New("x"))))
	require.True(t, ok)
	assert.Equal(t, 10, exitErr.Code)
}

func TestWithHintKeepsExitCode(t *testing.T) {
	err := WithHint(WithExit(ExitUnavailable, errors.New("unreachable")), "pass --endpoint")
	assert.EqualError(t, err, "unreachable. pass --endpoint")
	var exit *ExitError
	require.ErrorAs(t, err, &exit)
	assert.Equal(t, 17, exit.Code)
}

func TestIsUnavailable(t *testing.T) {
	assert.True(t, IsUnavailable(WithExit(ExitUnavailable, errors.New("x"))))
	assert.True(t, IsUnavailable(WithExit(1, &net.DNSError{Err: "no such host", Name: "x"})))
	assert.False(t, IsUnavailable(WithExit(ExitInvalidInput, errors.New("x"))))
}
