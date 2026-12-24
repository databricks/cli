package httptransport

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"slices"
	"sync"

	"github.com/databricks/cli/libs/log"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/common"
)

// RetriedDelete wraps base so that a delete answered with 404 succeeds when an earlier attempt of
// the same delete may have been applied without the client seeing the response. A delete is a
// DELETE, or one of the POSTs in postDeletes.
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
	case *resourceKeyTransport:
		// A nil base is the default transport picked per request; keep it nil for the caller.
		base := Unwrap(t.base)
		if base == nil {
			return nil
		}
		return &resourceKeyTransport{base: base}
	}
	return rt
}

// notApplied reports whether a write attempt certainly did not reach the backend: it failed to
// connect, directly or to the HTTPS_PROXY, or was throttled. Such an attempt neither marks the
// URL nor clears an earlier attempt's mark. A 503 is not among them: the gateway also answers 503
// when the backend dropped the connection after it got the request.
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

// postDeletes are the deletes sent as a POST, with the target in the body. Both answer a missing
// target with 404.
var postDeletes = []string{"/api/2.0/workspace/delete", "/api/2.2/jobs/delete"}

// isDelete reports whether req deletes something: a DELETE, or a POST in postDeletes.
func isDelete(req *http.Request) bool {
	return req.Method == http.MethodDelete || (req.Method == http.MethodPost && slices.Contains(postDeletes, req.URL.Path))
}

// deleteKey identifies the target of the delete req: its URL, and for a POST also its body, which
// names the target. A POST whose body can't be read again is keyed by its URL alone; the SDK
// repeats only requests whose body it can replay.
func deleteKey(req *http.Request) (string, error) {
	key := req.URL.String()
	if req.Method == http.MethodDelete || req.GetBody == nil {
		return key, nil
	}
	body, err := req.GetBody()
	if err != nil {
		return "", err
	}
	defer body.Close()
	data, err := io.ReadAll(body)
	if err != nil {
		return "", err
	}
	return key + "\n" + string(data), nil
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
	if !isDelete(req) {
		return base.RoundTrip(req)
	}

	key, err := deleteKey(req)
	if err != nil {
		return nil, err
	}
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

	return deletedResponse(req, resp), nil
}

// deletedResponse is the answer to the delete req, whose retry resp found the target gone: a
// success, since an earlier attempt may have deleted it before its response was lost.
func deletedResponse(req *http.Request, resp *http.Response) *http.Response {
	log.Debugf(req.Context(), "treating 404 on a retried DELETE %s as success: an earlier attempt may have deleted it", req.URL.Path)
	resp.Body.Close()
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
	}
}
