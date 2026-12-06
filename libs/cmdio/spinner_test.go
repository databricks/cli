package cmdio

import (
	"context"
	"io"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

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

	view := m.View()

	assert.NotEmpty(t, view)
	assert.Contains(t, view, "loading")
}

func TestSpinnerModelViewQuitting(t *testing.T) {
	m := newSpinnerModel(MockDiscard(t.Context()), io.Discard)
	m.quitting = true

	view := m.View()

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
			// The spinner runs with NO_COLOR too. The CLI adds no colors then.
			name:         "colors off",
			capabilities: TestOptions{StderrTTY: true, NoColor: true}.capabilities(),
			expected:     `\u001b[32mWaiting\u001b[0m` + escaped + `\u001b[8mhidden`,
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
