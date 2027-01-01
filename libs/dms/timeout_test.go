package dms

import (
	"context"
	"testing"
	"time"

	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/retry"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBestEffortContextEndsOnFakeTime(t *testing.T) {
	ctx := env.Set(t.Context(), retry.FakeClockVariable, "1")
	ctx = env.Set(ctx, BestEffortTimeoutMsVariable, "1000")
	ctx, cancel := BestEffortContext(ctx)
	defer cancel()

	// Two 600ms pauses outlast the 1s budget, as they would on the real clock.
	require.NoError(t, retry.Sleep(ctx, 600*time.Millisecond))
	assert.ErrorIs(t, retry.Sleep(ctx, 600*time.Millisecond), context.DeadlineExceeded)
}
