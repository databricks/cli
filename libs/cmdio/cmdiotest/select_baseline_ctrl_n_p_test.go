package cmdiotest_test

import (
	"testing"

	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/termemu"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestSelectBaseline_CtrlNCtrlP pins that Ctrl+N and Ctrl+P move the
// selection down and up by one item — the same as the down and up arrow
// keys. This test pins that equivalence.
func TestSelectBaseline_CtrlNCtrlP(t *testing.T) {
	t.Parallel()
	tm := newSelectOrdered(t, []cmdio.Tuple{
		{Name: "alpha", Id: "a"},
		{Name: "beta", Id: "b"},
		{Name: "gamma", Id: "c"},
	}, "Pick one")
	tm.WaitForScreen("Pick one")
	tm.WaitForScreen("alpha")
	tm.Golden("01-initial")

	tm.Type(termemu.KeyCtrlN)
	tm.Type(termemu.KeyCtrlN)
	tm.Golden("02-after-ctrl-n-twice")

	tm.Type(termemu.KeyCtrlP)
	tm.Golden("03-after-ctrl-p")

	tm.Type(termemu.KeyEnter)

	id, err := tm.Result()
	require.NoError(t, err, "raw output: %q", tm.Raw())
	assert.Equal(t, "b", id, "snapshot:\n%s", tm.Snapshot().Text())
}
