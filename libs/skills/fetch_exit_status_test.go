package skills

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"testing"

	"github.com/databricks/cli/libs/exitcode"
	"github.com/stretchr/testify/assert"
)

// TestFetchErrorExitStatus checks the exit status of the fetch failures that install and list report.
func TestFetchErrorExitStatus(t *testing.T) {
	refused := &url.Error{Op: "Get", URL: "https://x.test", Err: &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connection refused")}}
	tests := []struct {
		name string
		err  error
		want int
	}{
		{
			name: "server error",
			err:  &FetchError{StatusCode: http.StatusInternalServerError, Err: errors.New("m")},
			want: exitcode.Transient,
		},
		// A rate limit counts as one whatever status it came with: GitHub sends a 403.
		{
			name: "rate limited 403",
			err:  &FetchError{StatusCode: http.StatusForbidden, RateLimited: true, Err: errors.New("m")},
			want: exitcode.Transient,
		},
		{
			name: "forbidden",
			err:  &FetchError{StatusCode: http.StatusForbidden, Err: errors.New("m")},
			want: exitcode.Auth,
		},
		// No response: the network error decides.
		{
			name: "connection refused",
			err:  &FetchError{Err: refused},
			want: exitcode.Transient,
		},
		// A 200 whose body timed out.
		{
			name: "body timed out",
			err:  &FetchError{StatusCode: http.StatusOK, Err: fmt.Errorf("reading body: %w", context.DeadlineExceeded)},
			want: exitcode.Transient,
		},
		// A release file the server does not have, as fetchRelease reports it.
		{
			name: "release file not found",
			err:  fmt.Errorf("%w at %s: %w", errReleaseNotFound, "https://x.test/f", &FetchError{StatusCode: http.StatusNotFound, Err: fs.ErrNotExist}),
			want: exitcode.Rejected,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, exitcode.FromError(tt.err))
		})
	}
}
