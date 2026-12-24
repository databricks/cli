package cmdio

import (
	"bytes"
	"context"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"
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

func TestSpinnerStructPrintlnNonInteractive(t *testing.T) {
	ctx, stderr := NewTestContextWithStderr(t.Context())

	sp := NewSpinner(ctx)
	sp.Println("a line")
	sp.Println("")
	sp.Close()

	assert.Equal(t, "a line\n\n", stderr.String())
}

func TestSpinnerScreenRows(t *testing.T) {
	// Lines the program counts right go as they are, to wrap softly.
	assert.Equal(t, []string{"abcde"}, screenRows("abcde", 3, 24))
	assert.Equal(t, []string{"a\tb"}, screenRows("a\tb", 20, 24))
	assert.Equal(t, []string{"a\tb"}, screenRows("a\tb", 0, 0))
	assert.Equal(t, []string{"ab字"}, screenRows("ab字", 4, 24))
	assert.Equal(t, []string{"ab字"}, screenRows("ab字", 3, 24))
	// Lines it counts short go a row at a time.
	assert.Equal(t, []string{"ab", "字c", "d"}, screenRows("ab字cd", 3, 24))
	assert.Equal(t, []string{"a  ", "   ", "  b"}, screenRows("a\tb", 3, 24))
	assert.Equal(t, []string{"abc", "def", "g"}, screenRows("abcdefg", 3, 3))
	assert.Equal(t, []string{"one", "\x1b[m", "two"}, screenRows("one\n\ntwo", 10, 24))
	assert.Equal(t, []string{"\x1b[m"}, screenRows("", 10, 24))
	assert.Equal(t, []string{"abc", "def"}, screenRows("abc\r\ndef\r", 3, 24))
}

func TestSpinnerModelUpdateWindowSizeMsg(t *testing.T) {
	m := newSpinnerModel(MockDiscard(t.Context()), io.Discard)
	_, _ = m.Update(tea.WindowSizeMsg{Width: 70, Height: 20})
	assert.Equal(t, int64(70), m.screen.width.Load())
	assert.Equal(t, int64(20), m.screen.height.Load())
}

func TestSpinnerExpandTabs(t *testing.T) {
	assert.Equal(t, "no tabs", expandTabs("no tabs"))
	assert.Equal(t, "        x", expandTabs("\tx"))
	assert.Equal(t, "abcdefgh        x", expandTabs("abcdefgh\tx"))
	assert.Equal(t, "字      x", expandTabs("字\tx"))
	assert.Equal(t, "\x1b[1mab\x1b[m      x", expandTabs("\x1b[1mab\x1b[m\tx"))
}

// Println wraps from the first frame on: the program's first WindowSizeMsg
// can reach the model after it.
func TestSpinnerStartsWithTheProgramsWidth(t *testing.T) {
	ctx, _ := NewTestContextWithStderr(t.Context())
	c := fromContext(ctx)
	c.capabilities = TestOptions{PromptSupported: true}.capabilities()
	c.teaWindowSize = &tea.WindowSizeMsg{Width: 70, Height: 20}

	sp := c.NewSpinner(ctx)
	defer sp.Close()
	assert.Equal(t, int64(70), sp.screen.width.Load())
	assert.Equal(t, int64(20), sp.screen.height.Load())
}
