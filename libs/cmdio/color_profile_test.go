package cmdio

import (
	"io"
	"runtime"
	"strings"
	"testing"

	"github.com/charmbracelet/colorprofile"
	"github.com/databricks/cli/libs/env"
	"github.com/muesli/termenv"
	"github.com/stretchr/testify/assert"
)

// withEnv returns c with terminal color decided from the KEY=VALUE pairs in
// kv, as newCapabilities would decide it from a context.
func withEnv(c Capabilities, kv ...string) Capabilities {
	vars := make(map[string]string, len(kv))
	for _, pair := range kv {
		k, v, _ := strings.Cut(pair, "=")
		vars[k] = v
	}
	return c.withTerminalColor(termenvEnv(vars))
}

func TestColorProfile(t *testing.T) {
	cases := []struct {
		name string
		kv   []string
		want termenv.Profile
		// depth marks cases whose outcome depends on TERM or COLORTERM.
		// termenv ignores both on Windows, so those cases only run elsewhere.
		// The rest must hold on every platform.
		depth bool
	}{
		{"256-color terminal", []string{"TERM=xterm-256color"}, termenv.ANSI256, true},
		{"16-color terminal", []string{"TERM=xterm"}, termenv.ANSI, true},
		{"TERM unset", nil, termenv.Ascii, true},
		{"TERM=vt100", []string{"TERM=vt100"}, termenv.Ascii, true},
		{"TERM=screen", []string{"TERM=screen"}, termenv.Ascii, true},
		{"TERM=tmux-256color with COLORTERM=truecolor", []string{"TERM=tmux-256color", "COLORTERM=truecolor"}, termenv.TrueColor, true},
		{"COLORTERM=truecolor", []string{"TERM=xterm-256color", "COLORTERM=truecolor"}, termenv.TrueColor, true},
		{"COLORTERM=yes", []string{"TERM=xterm", "COLORTERM=yes"}, termenv.ANSI256, true},
		{"TERM=dumb", []string{"TERM=dumb"}, termenv.Ascii, true},
		{"TERM=dumb with CLICOLOR_FORCE", []string{"TERM=dumb", "CLICOLOR_FORCE=1"}, termenv.ANSI, true},
		{"NO_COLOR", []string{"TERM=xterm-256color", "NO_COLOR=1"}, termenv.Ascii, false},
		{"CLICOLOR=0", []string{"TERM=xterm-256color", "CLICOLOR=0"}, termenv.Ascii, false},
		{"CLICOLOR=0 with CLICOLOR_FORCE", []string{"TERM=xterm-256color", "CLICOLOR=0", "CLICOLOR_FORCE=1"}, termenv.ANSI256, true},
		{"CLICOLOR_FORCE forces basic color when the terminal has none", []string{"CLICOLOR_FORCE=1"}, termenv.ANSI, true},
		{"CI", []string{"TERM=xterm-256color", "CI=1"}, termenv.Ascii, false},
		{"CI with CLICOLOR_FORCE", []string{"TERM=xterm-256color", "CI=1", "CLICOLOR_FORCE=1"}, termenv.ANSI, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if c.depth && runtime.GOOS == "windows" {
				t.Skip("termenv on Windows ignores TERM and COLORTERM")
			}
			assert.Equal(t, c.want, withEnv(Capabilities{}, c.kv...).termProfile)
		})
	}
}

// A redirected stream stays plain whatever the environment says, and a
// terminal gets the profile the environment asks for.
func TestRedirectedStreamStaysPlain(t *testing.T) {
	ctx := colorEnvCleared(t.Context())
	ctx = env.Set(ctx, "TERM", "xterm-256color")
	ctx = env.Set(ctx, "CLICOLOR_FORCE", "1")
	c := newCapabilities(ctx, nil, nil, nil)
	ctx = InContext(ctx, &cmdIO{capabilities: c})

	assert.False(t, c.SupportsColor(io.Discard))
	r, color := NewRenderer(ctx, io.Discard)
	assert.False(t, color)
	assert.Equal(t, colorprofile.NoTTY, r.Profile())

	assert.True(t, c.SupportsColor(FakeTTY(io.Discard)))
	r, color = NewRenderer(ctx, FakeTTY(io.Discard))
	assert.True(t, color)
	assert.Equal(t, colorprofileFromTermenv(c.termProfile), r.Profile())
}

func TestTermenvEnvLookupIsCaseInsensitiveOnWindows(t *testing.T) {
	e := termenvEnv{"Term": "xterm-256color"}
	if runtime.GOOS == "windows" {
		assert.Equal(t, "xterm-256color", e.Getenv("TERM"))
	} else {
		assert.Empty(t, e.Getenv("TERM"))
	}
}
