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
		{"server error", &FetchError{StatusCode: http.StatusInternalServerError, Err: errors.New("m")}, exitcode.Transient},
		// A rate limit counts as one whatever status it came with: GitHub sends a 403.
		{"rate limited 403", &FetchError{StatusCode: http.StatusForbidden, RateLimited: true, Err: errors.New("m")}, exitcode.Transient},
		{"forbidden", &FetchError{StatusCode: http.StatusForbidden, Err: errors.New("m")}, exitcode.Auth},
		// No response: the network error decides.
		{"connection refused", &FetchError{Err: refused}, exitcode.Transient},
		// A 200 whose body timed out.
		{"body timed out", &FetchError{StatusCode: http.StatusOK, Err: fmt.Errorf("reading body: %w", context.DeadlineExceeded)}, exitcode.Transient},
		// A release file the server does not have, as fetchRelease reports it.
		{"release file not found", fmt.Errorf("%w at %s: %w", errReleaseNotFound, "https://x.test/f", &FetchError{StatusCode: http.StatusNotFound, Err: fs.ErrNotExist}), exitcode.Rejected},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, exitcode.FromError(tt.err))
		})
	}
}
