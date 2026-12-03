//go:build !linux && !darwin && !dragonfly && !freebsd && !netbsd && !openbsd && !windows

package cmdio

import (
	"errors"
	"io"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Where typed-ahead input cannot be discarded, the question fails and leaves
// the input unread, so a key pressed before the question cannot answer it.
func TestAskCancelableAfterQuestionWithoutDiscard(t *testing.T) {
	r, w, err := os.Pipe()
	require.NoError(t, err)
	t.Cleanup(func() { _ = r.Close() })
	_, err = w.WriteString("y\n")
	require.NoError(t, err)
	// With the writer closed, a read of input that should have stayed unread
	// ends at EOF instead of blocking the test.
	require.NoError(t, w.Close())
	ctx := InContext(t.Context(), NewTestIOWith(r, io.Discard, io.Discard, TestOptions{StdinTTY: true}))

	_, _, err = AskCancelableAfterQuestion(ctx, "Question", "")
	assert.ErrorIs(t, err, errors.ErrUnsupported)

	line, err := readLine(r)
	require.NoError(t, err)
	assert.Equal(t, "y", line)
}
