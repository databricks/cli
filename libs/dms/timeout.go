package dms

import (
	"context"
	"time"
)

// bestEffortTimeout bounds one best-effort history step. The client otherwise retries a throttled
// request for 15 minutes, which would hold the deploy lock that long for data the command can do without.
const bestEffortTimeout = 30 * time.Second

// BestEffortTimeoutMsVariable overrides bestEffortTimeout in milliseconds. Acceptance tests set it
// low to show the budget cutting a retry loop short without waiting for it.
const BestEffortTimeoutMsVariable = "DATABRICKS_BUNDLE_DMS_BEST_EFFORT_TIMEOUT_MS"

// BestEffortContext derives a context that expires after bestEffortTimeout, or the override if it
// is set to a positive number.
func BestEffortContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(ctx, msOverride(ctx, BestEffortTimeoutMsVariable, bestEffortTimeout))
}
