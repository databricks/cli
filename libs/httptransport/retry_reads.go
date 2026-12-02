package httptransport

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/databricks/cli/libs/retry"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/common"
	"github.com/databricks/databricks-sdk-go/config"
)

// RetryReads makes the clients built from cfg repeat a GET or HEAD answered with HTTP 500, 502 or
// 504, or whose response body was cut off, up to retry.MaxRetries times with the warning of
// libs/retry and the pauses in readRetryPauses. Reads have no side effects to apply twice, and a
// one-off failure on a read otherwise fails the whole command.
//
// The retries run inside one SDK attempt, so they give up with the failed answer rather than
// outlast the request context's deadline or the SDK's inactivity timeout, which keeps running
// while they pause. It leaves reads made inside retry.With to that loop, which retries them on its
// longer schedule, so that the two do not multiply the attempts.
//
// It is a stopgap: the Go SDK retries 429, 503 and some 504s itself, but not 500, 502, the other
// 504s or a cut-off body, and its ApiClient takes no retry hook from the config, so the transport
// is the only place to add this. Errors the SDK retries pass through to it. Remove this once the
// SDK retries such reads.
//
// To see a cut-off body, it reads ahead response bodies up to maxBufferedBody inside RoundTrip.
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

// readRetryPauses are the pauses before each retry. They are much shorter than libs/retry's 15s
// because they run inside a single SDK request, so they count against its inactivity timeout
// (http_timeout_seconds, 60s by default).
var readRetryPauses = [retry.MaxRetries]time.Duration{time.Second, 2 * time.Second}

// WithoutReadRetries returns rt without the retries added by RetryReads. It is for clients built
// from a RetryReads config that must see a failing read at once, such as a proxy relaying the
// answer to its own client or a best-effort probe.
func WithoutReadRetries(rt http.RoundTripper) http.RoundTripper {
	if r, ok := rt.(*readRetrier); ok {
		return r.Unwrap()
	}
	return rt
}

// ConfiguredTransport returns the transport the config's owner set, without the retries added by
// RetryReads: nil if RetryReads wrapped none and picks the default per request. It is for clients
// that build a transport of their own when the config sets none.
func ConfiguredTransport(rt http.RoundTripper) http.RoundTripper {
	if r, ok := rt.(*readRetrier); ok {
		return r.base
	}
	return rt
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

// retriedStatuses are the statuses RetryReads repeats a read on: an internal error, and the errors
// the gateway in front of the workspace sends when the backend reset the connection before
// answering (502, "upstream connect error or disconnect/reset before headers") or took too long
// (504, "upstream request timeout").
var retriedStatuses = []int{
	http.StatusInternalServerError,
	http.StatusBadGateway,
	http.StatusGatewayTimeout,
}

// maxBufferedBody caps the response body RetryReads reads ahead, so that it can repeat a read
// whose connection was cut mid-body. Larger bodies, such as file downloads, stream through as
// they come and a cut there still fails the read.
const maxBufferedBody = 4 << 20

// maxErrorBody caps the body of a failed attempt that RetryReads reads to describe the error.
const maxErrorBody = 1 << 20

func (t *readRetrier) RoundTrip(r *http.Request) (*http.Response, error) {
	base := t.Unwrap()
	// A read made inside retry.With is retried there, on a longer schedule.
	if !isRetriableRead(r) || retry.RetriedByCaller(r.Context()) {
		return base.RoundTrip(r)
	}
	start := time.Now()
	for attempt := 0; ; attempt++ {
		attemptStart := time.Now()
		resp, err := base.RoundTrip(r)
		if err != nil {
			return resp, err
		}
		failure := checkRead(r, resp)
		if failure == nil {
			return resp, nil
		}
		ctx := r.Context()
		if attempt >= retry.MaxRetries {
			return resp, nil
		}
		pause := retry.Interval(ctx, readRetryPauses[attempt])
		// The next attempt likely takes as long as this one.
		next := pause + time.Since(attemptStart)
		if outlastsDeadline(ctx, next) || time.Since(start)+next >= t.httpTimeout() {
			return resp, nil
		}
		resp.Body.Close()
		if err := retry.PauseFor(ctx, failure, pause); err != nil {
			return nil, err
		}
	}
}

// checkRead returns why the read r that resp answers is worth repeating, or nil if it is not. It
// reads ahead the body of resp and replaces it with one that gives the same bytes and error.
func checkRead(r *http.Request, resp *http.Response) error {
	if slices.Contains(retriedStatuses, resp.StatusCode) {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorBody))
		resp.Body.Close()
		resp.Body = io.NopCloser(bytes.NewReader(body))
		if sdkRetries(r, resp, body) {
			return nil
		}
		return fmt.Errorf("%d %s from %s %s", resp.StatusCode, http.StatusText(resp.StatusCode), r.Method, r.URL.Path)
	}
	if !hasBody(r, resp) || resp.ContentLength > maxBufferedBody {
		return nil
	}
	original := resp.Body
	body, err := io.ReadAll(io.LimitReader(original, maxBufferedBody+1))
	switch {
	case err != nil:
		original.Close()
		resp.Body = io.NopCloser(io.MultiReader(bytes.NewReader(body), errReader{err}))
		return fmt.Errorf("reading the response body of %s %s: %w", r.Method, r.URL.Path, err)
	case len(body) > maxBufferedBody:
		// A body of unknown length above the cap: stream the rest.
		resp.Body = readCloser{io.MultiReader(bytes.NewReader(body), original), original}
	default:
		original.Close()
		resp.Body = io.NopCloser(bytes.NewReader(body))
	}
	return nil
}

// sdkRetries reports whether the Go SDK retries the API error in resp itself (for example a 504
// with "deadline exceeded"), so that repeating it here as well would multiply the attempts.
func sdkRetries(r *http.Request, resp *http.Response, body []byte) bool {
	copied := *resp
	copied.Request = r
	copied.Body = io.NopCloser(bytes.NewReader(body))
	wrapper, err := common.NewResponseWrapper(&copied, common.RequestBody{})
	if err != nil {
		return false
	}
	apiErr, ok := errors.AsType[*apierr.APIError](apierr.GetAPIError(r.Context(), wrapper))
	return ok && apiErr.IsRetriable(r.Context())
}

// hasBody reports whether a client reads a body from resp.
func hasBody(r *http.Request, resp *http.Response) bool {
	return r.Method != http.MethodHead && resp.StatusCode != http.StatusNoContent && resp.StatusCode != http.StatusNotModified && resp.ContentLength != 0
}

type readCloser struct {
	io.Reader
	io.Closer
}

// errReader fails every read with err, to hand on the error of a body read ahead.
type errReader struct{ err error }

func (e errReader) Read([]byte) (int, error) { return 0, e.err }

// httpTimeout returns the SDK's inactivity timeout for requests made with t's config. The SDK
// starts it when it sends the request and extends it only while reading the response body, so the
// whole RoundTrip, retries and pauses included, must finish within it.
func (t *readRetrier) httpTimeout() time.Duration {
	if t.cfg.HTTPTimeoutSeconds > 0 {
		return time.Duration(t.cfg.HTTPTimeoutSeconds) * time.Second
	}
	// The SDK's default when http_timeout_seconds is unset (httpclient.defaultHTTPTimeout).
	return DefaultHTTPTimeout
}

// DefaultHTTPTimeout mirrors the SDK's per-request inactivity timeout when the config sets none
// (httpclient.defaultHTTPTimeout, which is unexported).
const DefaultHTTPTimeout = 60 * time.Second

// outlastsDeadline reports whether ctx would expire within d, in which case the caller is better
// served by the failed answer now than by a deadline error later.
func outlastsDeadline(ctx context.Context, d time.Duration) bool {
	deadline, ok := ctx.Deadline()
	return ok && time.Until(deadline) <= d
}

// isRetriableRead reports whether r can be sent again as is: a GET or HEAD without a body, since a
// body is consumed by the first attempt.
//
// Reads under /.well-known/, such as the host metadata the SDK's config resolution fetches, are
// left alone: libs/hostmetadata treats that fetch as best effort and caches a failure, and the
// pauses and warnings here would precede every command.
func isRetriableRead(r *http.Request) bool {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return false
	}
	if strings.HasPrefix(r.URL.Path, "/.well-known/") {
		return false
	}
	return r.Body == nil || r.Body == http.NoBody
}
