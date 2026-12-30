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
	"github.com/databricks/databricks-sdk-go/retries"
)

// MaxRetries is the number of additional attempts made after the first one fails.
const MaxRetries = 2

// IntervalMsVariable names the environment variable that overrides the pause between attempts.
const IntervalMsVariable = "DATABRICKS_BUNDLE_RETRY_INTERVAL_MS"

// DefaultInterval is the pause between attempts of With.
const DefaultInterval = 15 * time.Second

// interval returns the pause between attempts: the override in milliseconds if set and valid, 15s otherwise.
func interval(ctx context.Context) time.Duration {
	return Interval(ctx, DefaultInterval)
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
	if isInactivityTimeout(err) || isConnectionLost(err) {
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

// isInactivityTimeout reports whether the SDK gave up on a request because the server sent nothing
// for HTTPTimeout ("request timed out after 1m30s of inactivity"). The SDK does not retry it. The
// workspace files API stalls like this for a few minutes at a time; the server may or may not have
// applied the request, which is the same uncertainty as a 504.
//
// We match the message because the SDK builds it with fmt.Errorf in httpclient/api_client.go
// and exports no sentinel error or type for it.
func isInactivityTimeout(err error) bool {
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

// isConnectionLost reports whether the HTTP/2 health check closed the connection because a ping went
// unanswered (see libs/httptransport). It replaces the inactivity timeout for a request on
// a dead connection, with the same uncertainty about whether the server applied it, and the retry
// goes out on a new connection.
//
// We match the message because net/http builds it with errors.New in closeForLostPing and exports
// no sentinel error or type for it.
func isConnectionLost(err error) bool {
	urlErr, ok := errors.AsType[*url.Error](err)
	return ok && urlErr.Err.Error() == connectionLostMessage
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
	if _, ok := errors.AsType[*url.Error](err); !ok {
		return false
	}
	return slices.ContainsFunc(transientReadMessages, func(m string) bool {
		return strings.Contains(err.Error(), m)
	})
}

// isCutBody reports whether err is a response body cut off mid-read: the connection closed early
// (unexpected EOF), an HTTP/2 stream reset, a TCP reset, or a connection the HTTP/2 health check
// dropped (see isConnectionLost). libs/httptransport.RetryReads retries these for reads outside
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
	// A server's answer, whose message may quote a transport error of its own.
	if _, ok := errors.AsType[*apierr.APIError](err); ok {
		return false
	}
	msg := err.Error()
	if errors.Is(err, io.ErrUnexpectedEOF) || strings.Contains(msg, "stream error: stream ID ") || strings.HasSuffix(msg, connectionLostMessage) {
		return true
	}
	opErr, ok := errors.AsType[*net.OpError](err)
	return ok && opErr.Op == "read"
}

// With retries fn while check returns true for the error, up to MaxRetries times.
//
// A read's fn makes its calls with the context it is given: that context tells
// libs/httptransport.RetryReads to leave the retries to With, so a read that keeps failing is sent
// MaxRetries+1 times, not that many times per attempt, and keeps With's longer schedule. A write's
// fn ignores it and uses the caller's context, so that the reads the write makes along the way,
// such as waiting for the resource, keep the transport's retries. A write that With repeats marks
// that context with [WithWritesRetried], so that the transport does not also repeat its writes.
func With[T any](ctx context.Context, check func(context.Context, error) bool, fn func(context.Context) (T, error)) (T, error) {
	return WithPause(ctx, DefaultInterval, check, fn)
}

// WithPause is With with pause between attempts instead of the default 15s, for callers whose
// time budget a 15s pause would outlast. IntervalMsVariable overrides it as it does With's.
func WithPause[T any](ctx context.Context, pause time.Duration, check func(context.Context, error) bool, fn func(context.Context) (T, error)) (T, error) {
	fnCtx := context.WithValue(ctx, retriedByCallerKey{}, true)
	for attempt := 0; ; attempt++ {
		result, err := fn(fnCtx)
		if err == nil || attempt >= MaxRetries || !check(ctx, err) {
			return result, err
		}
		if err := PauseFor(ctx, err, Interval(ctx, pause)); err != nil {
			var zero T
			return zero, err
		}
	}
}

// IsContinue reports whether err asks a retries poller to poll again: a retries.Err that does not
// halt. It is the predicate of the SDK's retries.Poll, which the SDK does not export.
func IsContinue(err error) bool {
	e, ok := errors.AsType[*retries.Err](err)
	return ok && !e.Halt
}

// Poll is the SDK's retries.Poll, except that a positive IntervalMsVariable replaces its pause
// between polls (one second, growing to ten, plus jitter), as it replaces With's pause. A test
// whose fake keeps a resource pending for a poll or two then doesn't sleep for seconds. Nothing
// caps the polls as MaxRetries caps With's attempts, so an override of 0 keeps the SDK's pause.
func Poll[T any](ctx context.Context, timeout time.Duration, fn func() (*T, *retries.Err)) (*T, error) {
	pause := Interval(ctx, -1)
	if pause <= 0 {
		return retries.Poll(ctx, timeout, fn)
	}
	// retries.New has no option to set its backoff, so the polls run as one attempt of it: it still
	// applies the timeout, and a poll left to repeat after the deadline makes it return
	// retries.ErrTimedOut.
	return retries.New[T](retries.WithTimeout(timeout), retries.WithRetryFunc(IsContinue)).Run(ctx, func(ctx context.Context) (*T, error) {
		for {
			result, err := fn()
			if err == nil {
				return result, nil
			}
			if err.Halt {
				return nil, err
			}
			select {
			case <-ctx.Done():
				return nil, err
			case <-time.After(pause):
			}
		}
	})
}

type retriedByCallerKey struct{}

type writesRetriedByCallerKey struct{}

// WithWritesRetried returns ctx for a call whose writes the caller repeats with With, while its
// reads, such as waiting for the result, are not repeated by the caller alone: the transport
// leaves the writes to the caller and still retries the reads. See With.
func WithWritesRetried(ctx context.Context) context.Context {
	return context.WithValue(ctx, writesRetriedByCallerKey{}, true)
}

// WritesRetriedByCaller reports whether the caller repeats the writes made with ctx: ctx comes from
// With or from WithWritesRetried.
func WritesRetriedByCaller(ctx context.Context) bool {
	v, _ := ctx.Value(writesRetriedByCallerKey{}).(bool)
	return v || RetriedByCaller(ctx)
}

// RetriedByCaller reports whether ctx comes from With, whose caller retries the call itself.
func RetriedByCaller(ctx context.Context) bool {
	v, _ := ctx.Value(retriedByCallerKey{}).(bool)
	return v
}

// Delete retries a delete while it fails with a transient error, up to MaxRetries times. An error
// that isMissing accepts counts as success on a retry, since the earlier attempt may have deleted
// the target before its response was lost. On the first attempt that error is returned, since
// nothing says the target was ever deleted.
//
// fn sends the delete with the context it is given, which [WithWritesRetried] marks: the transport
// leaves the retries of the delete to Delete, and still retries the reads fn makes along the way,
// such as checking that the target exists. Without them, a one-off failure on such a read would be
// repeated by Delete, whose retry then takes a missing target for one the first attempt deleted.
func Delete(ctx context.Context, isMissing func(error) bool, fn func(context.Context) error) error {
	// A delete leaves the same result however often it is applied, so the transport errors of a
	// read are worth repeating too, such as a response cut off after the backend applied it.
	return DeleteWith(ctx, IsTransientRead, isMissing, fn)
}

// DeleteWith is Delete repeating the delete while check returns true for its error, for a target
// that someone else may create again in the meantime, so that fewer failures are repeated.
func DeleteWith(ctx context.Context, check func(context.Context, error) bool, isMissing func(error) bool, fn func(context.Context) error) error {
	retried := false
	_, err := With(ctx, check, func(context.Context) (struct{}, error) {
		err := fn(WithWritesRetried(ctx))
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
