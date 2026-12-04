package httptransport

import (
	"bytes"
	"errors"
	"io"
	"net"
	"net/http"
	"sync"

	"github.com/databricks/cli/libs/log"
	"github.com/databricks/databricks-sdk-go/apierr"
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
func RetriedDelete(base http.RoundTripper, insecureSkipVerify func() bool) http.RoundTripper {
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

// Unwrap returns the transport this one wraps, which is nil when it uses [HealthChecked]. Code that
// sends non-API traffic over the config's transport, such as a reverse proxy, uses it to skip the
// DELETE rewrite.
func (t *retriedDeleteTransport) Unwrap() http.RoundTripper {
	return t.base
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

	t.mu.Lock()
	defer t.mu.Unlock()
	if notApplied(resp, err) {
		return resp, err
	}
	if err != nil || resp.StatusCode >= http.StatusInternalServerError {
		t.uncertain[key] = true
		return resp, err
	}
	if !t.uncertain[key] || resp.StatusCode != http.StatusNotFound {
		delete(t.uncertain, key)
		return resp, nil
	}

	notFound, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil {
		return nil, err
	}
	// The SDK retries some errors by their message whatever the status, such as "Unknown worker
	// environment". Such a 404 says nothing about the target, so it goes to the SDK to retry.
	if (&apierr.APIError{StatusCode: resp.StatusCode, Message: string(notFound)}).IsRetriable(req.Context()) {
		resp.Body = io.NopCloser(bytes.NewReader(notFound))
		return resp, nil
	}
	delete(t.uncertain, key)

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
