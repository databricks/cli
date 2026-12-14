package cmdiotest_test

import (
	"testing"

	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/termemu"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestSelectBaseline_FilterCursorEditing pins how the search filter responds
// to cursor-editing keys: ←/→, Home/End, Delete, Ctrl+W. The goldens capture
// which keys actually edit the filter buffer in the current model.
func TestSelectBaseline_FilterCursorEditing(t *testing.T) {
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

	tm.Type("alp")
	tm.Golden("02-after-typing-alp")

	tm.Type(termemu.KeyLeft)
	tm.Type(termemu.KeyLeft)
	tm.Type("X")
	tm.Golden("03-after-insert-mid")

	tm.Type(termemu.KeyHome)
	tm.Type("Y")
	tm.Golden("04-after-insert-at-start")

	tm.Type(termemu.KeyEnd)
	tm.Type("Z")
	tm.Golden("05-after-insert-at-end")

	tm.Type(termemu.KeyCtrlU)
	tm.Golden("06-after-ctrl-u")

	tm.Type("alpha")
	tm.Type(termemu.KeyCtrlW)
	tm.Golden("07-after-ctrl-w")

	tm.Type(termemu.KeyCtrlC)

	id, err := tm.Result()
	require.Error(t, err)
	assert.EqualError(t, err, "^C")
	assert.Empty(t, id)
}
