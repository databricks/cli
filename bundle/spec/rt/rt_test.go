package rt

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestFirstNonzero(t *testing.T) {
	absent := Opt[int64]{}
	assert.Equal(t, Some(int64(4)), FirstNonzero(absent, Some(int64(0)), Some(int64(4)), Some(int64(1))))
	assert.Equal(t, Some(int64(1)), FirstNonzero(Some(int64(0)), absent, Some(int64(1))))
	// the last argument is the result when none before it is set and not 0, whatever it is
	assert.Equal(t, absent, FirstNonzero(Some(int64(0)), absent))
	assert.Equal(t, Some(int64(0)), FirstNonzero(absent, Some(int64(0))))
}
