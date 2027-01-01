package pipelines

import (
	"context"
	"testing"
	"time"

	"github.com/databricks/cli/bundle/run"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/retry"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// cancelRecorder records the options its Cancel receives; the other Runner methods are not called.
type cancelRecorder struct {
	run.Runner
	got run.CancelOptions
	err error
	// onFakeClock is whether Cancel's context had the fake clock on.
	onFakeClock bool
}

func (r *cancelRecorder) Cancel(ctx context.Context, opts run.CancelOptions) error {
	r.got = opts
	r.onFakeClock = retry.OnFakeClock(ctx)
	return r.err
}

func TestCancelWithTimeoutPassesOptions(t *testing.T) {
	for _, opts := range []StopCommandOpts{
		{},
		{NoWait: true},
		{Timeout: 48 * time.Hour},
	} {
		r := &cancelRecorder{}
		require.NoError(t, cancelWithTimeout(t.Context(), r, "my_pipeline", opts))
		assert.Equal(t, run.CancelOptions{NoWait: opts.NoWait, Timeout: opts.Timeout}, r.got)
	}
}

func TestCancelWithTimeoutWaitsOnRealTime(t *testing.T) {
	ctx := env.Set(t.Context(), retry.FakeClockVariable, "1")
	for _, tc := range []struct {
		opts StopCommandOpts
		fake bool
	}{
		{opts: StopCommandOpts{}, fake: true},
		{opts: StopCommandOpts{NoWait: true}, fake: true},
		{opts: StopCommandOpts{Timeout: time.Minute}, fake: false},
	} {
		r := &cancelRecorder{}
		require.NoError(t, cancelWithTimeout(ctx, r, "my_pipeline", tc.opts))
		assert.Equal(t, tc.fake, r.onFakeClock, "%+v", tc.opts)
	}
}
