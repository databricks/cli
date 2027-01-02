package httptransport

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"

	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/common"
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
	uncertain := !notApplied(resp, err) && (err != nil || mayBeApplied(resp.StatusCode) || sdkRetriesRejection(req, resp))
	key := req.Method + " " + req.URL.String()
	tracker.mu.Lock()
	defer tracker.mu.Unlock()
	tracker.last = key
	if uncertain {
		tracker.uncertain[key] = true
	}
}

// sdkRetriesRejection reports whether resp is a 4xx that the SDK retries because its message says
// the request timed out (sdkTimeoutMessages), which may come after the backend applied it. The
// SDK's other retried 4xx, such as a workspace without worker environments, say the backend
// was not ready. It leaves resp's body readable.
func sdkRetriesRejection(req *http.Request, resp *http.Response) bool {
	if resp.StatusCode < http.StatusBadRequest || resp.StatusCode >= http.StatusInternalServerError {
		return false
	}
	original := resp.Body
	body, err := io.ReadAll(io.LimitReader(original, maxErrorBody))
	resp.Body = rest(body, err, original)
	if err != nil {
		return false
	}
	apiErr, ok := errors.AsType[*apierr.APIError](apierr.GetAPIError(req.Context(), common.ResponseWrapper{
		ReadCloser: io.NopCloser(bytes.NewReader(body)),
		DebugBytes: body,
		Response:   resp,
	}))
	if !ok {
		return false
	}
	return slices.ContainsFunc(sdkTimeoutMessages, func(m string) bool { return strings.Contains(apiErr.Message, m) })
}

// sdkTimeoutMessages are the timeouts among the messages the SDK retries an error for, whatever its
// status (allTransientErrors in the SDK's apierr package).
var sdkTimeoutMessages = []string{"Timed out after ", "deadline exceeded"}

// writeTrackingTransport records the outcome of each write it sends for [WriteMayHaveApplied].
type writeTrackingTransport struct {
	base http.RoundTripper
}

func (t writeTrackingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := t.base.RoundTrip(req)
	trackWrite(req, resp, err)
	return resp, err
}
