package cmdiotest_test

import (
	"testing"

	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/termemu"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestSelectBaseline_FilterCursor pins Select's behavior when the user has
// navigated to a non-first item, then types a filter query. Documents how
// the cursor moves into and out of filter mode.
func TestSelectBaseline_FilterCursor(t *testing.T) {
	t.Parallel()
	tm := newSelectOrdered(t, []cmdio.Tuple{
		{Name: "alpha", Id: "a"},
		{Name: "beta", Id: "b"},
		{Name: "gamma", Id: "g"},
		{Name: "delta", Id: "d"},
		{Name: "epsilon", Id: "e"},
	}, "Pick one")
	tm.WaitForScreen("Pick one")
	tm.WaitForScreen("alpha")
	tm.Golden("01-initial")

	tm.Type(termemu.KeyDown)
	tm.Type(termemu.KeyDown)
	tm.Golden("02-on-gamma")

	tm.Type("a")
	tm.Golden("03-after-filter-a")

	tm.Type(termemu.KeyBackspace)
	tm.Golden("04-after-clear-filter")

	tm.Type(termemu.KeyEnter)

	id, err := tm.Result()
	require.NoError(t, err, "raw output: %q", tm.Raw())
	assert.Equal(t, "a", id, "snapshot:\n%s", tm.Snapshot().Text())
}
