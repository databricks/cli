package cmdio_test

import (
	"bytes"
	"io"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/stretchr/testify/assert"
)

func TestLogProgressWritesWhenNotQuiet(t *testing.T) {
	ctx, stderr := cmdio.NewTestContextWithStderr(t.Context())

	cmdio.LogProgress(ctx, "Uploading bundle files")

	assert.Contains(t, stderr.String(), "Uploading bundle files")
}

func TestLogProgressSuppressedWhenQuiet(t *testing.T) {
	ctx, stderr := cmdio.NewTestContextWithStderr(t.Context())
	ctx = cmdio.WithQuiet(ctx)

	cmdio.LogProgress(ctx, "Uploading bundle files")

	assert.Empty(t, stderr.String())
}

// LogString is for results the user asked for, so -qq must not silence it.
func TestLogStringNotAffectedByQuiet(t *testing.T) {
	ctx, stderr := cmdio.NewTestContextWithStderr(t.Context())
	ctx = cmdio.WithQuiet(ctx)

	cmdio.LogString(ctx, "Resources: 1 created")

	assert.Contains(t, stderr.String(), "Resources: 1 created")
}

func TestLogStringEscapesControlCharacters(t *testing.T) {
	const line = "\x1b[32mRun\x1b[0m failed: no such file \"a\x1b]0;title\x07\x1b[2J\rb\"\nsecond line"

	// Colors off: colors are stripped, everything else is escaped.
	ctx, stderr := cmdio.NewTestContextWithStderr(t.Context())
	cmdio.LogString(ctx, line)
	assert.Equal(t, `Run failed: no such file "a\u001b]0;title\u0007\u001b[2J\rb"`+"\nsecond line\n", stderr.String())

	// Colors on: the colors in the line are kept.
	var colored bytes.Buffer
	ctx = cmdio.InContext(t.Context(), cmdio.NewTestIO(nil, io.Discard, &colored))
	cmdio.LogString(ctx, line)
	// The stderr writer re-encodes SGR for the stream's profile, so the form of
	// the reset differs; check the text and the color rather than exact bytes.
	assert.Equal(t, `Run failed: no such file "a\u001b]0;title\u0007\u001b[2J\rb"`+"\nsecond line\n", ansi.Strip(colored.String()))
	assert.Contains(t, colored.String(), "\x1b[32mRun")
}

func TestLogRawStringWritesAsIs(t *testing.T) {
	// A local process's progress line, with its own colors.
	const line = "progress 1/2\rprogress 2/2\x1b[K \x1b[32mok\x1b[0m"
	for _, tc := range []struct {
		name    string
		opts    cmdio.TestOptions
		colored bool
	}{
		// On a terminal with color it is passed through.
		{
			name:    "color terminal",
			opts:    cmdio.TestOptions{StderrTTY: true},
			colored: true,
		},
		// Without color, its escape sequences are removed, as LogString does.
		{
			name: "no color",
			opts: cmdio.TestOptions{StderrTTY: true, NoColor: true},
		},
		{
			name: "stderr redirected",
			opts: cmdio.TestOptions{StdoutTTY: true},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var stderr bytes.Buffer
			ctx := cmdio.InContext(t.Context(), cmdio.NewTestIOWith(nil, io.Discard, &stderr, tc.opts))

			cmdio.LogRawString(ctx, line)

			got := stderr.String()
			assert.Equal(t, "progress 1/2\rprogress 2/2 ok\n", ansi.Strip(got))
			assert.Equal(t, tc.colored, strings.Contains(got, "\x1b[K"), "erase kept: %q", got)
			assert.Equal(t, tc.colored, strings.Contains(got, "\x1b[32mok"), "color kept: %q", got)
		})
	}
}

// Callers style LogString input for stdout (cmdio.Yellow checks stdout), so
// the styles must follow stderr's color support: stripped when stderr has
// none, kept when it is a color terminal.
func TestLogStringStylesFollowStderrColor(t *testing.T) {
	styled := "\x1b[33mhost key changed\x1b[0m: \x1b[4mdocs\x1b[0m"
	const plain = "host key changed: docs"

	for _, tc := range []struct {
		name string
		opts cmdio.TestOptions
		// colored is whether the styles reach stderr. The writer re-encodes
		// SGR for the stream's profile, so the colored case checks the color
		// and the link rather than the exact bytes.
		colored bool
	}{
		{
			name: "stdout-tty-stderr-redirected",
			opts: cmdio.TestOptions{StdoutTTY: true},
		},
		{
			name: "both-tty-no-color",
			opts: cmdio.TestOptions{StdoutTTY: true, StderrTTY: true, NoColor: true},
		},
		{
			name: "both-tty-ci",
			opts: cmdio.TestOptions{
				StdoutTTY: true,
				StderrTTY: true,
				Environ:   map[string]string{"TERM": "xterm-256color", "CI": "true"},
			},
		},
		{
			name:    "both-tty-color",
			opts:    cmdio.TestOptions{StdoutTTY: true, StderrTTY: true},
			colored: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stderr := &bytes.Buffer{}
			ctx := cmdio.InContext(t.Context(), cmdio.NewTestIOWith(nil, io.Discard, stderr, tc.opts))

			cmdio.LogString(ctx, styled)

			got := stderr.String()
			assert.Equal(t, plain+"\n", ansi.Strip(got))
			assert.Equal(t, tc.colored, strings.Contains(got, "\x1b[33m"), "yellow kept: %q", got)
			assert.Equal(t, tc.colored, strings.Contains(got, "\x1b[4m"), "underline kept: %q", got)
		})
	}
}

func TestLogStringEscapesHyperlinks(t *testing.T) {
	// Only colors and styles are kept: a hyperlink in a value could point the
	// text it shows at another target.
	stderr := &bytes.Buffer{}
	ctx := cmdio.InContext(t.Context(), cmdio.NewTestIOWith(nil, io.Discard, stderr, cmdio.TestOptions{StdoutTTY: true, StderrTTY: true}))

	cmdio.LogString(ctx, "see "+cmdio.Hyperlink("https://example.test", "docs"))

	assert.Equal(t, `see \u001b]8;;https://example.test\u001b\docs\u001b]8;;\u001b\`+"\n", stderr.String())
}

func TestIsQuiet(t *testing.T) {
	ctx := t.Context()
	assert.False(t, cmdio.IsQuiet(ctx))
	assert.True(t, cmdio.IsQuiet(cmdio.WithQuiet(ctx)))
}
