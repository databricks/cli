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
	"syscall"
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
	if errors.Is(err, ErrNotRepeatable) {
		return false
	}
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

// windowsConnectionReset is WSAECONNRESET ("An existing connection was forcibly closed by the
// remote host"). The SDK retries a reset by matching the Unix text "connection reset by peer",
// which Windows does not use. No Unix errno has this value, so the check only matches on Windows.
const windowsConnectionReset = syscall.Errno(10054)

// IsTransientRead returns true for errors worth retrying on an idempotent call (a read or an
// overwriting write): the transient server errors IsTransient covers, plus the transport errors
// in transientReadMessages, a bare EOF and a connection reset on Windows. A bare EOF means the
// server closed the connection during the TLS handshake (seen on GET /preview/scim/v2/Me), or,
// over HTTP/1.1, before responding; HTTP/2 reports a cut mid-request as "unexpected EOF". The SDK
// already retries the transport errors it recognizes
// (connection reset/refused, i/o timeout, TLS handshake) for its full RetryTimeout, so retrying
// every *url.Error would restart that multi-minute loop; these are the gaps it leaves. net/http
// bundles unexported http2 types, so we match the message, as the SDK does for its own transient
// url errors. It also covers a response body cut off mid-read (isCutBody), which the SDK returns
// outside any *url.Error.
func IsTransientRead(ctx context.Context, err error) bool {
	if errors.Is(err, ErrNotRepeatable) {
		return false
	}
	if IsTransient(ctx, err) || isCutBody(err) {
		return true
	}
	if _, ok := errors.AsType[*url.Error](err); !ok {
		return false
	}
	if errors.Is(err, io.EOF) || errors.Is(err, windowsConnectionReset) {
		return true
	}
	return slices.ContainsFunc(transientReadMessages, func(m string) bool {
		return strings.Contains(err.Error(), m)
	})
}

// IsConnectionLost reports whether the HTTP/2 health check closed the connection, before the
// response arrived (isConnectionLost) or while its body was read (isCutBody). The check takes
// about 45s to notice a dead connection, which callers with a time budget may need to allow for.
func IsConnectionLost(err error) bool {
	return isConnectionLost(err) || (isCutBody(err) && strings.HasSuffix(err.Error(), connectionLostMessage))
}

// isCutBody reports whether err is a response body cut off mid-read: the connection closed early
// (unexpected EOF), an HTTP/2 stream reset, a TCP reset, or a connection the HTTP/2 health check
// dropped (see isConnectionLost). libs/httptransport.RetryReads retries these for reads outside
// retry.With, and the SDK returns them as "response body: <error>". Beyond the dropped connection,
// it matches what libs/hostmetadata treats as a closed connection. The http2 errors are matched by
// message, since net/http bundles the http2 types: the message of one link of the chain, unlike
// httptransport.IsStreamError, which matches a substring of the whole message.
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
	if errors.Is(err, io.ErrUnexpectedEOF) || hasTransportLink(err) {
		return true
	}
	opErr, ok := errors.AsType[*net.OpError](err)
	return ok && opErr.Op == "read"
}

// hasTransportLink reports whether a link of err's chain is itself an HTTP/2 stream reset or a
// connection the health check dropped. A message that only quotes one, such as the status message
// of a terminal state in an SDK waiter's "failed to reach X, got FAILED: <message>", is not a
// failed read.
func hasTransportLink(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	if msg == connectionLostMessage || strings.HasPrefix(msg, "stream error: stream ID ") {
		return true
	}
	// Each link is checked on its own, so the walk asserts the unwrap methods of err itself
	// instead of searching the chain with errors.As.
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		return slices.ContainsFunc(joined.Unwrap(), hasTransportLink)
	}
	return hasTransportLink(errors.Unwrap(err))
}

// With retries fn while check returns true for the error, up to MaxRetries times.
//
// A read's fn makes its calls with the context it is given: that context tells
// libs/httptransport.RetryReads to leave the retries to With, so a read that keeps failing is sent
// MaxRetries+1 times, not that many times per attempt, and keeps With's longer schedule. A write's
// fn ignores it and uses the caller's context, so that the reads the write makes along the way,
// such as waiting for the resource, keep the transport's retries. So may a read that wants the
// transport's short retries of a 500 on every attempt, such as iamutil.GetCurrentUser. A write that
// With repeats marks that context with [WithWritesRetried], so that the transport does not also
// repeat its writes. An error marked [ErrNotRepeatable] is never repeated, whatever check says.
func With[T any](ctx context.Context, check func(context.Context, error) bool, fn func(context.Context) (T, error)) (T, error) {
	return WithPause(ctx, DefaultInterval, check, fn)
}

// WithPause is With with pause between attempts instead of the default 15s, for callers whose
// time budget a 15s pause would outlast. IntervalMsVariable overrides it as it does With's.
func WithPause[T any](ctx context.Context, pause time.Duration, check func(context.Context, error) bool, fn func(context.Context) (T, error)) (T, error) {
	fnCtx := context.WithValue(ctx, retriedByCallerKey{}, true)
	for attempt := 0; ; attempt++ {
		result, err := fn(fnCtx)
		if err == nil || attempt >= MaxRetries || errors.Is(err, ErrNotRepeatable) || !check(ctx, err) {
			return result, err
		}
		// A call cut off by ctx, such as a parallel upload after another one failed, is not retried
		// and gets no retry warning.
		if ctx.Err() != nil {
			var zero T
			return zero, ctx.Err()
		}
		if err := PauseFor(ctx, err, Interval(ctx, pause)); err != nil {
			var zero T
			return zero, err
		}
	}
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

// Wait runs poll, an SDK waiter's Poll (see SDKPoll) or one that pauses with Sleep on the context
// it is given, which reads a resource until it reaches its target state, calling onProgress (if
// set) on every poll, and starts it again when it fails with an error
// IsTransientRead accepts. The SDK waiters give up on the first failed GET, so a dropped
// connection (unexpected EOF, http2: client connection lost) would fail the command while the
// resource goes on; polling again only reads it. A wait can take hours, so the retry budget
// counts consecutive failures: it starts over once a poll succeeds. Restarts, and the pauses
// before them, get what is left of timeout; what names the resource in the error once none is left.
//
// Wait sits on top of libs/httptransport.RetryReads: poll sends its GETs with the context the
// waiter was built with, which Wait cannot mark. Unless that context comes from With, the
// transport still repeats a cut-off body twice within each poll, on its 1s and 2s pauses, before
// Wait sees it. A connection lost before the response reaches Wait at once, since neither the SDK
// nor the transport repeats it.
//
// When the polls keep failing, the error Wait returns is not transient for IsTransient and
// IsTransientRead (see [ErrWaitGaveUp]), so a caller that retries the whole operation on those
// does not send the write that started the wait again.
func Wait[T any](ctx context.Context, timeout time.Duration, what string, poll func(context.Context, time.Duration, func(*T)) (*T, error), onProgress func(*T)) (*T, error) {
	ctx, deadline := StartDeadline(ctx, timeout)
	// The first poll gets all of timeout, as the SDK waiter's Get would.
	remaining := timeout
	failures := 0
	for {
		if remaining <= 0 {
			// The SDK reads a timeout of 0 as its 20-minute default and a negative one as no timeout.
			return nil, fmt.Errorf("timed out after %s waiting for %s", timeout, what)
		}
		polled := false
		result, err := poll(ctx, remaining, func(v *T) {
			polled = true
			if onProgress != nil {
				onProgress(v)
			}
		})
		if err == nil || !IsTransientRead(ctx, err) {
			return result, err
		}
		if polled {
			failures = 0
		}
		failures++
		if failures > MaxRetries {
			return nil, &waitGaveUpError{err: err}
		}
		if err := PauseFor(ctx, err, min(interval(ctx), deadline.Remaining())); err != nil {
			return nil, err
		}
		remaining = deadline.Remaining()
	}
}

// SDKPoll adapts an SDK waiter's Poll, which takes no context and times its pauses itself, to Wait.
func SDKPoll[T any](poll func(time.Duration, func(*T)) (*T, error)) func(context.Context, time.Duration, func(*T)) (*T, error) {
	return func(_ context.Context, timeout time.Duration, callback func(*T)) (*T, error) {
		return poll(timeout, callback)
	}
}

// ErrWaitGaveUp matches, with errors.Is, the error of a Wait whose polls kept failing with
// transient read errors.
var ErrWaitGaveUp = errors.New("gave up polling")

// waitGaveUpError is the last poll error of a Wait that gave up. Its text is that error's, and it
// unwraps to it, but IsTransient and IsTransientRead reject it: the operation that started the
// wait was accepted, and repeating it would send its write again.
type waitGaveUpError struct {
	err error
}

func (e *waitGaveUpError) Error() string { return e.err.Error() }

func (e *waitGaveUpError) Unwrap() error { return e.err }

func (e *waitGaveUpError) Is(target error) bool {
	return target == ErrWaitGaveUp || target == ErrNotRepeatable
}

// ErrNotRepeatable matches, with errors.Is, the error of an operation that sent a write which may
// have been applied, such as a Wait that gave up or one that NotRepeatable marks. IsTransient and
// IsTransientRead reject it and With does not repeat it, so a caller that retries the whole
// operation does not send the write again.
var ErrNotRepeatable = errors.New("not repeatable")

// NotRepeatable marks err, from a write that may have been applied, as ErrNotRepeatable. Its text
// is err's, and it unwraps to err.
func NotRepeatable(err error) error {
	if err == nil {
		return nil
	}
	return &notRepeatableError{err: err}
}

type notRepeatableError struct {
	err error
}

func (e *notRepeatableError) Error() string { return e.err.Error() }

func (e *notRepeatableError) Unwrap() error { return e.err }

func (e *notRepeatableError) Is(target error) bool { return target == ErrNotRepeatable }

// Pause reports that the call that failed with err is retried and waits out the pause between
// attempts, for callers that run their own retry loop. It returns ctx.Err() if ctx is done first.
func Pause(ctx context.Context, err error) error {
	return PauseFor(ctx, err, interval(ctx))
}

// PauseFor is Pause with a pause of d.
func PauseFor(ctx context.Context, err error, d time.Duration) error {
	log.Warnf(ctx, "%s", retryMessage(err))
	return Sleep(ctx, d)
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
