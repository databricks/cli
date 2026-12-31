package pipelines

import (
	"context"
	"testing"
	"time"

	"github.com/databricks/cli/bundle/run"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// cancelRecorder records the options its Cancel receives; the other Runner methods are not called.
type cancelRecorder struct {
	run.Runner
	got run.CancelOptions
	err error
}

func (r *cancelRecorder) Cancel(_ context.Context, opts run.CancelOptions) error {
	r.got = opts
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
