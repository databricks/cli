//go:build !linux && !darwin && !windows

package cmdio

import (
	"errors"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// AskCancelableAfterQuestion must not read input it could not discard.
func TestDiscardInputIsUnsupported(t *testing.T) {
	r, w, err := os.Pipe()
	require.NoError(t, err)
	t.Cleanup(func() { _ = r.Close(); _ = w.Close() })

	assert.ErrorIs(t, discardInput(r), errors.ErrUnsupported)
}
