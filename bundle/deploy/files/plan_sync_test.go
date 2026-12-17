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
func TestRegisterFilesNodeSkipsWhenFilesAreNotCopied(t *testing.T) {
	b := &bundle.Bundle{Config: config.Root{Workspace: config.Workspace{
		FilePath: "/Workspace/Users/u/.bundle/b/default/files",
		SyncMode: config.SyncModeInPlace,
	}}}
	_, err := files.RegisterFilesNode(t.Context(), b, nil, nil)
	require.NoError(t, err)
	assert.Empty(t, b.Config.Resources.Files)
}
