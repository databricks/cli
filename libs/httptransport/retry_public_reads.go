package httptransport

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptrace"
	"slices"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/databricks/cli/libs/retry"
)

// RetryPublicReads returns base, or http.DefaultTransport if base is nil, with GET and HEAD
// requests repeated when they fail with a reset or closed connection, a cut-off body or one of
// publicReadRetriedStatuses, up to retry.MaxRetries times with the warning of libs/retry and the
// pauses in readRetryPauses.
//
// It is for clients that fetch files outside the Go SDK, such as the skills manifest or a
// pyproject.toml from GitHub, which get none of the SDK's retries or those of RetryReads. Unlike
// RetryReads it also repeats 503 and reset connections, which the SDK retries for its own requests.
// It leaves 429 alone, since a rate limit outlasts its pauses and callers report it at once, and a
// refused connection or a failed DNS lookup, since the host is likely unreachable.
//
// To see a cut-off body it reads ahead the body of a success or a retried status, up to maxBody
// bytes, usually the cap the caller applies. A larger body, such as a skill file over that cap on
// the shared skills client, which reads files uncapped, or the body of any other status, goes to the
// caller as it comes, and a cut there fails the read. It returns the last answer rather than pause
// past the request context's deadline or the time [WithCancelAt] names.
func RetryPublicReads(base http.RoundTripper, maxBody int64) http.RoundTripper {
	if base == nil {
		base = http.DefaultTransport
	}
	return publicReadRetrier{base: base, maxBody: maxBody}
}

// publicReadRetriedStatuses are the statuses RetryPublicReads repeats a read on.
var publicReadRetriedStatuses = []int{
	http.StatusInternalServerError,
	http.StatusBadGateway,
	http.StatusServiceUnavailable,
	http.StatusGatewayTimeout,
}

type cancelAtKey struct{}

// WithCancelAt tells RetryPublicReads when the caller will cancel requests made with ctx, for a
// caller that cancels on timers of its own rather than with a deadline. cancelAt is called before
// each pause and reports the time, or false if there is none.
func WithCancelAt(ctx context.Context, cancelAt func() (time.Time, bool)) context.Context {
	return context.WithValue(ctx, cancelAtKey{}, cancelAt)
}

// canceledWithin reports whether ctx will be canceled within d, by its deadline or the time
// WithCancelAt gave.
func canceledWithin(ctx context.Context, d time.Duration) bool {
	if outlastsDeadline(ctx, d) {
		return true
	}
	cancelAt, ok := ctx.Value(cancelAtKey{}).(func() (time.Time, bool))
	if !ok {
		return false
	}
	at, ok := cancelAt()
	return ok && time.Until(at) <= d
}

type publicReadRetrier struct {
	base    http.RoundTripper
	maxBody int64
}

func (t publicReadRetrier) RoundTrip(r *http.Request) (*http.Response, error) {
	// A body is used up by the first attempt, so only requests without one are sent again.
	if (r.Method != http.MethodGet && r.Method != http.MethodHead) || (r.Body != nil && r.Body != http.NoBody) {
		return t.base.RoundTrip(r)
	}
	ctx := r.Context()
	for attempt := 0; ; attempt++ {
		attemptStart := time.Now()
		resp, err, failure := t.attempt(r)
		if failure == nil || attempt >= retry.MaxRetries || ctx.Err() != nil {
			return resp, err
		}
		pause := retry.Interval(ctx, readRetryPauses[attempt])
		// The next attempt likely takes as long as this one.
		if canceledWithin(ctx, pause+time.Since(attemptStart)) {
			return resp, err
		}
		if resp != nil {
			resp.Body.Close()
		}
		if err := retry.PauseFor(ctx, failure, pause); err != nil {
			return nil, err
		}
	}
}

// attempt sends r once. It returns what to give the caller, with the body read ahead, and why the
// attempt is worth repeating, or nil if it is not.
func (t publicReadRetrier) attempt(r *http.Request) (*http.Response, error, error) {
	var wrote atomic.Bool
	traced := r.WithContext(httptrace.WithClientTrace(r.Context(), &httptrace.ClientTrace{
		WroteRequest: func(httptrace.WroteRequestInfo) { wrote.Store(true) },
	}))
	resp, err := t.base.RoundTrip(traced)
	if err != nil {
		// A connection that fails before the request is out, while connecting or in the TLS
		// handshake, is left alone: a firewall that blocks the host fails every attempt the same way.
		if wrote.Load() && isReset(err) {
			return nil, err, err
		}
		return nil, err, nil
	}
	retried := slices.Contains(publicReadRetriedStatuses, resp.StatusCode)
	if !retried && (resp.StatusCode < 200 || resp.StatusCode >= 300) {
		return resp, nil, nil
	}
	original := resp.Body
	body, err := io.ReadAll(io.LimitReader(original, t.maxBody+1))
	resp.Body = rest(body, err, original)
	if err != nil {
		return resp, nil, fmt.Errorf("a cut-off response body from %s %s: %w", r.Method, r.URL.Path, err)
	}
	if int64(len(body)) > t.maxBody {
		return resp, nil, nil
	}
	original.Close()
	resp.Body = io.NopCloser(bytes.NewReader(body))
	// A server that says when to come back is not retried on the fixed pauses, which would land
	// inside the outage it announced.
	if retried && resp.Header.Get("Retry-After") != "" {
		return resp, nil, nil
	}
	if retried {
		return resp, nil, fmt.Errorf("%d %s from %s %s", resp.StatusCode, http.StatusText(resp.StatusCode), r.Method, r.URL.Path)
	}
	return resp, nil, nil
}

// isReset reports whether err says the connection was reset or closed before the answer came,
// which a new connection likely gets past.
func isReset(err error) bool {
	return errors.Is(err, syscall.ECONNRESET) || IsClosedConnection(err)
}
