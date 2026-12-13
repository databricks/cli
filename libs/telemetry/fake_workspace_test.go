package telemetry

import (
	"testing"

	"github.com/databricks/cli/internal/testutil"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/fakeworkspace"
	"github.com/stretchr/testify/assert"
)

func TestDisabledInFakeWorkspaceMode(t *testing.T) {
	testutil.CleanupEnvironment(t)
	ctx := t.Context()
	assert.False(t, Disabled(ctx))
	assert.True(t, Disabled(env.Set(ctx, fakeworkspace.EnvVar, "")))
}
