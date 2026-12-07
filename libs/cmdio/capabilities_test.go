package cmdio

import (
	"context"
	"io"
	"testing"

	"github.com/databricks/cli/libs/env"
	"github.com/stretchr/testify/assert"
)

func TestNewCapabilities_Env(t *testing.T) {
	// Pin every variable that color is decided from so the developer's shell
	// can't leak in.
	ctx := colorEnvCleared(t.Context())
	ctx = env.Set(ctx, "TERM", "xterm-256color")

	c := newCapabilities(ctx, nil, nil, nil)
	assert.False(t, c.dumb)
	assert.True(t, c.termColor)

	c = newCapabilities(env.Set(ctx, "NO_COLOR", "1"), nil, nil, nil)
	assert.False(t, c.dumb)
	assert.False(t, c.termColor)

	c = newCapabilities(env.Set(ctx, "TERM", "dumb"), nil, nil, nil)
	assert.True(t, c.dumb)

	c = newCapabilities(env.Set(ctx, "CLICOLOR", "0"), nil, nil, nil)
	assert.False(t, c.termColor)
}

func TestCapabilities_SupportsInteractive(t *testing.T) {
	tests := []struct {
		name     string
		caps     Capabilities
		expected bool
	}{
		{"normal terminal", Capabilities{stderrIsTTY: true}, true},
		{"NO_COLOR only removes color", withEnv(Capabilities{stderrIsTTY: true}, "NO_COLOR=1"), true},
		{"TERM=dumb can't redraw", Capabilities{stderrIsTTY: true, dumb: true}, false},
		{"stderr not TTY", Capabilities{stderrIsTTY: false}, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.expected, tt.caps.SupportsInteractive())
		})
	}
}

func TestCapabilities_SupportsPrompt(t *testing.T) {
	tests := []struct {
		name     string
		caps     Capabilities
		expected bool
	}{
		{"full TTY support", Capabilities{stdinIsTTY: true, stdoutIsTTY: true, stderrIsTTY: true}, true},
		{"MSYS2 pipe stdin blocks prompts", Capabilities{stdinIsTTY: true, stdoutIsTTY: true, stderrIsTTY: true, stdinIsMSYSPipe: true}, false},
		{"stdin not TTY", Capabilities{stdoutIsTTY: true, stderrIsTTY: true}, false},
		{"stdout not TTY (prompts write to stderr, so this is OK)", Capabilities{stdinIsTTY: true, stderrIsTTY: true}, true},
		{"stderr not TTY", Capabilities{stdinIsTTY: true, stdoutIsTTY: true}, false},
		{"NO_COLOR still prompts", withEnv(Capabilities{stdinIsTTY: true, stdoutIsTTY: true, stderrIsTTY: true}, "NO_COLOR=1"), true},
		{"TERM=dumb", Capabilities{stdinIsTTY: true, stdoutIsTTY: true, stderrIsTTY: true, dumb: true}, false},
		{"no TTY support at all", Capabilities{}, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.expected, tt.caps.SupportsPrompt())
		})
	}
}

func TestCapabilities_SupportsPager(t *testing.T) {
	tests := []struct {
		name     string
		caps     Capabilities
		expected bool
	}{
		{"full TTY support", Capabilities{stdinIsTTY: true, stdoutIsTTY: true, stderrIsTTY: true}, true},
		{"NO_COLOR keeps the pager (uncolored)", withEnv(Capabilities{stdinIsTTY: true, stdoutIsTTY: true, stderrIsTTY: true}, "NO_COLOR=1"), true},
		{"TERM=dumb can't redraw", Capabilities{stdinIsTTY: true, stdoutIsTTY: true, stderrIsTTY: true, dumb: true}, false},
		{"stdout redirected", Capabilities{stdinIsTTY: true, stderrIsTTY: true}, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.expected, tt.caps.SupportsPager())
		})
	}
}

func TestCapabilities_SupportsColor(t *testing.T) {
	tests := []struct {
		name     string
		caps     Capabilities
		writer   io.Writer
		expected bool
	}{
		{"TTY with a color terminal", withEnv(Capabilities{}, "TERM=xterm-256color"), FakeTTY(io.Discard), true},
		{"TTY with NO_COLOR set", withEnv(Capabilities{}, "TERM=xterm-256color", "NO_COLOR=1"), FakeTTY(io.Discard), false},
		{"TTY with CI set", withEnv(Capabilities{}, "TERM=xterm-256color", "CI=1"), FakeTTY(io.Discard), false},
		{"TTY with CLICOLOR=0 and CLICOLOR_FORCE", withEnv(Capabilities{}, "TERM=xterm-256color", "CLICOLOR=0", "CLICOLOR_FORCE=1"), FakeTTY(io.Discard), true},
		{"non-TTY writer", withEnv(Capabilities{}, "TERM=xterm-256color"), io.Discard, false},
		{"non-TTY with CLICOLOR_FORCE", withEnv(Capabilities{}, "TERM=xterm", "CLICOLOR_FORCE=1"), io.Discard, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.expected, tt.caps.SupportsColor(tt.writer))
		})
	}
}

func TestCapabilities_SupportsStreamColor(t *testing.T) {
	tests := []struct {
		name           string
		caps           Capabilities
		stdout, stderr bool
	}{
		{"both TTYs", withEnv(Capabilities{stdoutIsTTY: true, stderrIsTTY: true}, "TERM=xterm"), true, true},
		{"NO_COLOR", withEnv(Capabilities{stdoutIsTTY: true, stderrIsTTY: true}, "TERM=xterm", "NO_COLOR=1"), false, false},
		{"only stdout TTY", withEnv(Capabilities{stdoutIsTTY: true}, "TERM=xterm"), true, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.stdout, tt.caps.SupportsStdoutColor())
			assert.Equal(t, tt.stderr, tt.caps.SupportsStderrColor())
		})
	}
}

func TestCapabilities_InteractiveMode(t *testing.T) {
	tests := []struct {
		name     string
		caps     Capabilities
		expected InteractiveMode
	}{
		{"full interactive", Capabilities{stdinIsTTY: true, stderrIsTTY: true}, InteractiveModeFull},
		{"full interactive with NO_COLOR", withEnv(Capabilities{stdinIsTTY: true, stderrIsTTY: true}, "NO_COLOR=1"), InteractiveModeFull},
		{"output only - stdin not TTY", Capabilities{stdinIsTTY: false, stderrIsTTY: true}, InteractiveModeOutputOnly},
		{"output only - MSYS2 pipe stdin", Capabilities{stdinIsTTY: true, stderrIsTTY: true, stdinIsMSYSPipe: true}, InteractiveModeOutputOnly},
		{"none - stderr not TTY", Capabilities{stdinIsTTY: true, stderrIsTTY: false}, InteractiveModeNone},
		{"none - TERM=dumb", Capabilities{stdinIsTTY: true, stderrIsTTY: true, dumb: true}, InteractiveModeNone},
		{"none - no TTY support at all", Capabilities{}, InteractiveModeNone},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.expected, tt.caps.InteractiveMode())
		})
	}
}

func TestNewTestIOWithMapsStreamsToCapabilities(t *testing.T) {
	tests := []struct {
		name          string
		opts          TestOptions
		wantPrompt    bool
		wantStdoutTTY bool
		wantStdout    bool
		wantStderr    bool
	}{
		{
			name: "zero value is three pipes",
		},
		{
			name:          "all terminals",
			opts:          TestOptions{StdinTTY: true, StdoutTTY: true, StderrTTY: true},
			wantPrompt:    true,
			wantStdoutTTY: true,
			wantStdout:    true,
			wantStderr:    true,
		},
		{
			name:          "all terminals, NoColor",
			opts:          TestOptions{StdinTTY: true, StdoutTTY: true, StderrTTY: true, NoColor: true},
			wantPrompt:    true,
			wantStdoutTTY: true,
		},
		{
			name:          "stdout terminal only",
			opts:          TestOptions{StdoutTTY: true},
			wantStdoutTTY: true,
			wantStdout:    true,
		},
		{
			name: "stderr terminal only, color off",
			opts: TestOptions{StderrTTY: true, NoColor: true},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c := NewTestIOWith(nil, nil, nil, tc.opts).capabilities
			assert.Equal(t, tc.wantPrompt, c.SupportsPrompt(), "SupportsPrompt")
			assert.Equal(t, tc.wantStdoutTTY, c.stdoutIsTTY, "stdout is a terminal")
			assert.Equal(t, tc.wantStdout, c.SupportsStdoutColor(), "SupportsStdoutColor")
			assert.Equal(t, tc.wantStderr, c.SupportsStderrColor(), "SupportsStderrColor")
		})
	}
}

// colorEnvCleared unsets, in ctx, every variable color is decided from.
func colorEnvCleared(ctx context.Context) context.Context {
	ctx = env.Set(ctx, "NO_COLOR", "")
	ctx = env.Set(ctx, "TERM", "")
	ctx = env.Set(ctx, "COLORTERM", "")
	ctx = env.Set(ctx, "CI", "")
	ctx = env.Set(ctx, "CLICOLOR", "")
	return env.Set(ctx, "CLICOLOR_FORCE", "")
}
