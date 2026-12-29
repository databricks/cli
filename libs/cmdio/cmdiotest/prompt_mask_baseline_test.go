package cmdiotest_test

import (
	"testing"

	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/termemu"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestPromptBaseline_Mask pins runprompts behavior
// when configured with Mask='*'. This is the shape used by `databricks
// configure` for personal access token entry (cmd/configure/configure.go:46).
func TestPromptBaseline_Mask(t *testing.T) {
	t.Parallel()
	tm := newPrompt(t, cmdio.PromptOptions{
		Label: "Personal access token",
		Mask:  '*',
	})
	tm.WaitForScreen("Personal access token")
	tm.Golden("01-empty")

	tm.Type("dapi-secret")
	tm.Golden("02-after-typing")

	tm.Type(termemu.KeyBackspace)
	tm.Type(termemu.KeyBackspace)
	tm.Type(termemu.KeyBackspace)
	tm.Golden("03-after-backspace")

	tm.Type(termemu.KeyEnter)

	v, err := tm.Result()
	require.NoError(t, err, "raw output: %q", tm.Raw())
	assert.Equal(t, "dapi-sec", v, "snapshot:\n%s", tm.Snapshot().Text())
}
