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
	"github.com/databricks/databricks-sdk-go/httpclient"
)

// RetryReads makes the clients built from cfg repeat a GET or HEAD answered with HTTP 500, 502 or
// 504, or whose response body was cut off, up to retry.MaxRetries times with the warning of
// libs/retry and the pauses in readRetryPauses. Reads have no side effects to apply twice, and a
// one-off failure on a read otherwise fails the whole command. The writes that isRetriableWrite
// lists are repeated the same way: applying one twice leaves the same result.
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
// It also records the outcome of each write attempt for [WriteMayHaveApplied], which needs the
// attempts the SDK repeats without telling its caller; that part stays when the read retries go.
//
// To see a cut-off body, it reads ahead inside RoundTrip the JSON bodies that the SDK reads into
// memory anyway, up to maxBufferedBody and for at most half the SDK's inactivity timeout.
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

// DisableRetries disables the SDK's retries and the read and write retries added by RetryReads.
func DisableRetries(cfg *httpclient.ClientConfig) {
	// The SDK retries some connection errors regardless of ErrorRetriable, so a minimal window is
	// needed to stop after the first attempt.
	cfg.ErrorRetriable = func(context.Context, error) bool { return false }
	cfg.TransientErrors = nil
	cfg.RetryTimeout = time.Nanosecond
	cfg.Transport = WithoutReadRetries(cfg.Transport)
}

// ConfiguredTransport returns the transport the config's owner set, without the retries added by
// RetryReads: nil if RetryReads wrapped none and picks the default per request. It is for clients
// that build a transport of their own when the config sets none.
func ConfiguredTransport(rt http.RoundTripper) http.RoundTripper {
	switch t := rt.(type) {
	case *readRetrier:
		return ConfiguredTransport(t.base)
	case *resourceKeyTransport:
		return ConfiguredTransport(t.base)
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
// whose connection was cut mid-body. Larger bodies stream through as they come and a cut there
// still fails the read.
const maxBufferedBody = 4 << 20

// maxErrorBody caps the body of a failed attempt that RetryReads reads to tell whether the SDK
// retries the error itself.
const maxErrorBody = 1 << 20

// sdkTransientErrors mirrors the TransientErrors the SDK sets in config/api_client.go: it retries
// an error whose message contains one of them, on any status.
var sdkTransientErrors = []string{"REQUEST_LIMIT_EXCEEDED"}

func (t *readRetrier) RoundTrip(r *http.Request) (*http.Response, error) {
	// Every attempt passes through the tracker, including the ones the SDK or this loop repeats
	// without telling the caller.
	base := writeTrackingTransport{t.Unwrap()}
	// A request made inside retry.With is retried there, on a longer schedule.
	switch {
	case isRetriableRead(r):
		if retry.RetriedByCaller(r.Context()) {
			return base.RoundTrip(r)
		}
	case isRetriableWrite(r):
		if retry.WritesRetriedByCaller(r.Context()) {
			return base.RoundTrip(r)
		}
	default:
		return base.RoundTrip(r)
	}
	start := time.Now()
	// The pauses below count toward the HTTP timeout. On the fake clock they take no real time, except
	// under an SDK waiter, which times its polls on real timers that fake pauses don't advance: a read
	// outside every fake time limit may be under one, and the SDK marks its waiters' reads. The CLI's
	// copies of those waiters poll with retry.Poll, on the fake clock throughout.
	pauseCtx := r.Context()
	if retry.OnFakeClock(pauseCtx) && (!retry.HasFakeLimit(pauseCtx) || (fromSDKWaiter(r) && !retry.InPoll(pauseCtx))) {
		pauseCtx = retry.WithRealClock(pauseCtx)
	}
	pauseCtx, budget := retry.StartDeadline(pauseCtx, t.httpTimeout())
	// The SDK extends its inactivity timeout only on reads of the body that RoundTrip returns,
	// so reading ahead stops well before the timeout and hands the rest of the body over.
	readAheadUntil := start.Add(t.httpTimeout() / 2)
	attemptReq := r
	// mayHaveApplied says whether an earlier attempt failed after the backend may have applied it:
	// a 5xx, or a success whose body was cut off.
	mayHaveApplied := false
	for attempt := 0; ; attempt++ {
		attemptStart := time.Now()
		resp, err := base.RoundTrip(attemptReq)
		if err != nil {
			return resp, err
		}
		// A retried delete that finds nothing is done. RetriedDelete does the same for the retries
		// of the SDK, but not after a success whose body was cut off, which only this loop repeats.
		if mayHaveApplied && resp.StatusCode == http.StatusNotFound && isDelete(r) {
			if isDeletedAnswer(r, resp) {
				return deletedResponse(r, resp), nil
			}
		}
		mayHaveApplied = mayHaveApplied || resp.StatusCode >= http.StatusInternalServerError || resp.StatusCode < http.StatusBadRequest
		failure := checkRead(r, resp, readAheadUntil)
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
		if outlastsDeadline(ctx, next) || next >= budget.Remaining() {
			return resp, nil
		}
		resp.Body.Close()
		if err := retry.PauseFor(pauseCtx, failure, pause); err != nil {
			return nil, err
		}
		attemptReq, err = replay(r)
		if err != nil {
			return nil, err
		}
	}
}

// fromSDKWaiter reports whether r is a read of an SDK waiter, which adds sdk-feature/long-running to
// the User-Agent of its requests.
func fromSDKWaiter(r *http.Request) bool {
	return strings.Contains(r.Header.Get("User-Agent"), "sdk-feature/long-running")
}

// isDeletedAnswer reports whether the 404 resp says the target of the delete r is gone, rather than
// a failure the SDK retries, such as "Unknown worker environment". It leaves resp's body readable,
// and a 404 whose body is cut off is not taken as an answer.
func isDeletedAnswer(r *http.Request, resp *http.Response) bool {
	original := resp.Body
	body, err := io.ReadAll(io.LimitReader(original, maxErrorBody))
	resp.Body = rest(body, err, original)
	return err == nil && !isRetriable(r.Context(), resp, body)
}

// replay returns r ready to be sent again: the first attempt consumed its body, so it gets a new
// one from GetBody.
func replay(r *http.Request) (*http.Request, error) {
	if r.Body == nil || r.Body == http.NoBody {
		return r, nil
	}
	next := r.Clone(r.Context())
	body, err := r.GetBody()
	if err != nil {
		return nil, err
	}
	next.Body = body
	return next, nil
}

// checkRead returns why the read r that resp answers is worth repeating, or nil if it is not. It
// reads ahead the body of resp and replaces it with one that gives the same bytes and error.
func checkRead(r *http.Request, resp *http.Response, readAheadUntil time.Time) error {
	if slices.Contains(retriedStatuses, resp.StatusCode) {
		original := resp.Body
		body, err := io.ReadAll(io.LimitReader(original, maxErrorBody))
		resp.Body = rest(body, err, original)
		// A cut-off error body can't be handed to the SDK, which would fail on reading it, so only
		// a complete one is left to the SDK's own retries.
		if err == nil && sdkRetries(r, resp, body) {
			return nil
		}
		return fmt.Errorf("%d %s from %s %s", resp.StatusCode, http.StatusText(resp.StatusCode), r.Method, r.URL.Path)
	}
	if !sdkBuffersBody(r, resp) || resp.ContentLength > maxBufferedBody {
		return nil
	}
	original := resp.Body
	body, complete, err := readAhead(original, readAheadUntil)
	resp.Body = rest(body, err, original)
	// A read cut short by the caller's own cancellation is not worth repeating.
	if err != nil && r.Context().Err() == nil {
		return fmt.Errorf("a cut-off response body from %s %s: %w", r.Method, r.URL.Path, err)
	}
	if complete {
		original.Close()
		resp.Body = io.NopCloser(bytes.NewReader(body))
	}
	return nil
}

// readAhead reads body until it ends, more than maxBufferedBody bytes are read or until passes,
// and reports whether it read the whole body.
func readAhead(body io.Reader, until time.Time) ([]byte, bool, error) {
	var buf bytes.Buffer
	chunk := make([]byte, 32<<10)
	for buf.Len() <= maxBufferedBody && time.Now().Before(until) {
		n, err := body.Read(chunk)
		buf.Write(chunk[:n])
		if err == io.EOF {
			return buf.Bytes(), true, nil
		}
		if err != nil {
			return buf.Bytes(), false, err
		}
	}
	return buf.Bytes(), false, nil
}

// rest returns a body that gives the bytes read from original, then err if reading failed, or
// else the rest of original.
func rest(read []byte, err error, original io.ReadCloser) io.ReadCloser {
	if err != nil {
		original.Close()
		return io.NopCloser(io.MultiReader(bytes.NewReader(read), errReader{err}))
	}
	return readCloser{io.MultiReader(bytes.NewReader(read), original), original}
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
	if !ok {
		return false
	}
	for _, s := range sdkTransientErrors {
		if strings.Contains(apiErr.Message, s) {
			return true
		}
	}
	return apiErr.IsRetriable(r.Context())
}

// sdkBuffersBody reports whether the SDK reads all of resp into memory before handing it on
// (common.NewResponseWrapper), so that reading it ahead here changes nothing for the caller.
// Other bodies, such as file downloads, reach their caller as a stream.
func sdkBuffersBody(r *http.Request, resp *http.Response) bool {
	if r.Method == http.MethodHead || resp.StatusCode == http.StatusNoContent || resp.StatusCode == http.StatusNotModified || resp.ContentLength == 0 {
		return false
	}
	return r.Header.Get("Accept") == "application/json" || strings.HasPrefix(resp.Header.Get("Content-Type"), "application/json")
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
	left, ok := retry.TimeLeft(ctx)
	return ok && left <= d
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

// retriedDeletes are the path prefixes of the DELETEs isRetriableWrite repeats. Each answers
// with an empty body, so the empty answer of a retry that finds the target gone stands in for it.
var retriedDeletes = []string{
	"/api/2.1/unity-catalog/schemas/",
	"/api/2.0/repos/",
	"/api/2.0/alerts/",
}

// isRetriableWrite reports whether r is a write that leaves the same result however many times
// it is applied, so that a failed attempt the backend may have applied can be sent again. Its
// body must be replayable (GetBody), which the SDK gives every request whose body it holds in
// memory.
//
// The writes are listed one by one rather than by method, since a POST or PATCH may add to what
// is there. So are the DELETEs: a retried one that finds the target gone succeeds with an empty
// answer, which is wrong for a DELETE that returns a long-running operation to wait on, such as
// the postgres deletes.
func isRetriableWrite(r *http.Request) bool {
	if r.Body != nil && r.Body != http.NoBody && r.GetBody == nil {
		return false
	}
	path := r.URL.Path
	switch r.Method {
	case http.MethodDelete:
		return slices.ContainsFunc(retriedDeletes, func(prefix string) bool { return strings.HasPrefix(path, prefix) })
	case http.MethodPut:
		// Both replace what is there: an object's whole access control list, and the webhook
		// trigger named in the body (an upsert).
		return strings.HasPrefix(path, "/api/2.0/permissions/") || path == "/api/2.0/git-webhooks"
	case http.MethodPost:
	default:
		return false
	}
	switch path {
	case
		// Succeed when the directory exists.
		"/api/2.0/workspace/mkdirs",
		"/api/2.0/dbfs/mkdirs",
		// Set the whole value: a secret, a job's settings, a policy's definition.
		"/api/2.0/secrets/put",
		"/api/2.2/jobs/reset",
		"/api/2.0/policies/clusters/edit",
		// Canceling a run that is already canceled or done is accepted.
		"/api/2.2/jobs/runs/cancel",
		// Only checks the config.
		"/api/2.0/ai-training/config:validate":
		return true
	}
	// A retry of a delete that finds the target gone succeeds: RoundTrip turns that 404 into a
	// success for the retries it makes, and RetriedDelete for those of the SDK.
	if slices.Contains(postDeletes, path) {
		return true
	}
	// Publishes the dashboard's current draft, the same each time.
	return strings.HasPrefix(path, "/api/2.0/lakeview/dashboards/") && strings.HasSuffix(path, "/published")
}
