package acceptance_test

import (
	"testing"

	"github.com/databricks/cli/acceptance/internal"
	"github.com/stretchr/testify/assert"
)

func TestDbrSkipReason(t *testing.T) {
	prev, prevForcerun := WorkspaceTmpDir, Forcerun
	WorkspaceTmpDir, Forcerun = true, false
	t.Cleanup(func() { WorkspaceTmpDir, Forcerun = prev, prevForcerun })

	unset := &internal.TestConfig{Cloud: new(true)}
	optIn := &internal.TestConfig{Cloud: new(true), RunsOnDbr: new(true)}
	optOut := &internal.TestConfig{Cloud: new(true), RunsOnDbr: new(false)}

	t.Run("local runs are opt-out", func(t *testing.T) {
		t.Setenv("CLOUD_ENV", "")
		assert.Empty(t, getSkipReason(unset, "test.toml", false, false))
		assert.Empty(t, getSkipReason(optIn, "test.toml", false, false))
		assert.Contains(t, getSkipReason(optOut, "test.toml", false, false), "RunsOnDbr")
	})

	t.Run("cloud runs are opt-in", func(t *testing.T) {
		t.Setenv("CLOUD_ENV", "aws")
		assert.Contains(t, getSkipReason(unset, "test.toml", false, false), "RunsOnDbr")
		assert.Empty(t, getSkipReason(optIn, "test.toml", false, false))
		assert.Contains(t, getSkipReason(optOut, "test.toml", false, false), "RunsOnDbr")
	})
}
