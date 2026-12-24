package httptransport

import (
	"context"
	"errors"

	"github.com/databricks/cli/libs/retry"
	"github.com/databricks/databricks-sdk-go/apierr"
)

// IsUncertainWrite reports whether a write request failed in a way that leaves it unknown
// whether the backend applied it. Besides the transient errors retry.IsTransientRead covers,
// including a response cut off after the request was handled (observed on AI Gateway creates as
// "response body: stream error: stream ID N; INTERNAL_ERROR", 2026-11), these are:
//   - 499 CANCELLED: the backend canceled its own handling of the request (observed on model
//     provider service creates, 2026-11), possibly after the resource was written;
//   - an HTTP/2 stream reset before any response, e.g. `Post "https://...": stream error: stream
//     ID N; INTERNAL_ERROR`. It may come before or after the request was handled.
func IsUncertainWrite(ctx context.Context, err error) bool {
	if retry.IsTransientRead(ctx, err) {
		return true
	}
	if apiErr, ok := errors.AsType[*apierr.APIError](err); ok {
		// Match the status, not apierr.ErrCancelled: a mapped error_code takes precedence over it.
		return apiErr.StatusCode == statusCanceled
	}
	return IsStreamError(err)
}

// statusCanceled is the non-standard status the API uses for CANCELLED.
const statusCanceled = 499

// RepeatWithToken sends a write that carries an idempotency token again while it fails in a way
// that leaves it unknown whether the backend applied it (IsUncertainWrite). The backend answers a
// request whose token it has seen with what the first request made, so the repeat cannot make a
// second one; another caller mints its own token, so it cannot get this one's result either. The
// caller mints the token once, before the first attempt.
func RepeatWithToken[T any](ctx context.Context, write func(ctx context.Context) (T, error)) (T, error) {
	// The write keeps the caller's context and with it the transport's read retries for the reads
	// it makes, and for those of a waiter it returns (see retry.With).
	return retry.With(ctx, IsUncertainWrite, func(context.Context) (T, error) {
		return write(ctx)
	})
}
