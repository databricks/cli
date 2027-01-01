package httptransport

import (
	"context"
	"net/http"
	"sync"
)

type writeTrackerKey struct{}

// writeTracker records, per write request, whether an attempt of it may have been applied.
type writeTracker struct {
	mu sync.Mutex
	// uncertain holds the writes, by method and URL, with an attempt that failed in a way that
	// leaves it unknown whether the backend applied it.
	uncertain map[string]bool
	// last is the latest write sent.
	last string
}

// WithWriteTracking returns a context whose writes [WriteMayHaveApplied] reports on. The SDK
// retries a write on its own after some failures that may come after the backend applied it, such
// as a connection reset while waiting for the response, and returns only the last attempt's
// error. A create retried this way fails with "already exists" for the resource its first attempt
// created; the caller can tell that apart from a name taken by someone else only by knowing the
// earlier attempt.
func WithWriteTracking(ctx context.Context) context.Context {
	return context.WithValue(ctx, writeTrackerKey{}, &writeTracker{uncertain: map[string]bool{}})
}

// WriteMayHaveApplied reports whether any attempt of the latest write sent with ctx, a context
// from [WithWriteTracking], failed in a way that leaves it unknown whether the backend applied it. Other writes made with ctx don't count: a failed write before a create, or a token
// refresh, says nothing about the create. It is false for a context without tracking.
func WriteMayHaveApplied(ctx context.Context) bool {
	tracker, _ := ctx.Value(writeTrackerKey{}).(*writeTracker)
	if tracker == nil {
		return false
	}
	tracker.mu.Lock()
	defer tracker.mu.Unlock()
	return tracker.uncertain[tracker.last]
}

// trackWrite records the outcome of a write attempt on the tracker in req's context, if any.
func trackWrite(req *http.Request, resp *http.Response, err error) {
	if req.Method == http.MethodGet || req.Method == http.MethodHead {
		return
	}
	tracker, _ := req.Context().Value(writeTrackerKey{}).(*writeTracker)
	if tracker == nil {
		return
	}
	key := req.Method + " " + req.URL.String()
	tracker.mu.Lock()
	defer tracker.mu.Unlock()
	tracker.last = key
	if !notApplied(resp, err) && (err != nil || mayBeApplied(resp.StatusCode)) {
		tracker.uncertain[key] = true
	}
}

// writeTrackingTransport records the outcome of each write it sends for [WriteMayHaveApplied].
type writeTrackingTransport struct {
	base http.RoundTripper
}

func (t writeTrackingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := t.base.RoundTrip(req)
	trackWrite(req, resp, err)
	return resp, err
}
