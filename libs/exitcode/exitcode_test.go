package exitcode

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/config"
	"github.com/databricks/databricks-sdk-go/httpclient"
	"github.com/databricks/databricks-sdk-go/retries"
	sdkgoapierr "github.com/databricks/sdk-go/core/apierr"
	"github.com/stretchr/testify/assert"
)

// statusErr carries the status of an HTTP response, as libs/skills.FetchError does.
type statusErr struct {
	status int
	err    error
}

func (e statusErr) Error() string       { return "fetch failed" }
func (e statusErr) Unwrap() error       { return e.err }
func (e statusErr) HTTPStatusCode() int { return e.status }

// timeoutErr is a transport error that reports a timeout, as net/http's are.
type timeoutErr struct{}

func (timeoutErr) Error() string { return "timeout awaiting response headers" }
func (timeoutErr) Timeout() bool { return true }

func apiError(status int) error {
	return fmt.Errorf("calling the service: %w", &apierr.APIError{StatusCode: status, ErrorCode: "X", Message: "m"})
}

func TestFromError(t *testing.T) {
	_, statErr := os.Stat("/no/such/path/for/exitcode/test")
	// What url.Parse returns for "https://bad%zz.test".
	parseErr := &url.Error{Op: "parse", URL: "https://bad%zz.test", Err: url.EscapeError("%zz")}

	tests := []struct {
		name string
		err  error
		want int
	}{
		{
			name: "nil",
			err:  nil,
			want: 0,
		},
		{
			name: "unclassified",
			err:  errors.New("boom"),
			want: Failure,
		},
		{
			name: "canceled",
			err:  context.Canceled,
			want: Failure,
		},

		{
			name: "usage",
			err:  AsUsage(errors.New("unknown flag: --x")),
			want: Usage,
		},
		{
			name: "usage wrapped",
			err:  fmt.Errorf("w: %w", AsUsage(errors.New("x"))),
			want: Usage,
		},

		{
			name: "missing file",
			err:  statErr,
			want: FileSystem,
		},
		{
			name: "permission",
			err:  fmt.Errorf("w: %w", fs.ErrPermission),
			want: FileSystem,
		},
		{
			name: "program not installed",
			err:  &exec.Error{Name: "terraform", Err: exec.ErrNotFound},
			want: FileSystem,
		},
		{
			name: "argument list too long",
			err:  &fs.PathError{Op: "fork/exec", Path: "/usr/bin/bash", Err: errors.New("argument list too long")},
			want: Failure,
		},
		{
			name: "program not permitted",
			err:  &fs.PathError{Op: "fork/exec", Path: "/usr/bin/bash", Err: fs.ErrPermission},
			want: FileSystem,
		},

		{
			name: "no credentials",
			err:  fmt.Errorf("w: %w", config.ErrCannotConfigureDefault),
			want: Auth,
		},
		{
			name: "401",
			err:  apiError(401),
			want: Auth,
		},
		{
			name: "403",
			err:  apiError(403),
			want: Auth,
		},

		{
			name: "rate limit by error code",
			err:  fmt.Errorf("w: %w", &apierr.APIError{StatusCode: 403, ErrorCode: "REQUEST_LIMIT_EXCEEDED", Message: "m"}),
			want: Transient,
		},
		{
			name: "local port in use",
			err:  &net.OpError{Op: "listen", Net: "tcp", Err: errors.New("address already in use")},
			want: Failure,
		},
		{
			name: "local socket not permitted",
			err:  &net.OpError{Op: "listen", Net: "tcp", Err: fs.ErrPermission},
			want: Failure,
		},
		{
			name: "newer sdk rate limit by error code",
			err:  sdkgoapierr.FromHTTP(sdkgoapierr.HTTPInput{StatusCode: 403, Body: []byte(`{"error_code": "REQUEST_LIMIT_EXCEEDED", "message": "m"}`)}),
			want: Transient,
		},
		{
			name: "newer sdk rate limit by canonical code",
			err:  sdkgoapierr.FromHTTP(sdkgoapierr.HTTPInput{StatusCode: 403, Body: []byte(`{"error_code": "RESOURCE_EXHAUSTED"}`)}),
			want: Transient,
		},
		{
			name: "400",
			err:  apiError(400),
			want: Rejected,
		},
		{
			name: "404",
			err:  apiError(404),
			want: Rejected,
		},
		{
			name: "409",
			err:  apiError(409),
			want: Rejected,
		},

		{
			name: "408",
			err:  apiError(408),
			want: Transient,
		},
		{
			name: "429",
			err:  apiError(429),
			want: Transient,
		},
		{
			name: "500",
			err:  apiError(500),
			want: Transient,
		},
		{
			name: "503",
			err:  apiError(503),
			want: Transient,
		},
		{
			name: "deadline",
			err:  fmt.Errorf("w: %w", context.DeadlineExceeded),
			want: Transient,
		},
		{
			name: "connection refused",
			err:  &url.Error{Op: "Get", URL: "https://x.test", Err: &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connection refused")}},
			want: Transient,
		},
		{
			name: "request timeout",
			err:  &url.Error{Op: "Get", URL: "https://x.test", Err: timeoutErr{}},
			want: Transient,
		},
		{
			name: "tls handshake",
			err:  &url.Error{Op: "Get", URL: "https://x.test", Err: errors.New("tls: first record does not look like a TLS handshake")},
			want: Failure,
		},
		{
			name: "http 400 not an api error",
			err:  &httpclient.HttpError{Response: &http.Response{StatusCode: http.StatusBadRequest}},
			want: Rejected,
		},
		{
			name: "http 503 not an api error",
			err:  &httpclient.HttpError{Response: &http.Response{StatusCode: http.StatusServiceUnavailable}},
			want: Transient,
		},
		{
			name: "dns timeout",
			err:  &net.DNSError{Err: "i/o timeout", Name: "x.test", IsTimeout: true},
			want: Transient,
		},
		{
			name: "host does not exist",
			err:  &net.DNSError{Err: "no such host", Name: "x.test", IsNotFound: true},
			want: Failure,
		},
		{
			name: "invalid port",
			err:  &url.Error{Op: "Get", URL: "http://127.0.0.1:65536", Err: &net.OpError{Op: "dial", Net: "tcp", Err: &net.AddrError{Err: "invalid port", Addr: "127.0.0.1:65536"}}},
			want: Failure,
		},

		{
			name: "status error 500",
			err:  statusErr{status: 500},
			want: Transient,
		},
		{
			name: "status error rate limited",
			err:  statusErr{status: 429},
			want: Transient,
		},
		{
			name: "status error without a response",
			err:  statusErr{status: 0, err: &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connection refused")}},
			want: Transient,
		},
		{
			name: "status error body timed out after a 200",
			err:  statusErr{status: http.StatusOK, err: context.DeadlineExceeded},
			want: Transient,
		},
		{
			name: "newer sdk 403",
			err:  sdkgoapierr.FromHTTP(sdkgoapierr.HTTPInput{StatusCode: 403, Body: []byte(`{"error_code": "PERMISSION_DENIED"}`)}),
			want: Auth,
		},
		{
			name: "newer sdk 404",
			err:  sdkgoapierr.FromHTTP(sdkgoapierr.HTTPInput{StatusCode: 404, Body: []byte(`{}`)}),
			want: Rejected,
		},
		{
			name: "newer sdk 503",
			err:  sdkgoapierr.FromHTTP(sdkgoapierr.HTTPInput{StatusCode: 503, Body: []byte(`{}`)}),
			want: Transient,
		},

		{
			name: "status without class",
			err:  apiError(302),
			want: Failure,
		},
		{
			name: "malformed url",
			err:  parseErr,
			want: Failure,
		},

		// A service's answer decides, even when a wrapper also matches a file
		// system condition.
		{
			name: "api error joined with not exist",
			err:  errors.Join(fs.ErrNotExist, apiError(400)),
			want: Rejected,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, FromError(tt.err))
		})
	}
}

func TestAsUsageKeepsChain(t *testing.T) {
	inner := errors.New("inner")
	err := AsUsage(inner)
	assert.Equal(t, "inner", err.Error())
	assert.ErrorIs(t, err, inner)
}

func TestFromErrorNetworkTypes(t *testing.T) {
	// syscall.Errno satisfies net.Error, so a network check on that interface
	// would classify every file system error as transient.
	_, statErr := os.Stat("/no/such/path/for/exitcode/test")
	assert.Equal(t, FileSystem, FromError(statErr))
	assert.Equal(t, Transient, FromError(&net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connection refused")}))
}

func TestAsConsequence(t *testing.T) {
	err := AsConsequence(&apierr.APIError{StatusCode: 503})
	assert.True(t, IsConsequence(fmt.Errorf("wrapped: %w", err)))
	assert.False(t, IsConsequence(errors.New("x")))
	// On its own it keeps the class of its chain.
	assert.Equal(t, Transient, FromError(err))
}

func TestCanceledIsUnclassified(t *testing.T) {
	assert.Equal(t, Failure, FromError(context.Canceled))
	// A connection that the canceled context ended.
	assert.Equal(t, Failure, FromError(&net.OpError{Op: "dial", Net: "tcp", Err: context.Canceled}))
}

func TestSDKWaiterTimeoutIsTransient(t *testing.T) {
	_, err := retries.Poll(t.Context(), time.Millisecond, func() (*struct{}, *retries.Err) {
		return nil, retries.Continues("cluster is PENDING")
	})
	_, ok := errors.AsType[*retries.ErrTimedOut](err)
	assert.True(t, ok, err)
	assert.Equal(t, Transient, FromError(fmt.Errorf("waiting for the cluster: %w", err)))

	// A waiter that a canceled context ended, such as on Ctrl+C, also reports a timeout.
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = retries.Poll(ctx, time.Minute, func() (*struct{}, *retries.Err) {
		return nil, retries.Continue(ctx.Err())
	})
	_, ok = errors.AsType[*retries.ErrTimedOut](err)
	assert.True(t, ok, err)
	assert.Equal(t, Failure, FromError(err))
}

func TestJoinTakesTheLowestCode(t *testing.T) {
	_, statErr := os.Stat("/no/such/path/for/exitcode/test")
	assert.Equal(t, FileSystem, FromError(Join(apiError(500), statErr)))
	assert.Equal(t, FileSystem, FromError(Join(statErr, apiError(500))))
	assert.Equal(t, Auth, FromError(fmt.Errorf("2 runs failed: %w", Join(apiError(404), apiError(403)))))
	assert.Equal(t, Failure, FromError(Join(apiError(403), errors.New("boom"))))
	assert.Equal(t, Usage, FromError(Join(AsUsage(errors.New("bad flag")), apiError(500))))
	// A usage error marking the join decides, as it does any other chain.
	assert.Equal(t, Usage, FromError(AsUsage(Join(apiError(500), statErr))))
	assert.Equal(t, Transient, FromError(WithCause("both failed", Join(apiError(503), apiError(429)))))
	// errors.Join and two %w verbs also add a cause to a failure, so their chain decides as before.
	assert.Equal(t, Rejected, FromError(fmt.Errorf("%w at %s: %w", errors.New("release not found"), "https://x.test", apiError(404))))
}

func TestJoinText(t *testing.T) {
	assert.NoError(t, Join(nil, nil))
	b := errors.New("b")
	err := Join(errors.New("a"), nil, b)
	assert.EqualError(t, err, "a\nb")
	assert.ErrorIs(t, err, b)
}
