package files_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/deploy/files"
	"github.com/databricks/cli/bundle/direct/dstate"
	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/testserver"
	"github.com/databricks/databricks-sdk-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Source-linked deployments need the Databricks Runtime, which acceptance tests can't run in, so
// the skip is tested here.
func TestPlanSyncSkipsWhenFilesAreNotCopied(t *testing.T) {
	for _, mode := range []config.SyncMode{config.SyncModeInPlace, config.SyncModeImmutable} {
		b := &bundle.Bundle{Config: config.Root{Workspace: config.Workspace{
			FilePath: "/Workspace/Users/u/.bundle/b/default/files",
			SyncMode: mode,
		}}}
		diags := bundle.Apply(t.Context(), b, files.PlanSync(nil))
		require.NoError(t, diags.Error(), mode)
		assert.Empty(t, b.Config.Resources.Files, mode)
		assert.Empty(t, b.Files, mode)
	}
}

// The deployment metadata service has no type for the files node yet, so a deployment whose
// state it holds doesn't get the node, and deploys upload the files with files.Upload. No
// acceptance test reaches this mode: only a state written with that feature enters it.
func TestPlanSyncSkipsWhenServiceHoldsState(t *testing.T) {
	server := testserver.New(t)
	testserver.AddDefaultHandlers(server)
	client, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "testtoken"})
	require.NoError(t, err)

	path := filepath.Join(t.TempDir(), "resources.json")
	data, err := json.Marshal(map[string]any{
		"state_version": 3,
		"lineage":       "test-lineage",
		"features":      map[string]struct{}{dstate.FeatureDeploymentHistory: {}},
		"state":         map[string]dstate.ResourceEntry{},
	})
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(path, data, 0o600))

	ctx := cmdctx.SetWorkspaceClient(t.Context(), client)
	b := &bundle.Bundle{Config: config.Root{Workspace: config.Workspace{
		FilePath: "/Workspace/Users/u/.bundle/b/default/files",
	}}}
	require.NoError(t, b.DeploymentBundle.StateDB.Open(ctx, path, dstate.WritingDeploymentHistoryOnly, dstate.WithRecovery(false), dstate.OpenDmsArgs{}))
	require.True(t, b.DeploymentBundle.StateDB.IsDeploymentMetadataService())

	diags := bundle.Apply(ctx, b, files.PlanSync(nil))
	require.NoError(t, diags.Error())
	assert.Empty(t, b.Config.Resources.Files)
}
