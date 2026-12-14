package cmdiotest_test

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"charm.land/huh/v2"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/cmdio/cmdiotest"
	"github.com/databricks/cli/libs/termemu"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// runConfirm runs a Confirm field through RunHuhField with a theme that
// records the background huh last resolved it for. The form's program asks
// the terminal for its background (OSC 11), and the responder answers it.
func runConfirm(t *testing.T, responder *cmdiotest.Responder) (*cmdiotest.Program[bool], *atomic.Bool) {
	t.Helper()
	var dark atomic.Bool
	theme := huh.ThemeFunc(func(isDark bool) *huh.Styles {
		dark.Store(isDark)
		return huh.ThemeBase(isDark)
	})
	tm := cmdiotest.StartOnPipetermWith(t, cmdiotest.Options{Responder: responder, StdinTTY: true}, func(ctx context.Context) (bool, error) {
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
		{
			name:     "black",
			reply:    "\x1b]11;rgb:0000/0000/0000\x1b\\",
			wantDark: true,
		},
		{
			name:     "white",
			reply:    "\x1b]11;rgb:ffff/ffff/ffff\x1b\\",
			wantDark: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			responder := &cmdiotest.Responder{Replies: map[string]string{"OSC 11": tt.reply}}
			tm, dark := runConfirm(t, responder)
			tm.WaitForScreen("Continue?")
			// The first frame can be drawn before the background query is
			// written; the replies that must land before Enter are its answer.
			waitForQuery(t, tm, "OSC 11")
			tm.WaitForReplies()
			tm.Type(termemu.KeyEnter)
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
	tm := cmdiotest.StartOnPipetermWith(t, cmdiotest.Options{Responder: slowTerminal, CaptureLeftover: true, StdinTTY: true}, func(ctx context.Context) (string, error) {
		var value string
		err := cmdio.RunHuhField(ctx, huh.NewInput().Title("Name").Value(&value))
		return value, err
	})
	tm.WaitForScreen("Name")
	tm.Type("ab")
	tm.WaitForScreen("ab")
	tm.Type(termemu.KeyEnter)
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

// waitForQuery waits until the program has sent the terminal query named q
// (as SnapshotQueries lists it).
func waitForQuery[T any](t *testing.T, tm *cmdiotest.Program[T], q string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !strings.Contains(tm.SnapshotQueries(), q) {
		if time.Now().After(deadline) {
			t.Fatalf("query %s not sent within 5s; queries:\n%s", q, tm.SnapshotQueries())
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// TestHuhField_UnthemedSelectReadableOnDark checks the default theme of a
// field that brings none: on a dark terminal its unselected options are drawn
// in the light gray huh v1 used (xterm 252), not the near-black (235) that huh
// v2.0.3's ThemeCharm picks for a dark background.
func TestHuhField_UnthemedSelectReadableOnDark(t *testing.T) {
	t.Parallel()
	responder := &cmdiotest.Responder{Replies: map[string]string{"OSC 11": "\x1b]11;rgb:0000/0000/0000\x1b\\"}}
	tm := cmdiotest.StartOnPipetermWith(t, cmdiotest.Options{Responder: responder, StdinTTY: true}, func(ctx context.Context) (string, error) {
		var picked string
		err := cmdio.RunHuhField(ctx, huh.NewSelect[string]().Title("Pick one").Options(huh.NewOptions("alpha", "beta")...).Value(&picked))
		return picked, err
	})
	tm.WaitForScreen("beta")
	waitForQuery(t, tm, "OSC 11")
	tm.WaitForReplies()
	tm.Type(termemu.KeyEnter)
	picked, err := tm.Result()
	require.NoError(t, err, "raw output: %q", tm.Raw())
	assert.Equal(t, "alpha", picked)
	raw := tm.Raw()
	assert.Contains(t, raw, "\x1b[38;5;252m", "unselected option should be drawn in 252")
	assert.NotContains(t, raw, "38;5;235", "no frame should draw text in 235 on a dark background")
}
