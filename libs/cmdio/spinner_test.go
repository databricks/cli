package cmdio

import (
	"bytes"
	"context"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/ansi"
	"github.com/databricks/cli/libs/env"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestSpinnerSuffixOnFakeTTY runs the spinner the way a command does, with
// stderr that only poses as a terminal. Bubble Tea sizes nothing it can't
// query, so the spinner must still be drawn at a usable width.
func TestSpinnerSuffixOnFakeTTY(t *testing.T) {
	stderr := &syncBuffer{}
	ctx := env.Set(env.Set(t.Context(), "COLUMNS", ""), "LINES", "")
	// The terminal flags come from TestOptions, not the process (TERM=dumb
	// would make the spinner a no-op). The test size is cleared so the spinner
	// takes the production path, fallbackWindowSize.
	c := NewTestIOWith(nil, io.Discard, FakeTTY(stderr), TestOptions{StderrTTY: true})
	c.teaWindowSize = nil
	ctx = InContext(ctx, c)
	sp := c.NewSpinner(ctx)
	defer sp.Close()

	sp.Update("Uploading")
	require.Eventually(t, func() bool {
		return strings.Contains(stderr.String(), "Uploading")
	}, 5*time.Second, 10*time.Millisecond)
}

func TestSpinnerModelInit(t *testing.T) {
	m := newSpinnerModel(MockDiscard(t.Context()), io.Discard)
	assert.False(t, m.quitting)
	assert.Empty(t, m.suffix)
	assert.NotNil(t, m.spinner)
}

func TestSpinnerModelUpdateSuffixMsg(t *testing.T) {
	m := newSpinnerModel(MockDiscard(t.Context()), io.Discard)
	msg := suffixMsg("processing files")

	updatedModel, _ := m.Update(msg)
	updated := updatedModel.(spinnerModel)

	assert.Equal(t, "processing files", updated.suffix)
	assert.False(t, updated.quitting)
}

func TestSpinnerModelUpdateQuitMsg(t *testing.T) {
	m := newSpinnerModel(MockDiscard(t.Context()), io.Discard)
	msg := quitMsg{}

	updatedModel, cmd := m.Update(msg)
	updated := updatedModel.(spinnerModel)

	assert.True(t, updated.quitting)
	assert.NotNil(t, cmd) // Should return tea.Quit
}

func TestSpinnerModelViewActive(t *testing.T) {
	m := newSpinnerModel(MockDiscard(t.Context()), io.Discard)
	m.suffix = "loading"

	view := m.render()

	assert.NotEmpty(t, view)
	assert.Contains(t, view, "loading")
}

func TestSpinnerModelViewQuitting(t *testing.T) {
	m := newSpinnerModel(MockDiscard(t.Context()), io.Discard)
	m.quitting = true

	view := m.render()

	assert.Empty(t, view)
}

func TestSpinnerStructUpdateBeforeClose(t *testing.T) {
	ctx := t.Context()
	ctx, _ = NewTestContextWithStderr(ctx)

	sp := NewSpinner(ctx)

	sp.Update("test message 1")
	sp.Update("test message 2")
	sp.Close()

	// No panics = success
}

func TestSpinnerStructCloseIdempotent(t *testing.T) {
	ctx := t.Context()
	ctx, _ = NewTestContextWithStderr(ctx)

	sp := NewSpinner(ctx)

	sp.Close()
	sp.Close() // Should not panic
	sp.Close() // Should not panic
}

func TestSpinnerStructUpdateAfterClose(t *testing.T) {
	ctx := t.Context()
	ctx, _ = NewTestContextWithStderr(ctx)

	sp := NewSpinner(ctx)

	sp.Close()
	sp.Update("after close") // Should not panic
}

func TestSpinnerStructNonInteractive(t *testing.T) {
	ctx := t.Context()
	// Create context without TTY simulation (non-interactive)
	ctx, _ = NewTestContextWithStderr(ctx)

	sp := NewSpinner(ctx)
	sp.Update("should be discarded")
	sp.Close()

	// Should complete without error in non-interactive mode
}

func TestSpinnerStructContextCancellation(t *testing.T) {
	ctx := t.Context()
	ctx, _ = NewTestContextWithStderr(ctx)

	ctx, cancel := context.WithCancel(ctx)

	sp := NewSpinner(ctx)

	sp.Update("message")
	cancel() // Should trigger cleanup
	time.Sleep(100 * time.Millisecond)

	// Spinner should handle cancellation gracefully
	// Close should still be safe to call
	sp.Close()
}

func TestSpinnerStructConcurrentClose(t *testing.T) {
	ctx := t.Context()
	ctx, _ = NewTestContextWithStderr(ctx)

	ctx, cancel := context.WithCancel(ctx)

	sp := NewSpinner(ctx)
	sp.Update("message")

	// Trigger concurrent Close() from context cancellation and explicit call
	var wg sync.WaitGroup

	// Goroutine 1: Cancel context (triggers Close via context handler)
	wg.Go(func() {
		cancel()
	})

	// Goroutine 2: Explicit Close
	wg.Go(func() {
		sp.Close()
	})

	// Both should complete without deadlock or race
	wg.Wait()

	// Additional Close should still be safe
	sp.Close()
}

func TestSpinnerGlyphFollowsRenderer(t *testing.T) {
	// lipgloss v2 styles always emit color; the glyph must still follow the
	// renderer's profile, which is NoTTY for a writer without color.
	m := newSpinnerModel(MockDiscard(t.Context()), &bytes.Buffer{})
	assert.NotContains(t, m.render(), "\x1b")

	m.glyph = &Renderer{profile: colorprofile.ANSI}
	assert.Contains(t, m.render(), "\x1b[92m")
}

func TestSpinnerModelEscapesControlCharactersInSuffix(t *testing.T) {
	const suffix = "\x1b[32mWaiting\x1b[0m: a\x1b]0;t\x07\x1b[2J\rb \x1b[8mhidden"
	const escaped = `: a\u001b]0;t\u0007\u001b[2J\rb `

	cases := []struct {
		name         string
		capabilities Capabilities
		expected     string
	}{
		{
			name:         "colors on",
			capabilities: TestOptions{StderrTTY: true}.capabilities(),
			// The CLI's own colors are kept; a style left on is ended.
			expected: "\x1b[32mWaiting\x1b[0m" + escaped + "\x1b[8mhidden\x1b[0m",
		},
		{
			// The spinner runs with NO_COLOR too. Its colors and styles are then
			// removed rather than shown as text.
			name:         "colors off",
			capabilities: TestOptions{StderrTTY: true, NoColor: true}.capabilities(),
			expected:     `Waiting` + escaped + `hidden`,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			require.True(t, c.capabilities.SupportsInteractive())
			ctx := InContext(t.Context(), &cmdIO{capabilities: c.capabilities, out: io.Discard, err: io.Discard})
			m := newSpinnerModel(ctx, io.Discard)

			updatedModel, _ := m.Update(suffixMsg(suffix))

			assert.Equal(t, c.expected, updatedModel.(spinnerModel).suffix)
		})
	}
}

func TestSpinnerShowsAStyledBarWithoutColor(t *testing.T) {
	// Progress bars style their text with lipgloss, which always emits SGR (as
	// fs cp's upload bar does).
	bar := lipgloss.NewStyle().Foreground(lipgloss.Color("10")).Render("████") + "░░"

	for _, tc := range []struct {
		name    string
		opts    TestOptions
		colored bool
	}{
		{
			name:    "color terminal",
			opts:    TestOptions{StderrTTY: true},
			colored: true,
		},
		{
			name: "no color",
			opts: TestOptions{StderrTTY: true, NoColor: true},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := tc.opts.capabilities()
			ctx := InContext(t.Context(), &cmdIO{capabilities: c, out: io.Discard, err: io.Discard})
			m, _ := newSpinnerModel(ctx, io.Discard).Update(suffixMsg("Uploading " + bar))

			// What the terminal gets: the view written with the program's profile.
			var screen bytes.Buffer
			_, err := io.WriteString((&Renderer{profile: teaColorProfile(c, c.termColor && c.stderrIsTTY)}).Writer(&screen), m.(spinnerModel).render())
			require.NoError(t, err)
			assert.Contains(t, ansi.Strip(screen.String()), "Uploading ████░░")
			assert.NotContains(t, screen.String(), `\u001b`)
			// An SGR right before the bar colors it.
			assert.Equal(t, tc.colored, strings.Contains(screen.String(), "m████"), "bar colored: %q", screen.String())
		})
	}
}
