package testcli

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestWaitForTextFailsFastWhenCommandExits(t *testing.T) {
	r := NewRunner(t, t.Context(), "no-such-command")
	r.RunBackground()

	start := time.Now()
	err := r.waitForText("never printed", time.Minute)
	require.Error(t, err)
	assert.Less(t, time.Since(start), 10*time.Second)
	assert.Contains(t, err.Error(), "command exited without printing")
	assert.Contains(t, err.Error(), `unknown command "no-such-command"`)
}

func TestWaitForTextFailsFastWhenCommandSucceeds(t *testing.T) {
	r := NewRunner(t, t.Context(), "version")
	r.RunBackground()

	start := time.Now()
	err := r.waitForText("never printed", time.Minute)
	require.Error(t, err)
	assert.Less(t, time.Since(start), 10*time.Second)
	assert.Contains(t, err.Error(), "command exited without printing \"never printed\"\nstdout: Databricks CLI v")
}
