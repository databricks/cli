package rules

import (
	"path"
	"strings"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/libs/diag"
)

//spec:let
func immutableFolder(workspaceSyncMode config.SyncMode, experimentalImmutableFolder, presetsSourceLinkedDeployment *bool) bool {
	return config.EffectiveSyncMode(workspaceSyncMode, experimentalImmutableFolder, presetsSourceLinkedDeployment) == config.SyncModeImmutable
}

// The default paths below the root are taken from the root with "~/" expanded but before its
// /Workspace prefix; each of them gets the prefix on its own. So a root of /Workspace becomes
// /Workspace/Workspace while its files stay at /Workspace/files.
//
//spec:let
//spec:arg root     workspace.root_path@defaulted
//spec:arg userName workspace.current_user.userName
func expandedRootPath(root, userName string) (string, diag.Diagnostics) {
	if userName == "" {
		return "", diag.Errorf("unable to expand workspace root: current user not set")
	}
	if strings.HasPrefix(root, "~/") {
		return path.Join("/Workspace/Users/"+userName, root[2:]), nil
	}
	return root, nil
}
