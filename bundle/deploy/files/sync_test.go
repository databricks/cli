package files_test

import (
	"testing"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/deploy"
	"github.com/databricks/cli/bundle/deploy/files"
	"github.com/stretchr/testify/assert"
)

func TestProtectedSyncPaths(t *testing.T) {
	const filePath = "/Workspace/Users/u/.bundle/b/default/files"
	tests := []struct {
		statePath string
		dir       string
		protected bool
	}{
		{"/Workspace/Users/u/.bundle/b/default/state", "", false},
		{filePath + "/state", "state/", true},
		{filePath + "/a/state/", "a/state/", true},
		{filePath, "", true},
		{filePath + "-state", "", false},
		{"/Workspace/Users/u/.bundle/b/default", "", false},
	}
	for _, tc := range tests {
		b := &bundle.Bundle{Config: config.Root{Workspace: config.Workspace{FilePath: filePath, StatePath: tc.statePath}}}
		got := files.ProtectedSyncPaths(b)
		if !tc.protected {
			assert.Empty(t, got, tc.statePath)
			continue
		}
		for _, name := range []string{"deploy.lock", "resources.json", "terraform.tfstate", "terraform.tfstate.backup", "metadata.json", "resources.deployment.json", deploy.DeploymentStateFileName} {
			assert.Contains(t, got, tc.dir+name, tc.statePath)
		}
		assert.Len(t, got, 7, tc.statePath)
	}
}
