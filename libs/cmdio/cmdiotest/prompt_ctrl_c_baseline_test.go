package cmdiotest_test

import (
	"testing"

	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/cmdio/cmdiotest/termtest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestPromptBaseline_CtrlC pins Ctrl+C cancellation for RunPrompt. Mirrors
// the equivalent Secret test: error is returned, value is empty, snapshot
// captures any "^C" that the terminal echoed.
func TestPromptBaseline_CtrlC(t *testing.T) {
	t.Parallel()
	tm := termtest.NewPrompt(t, cmdio.PromptOptions{
		Label: "Workspace name",
	})
	tm.WaitFor("Workspace name")
	tm.Golden("01-empty")

	tm.Type("partial input")
	tm.Golden("02-after-typing")

	tm.Type(termtest.KeyCtrlC)

	v, err := tm.Result()
	require.Error(t, err)
	assert.EqualError(t, err, "^C")
	assert.Empty(t, v)
}

// TestPromptBaseline_EscCtrlC pins that Esc followed by Ctrl+C cancels when
// both arrive in one read, as they do under tmux's escape-time or over a slow
// link. Bubble Tea parses the pair as Alt+Ctrl+C.
func TestPromptBaseline_EscCtrlC(t *testing.T) {
	t.Parallel()
	tm := termtest.NewPrompt(t, cmdio.PromptOptions{
		Label: "Workspace name",
	})
	tm.WaitFor("Workspace name")

	tm.Type("partial input")
	tm.Type(termtest.KeyEsc + termtest.KeyCtrlC)

	v, err := tm.Result()
	assert.EqualError(t, err, "^C")
	assert.Empty(t, v)
}
