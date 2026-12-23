package dresources

import (
	"context"

	"github.com/databricks/cli/libs/retry"
)

// repeatTokenCreate sends a create request that carries an idempotency token again while it fails
// in a way that leaves it unknown whether the backend applied it (isUncertainCreateError). The
// backend answers a request whose token it has seen with what the first request created, so the
// repeat cannot create a second resource; a deploy of another bundle mints its own token, so it
// cannot get this one's resource either. The caller mints the token once, before the first
// attempt.
func repeatTokenCreate[T any](ctx context.Context, create func(ctx context.Context) (T, error)) (T, error) {
	// The create is a write, so it keeps the caller's context and with it the transport's read
	// retries for the reads it makes (see retry.With).
	return retry.With(ctx, isUncertainCreateError, func(context.Context) (T, error) {
		return create(ctx)
	})
}
