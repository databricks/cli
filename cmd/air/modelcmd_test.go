package aircmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"testing"
	"time"

	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/retries"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v4"
)

func TestStoppedWaiting(t *testing.T) {
	assert.NoError(t, stoppedWaiting(t.Context(), errors.New("boom")))

	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	// The SDK's endpoint poller reports Ctrl-C as its own timeout.
	assert.ErrorIs(t, stoppedWaiting(canceled, &retries.ErrTimedOut{}), errInterrupted)
	assert.ErrorIs(t, stoppedWaiting(canceled, context.Canceled), errInterrupted)

	expired, cancelExpired := context.WithTimeout(t.Context(), -time.Second)
	defer cancelExpired()
	assert.ErrorIs(t, stoppedWaiting(expired, context.DeadlineExceeded), errTimedOut)
	assert.ErrorIs(t, stoppedWaiting(t.Context(), &retries.ErrTimedOut{}), errTimedOut)

	// The SDK's rate limiter fails a request past the deadline before the
	// context's timer marks it done.
	passed := deadlinePassedContext{t.Context()}
	assert.ErrorIs(t, stoppedWaiting(passed, errors.New("failed in rate limiter: rate: Wait(n=1) would exceed context deadline")), errTimedOut)
}

// deadlinePassedContext has a deadline that has passed but isn't done yet.
type deadlinePassedContext struct{ context.Context }

func (deadlinePassedContext) Deadline() (time.Time, bool) {
	return time.Now().Add(-time.Millisecond), true
}

func TestModelErrorCode(t *testing.T) {
	for _, tt := range []struct {
		name      string
		err       error
		code      string
		retryable bool
	}{
		{
			name:      "interrupted",
			err:       fmt.Errorf("air serve %w", errInterrupted),
			code:      "INTERRUPTED",
			retryable: true,
		},
		{
			name:      "timed out",
			err:       fmt.Errorf("air models register %w", errTimedOut),
			code:      "TIMEOUT",
			retryable: true,
		},
		{
			name: "invalid input",
			err:  withCode(codeInvalidArgs, false, errors.New("uc_model must be a Unity Catalog model name")),
			code: "INVALID_ARGS",
		},
		{
			name:      "staging failed",
			err:       withCode(codeStagingFailed, true, errors.New("copying failed")),
			code:      "STAGING_FAILED",
			retryable: true,
		},
		{
			name:      "server unavailable",
			err:       fmt.Errorf("x: %w", &apierr.APIError{ErrorCode: "TEMPORARILY_UNAVAILABLE", StatusCode: 503}),
			code:      "TEMPORARILY_UNAVAILABLE",
			retryable: true,
		},
		{
			name: "bad request",
			err:  fmt.Errorf("x: %w", &apierr.APIError{ErrorCode: "INVALID_PARAMETER_VALUE", StatusCode: 400}),
			code: "INVALID_PARAMETER_VALUE",
		},
		{
			name: "rejected credential",
			err:  &apierr.APIError{ErrorCode: "UNAUTHENTICATED", StatusCode: 401},
			code: "UNAUTHENTICATED",
		},
		{
			name: "rejected credential without a code",
			err:  &apierr.APIError{StatusCode: 401},
			code: "UNAUTHENTICATED",
		},
		{
			name: "missing privilege",
			err:  fmt.Errorf("x: %w", &apierr.APIError{ErrorCode: "PERMISSION_DENIED", StatusCode: 403}),
			code: "PERMISSION_DENIED",
		},
		{
			name:      "request timeout",
			err:       &apierr.APIError{ErrorCode: "REQUEST_TIMEOUT", StatusCode: 408},
			code:      "REQUEST_TIMEOUT",
			retryable: true,
		},
		{
			name:      "5xx without a body",
			err:       &apierr.APIError{StatusCode: 502},
			code:      "INTERNAL_ERROR",
			retryable: true,
		},
		{
			name: "not implemented",
			err:  &apierr.APIError{ErrorCode: "NOT_IMPLEMENTED", StatusCode: 501},
			code: "NOT_IMPLEMENTED",
		},
		{
			name: "bad request without a code",
			err:  &apierr.APIError{ErrorCode: "<nil>", StatusCode: 400},
			code: "BAD_REQUEST",
		},
		{
			// The gateway's answer to a revoked token: its error_code is the number 403.
			name: "refused token, with the status as its code",
			err:  fmt.Errorf("x: %w", &apierr.APIError{ErrorCode: "403", StatusCode: 403, Message: "Invalid access token."}),
			code: "PERMISSION_DENIED",
		},
		{
			name: "missing endpoint, with the server's code",
			err:  &apierr.APIError{ErrorCode: "RESOURCE_DOES_NOT_EXIST", StatusCode: 404},
			code: "RESOURCE_DOES_NOT_EXIST",
		},
		{
			name: "conflict, with the server's code",
			err:  &apierr.APIError{ErrorCode: "RESOURCE_CONFLICT", StatusCode: 409},
			code: "RESOURCE_CONFLICT",
		},
		{
			name: "not found without a code",
			err:  &apierr.APIError{StatusCode: 404},
			code: "NOT_FOUND",
		},
		{
			name: "conflict without a code",
			err:  &apierr.APIError{StatusCode: 409},
			code: "RESOURCE_CONFLICT",
		},
		{
			name:      "too many requests without a code",
			err:       &apierr.APIError{StatusCode: 429},
			code:      "REQUEST_LIMIT_EXCEEDED",
			retryable: true,
		},
		{
			name: "another client error without a code",
			err:  &apierr.APIError{StatusCode: 422},
			code: "INTERNAL_ERROR",
		},
		{
			name:      "lost connection",
			err:       errors.New("connection reset by peer"),
			code:      "INTERNAL_ERROR",
			retryable: true,
		},
		{
			name: "endpoint not ready",
			err:  withCode(codeEndpointNotReady, false, errEndpointNotReady),
			code: "ENDPOINT_NOT_READY",
		},
	} {
		code, retryable := modelErrorCode(tt.err)
		assert.Equal(t, tt.code, code, tt.name)
		assert.Equal(t, tt.retryable, retryable, tt.name)
	}
}

func TestTransientModelRequest(t *testing.T) {
	for _, tt := range []struct {
		name      string
		err       error
		transient bool
	}{
		{
			name:      "server error",
			err:       &apierr.APIError{ErrorCode: "INTERNAL_ERROR", StatusCode: 500},
			transient: true,
		},
		{
			name:      "response cut off mid-body",
			err:       fmt.Errorf("response body: %w", io.ErrUnexpectedEOF),
			transient: true,
		},
		{
			name: "not implemented",
			err:  &apierr.APIError{ErrorCode: "NOT_IMPLEMENTED", StatusCode: 501},
		},
		{
			name: "bad request",
			err:  &apierr.APIError{ErrorCode: "INVALID_PARAMETER_VALUE", StatusCode: 400},
		},
		{
			name: "any other error",
			err:  errors.New("boom"),
		},
	} {
		assert.Equal(t, tt.transient, transientModelRequest(t.Context(), tt.err), tt.name)
	}
}

func TestWholeNumber(t *testing.T) {
	var n wholeNumber
	require.NoError(t, yaml.Unmarshal([]byte("4"), &n))
	assert.Equal(t, wholeNumber(4), n)
	for _, text := range []string{"0.5", "two", "[1]", `"3"`} {
		assert.ErrorContains(t, yaml.Unmarshal([]byte(text), &n), "is not a whole number", text)
	}
}

func TestValidateUCModelName(t *testing.T) {
	assert.NoError(t, validateUCModelName("main.serving.defect-detector", "uc_model"))
	for _, name := range []string{"", "qwen", "a.b", "a.b.c.d", "a.b/c.d", "a. b.c", "main.models.`qwen`"} {
		assert.ErrorContains(t, validateUCModelName(name, "--uc-model"), "--uc-model must be a Unity Catalog model name", name)
	}
}
