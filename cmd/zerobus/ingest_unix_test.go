//go:build unix

package zerobus

import (
	"os"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCatchStopCancelsOnSIGTERM(t *testing.T) {
	ctx, caught := catchStop(t.Context())
	require.NoError(t, syscall.Kill(os.Getpid(), syscall.SIGTERM))
	select {
	case <-ctx.Done():
	case <-time.After(10 * time.Second):
		t.Fatal("SIGTERM did not cancel the context")
	}
	assert.Equal(t, syscall.SIGTERM, caught())
}

func TestCatchStopWithoutSignal(t *testing.T) {
	ctx, caught := catchStop(t.Context())
	assert.NoError(t, ctx.Err())
	assert.Nil(t, caught())
	assert.Error(t, ctx.Err())
}
