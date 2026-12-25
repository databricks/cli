package dresources

import (
	"context"

	"github.com/databricks/cli/libs/httptransport"
)

// repeatTokenCreate sends a create request that carries an idempotency token again while it fails
// in a way that leaves it unknown whether the backend applied it (see httptransport.RepeatWithToken).
// A deploy of another bundle mints its own token, so it cannot get this one's resource. The caller
// mints the token once, before the first attempt.
func repeatTokenCreate[T any](ctx context.Context, create func(ctx context.Context) (T, error)) (T, error) {
	return httptransport.RepeatWithToken(ctx, create)
}
