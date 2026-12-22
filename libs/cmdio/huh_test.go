package cmdio_test

import (
	"bytes"
	"io"
	"strings"
	"testing"
	"time"

	"charm.land/huh/v2"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRunHuhFieldUsesContextIO(t *testing.T) {
	// TERM=dumb in the context makes huh run the form in accessible mode,
	// without a program, whatever the process's TERM is.
	t.Run("program", func(t *testing.T) {
		assertHuhFieldUsesContextIO(t, "xterm-256color")
	})
	t.Run("accessible", func(t *testing.T) {
		assertHuhFieldUsesContextIO(t, "dumb")
	})
}

func assertHuhFieldUsesContextIO(t *testing.T, term string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	opts := cmdio.TestOptions{PromptSupported: true, Environ: map[string]string{"TERM": term}}
	ctx := cmdio.InContext(t.Context(), cmdio.NewTestIOWith(strings.NewReader("hello\r"), &stdout, &stderr, opts))

	var value string
	err := cmdio.RunHuhField(ctx, huh.NewInput().Title("Name").Value(&value))
	require.NoError(t, err)

	// The answer is read from the context's input and the form draws on its
	// stderr. The form quits before its first frame, so only the terminal
	// setup sequences reach stderr.
	assert.Equal(t, "hello", value)
	assert.Empty(t, stdout.String())
	assert.NotEmpty(t, stderr.String())
}

// Under the kitty keyboard protocol Shift+Enter, Shift+Backspace and
// Shift+Delete arrive as their own keys (CSI code ; modifiers u), and a lock
// key adds its bit to the modifiers: Shift is 2, Shift with Caps Lock is 66.
func TestRunHuhFieldShiftKeysActAsPlainKeys(t *testing.T) {
	tests := []struct {
		name  string
		typed string
		want  string
	}{
		{
			name:  "shift+enter submits",
			typed: "hello\x1b[13;2u",
			want:  "hello",
		},
		{
			name:  "shift+enter with caps lock submits",
			typed: "hello\x1b[13;66u",
			want:  "hello",
		},
		{
			name:  "shift+backspace deletes",
			typed: "hellox\x1b[127;2u\x1b[13;2u",
			want:  "hello",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			in, inW := io.Pipe()
			defer inW.Close()
			ctx := cmdio.InContext(t.Context(), cmdio.NewTestIO(in, &stdout, &stderr))

			// The chord ending tt.typed submits the field, so the keys typed
			// after it never reach the form. Without that, they would turn
			// the value into "hello!".
			go func() {
				_, _ = inW.Write([]byte(tt.typed))
				time.Sleep(time.Second)
				_, _ = inW.Write([]byte("!\r"))
			}()

			var value string
			err := cmdio.RunHuhField(ctx, huh.NewInput().Title("Name").Value(&value))
			require.NoError(t, err)
			assert.Equal(t, tt.want, value)
		})
	}
}

// Without a terminal there is no answer to the form's background query, so
// the theme stays the dark one the form assumes until an answer arrives, and
// the form still completes.
func TestRunHuhFieldWithoutTerminalAssumesDarkTheme(t *testing.T) {
	var stdout, stderr bytes.Buffer
	ctx := cmdio.InContext(t.Context(), cmdio.NewTestIO(strings.NewReader("\r"), &stdout, &stderr))

	var calls int
	var dark bool
	theme := huh.ThemeFunc(func(isDark bool) *huh.Styles {
		calls++
		dark = isDark
		return huh.ThemeBase(isDark)
	})
	// Enter picks the button for the current value, so it starts on Yes.
	yes := true
	err := cmdio.RunHuhField(ctx, huh.NewConfirm().Title("Continue?").Value(&yes).WithTheme(theme))
	require.NoError(t, err)
	assert.True(t, yes)
	assert.Positive(t, calls)
	assert.True(t, dark)
}

// Ctrl+C is huh's quit key; the form reports it as huh.ErrUserAborted, as
// Form.Run does.
func TestRunHuhFieldCtrlCAborts(t *testing.T) {
	var stdout, stderr bytes.Buffer
	ctx := cmdio.InContext(t.Context(), cmdio.NewTestIO(strings.NewReader("\x03"), &stdout, &stderr))

	var value string
	err := cmdio.RunHuhField(ctx, huh.NewInput().Title("Name").Value(&value))
	assert.ErrorIs(t, err, huh.ErrUserAborted)
}
