package dms

import (
	"context"
	"time"

	"github.com/databricks/cli/libs/retry"
)

// bestEffortTimeout bounds one best-effort history step. The client otherwise retries a throttled
// request for 15 minutes, which would hold the deploy lock that long for data the command can do without.
const bestEffortTimeout = 30 * time.Second

// BestEffortTimeoutMsVariable overrides bestEffortTimeout in milliseconds. Acceptance tests set it
// low to show the budget cutting a retry loop short without waiting for it.
const BestEffortTimeoutMsVariable = "DATABRICKS_BUNDLE_DMS_BEST_EFFORT_TIMEOUT_MS"

// BestEffortTimeout is bestEffortTimeout, or the override if it is set to a positive number.
func BestEffortTimeout(ctx context.Context) time.Duration {
	return msOverride(ctx, BestEffortTimeoutMsVariable, bestEffortTimeout)
}

// BestEffortContext derives a context that expires after BestEffortTimeout.
func BestEffortContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return retry.WithTimeout(ctx, BestEffortTimeout(ctx))
}
