package cmdiotest_test

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"

	"charm.land/huh/v2"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/cmdio/cmdiotest/termtest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// runConfirm runs a Confirm field through RunHuhField with a theme that
// records the background huh last resolved it for. The form's program asks
// the terminal for its background (OSC 11), and the responder answers it.
func runConfirm(t *testing.T, responder *termtest.Responder) (*termtest.Term[bool], *atomic.Bool) {
	t.Helper()
	var dark atomic.Bool
	theme := huh.ThemeFunc(func(isDark bool) *huh.Styles {
		dark.Store(isDark)
		return huh.ThemeBase(isDark)
	})
	tm := termtest.RunWith(t, termtest.Options{Responder: responder, StdinTTY: true}, func(ctx context.Context) (bool, error) {
		// Enter picks the button for the current value, so it starts on Yes.
		yes := true
		err := cmdio.RunHuhField(ctx, huh.NewConfirm().Title("Continue?").Value(&yes).WithTheme(theme))
		return yes, err
	})
	return tm, &dark
}

// TestHuhField_ThemeFollowsBackground checks that the answer to the form's
// background query reaches the field's theme: black makes it dark, white
// light. The reply is processed before Enter, so the frame drawn after it is
// the last call to the theme.
func TestHuhField_ThemeFollowsBackground(t *testing.T) {
	tests := []struct {
		name     string
		reply    string
		wantDark bool
	}{
		{name: "black", reply: "\x1b]11;rgb:0000/0000/0000\x1b\\", wantDark: true},
		{name: "white", reply: "\x1b]11;rgb:ffff/ffff/ffff\x1b\\", wantDark: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			responder := &termtest.Responder{Replies: map[string]string{"OSC 11": tt.reply}}
			tm, dark := runConfirm(t, responder)
			tm.WaitFor("Continue?")
			tm.WaitForReplies()
			tm.Type(termtest.KeyEnter)
			yes, err := tm.Result()
			require.NoError(t, err, "raw output: %q", tm.Raw())
			assert.True(t, yes)
			assert.Equal(t, tt.wantDark, dark.Load())
			assert.Contains(t, tm.SnapshotQueries(), "OSC 11")
		})
	}
}

// TestHuhField_QuitWaitsForReplies checks that a form is under the reply
// guard: when the terminal answers only after the user has submitted, the
// answers are still read by the program instead of being left for the shell.
func TestHuhField_QuitWaitsForReplies(t *testing.T) {
	t.Parallel()
	skipLeftoverOnWindows(t)
	tm := termtest.RunWith(t, termtest.Options{Responder: slowTerminal, CaptureLeftover: true, StdinTTY: true}, func(ctx context.Context) (string, error) {
		var value string
		err := cmdio.RunHuhField(ctx, huh.NewInput().Title("Name").Value(&value))
		return value, err
	})
	tm.WaitFor("Name")
	tm.Type("ab")
	tm.WaitFor("ab")
	tm.Type(termtest.KeyEnter)
	v, err := tm.Result()
	require.NoError(t, err, "raw output: %q", tm.Raw())
	assert.Equal(t, "ab", v)
	leftover, err := tm.Leftover()
	require.NoError(t, err)
	assert.Empty(t, leftover, "replies left for the shell: %q", leftover)
	queries := tm.SnapshotQueries()
	assert.Contains(t, queries, "OSC 11")
	assert.True(t, strings.HasSuffix(queries, "CPR"), "the guard's cursor request should be the last query, got:\n%s", queries)
}
