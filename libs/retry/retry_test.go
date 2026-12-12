package retry

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"syscall"
	"testing"
	"time"

	"github.com/databricks/cli/libs/env"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/config"
	"github.com/databricks/databricks-sdk-go/service/iam"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestIsTransient(t *testing.T) {
	ctx := t.Context()
	assert.True(t, IsTransient(ctx, &apierr.APIError{StatusCode: http.StatusGatewayTimeout, Message: "TEMPORARILY_UNAVAILABLE"}))
	assert.True(t, IsTransient(ctx, &apierr.APIError{StatusCode: http.StatusInternalServerError}))
	assert.True(t, IsTransient(ctx, &apierr.APIError{StatusCode: http.StatusRequestTimeout}))
	// Retried by the SDK already.
	assert.False(t, IsTransient(ctx, &apierr.APIError{StatusCode: http.StatusServiceUnavailable}))
	assert.False(t, IsTransient(ctx, &apierr.APIError{StatusCode: http.StatusGatewayTimeout, Message: "deadline exceeded"}))
	assert.False(t, IsTransient(ctx, &apierr.APIError{StatusCode: http.StatusForbidden}))
	assert.False(t, IsTransient(ctx, errors.New("boom")))

	// The SDK's inactivity timeout, which it does not retry itself.
	inactivity := &url.Error{Op: "Post", URL: "https://example.test/api/2.0/workspace-files/import-file/a", Err: errors.New("request timed out after 1m30s of inactivity")}
	assert.True(t, IsTransient(ctx, inactivity))
	assert.True(t, IsTransient(ctx, fmt.Errorf("failed to upload: %w", inactivity)))
	assert.True(t, IsTransientRead(ctx, inactivity))
	canceled := &url.Error{Op: "Post", URL: "https://example.test/api/2.0/workspace-files/import-file/a", Err: context.Canceled}
	assert.False(t, IsTransient(ctx, canceled))

	// The HTTP/2 health check closed a dead connection, which ends the request before the
	// inactivity timeout would.
	connLost := &url.Error{Op: "Post", URL: "https://example.test/api/2.0/workspace-files/import-file/a", Err: errors.New("http2: client connection lost")}
	assert.True(t, IsTransient(ctx, connLost))
	assert.True(t, IsTransient(ctx, fmt.Errorf("failed to upload: %w", connLost)))
}

func TestIsTransientRead(t *testing.T) {
	ctx := t.Context()
	// Everything IsTransient covers is transient for a read too.
	assert.True(t, IsTransientRead(ctx, &apierr.APIError{StatusCode: http.StatusInternalServerError}))
	assert.True(t, IsTransientRead(ctx, &apierr.APIError{StatusCode: http.StatusRequestTimeout}))
	// REFUSED_STREAM is the transport failure the SDK leaves unretried, so we replay the read (issue #6472).
	refusedStream := &url.Error{Op: "Get", URL: "https://example.test/api/2.0/workspace/get-status", Err: errors.New("stream error: stream ID 1; REFUSED_STREAM; received from peer")}
	assert.True(t, IsTransientRead(ctx, refusedStream))
	// The connection cut mid-response, seen on GET /clusters/get.
	unexpectedEOF := &url.Error{Op: "Get", URL: "https://example.test/api/2.1/clusters/get", Err: io.ErrUnexpectedEOF}
	assert.True(t, IsTransientRead(ctx, unexpectedEOF))
	// The HTTP/2 health check closed a dead connection; the retry dials a new one.
	connLost := &url.Error{Op: "Post", URL: "https://example.test/api/2.0/workspace-files/import-file/a?overwrite=true", Err: errors.New("http2: client connection lost")}
	assert.True(t, IsTransientRead(ctx, connLost))
	// The server closed the connection during the TLS handshake, seen on GET /preview/scim/v2/Me.
	eof := &url.Error{Op: "Get", URL: "https://example.test/api/2.0/preview/scim/v2/Me", Err: io.EOF}
	assert.True(t, IsTransientRead(ctx, eof))
	assert.False(t, IsTransient(ctx, eof))
	// WSAECONNRESET, Windows' connection reset, which the SDK's "connection reset by peer" match misses.
	windowsReset := &url.Error{Op: "Post", URL: "https://example.test/api/2.0/workspace-files/import-file/a?overwrite=true", Err: &net.OpError{Op: "read", Net: "tcp", Err: os.NewSyscallError("wsarecv", syscall.Errno(10054))}}
	assert.True(t, IsTransientRead(ctx, windowsReset))
	assert.False(t, IsTransient(ctx, windowsReset))
	// Transport errors the SDK already retries for its full RetryTimeout must not be retried again.
	connRefused := &url.Error{Op: "Get", URL: "https://example.test/api/2.0/workspace/get-status", Err: errors.New("dial tcp 10.0.0.1:443: connect: connection refused")}
	assert.False(t, IsTransientRead(ctx, connRefused))
	// A canceled request is a *url.Error too, but not REFUSED_STREAM, so it fails fast rather than logging a retry.
	canceled := &url.Error{Op: "Get", URL: "https://example.test/api/2.0/workspace/get-status", Err: context.Canceled}
	assert.False(t, IsTransientRead(ctx, canceled))
	// Not transient: retried by the SDK, client errors, and plain non-url errors.
	assert.False(t, IsTransientRead(ctx, &apierr.APIError{StatusCode: http.StatusServiceUnavailable}))
	assert.False(t, IsTransientRead(ctx, &apierr.APIError{StatusCode: http.StatusNotFound}))
	assert.False(t, IsTransientRead(ctx, &apierr.APIError{StatusCode: http.StatusForbidden}))
	assert.False(t, IsTransientRead(ctx, errors.New("boom")))
	// A server's answer that quotes a transport error is not a cut-off body.
	assert.False(t, IsTransientRead(ctx, &apierr.APIError{StatusCode: http.StatusBadRequest, Message: "upstream: stream error: stream ID 1; PROTOCOL_ERROR"}))
}

// errTransient is a 504 the SDK does not retry.
var errTransient = &apierr.APIError{StatusCode: http.StatusGatewayTimeout, Message: "TEMPORARILY_UNAVAILABLE"}

// testContext shortens the pause between attempts.
func testContext(t *testing.T) context.Context {
	return env.Set(t.Context(), IntervalMsVariable, "1")
}

func TestInterval(t *testing.T) {
	ctx := t.Context()
	assert.Equal(t, 15*time.Second, interval(ctx))
	assert.Equal(t, 100*time.Millisecond, interval(env.Set(ctx, IntervalMsVariable, "100")))
	assert.Equal(t, 15*time.Second, interval(env.Set(ctx, IntervalMsVariable, "abc")))
}

func TestWithRetriesUntilSuccess(t *testing.T) {
	ctx := testContext(t)
	calls := 0
	got, err := With(ctx, func(context.Context, error) bool { return true }, func(context.Context) (int, error) {
		calls++
		if calls <= MaxRetries {
			return 0, errors.New("fail")
		}
		return 42, nil
	})
	require.NoError(t, err)
	assert.Equal(t, 42, got)
	assert.Equal(t, MaxRetries+1, calls)
}

func TestWithGivesUp(t *testing.T) {
	ctx := testContext(t)
	calls := 0
	_, err := With(ctx, func(context.Context, error) bool { return true }, func(context.Context) (int, error) {
		calls++
		return 0, errors.New("fail")
	})
	require.EqualError(t, err, "fail")
	assert.Equal(t, MaxRetries+1, calls)
}

func TestWithDoesNotRetryWhenCheckFails(t *testing.T) {
	ctx := testContext(t)
	calls := 0
	_, err := With(ctx, func(context.Context, error) bool { return false }, func(context.Context) (int, error) {
		calls++
		return 0, errors.New("fail")
	})
	require.Error(t, err)
	assert.Equal(t, 1, calls)
}

func TestWithStopsOnContextCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(env.Set(t.Context(), IntervalMsVariable, "3600000"))
	calls := 0
	_, err := With(ctx, func(context.Context, error) bool { return true }, func(context.Context) (int, error) {
		calls++
		cancel()
		return 0, errors.New("fail")
	})
	require.ErrorIs(t, err, context.Canceled)
	assert.Equal(t, 1, calls)
}

func TestRetryMessage(t *testing.T) {
	apiErr := &apierr.APIError{StatusCode: http.StatusGatewayTimeout, Message: "boom"}
	assert.Equal(t, "retrying after x", retryMessage(errors.New("x")))
	assert.Equal(t, "retrying after 504 Gateway Timeout", retryMessage(apiErr))
	assert.Equal(t, "retrying after 504 Gateway Timeout: failed to upload /a/b: boom", retryMessage(fmt.Errorf("failed to upload /a/b: %w", apiErr)))
}

func TestDeleteMissingAfterRetryIsSuccess(t *testing.T) {
	errs := []error{errTransient, fs.ErrNotExist}
	calls := 0
	err := Delete(testContext(t), isNotExist, func(context.Context) error {
		calls++
		return errs[calls-1]
	})
	require.NoError(t, err)
	assert.Equal(t, 2, calls)
}

func TestDeleteRetriesACutOffResponse(t *testing.T) {
	// The first attempt was applied, but its response was cut off.
	errs := []error{fmt.Errorf("response body: %w", io.ErrUnexpectedEOF), fs.ErrNotExist}
	calls := 0
	err := Delete(testContext(t), isNotExist, func(context.Context) error {
		calls++
		return errs[calls-1]
	})
	require.NoError(t, err)
	assert.Equal(t, 2, calls)
}

func TestDeleteMissingOnFirstAttemptIsError(t *testing.T) {
	calls := 0
	err := Delete(testContext(t), isNotExist, func(context.Context) error {
		calls++
		return fs.ErrNotExist
	})
	require.ErrorIs(t, err, fs.ErrNotExist)
	assert.Equal(t, 1, calls)
}

// isNotExist reports a missing file, as the retrying filer does.
func isNotExist(err error) bool {
	return errors.Is(err, fs.ErrNotExist)
}

func TestIntervalOverridesGivenPause(t *testing.T) {
	ctx := t.Context()
	assert.Equal(t, time.Second, Interval(ctx, time.Second))
	assert.Equal(t, 100*time.Millisecond, Interval(env.Set(ctx, IntervalMsVariable, "100"), time.Second))
}

func TestWithMarksTheContextItGivesFn(t *testing.T) {
	ctx := t.Context()
	assert.False(t, RetriedByCaller(ctx))
	_, err := With(ctx, func(context.Context, error) bool { return false }, func(ctx context.Context) (int, error) {
		assert.True(t, RetriedByCaller(ctx))
		return 0, nil
	})
	require.NoError(t, err)
}

func TestIsTransientReadCoversACutOffBody(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want bool
	}{
		{
			name: "unexpected EOF",
			err:  io.ErrUnexpectedEOF,
			want: true,
		},
		{
			name: "HTTP/2 stream reset",
			err:  errors.New("stream error: stream ID 5; INTERNAL_ERROR; received from peer"),
			want: true,
		},
		{
			name: "connection dropped by the HTTP/2 health check",
			err:  errors.New("http2: client connection lost"),
			want: true,
		},
		{
			name: "TCP reset",
			err:  &net.OpError{Op: "read", Net: "tcp", Err: syscall.ECONNRESET},
			want: true,
		},
		{
			name: "canceled by the caller",
			err:  &net.OpError{Op: "read", Net: "tcp", Err: context.Canceled},
		},
		{
			name: "reset before the body, already retried by the SDK",
			err:  &url.Error{Op: "Get", URL: "https://x", Err: &net.OpError{Op: "read", Net: "tcp", Err: syscall.ECONNRESET}},
		},
		{
			name: "failed write",
			err:  &net.OpError{Op: "write", Net: "tcp", Err: syscall.EPIPE},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// The SDK wraps the error from reading the body this way (common/response.go).
			err := fmt.Errorf("response body: %w", tc.err)
			assert.Equal(t, tc.want, IsTransientRead(t.Context(), err))
			assert.False(t, IsTransient(t.Context(), err))
		})
	}
}

func TestIsTransientReadOfNoError(t *testing.T) {
	// Callers classify the result of every attempt, successful ones included.
	assert.False(t, IsTransientRead(t.Context(), nil))
}

func TestWithPauseWaitsTheGivenPause(t *testing.T) {
	attempts := 0
	start := time.Now()
	_, err := WithPause(t.Context(), 10*time.Millisecond, IsTransient, func(context.Context) (struct{}, error) {
		attempts++
		return struct{}{}, errTransient
	})
	require.ErrorIs(t, err, errTransient)
	assert.Equal(t, 1+MaxRetries, attempts)
	elapsed := time.Since(start)
	assert.GreaterOrEqual(t, elapsed, MaxRetries*10*time.Millisecond)
	assert.Less(t, elapsed, DefaultInterval)
}

// The EOF in TestIsTransientRead must match what a real SDK call returns when the server closes
// the connection without responding.
func TestIsTransientReadOnServerClosingConnection(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/2.0/preview/scim/v2/Me" {
			http.NotFound(w, r)
			return
		}
		conn, _, err := w.(http.Hijacker).Hijack()
		if assert.NoError(t, err) {
			conn.Close()
		}
	}))
	defer server.Close()

	// noEnvLoader keeps ambient DATABRICKS_* variables and ~/.databrickscfg out of the config
	// without clearing the process environment, which Windows needs to open sockets.
	w, err := databricks.NewWorkspaceClient(&databricks.Config{
		Host:     server.URL,
		Token:    "token",
		AuthType: "pat",
		Loaders:  []config.Loader{noEnvLoader{}},
	})
	require.NoError(t, err)
	_, err = w.CurrentUser.Me(t.Context(), iam.MeRequest{})
	_, isURLError := errors.AsType[*url.Error](err)
	assert.True(t, isURLError)
	assert.ErrorIs(t, err, io.EOF)
	assert.True(t, IsTransientRead(t.Context(), err))
}

type noEnvLoader struct{}

func (noEnvLoader) Name() string                   { return "none" }
func (noEnvLoader) Configure(*config.Config) error { return nil }

func TestIsConnectionLost(t *testing.T) {
	lost := errors.New("http2: client connection lost")
	assert.True(t, IsConnectionLost(&url.Error{Op: "Get", URL: "https://x", Err: lost}))
	// The SDK wraps an error from reading the body this way (common/response.go).
	assert.True(t, IsConnectionLost(fmt.Errorf("response body: %w", lost)))
	assert.False(t, IsConnectionLost(&url.Error{Op: "Get", URL: "https://x", Err: io.EOF}))
	assert.False(t, IsConnectionLost(fmt.Errorf("response body: %w", io.ErrUnexpectedEOF)))
	assert.False(t, IsConnectionLost(nil))
}
