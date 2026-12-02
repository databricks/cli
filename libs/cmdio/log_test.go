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

	// Colors off: the CLI adds none, so none is kept.
	ctx, stderr := cmdio.NewTestContextWithStderr(t.Context())
	cmdio.LogString(ctx, line)
	assert.Equal(t, `\u001b[32mRun\u001b[0m failed: no such file "a\u001b]0;title\u0007\u001b[2J\rb"`+"\nsecond line\n", stderr.String())

	// Colors on: the CLI's own colors are in the line and are kept.
	var colored bytes.Buffer
	ctx = cmdio.InContext(t.Context(), cmdio.NewTestIO(nil, io.Discard, &colored))
	cmdio.LogString(ctx, line)
	assert.Equal(t, "\x1b[32mRun\x1b[0m"+` failed: no such file "a\u001b]0;title\u0007\u001b[2J\rb"`+"\nsecond line\n", colored.String())
}

func TestLogRawStringWritesAsIs(t *testing.T) {
	var stderr bytes.Buffer
	ctx := cmdio.InContext(t.Context(), cmdio.NewTestIOWith(nil, io.Discard, &stderr, cmdio.TestOptions{StderrTTY: true}))

	cmdio.LogRawString(ctx, "progress 1/2\rprogress 2/2\x1b[K")

	assert.Equal(t, "progress 1/2\rprogress 2/2\x1b[K\n", stderr.String())
}

// Callers style LogString input for stdout (cmdio.Yellow checks stdout), so
// the styles must follow stderr's color support: stripped when stderr has
// none, kept when it is a color terminal.
func TestLogStringStylesFollowStderrColor(t *testing.T) {
	styled := "\x1b[33mhost key changed\x1b[0m: " + cmdio.Hyperlink("https://example.test", "docs")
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
			assert.Equal(t, tc.colored, strings.Contains(got, "\x1b]8;;https://example.test"), "link kept: %q", got)
		})
	}
}

func TestIsQuiet(t *testing.T) {
	ctx := t.Context()
	assert.False(t, cmdio.IsQuiet(ctx))
	assert.True(t, cmdio.IsQuiet(cmdio.WithQuiet(ctx)))
}
