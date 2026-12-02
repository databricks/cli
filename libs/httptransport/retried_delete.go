package httptransport

import (
	"bytes"
	"io"
	"net/http"
	"sync"

	"github.com/databricks/cli/libs/log"
)

// RetriedDelete wraps base so that a DELETE answered with 404 succeeds when the previous attempt of
// the same DELETE failed without a response or with a 5xx.
//
// The SDK retries a DELETE after a connection reset or a 504 on its own. When the backend applied
// the first attempt before its response was lost, the retry finds the resource gone and gets a 404,
// and the command would fail even though the delete worked. The SDK gives the caller no way to tell
// such a 404 from one for a resource that never existed, so the transport, which sees every
// attempt, makes that call. A DELETE whose first attempt is answered with 404 still fails.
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
	// uncertain holds the URLs of DELETEs whose last attempt may have been applied without the
	// client seeing the response.
	uncertain map[string]bool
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
	if err != nil || resp.StatusCode >= http.StatusInternalServerError {
		t.uncertain[key] = true
		return resp, err
	}
	wasUncertain := t.uncertain[key]
	delete(t.uncertain, key)
	if !wasUncertain || resp.StatusCode != http.StatusNotFound {
		return resp, nil
	}

	log.Debugf(req.Context(), "treating 404 on a retried DELETE %s as success: an earlier attempt deleted it", req.URL.Path)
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
	}, nil
}
