package httptransport

import (
	"fmt"
	"io"
	"net/http"
	"strconv"

	"github.com/databricks/cli/libs/retry"
	"github.com/databricks/databricks-sdk-go/config"
)

// RetryReads makes the clients built from cfg repeat a GET or HEAD answered with HTTP 500, up to
// retry.MaxRetries times with the pause and warning of libs/retry. When it gives up, it marks the
// response with retry.ReadRetriedHeader so that libs/retry does not retry the read again. Reads
// have no side effects to apply twice, and a one-off 500 on a read otherwise fails the whole
// command.
//
// It is a stopgap: the Go SDK retries 429, 503 and some 504s itself, but not 500, and its
// ApiClient takes no retry hook from the config, so the transport is the only place to add this.
// Remove it once the SDK retries reads answered with 500.
//
// Call it before cfg is resolved, so the SDK's own clients for cfg use it too. A config without a
// transport gets the health-checked one, picked per request so that skip_verify from the resolved
// config applies. Calling it twice on the same config has no further effect.
func RetryReads(cfg *config.Config) {
	if _, ok := cfg.HTTPTransport.(*readRetrier); ok {
		return
	}
	cfg.HTTPTransport = &readRetrier{cfg: cfg, base: cfg.HTTPTransport}
}

type readRetrier struct {
	cfg  *config.Config
	base http.RoundTripper
}

// Unwrap returns the transport that sends the requests. It is picked per request because
// skip_verify is known only once the config is resolved.
func (t *readRetrier) Unwrap() http.RoundTripper {
	if t.base != nil {
		return t.base
	}
	return HealthChecked(t.cfg.InsecureSkipVerify)
}

func (t *readRetrier) RoundTrip(r *http.Request) (*http.Response, error) {
	base := t.Unwrap()
	if !isRetriableRead(r) {
		return base.RoundTrip(r)
	}
	for attempt := 0; ; attempt++ {
		resp, err := base.RoundTrip(r)
		if err != nil || resp.StatusCode != http.StatusInternalServerError {
			return resp, err
		}
		if attempt >= retry.MaxRetries {
			if resp.Header == nil {
				resp.Header = http.Header{}
			}
			resp.Header.Set(retry.ReadRetriedHeader, strconv.Itoa(attempt))
			return resp, nil
		}
		// Read the rest of the body so the connection can be reused.
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
		resp.Body.Close()
		failure := fmt.Errorf("%d %s from %s %s", resp.StatusCode, http.StatusText(resp.StatusCode), r.Method, r.URL.Path)
		if err := retry.Pause(r.Context(), failure); err != nil {
			return nil, err
		}
	}
}

// isRetriableRead reports whether r can be sent again as is: a GET or HEAD without a body, since a
// body is consumed by the first attempt.
func isRetriableRead(r *http.Request) bool {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return false
	}
	return r.Body == nil || r.Body == http.NoBody
}
