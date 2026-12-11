package httptransport

import (
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestIsStreamError(t *testing.T) {
	assert.True(t, IsStreamError(fmt.Errorf("response body: %w", errors.New("stream error: stream ID 1; INTERNAL_ERROR; received from peer"))))
	assert.False(t, IsStreamError(errors.New("connection reset")))
	assert.False(t, IsStreamError(nil))
}
