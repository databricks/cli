package httptransport

import (
	"context"
	"net/http"
	"sync/atomic"
)

type writeTrackerKey struct{}

// WithWriteTracking returns a context whose writes [WriteMayHaveApplied] reports on. The SDK
// retries a write on its own after some failures that may come after the backend applied it, such
// as a connection reset while waiting for the response, and returns only the last attempt's
// error. A create retried this way fails with "already exists" for the resource its first attempt
// created; the caller can tell that apart from a name taken by someone else only by knowing the
// earlier attempt.
func WithWriteTracking(ctx context.Context) context.Context {
	return context.WithValue(ctx, writeTrackerKey{}, new(atomic.Bool))
}

// WriteMayHaveApplied reports whether a write sent with ctx, a context from [WithWriteTracking],
// failed in a way that leaves it unknown whether the backend applied it. It is false for a context
// without tracking.
func WriteMayHaveApplied(ctx context.Context) bool {
	tracker, _ := ctx.Value(writeTrackerKey{}).(*atomic.Bool)
	return tracker != nil && tracker.Load()
}

// trackWrite records the outcome of a write attempt on the tracker in req's context, if any.
func trackWrite(req *http.Request, resp *http.Response, err error) {
	if req.Method == http.MethodGet || req.Method == http.MethodHead {
		return
	}
	tracker, _ := req.Context().Value(writeTrackerKey{}).(*atomic.Bool)
	if tracker == nil || notApplied(resp, err) {
		return
	}
	if err != nil || mayBeApplied(resp.StatusCode) {
		tracker.Store(true)
	}
}
