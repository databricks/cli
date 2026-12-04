package cmdio_test

import (
	"bytes"
	"io"
	"strings"
	"sync"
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

// lockedBuffer is a bytes.Buffer safe for concurrent writes, standing in for
// a stderr that is.
type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// The stderr writer is built once per cmdIO; concurrent first calls must
// agree on it (run with -race).
func TestLogStringConcurrent(t *testing.T) {
	stderr := &lockedBuffer{}
	ctx := cmdio.InContext(t.Context(), cmdio.NewTestIOWith(nil, io.Discard, stderr, cmdio.TestOptions{StdoutTTY: true}))

	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() { cmdio.LogString(ctx, "\x1b[33mline\x1b[0m") })
	}
	wg.Wait()

	assert.Equal(t, strings.Repeat("line\n", 8), stderr.String())
}

func TestIsQuiet(t *testing.T) {
	ctx := t.Context()
	assert.False(t, cmdio.IsQuiet(ctx))
	assert.True(t, cmdio.IsQuiet(cmdio.WithQuiet(ctx)))
}
