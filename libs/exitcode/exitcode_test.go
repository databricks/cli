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

	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/config"
	"github.com/databricks/databricks-sdk-go/httpclient"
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
		{"nil", nil, 0},
		{"unclassified", errors.New("boom"), Failure},
		{"canceled", context.Canceled, Failure},

		{"usage", AsUsage(errors.New("unknown flag: --x")), Usage},
		{"usage wrapped", fmt.Errorf("w: %w", AsUsage(errors.New("x"))), Usage},

		{"missing file", statErr, FileSystem},
		{"permission", fmt.Errorf("w: %w", fs.ErrPermission), FileSystem},
		{"program not installed", &exec.Error{Name: "terraform", Err: exec.ErrNotFound}, FileSystem},
		{"argument list too long", &fs.PathError{Op: "fork/exec", Path: "/usr/bin/bash", Err: errors.New("argument list too long")}, Failure},
		{"program not permitted", &fs.PathError{Op: "fork/exec", Path: "/usr/bin/bash", Err: fs.ErrPermission}, FileSystem},

		{"no credentials", fmt.Errorf("w: %w", config.ErrCannotConfigureDefault), Auth},
		{"401", apiError(401), Auth},
		{"403", apiError(403), Auth},

		{"rate limit by error code", fmt.Errorf("w: %w", &apierr.APIError{StatusCode: 403, ErrorCode: "REQUEST_LIMIT_EXCEEDED", Message: "m"}), Transient},
		{"local port in use", &net.OpError{Op: "listen", Net: "tcp", Err: errors.New("address already in use")}, Failure},
		{"local socket not permitted", &net.OpError{Op: "listen", Net: "tcp", Err: fs.ErrPermission}, Failure},
		{"newer sdk rate limit by error code", sdkgoapierr.FromHTTP(sdkgoapierr.HTTPInput{StatusCode: 403, Body: []byte(`{"error_code": "REQUEST_LIMIT_EXCEEDED", "message": "m"}`)}), Transient},
		{"newer sdk rate limit by canonical code", sdkgoapierr.FromHTTP(sdkgoapierr.HTTPInput{StatusCode: 403, Body: []byte(`{"error_code": "RESOURCE_EXHAUSTED"}`)}), Transient},
		{"400", apiError(400), Rejected},
		{"404", apiError(404), Rejected},
		{"409", apiError(409), Rejected},

		{"408", apiError(408), Transient},
		{"429", apiError(429), Transient},
		{"500", apiError(500), Transient},
		{"503", apiError(503), Transient},
		{"deadline", fmt.Errorf("w: %w", context.DeadlineExceeded), Transient},
		{"connection refused", &url.Error{Op: "Get", URL: "https://x.test", Err: &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connection refused")}}, Transient},
		{"request timeout", &url.Error{Op: "Get", URL: "https://x.test", Err: timeoutErr{}}, Transient},
		{"tls handshake", &url.Error{Op: "Get", URL: "https://x.test", Err: errors.New("tls: first record does not look like a TLS handshake")}, Failure},
		{"http 400 not an api error", &httpclient.HttpError{Response: &http.Response{StatusCode: http.StatusBadRequest}}, Rejected},
		{"http 503 not an api error", &httpclient.HttpError{Response: &http.Response{StatusCode: http.StatusServiceUnavailable}}, Transient},
		{"dns timeout", &net.DNSError{Err: "i/o timeout", Name: "x.test", IsTimeout: true}, Transient},
		{"host does not exist", &net.DNSError{Err: "no such host", Name: "x.test", IsNotFound: true}, Failure},
		{"invalid port", &url.Error{Op: "Get", URL: "http://127.0.0.1:65536", Err: &net.OpError{Op: "dial", Net: "tcp", Err: &net.AddrError{Err: "invalid port", Addr: "127.0.0.1:65536"}}}, Failure},

		{"status error 500", statusErr{status: 500}, Transient},
		{"status error rate limited", statusErr{status: 429}, Transient},
		{"status error without a response", statusErr{status: 0, err: &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connection refused")}}, Transient},
		{"status error body timed out after a 200", statusErr{status: http.StatusOK, err: context.DeadlineExceeded}, Transient},
		{"newer sdk 403", sdkgoapierr.FromHTTP(sdkgoapierr.HTTPInput{StatusCode: 403, Body: []byte(`{"error_code": "PERMISSION_DENIED"}`)}), Auth},
		{"newer sdk 404", sdkgoapierr.FromHTTP(sdkgoapierr.HTTPInput{StatusCode: 404, Body: []byte(`{}`)}), Rejected},
		{"newer sdk 503", sdkgoapierr.FromHTTP(sdkgoapierr.HTTPInput{StatusCode: 503, Body: []byte(`{}`)}), Transient},

		{"status without class", apiError(302), Failure},
		{"malformed url", parseErr, Failure},

		// A service's answer decides, even when a wrapper also matches a file
		// system condition.
		{"api error joined with not exist", errors.Join(fs.ErrNotExist, apiError(400)), Rejected},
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
