// Package retry retries calls that fail with transient server errors the SDK does not retry itself.
package retry

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/databricks-sdk-go/apierr"
)

// MaxRetries is the number of additional attempts made after the first one fails.
const MaxRetries = 2

// IntervalMsVariable names the environment variable that overrides the pause between attempts.
const IntervalMsVariable = "DATABRICKS_BUNDLE_RETRY_INTERVAL_MS"

const defaultInterval = 15 * time.Second

// interval returns the pause between attempts: the override in milliseconds if set and valid, 15s otherwise.
func interval(ctx context.Context) time.Duration {
	return Interval(ctx, defaultInterval)
}

// Interval returns the override from IntervalMsVariable if set and valid, d otherwise. It lets
// callers with their own pause, like libs/httptransport.RetryReads, keep tests fast.
func Interval(ctx context.Context, d time.Duration) time.Duration {
	v, ok := env.Lookup(ctx, IntervalMsVariable)
	if !ok {
		return d
	}
	ms, err := strconv.Atoi(v)
	if err != nil {
		return d
	}
	return time.Duration(ms) * time.Millisecond
}

// IsTransient returns true for 5xx and 408 errors that the SDK did not already retry, for the
// SDK's client-side inactivity timeout, and for an HTTP/2 connection closed by its health check.
// The SDK retries 504s matching its allTransientErrors patterns (e.g. "deadline exceeded");
// this covers the remaining 504s like TEMPORARILY_UNAVAILABLE.
func IsTransient(ctx context.Context, err error) bool {
	if IsInactivityTimeout(err) || IsConnectionLost(err) {
		return true
	}
	apiErr, ok := errors.AsType[*apierr.APIError](err)
	if !ok {
		return false
	}
	if apiErr.IsRetriable(ctx) {
		// Already handled by SDK
		return false
	}
	return apiErr.StatusCode >= 500 || apiErr.StatusCode == http.StatusRequestTimeout
}

// IsInactivityTimeout reports whether the SDK gave up on a request because the server sent nothing
// for HTTPTimeout ("request timed out after 1m30s of inactivity"). The SDK does not retry it. The
// workspace files API stalls like this for a few minutes at a time; the server may or may not have
// applied the request, which is the same uncertainty as a 504.
//
// We match the message because the SDK builds it with fmt.Errorf in httpclient/api_client.go
// and exports no sentinel error or type for it.
func IsInactivityTimeout(err error) bool {
	urlErr, ok := errors.AsType[*url.Error](err)
	if !ok {
		return false
	}
	msg := urlErr.Err.Error()
	return strings.HasPrefix(msg, "request timed out after ") && strings.HasSuffix(msg, " of inactivity")
}

// connectionLostMessage is the error net/http gives when the HTTP/2 health check closes a
// connection whose ping went unanswered.
const connectionLostMessage = "http2: client connection lost"

// IsConnectionLost reports whether the HTTP/2 health check closed the connection because a ping went
// unanswered (see libs/httptransport). It replaces the inactivity timeout for a request on
// a dead connection, with the same uncertainty about whether the server applied it, and the retry
// goes out on a new connection.
//
// We match the message because net/http builds it with errors.New in closeForLostPing and exports
// no sentinel error or type for it.
func IsConnectionLost(err error) bool {
	urlErr, ok := errors.AsType[*url.Error](err)
	return ok && urlErr.Err.Error() == connectionLostMessage
}

// IsResponseBodyEOF reports whether the connection closed while the SDK read a response body. Other
// unexpected EOFs, such as a truncated local file, do not match.
//
// We match the wrapper message because the SDK builds it with fmt.Errorf in common/response.go and
// httpclient/response.go and exports no sentinel error or type for it.
func IsResponseBodyEOF(err error) bool {
	for ; err != nil; err = errors.Unwrap(err) {
		if !errors.Is(errors.Unwrap(err), io.ErrUnexpectedEOF) {
			continue
		}
		msg := err.Error()
		if strings.HasPrefix(msg, "response body: ") || strings.HasPrefix(msg, "failed to read response body: ") {
			return true
		}
	}
	return false
}

// transientReadMessages are the transport errors, matched by message, that are worth retrying on
// an idempotent call:
//   - REFUSED_STREAM, the HTTP/2 refusal in issue #6472, where the server refused the stream before
//     processing the request.
//   - unexpected EOF, where the connection was cut mid-response. Observed on GET /clusters/get and
//     POST /workspace-files/import-file.
var transientReadMessages = []string{"REFUSED_STREAM", "unexpected EOF"}

// IsTransientRead returns true for errors worth retrying on an idempotent call (a read or an
// overwriting write): the transient server errors IsTransient covers, plus the transport errors
// in transientReadMessages. The SDK already retries the transport errors it recognizes
// (connection reset/refused, i/o timeout, TLS handshake) for its full RetryTimeout, so retrying
// every *url.Error would restart that multi-minute loop; these are the gaps it leaves. net/http
// bundles unexported http2 types, so we match the message, as the SDK does for its own transient
// url errors. It also covers a response body cut off mid-read (isCutBody), which the SDK returns
// outside any *url.Error.
func IsTransientRead(ctx context.Context, err error) bool {
	if IsTransient(ctx, err) || isCutBody(err) {
		return true
	}
	return IsTransientReadTransport(err)
}

// IsTransientReadTransport matches the transport failures the SDK does not retry on reads.
func IsTransientReadTransport(err error) bool {
	if _, ok := errors.AsType[*url.Error](err); !ok {
		return false
	}
	return slices.ContainsFunc(transientReadMessages, func(m string) bool {
		return strings.Contains(err.Error(), m)
	})
}

// isCutBody reports whether err is a response body cut off mid-read: the connection closed early
// (unexpected EOF), an HTTP/2 stream reset, a TCP reset, or a connection the HTTP/2 health check
// dropped (see IsConnectionLost). libs/httptransport.RetryReads retries these for reads outside
// retry.With, and the SDK returns them as "response body: <error>". Beyond the dropped connection,
// it matches what libs/hostmetadata treats as a closed connection. The http2 errors are matched by
// message, as httptransport.IsStreamError does, since net/http bundles the http2 types.
func isCutBody(err error) bool {
	if err == nil {
		return false
	}
	// A failure before the body, such as a reset while sending the request, comes in a *url.Error
	// and the SDK already retried it.
	if _, ok := errors.AsType[*url.Error](err); ok {
		return false
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	msg := err.Error()
	if errors.Is(err, io.ErrUnexpectedEOF) || strings.Contains(msg, "stream error: stream ID ") || strings.HasSuffix(msg, connectionLostMessage) {
		return true
	}
	opErr, ok := errors.AsType[*net.OpError](err)
	return ok && opErr.Op == "read"
}

// StatusCanceled is the non-standard status the API returns with CANCELLED when the backend
// cancels its own handling of a request.
const StatusCanceled = 499

// IsServiceStatus reports HTTP statuses that can indicate a transient service failure. Unlike
// IsTransient, which only adds retries the SDK doesn't do, it includes 429 (the SDK retries it
// itself) and excludes 501 (the API is not enabled in the workspace).
func IsServiceStatus(status int) bool {
	return status == http.StatusRequestTimeout || status == http.StatusTooManyRequests ||
		(status >= http.StatusInternalServerError && status != http.StatusNotImplemented)
}

// oauthTokenStatuses are the transient statuses the SDK's refresh client reports as an apierr
// sentinel instead of an HTTP error.
var oauthTokenStatuses = []int{http.StatusTooManyRequests, http.StatusInternalServerError, http.StatusServiceUnavailable, http.StatusGatewayTimeout}

// OAuthTokenStatus matches any error unwrapping to a transient OAuth token sentinel from the SDK.
// Callers must check *apierr.APIError first, since it may unwrap to a sentinel for a different status.
func OAuthTokenStatus(err error) (int, bool) {
	for _, status := range oauthTokenStatuses {
		if sentinel, ok := apierr.ByStatusCode(status); ok && errors.Is(err, sentinel) {
			return status, true
		}
	}
	return 0, false
}

// CutBodyError is the error With returns for a response body cut off mid-read. The bare unexpected
// EOF also comes from decoding a truncated local file, so callers need the mark to tell them apart.
// Error and Unwrap pass the wrapped error through unchanged.
type CutBodyError struct {
	Err error
}

func (e CutBodyError) Error() string { return e.Err.Error() }
func (e CutBodyError) Unwrap() error { return e.Err }

// With retries fn while check returns true for the error, up to MaxRetries times. An error it
// gives up on is a CutBodyError if it is a response body cut off mid-read.
//
// A read's fn makes its calls with the context it is given: that context tells
// libs/httptransport.RetryReads to leave the retries to With, so a read that keeps failing is sent
// MaxRetries+1 times, not that many times per attempt, and keeps With's longer schedule. A write's
// fn ignores it and uses the caller's context, so that the reads the write makes along the way,
// such as waiting for the resource, keep the transport's retries.
func With[T any](ctx context.Context, check func(context.Context, error) bool, fn func(context.Context) (T, error)) (T, error) {
	fnCtx := context.WithValue(ctx, retriedByCallerKey{}, true)
	for attempt := 0; ; attempt++ {
		result, err := fn(fnCtx)
		if err == nil {
			return result, nil
		}
		if attempt >= MaxRetries || !check(ctx, err) {
			if isCutBody(err) {
				err = CutBodyError{Err: err}
			}
			return result, err
		}
		if err := Pause(ctx, err); err != nil {
			var zero T
			return zero, err
		}
	}
}

type retriedByCallerKey struct{}

// RetriedByCaller reports whether ctx comes from With, whose caller retries the call itself.
func RetriedByCaller(ctx context.Context) bool {
	v, _ := ctx.Value(retriedByCallerKey{}).(bool)
	return v
}

// Delete retries a delete while it fails with a transient error, up to MaxRetries times. An error
// that isMissing accepts counts as success on a retry, since the earlier attempt may have deleted
// the target before its response was lost. On the first attempt that error is returned, since
// nothing says the target was ever deleted.
func Delete(ctx context.Context, isMissing func(error) bool, fn func() error) error {
	retried := false
	_, err := With(ctx, IsTransient, func(context.Context) (struct{}, error) {
		err := fn()
		if retried && isMissing(err) {
			return struct{}{}, nil
		}
		retried = true
		return struct{}{}, err
	})
	return err
}

// Pause reports that the call that failed with err is retried and waits out the pause between
// attempts, for callers that run their own retry loop. It returns ctx.Err() if ctx is done first.
func Pause(ctx context.Context, err error) error {
	return PauseFor(ctx, err, interval(ctx))
}

// PauseFor is Pause with a pause of d.
func PauseFor(ctx context.Context, err error, d time.Duration) error {
	log.Warnf(ctx, "%s", retryMessage(err))
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d):
		return nil
	}
}

// retryMessage describes the error that triggered a retry.
func retryMessage(err error) string {
	// The "retrying after " prefix is what acceptance tests suppress (SuppressLines.warn_retry).
	msg := "retrying after " + err.Error()
	if apiErr, ok := errors.AsType[*apierr.APIError](err); ok {
		endpoint := ""
		if e := diag.FormatAPIErrorEndpoint(apiErr); e != "" {
			endpoint = " from " + e
		}
		status := diag.FormatAPIErrorStatus(apiErr)
		msg = fmt.Sprintf("retrying after %s%s", status, endpoint)
		// Include the context the caller added to the error, e.g. the path of the file being written.
		if err.Error() != apiErr.Error() {
			msg += ": " + err.Error()
		}
	}
	return msg
}
