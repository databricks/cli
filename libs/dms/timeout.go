package dms

import (
	"context"
	"strconv"
	"time"

	"github.com/databricks/cli/libs/env"
)

// bestEffortTimeout bounds one best-effort history step. The client otherwise retries a throttled
// request for 15 minutes, which would hold the deploy lock that long for data the command can do without.
const bestEffortTimeout = 30 * time.Second

// BestEffortTimeoutMsVariable overrides bestEffortTimeout in milliseconds.
const BestEffortTimeoutMsVariable = "DATABRICKS_BUNDLE_DMS_BEST_EFFORT_TIMEOUT_MS"

// BestEffortContext derives a context that expires after bestEffortTimeout, or the override if it
// is set to a positive number.
func BestEffortContext(ctx context.Context) (context.Context, context.CancelFunc) {
	timeout := bestEffortTimeout
	if ms, err := strconv.Atoi(env.Get(ctx, BestEffortTimeoutMsVariable)); err == nil && ms > 0 {
		timeout = time.Duration(ms) * time.Millisecond
	}
	return context.WithTimeout(ctx, timeout)
}
