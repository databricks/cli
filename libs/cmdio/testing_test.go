package cmdio_test

import (
	"context"
	"io"
	"testing"

	"github.com/databricks/cli/libs/cmdio"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNewTestContextWithStdout(t *testing.T) {
	ctx, stdout := cmdio.NewTestContextWithStdout(t.Context())

	// Render writes to stdout
	data := map[string]string{"message": "test output"}
	err := cmdio.Render(ctx, data)
	require.NoError(t, err)

	assert.Contains(t, stdout.String(), "test output")
}

func TestNewTestContextWithStderr(t *testing.T) {
	ctx, stderr := cmdio.NewTestContextWithStderr(t.Context())

	require.NotPanics(t, func() {
		cmdio.LogString(ctx, "test message")
	})

	assert.Contains(t, stderr.String(), "test message")
}

// Environ decides color and TERM=dumb from the given variables, as a real
// command does, so the pins can cover the color environment.
func TestNewTestIOWithEnviron(t *testing.T) {
	out := cmdio.FakeTTY(io.Discard)
	withEnviron := func(opts cmdio.TestOptions) context.Context {
		return cmdio.InContext(t.Context(), cmdio.NewTestIOWith(nil, out, io.Discard, opts))
	}

	plain := withEnviron(cmdio.TestOptions{PromptSupported: true, Environ: map[string]string{"TERM": "xterm-256color", "NO_COLOR": "1"}})
	assert.False(t, cmdio.SupportsColor(plain, out))
	assert.True(t, cmdio.IsPromptSupported(plain))

	dumb := withEnviron(cmdio.TestOptions{PromptSupported: true, Environ: map[string]string{"TERM": "dumb"}})
	assert.False(t, cmdio.IsPromptSupported(dumb))

	// NoColor applies on top of Environ.
	noColor := withEnviron(cmdio.TestOptions{PromptSupported: true, NoColor: true, Environ: map[string]string{"TERM": "xterm-256color"}})
	assert.False(t, cmdio.SupportsColor(noColor, out))

	colored := withEnviron(cmdio.TestOptions{PromptSupported: true, Environ: map[string]string{"TERM": "xterm-256color"}})
	assert.True(t, cmdio.SupportsColor(colored, out))
}
