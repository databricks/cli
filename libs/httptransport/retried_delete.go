package httptransport

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"sync"

	"github.com/databricks/cli/libs/log"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/common"
)

// RetriedDelete wraps base so that a DELETE answered with 404 succeeds when an earlier attempt of
// the same DELETE may have been applied without the client seeing the response.
//
// The SDK retries a DELETE on its own after a lost connection, a 429, a 503, and other statuses
// whose message it treats as transient (such as a 500 "deadline exceeded"). When the backend
// applied the first attempt before its response was lost, the retry finds the resource gone and
// gets a 404, and the command would fail even though the delete worked. The SDK gives the caller no
// way to tell such a 404 from one for a resource that never existed, so the transport, which sees
// every attempt, makes that call. A DELETE whose first attempt is answered with 404 still fails.
//
// This is the transport-level counterpart of libs/retry.Delete and the Files API deleteRetrier in
// libs/filer, which apply the same rule to their own retries.
//
// If base is nil, the transport uses [HealthChecked] with the value insecureSkipVerify returns at
// request time, which is after the config is resolved.
//
// If base has the retries of [RetryReads], the rewrite goes beneath them, so that the retries stay
// outermost and a later RetryReads on the same config sees them and adds no second layer.
func RetriedDelete(base http.RoundTripper, insecureSkipVerify func() bool) http.RoundTripper {
	if r, ok := base.(*readRetrier); ok {
		return &readRetrier{cfg: r.cfg, base: RetriedDelete(r.base, insecureSkipVerify)}
	}
	return &retriedDeleteTransport{
		base:               base,
		insecureSkipVerify: insecureSkipVerify,
		uncertain:          map[string]bool{},
	}
}

type retriedDeleteTransport struct {
	base               http.RoundTripper
	insecureSkipVerify func() bool

	mu sync.Mutex
	// uncertain holds the URLs of DELETEs whose earlier attempt may have been applied without the
	// client seeing the response.
	uncertain map[string]bool
}

// Unwrap returns the transport this one wraps, which is nil when it uses [HealthChecked].
func (t *retriedDeleteTransport) Unwrap() http.RoundTripper {
	return t.base
}

// Unwrap returns rt without the DELETE rewrite of [RetriedDelete], keeping the retries of
// [RetryReads] when it wraps the rewrite: nil when the rewrite uses [HealthChecked], and rt itself
// when it has no rewrite. Code that sends non-API traffic over the config's transport, such as a
// reverse proxy, uses it to skip the DELETE rewrite.
func Unwrap(rt http.RoundTripper) http.RoundTripper {
	switch t := rt.(type) {
	case *readRetrier:
		return &readRetrier{cfg: t.cfg, base: Unwrap(t.base)}
	case *retriedDeleteTransport:
		return t.base
	}
	return rt
}

// notApplied reports whether a DELETE attempt certainly did not reach the backend: it failed to
// connect, directly or to the HTTPS_PROXY, or was throttled. Such an attempt neither marks the URL nor clears an earlier attempt's
// mark. A 503 is not among them: the gateway also answers 503 when the backend dropped the
// connection after it got the request.
func notApplied(resp *http.Response, err error) bool {
	if err != nil {
		opErr, ok := errors.AsType[*net.OpError](err)
		return ok && (opErr.Op == "dial" || opErr.Op == "proxyconnect")
	}
	return resp.StatusCode == http.StatusTooManyRequests
}

// mayBeApplied reports whether an attempt answered with status may have been applied: a 5xx, or a
// 408, which libs/retry.IsTransient and the Files API deleteRetrier also treat as possibly applied.
func mayBeApplied(status int) bool {
	return status >= http.StatusInternalServerError || status == http.StatusRequestTimeout
}

// isRetriable reports whether the SDK retries an error response with this body. The SDK retries
// some errors by their message or error code whatever the status, such as "Unknown worker
// environment". Such a response says nothing about the target.
func isRetriable(ctx context.Context, resp *http.Response, body []byte) bool {
	err := apierr.GetAPIError(ctx, common.ResponseWrapper{
		ReadCloser: io.NopCloser(bytes.NewReader(body)),
		DebugBytes: body,
		Response:   resp,
	})
	apiErr, ok := errors.AsType[*apierr.APIError](err)
	return ok && apiErr.IsRetriable(ctx)
}

func (t *retriedDeleteTransport) isUncertain(key string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.uncertain[key]
}

func (t *retriedDeleteTransport) setUncertain(key string, uncertain bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if uncertain {
		t.uncertain[key] = true
	} else {
		delete(t.uncertain, key)
	}
}

func (t *retriedDeleteTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	base := t.base
	if base == nil {
		base = HealthChecked(t.insecureSkipVerify())
	}
	if req.Method != http.MethodDelete {
		return base.RoundTrip(req)
	}

	key := req.URL.String()
	resp, err := base.RoundTrip(req)
	if notApplied(resp, err) {
		return resp, err
	}
	if err != nil || mayBeApplied(resp.StatusCode) {
		t.setUncertain(key, true)
		return resp, err
	}
	if resp.StatusCode < http.StatusBadRequest {
		t.setUncertain(key, false)
		return resp, nil
	}
	if !t.isUncertain(key) {
		return resp, nil
	}

	// The body is read outside the lock: a body that stalls must not hold up other DELETEs.
	errorBody, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil {
		return nil, err
	}
	resp.Body = io.NopCloser(bytes.NewReader(errorBody))
	// A response the SDK retries goes back to it with the mark kept, so the retry's 404 still counts.
	if isRetriable(req.Context(), resp, errorBody) {
		return resp, nil
	}
	t.setUncertain(key, false)
	if resp.StatusCode != http.StatusNotFound {
		return resp, nil
	}

	log.Debugf(req.Context(), "treating 404 on a retried DELETE %s as success: an earlier attempt may have deleted it", req.URL.Path)
	body := []byte("{}")
	return &http.Response{
		Status:        "200 OK",
		StatusCode:    http.StatusOK,
		Proto:         resp.Proto,
		ProtoMajor:    resp.ProtoMajor,
		ProtoMinor:    resp.ProtoMinor,
		Header:        http.Header{"Content-Type": []string{"application/json"}},
		Body:          io.NopCloser(bytes.NewReader(body)),
		ContentLength: int64(len(body)),
		Request:       req,
	}, nil
}
