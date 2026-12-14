package cmdiotest_test

import (
	"fmt"
	"testing"

	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/termemu"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestSelectBaseline_CtrlFCtrlB pins that Ctrl+F and Ctrl+B page through
// the selection list — distinct from Ctrl+N / Ctrl+P which move by one
// item. The list has 12 items against the default 5-row viewport, so a
// single Ctrl+F should advance the highlighted item by roughly a page
// rather than a single row, and Ctrl+B should walk it back.
func TestSelectBaseline_CtrlFCtrlB(t *testing.T) {
	t.Parallel()
	items := make([]cmdio.Tuple, 0, 12)
	for i := 1; i <= 12; i++ {
		items = append(items, cmdio.Tuple{
			Name: fmt.Sprintf("item-%02d", i),
			Id:   fmt.Sprintf("id%02d", i),
		})
	}

	tm := newSelectOrdered(t, items, "Pick one")
	tm.WaitForScreen("Pick one")
	tm.WaitForScreen("item-01")
	tm.Golden("01-initial")

	tm.Type(termemu.KeyCtrlF)
	tm.Golden("02-after-ctrl-f")

	tm.Type(termemu.KeyCtrlF)
	tm.Golden("03-after-ctrl-f-twice")

	tm.Type(termemu.KeyCtrlB)
	tm.Golden("04-after-ctrl-b")

	tm.Type(termemu.KeyEnter)

	id, err := tm.Result()
	require.NoError(t, err, "raw output: %q", tm.Raw())
	assert.Equal(t, "id03", id, "snapshot:\n%s", tm.Snapshot().Text())
}
