package httptransport

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"slices"
	"syscall"
	"time"

	"github.com/databricks/cli/libs/retry"
)

// RetryPublicReads returns base, or http.DefaultTransport if base is nil, with GET and HEAD
// requests repeated when they fail with a reset or cut connection, a cut-off body or one of
// publicReadRetriedStatuses, up to retry.MaxRetries times with the warning of libs/retry and the
// pauses in readRetryPauses.
//
// It is for clients that fetch files outside the Go SDK, such as the skills manifest or a
// pyproject.toml from GitHub, which get none of the SDK's retries or those of RetryReads. Unlike
// RetryReads it also repeats 503 and reset connections, which the SDK retries for its own requests.
// It leaves 429 alone: a rate limit outlasts its pauses, and callers report it at once. A refused connection or a failed DNS lookup is not repeated: the host is likely
// unreachable, and callers such as libs/skills fall back to a bundled copy within a short budget. It reads each response body whole, so it suits small files only.
func RetryPublicReads(base http.RoundTripper) http.RoundTripper {
	if base == nil {
		base = http.DefaultTransport
	}
	return publicReadRetrier{base}
}

// publicReadRetriedStatuses are the statuses RetryPublicReads repeats a read on.
var publicReadRetriedStatuses = []int{
	http.StatusInternalServerError,
	http.StatusBadGateway,
	http.StatusServiceUnavailable,
	http.StatusGatewayTimeout,
}

type publicReadRetrier struct {
	base http.RoundTripper
}

func (t publicReadRetrier) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return t.base.RoundTrip(r)
	}
	ctx := r.Context()
	for attempt := 0; ; attempt++ {
		attemptStart := time.Now()
		resp, failure := t.attempt(r)
		if p, ok := errors.AsType[permanent](failure); ok {
			return nil, p.err
		}
		if failure == nil || attempt >= retry.MaxRetries || ctx.Err() != nil {
			return resp, failureErr(resp, failure)
		}
		pause := retry.Interval(ctx, readRetryPauses[attempt])
		// The next attempt likely takes as long as this one.
		if outlastsDeadline(ctx, pause+time.Since(attemptStart)) {
			return resp, failureErr(resp, failure)
		}
		if resp != nil {
			resp.Body.Close()
		}
		if err := retry.PauseFor(ctx, failure, pause); err != nil {
			return nil, err
		}
	}
}

// attempt sends r once and returns the response with its body read ahead, and why the attempt is
// worth repeating, or nil if it is not. A transport error comes back with a nil response.
func (t publicReadRetrier) attempt(r *http.Request) (*http.Response, error) {
	resp, err := t.base.RoundTrip(r)
	if err != nil {
		if isConnectionCut(err) {
			return nil, err
		}
		return nil, permanent{err}
	}
	original := resp.Body
	body, err := io.ReadAll(io.LimitReader(original, maxBufferedBody+1))
	resp.Body = rest(body, err, original)
	if err != nil {
		return resp, fmt.Errorf("a cut-off response body from %s %s: %w", r.Method, r.URL.Path, err)
	}
	if len(body) > maxBufferedBody {
		return resp, nil
	}
	original.Close()
	resp.Body = io.NopCloser(bytes.NewReader(body))
	if slices.Contains(publicReadRetriedStatuses, resp.StatusCode) {
		return resp, fmt.Errorf("%d %s from %s %s", resp.StatusCode, http.StatusText(resp.StatusCode), r.Method, r.URL.Path)
	}
	return resp, nil
}

// failureErr returns what the last attempt gives its caller: the transport error if it had no
// response, else nil, leaving the status or the cut-off body to the caller.
func failureErr(resp *http.Response, failure error) error {
	if resp != nil {
		return nil
	}
	return failure
}

// permanent wraps a transport error that RetryPublicReads does not repeat.
type permanent struct{ err error }

func (p permanent) Error() string { return p.err.Error() }

// isConnectionCut reports whether err says the connection was reset or closed before the answer
// came, which a new connection likely gets past. A reset is a failed read on the connection: on
// Windows it is WSAECONNRESET, which syscall.ECONNRESET does not match.
func isConnectionCut(err error) bool {
	if errors.Is(err, syscall.ECONNRESET) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || IsStreamError(err) {
		return true
	}
	opErr, ok := errors.AsType[*net.OpError](err)
	return ok && opErr.Op == "read"
}
