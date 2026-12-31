package tailwriter

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestWriterRetainsTail(t *testing.T) {
	t.Run("retains only the tail", func(t *testing.T) {
		w := &Writer{MaxBytes: 4}
		n, err := w.Write([]byte("abcdefgh"))
		require.NoError(t, err)
		assert.Equal(t, 8, n)
		assert.Equal(t, "efgh", w.String())
	})

	t.Run("preserves a short write", func(t *testing.T) {
		w := &Writer{MaxBytes: 4}
		_, err := w.Write([]byte("ab"))
		require.NoError(t, err)
		assert.Equal(t, "ab", w.String())
	})
}
