package cmdiotest_test

import (
	"testing"

	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/termemu"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Terminals with the kitty keyboard protocol or modifyOtherKeys enabled send
// Shift+Enter as its own key; prompt and select must still submit on it.
func TestPrompt_ShiftEnterSubmits(t *testing.T) {
	for name, seq := range map[string]string{
		"kitty":           "\x1b[13;2u",
		"modifyOtherKeys": "\x1b[27;2;13~",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			tm := newPrompt(t, cmdio.PromptOptions{Label: "Name"})
			tm.WaitForScreen("Name")
			tm.Type("ab")
			tm.WaitForScreen("ab")
			tm.Type(seq)
			v, err := tm.Result()
			require.NoError(t, err, "raw output: %q", tm.Raw())
			assert.Equal(t, "ab", v)
		})
	}
}

func TestSelect_ShiftEnterSubmits(t *testing.T) {
	t.Parallel()
	tm := newSelectOrdered(t, []cmdio.Tuple{
		{Name: "alpha", Id: "a"},
		{Name: "beta", Id: "b"},
	}, "Pick")
	tm.WaitForScreen("alpha")
	tm.Type(termemu.KeyDown)
	tm.Type("\x1b[13;2u")
	v, err := tm.Result()
	require.NoError(t, err, "raw output: %q", tm.Raw())
	assert.Equal(t, "b", v)
}
