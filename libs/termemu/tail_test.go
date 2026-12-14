package termemu

import (
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTailEmpty(t *testing.T) {
	tail := NewTail(4)
	assert.Nil(t, tail.Bytes())
}

func TestTailKeepsEverythingBelowBound(t *testing.T) {
	tail := NewTail(10)
	n, err := tail.Write([]byte("abc"))
	require.NoError(t, err)
	assert.Equal(t, 3, n)
	_, _ = tail.Write([]byte("de"))
	assert.Equal(t, "abcde", string(tail.Bytes()))
}

// Filling the buffer exactly keeps every byte: the bound is inclusive, so the
// first byte must not be dropped one write early.
func TestTailExactBoundaryKeepsAll(t *testing.T) {
	tail := NewTail(5)
	_, _ = tail.Write([]byte("ab"))
	_, _ = tail.Write([]byte("cde"))
	assert.Equal(t, "abcde", string(tail.Bytes()))
}

// One byte past the bound drops the oldest byte, whichever write brings it in.
func TestTailOneOverBoundDropsOldest(t *testing.T) {
	tail := NewTail(5)
	_, _ = tail.Write([]byte("ab"))
	_, _ = tail.Write([]byte("cdef"))
	assert.Equal(t, "bcdef", string(tail.Bytes()))
}

func TestTailWriteLongerThanBoundKeepsLastBytes(t *testing.T) {
	tail := NewTail(4)
	_, _ = tail.Write([]byte("xy"))
	n, err := tail.Write([]byte("0123456789"))
	require.NoError(t, err)
	assert.Equal(t, 10, n)
	assert.Equal(t, "6789", string(tail.Bytes()))
}

// A write of exactly the bound replaces whatever was kept before.
func TestTailWriteExactlyBoundReplaces(t *testing.T) {
	tail := NewTail(3)
	_, _ = tail.Write([]byte("ab"))
	_, _ = tail.Write([]byte("xyz"))
	assert.Equal(t, "xyz", string(tail.Bytes()))
}

func TestTailWraparoundAcrossManyWrites(t *testing.T) {
	tail := NewTail(4)
	for _, c := range []string{"a", "b", "c", "d", "e", "f", "g"} {
		_, _ = tail.Write([]byte(c))
	}
	assert.Equal(t, "defg", string(tail.Bytes()))
}

func TestTailZeroBoundKeepsNothing(t *testing.T) {
	tail := NewTail(0)
	_, _ = tail.Write([]byte("abc"))
	assert.Nil(t, tail.Bytes())
}

// Bytes returns a copy, so a later write cannot change what the caller holds.
func TestTailBytesIsCopy(t *testing.T) {
	tail := NewTail(4)
	_, _ = tail.Write([]byte("abcd"))
	got := tail.Bytes()
	_, _ = tail.Write([]byte("wxyz"))
	assert.Equal(t, "abcd", string(got))
	assert.Equal(t, "wxyz", string(tail.Bytes()))
}

// The tail is written by the goroutine that feeds the screen and read by the
// one that reports a failure, so reads and writes must not race.
func TestTailConcurrentWriteAndRead(t *testing.T) {
	tail := NewTail(64)
	var wg sync.WaitGroup
	wg.Go(func() {
		for range 1000 {
			_, _ = tail.Write([]byte("0123456789"))
		}
	})
	wg.Go(func() {
		for range 1000 {
			assert.LessOrEqual(t, len(tail.Bytes()), 64)
		}
	})
	wg.Wait()
	assert.Len(t, tail.Bytes(), 64)
}
