package files_test

import (
	"testing"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/deploy/files"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Source-linked deployments need the Databricks Runtime, which acceptance tests can't run in, so
// the skip is tested here.
func TestPlanSyncSkipsWhenFilesAreNotCopied(t *testing.T) {
	b := &bundle.Bundle{Config: config.Root{Workspace: config.Workspace{
		FilePath: "/Workspace/Users/u/.bundle/b/default/files",
		SyncMode: config.SyncModeInPlace,
	}}}
	diags := bundle.Apply(t.Context(), b, files.PlanSync(nil))
	require.NoError(t, diags.Error())
	assert.Empty(t, b.Config.Resources.Files)
	assert.Empty(t, b.Files)
}
