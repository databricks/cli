package cmdiotest_test

import (
	"testing"

	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/termemu"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestPromptBaseline_CtrlFCtrlB pins that Ctrl+F and Ctrl+B move the cursor
// one character forward and backward in [cmdio.RunPrompt], the same as the
// right and left arrow keys. The emacs-style bindings are de-facto aliases
// for the arrow keys; this test pins that equivalence.
func TestPromptBaseline_CtrlFCtrlB(t *testing.T) {
	t.Parallel()
	tm := newPrompt(t, cmdio.PromptOptions{
		Label: "Workspace name",
	})
	tm.WaitForScreen("Workspace name")
	tm.Type("hello")
	tm.Golden("01-cursor-end")

	tm.Type(termemu.KeyCtrlB)
	tm.Type(termemu.KeyCtrlB)
	tm.Golden("02-after-ctrl-b-twice")

	tm.Type(termemu.KeyCtrlF)
	tm.Golden("03-after-ctrl-f")

	tm.Type(termemu.KeyEnter)
	v, err := tm.Result()
	require.NoError(t, err, "raw output: %q", tm.Raw())
	assert.Equal(t, "hello", v)
}
