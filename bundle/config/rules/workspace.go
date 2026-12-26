package rules

import (
	"context"
	"fmt"
	"path"
	"strings"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/env"
)

// __TEST_DATABRICKS_IMMUTABLE_FOLDER lets the full test suite run on the immutable folder code
// path without modifying any databricks.yml files.
//
//spec:rewrite workspace.sync_mode
func syncModeForTests(ctx context.Context, value config.SyncMode, valuePresent bool) (config.SyncMode, bool) {
	if env.Get(ctx, "__TEST_DATABRICKS_IMMUTABLE_FOLDER") != "" {
		return config.SyncModeImmutable, true
	}
	return value, valuePresent
}

//spec:let
func immutableFolder(workspaceSyncMode config.SyncMode, experimentalImmutableFolder, presetsSourceLinkedDeployment *bool) bool {
	return config.EffectiveSyncMode(workspaceSyncMode, experimentalImmutableFolder, presetsSourceLinkedDeployment) == config.SyncModeImmutable
}

//spec:default workspace.root_path
func defaultRootPath(bundleName, bundleTarget string) (string, diag.Diagnostics) {
	if bundleName == "" {
		return "", diag.Errorf("unable to define default workspace root: bundle name not defined")
	}
	if bundleTarget == "" {
		return "", diag.Errorf("unable to define default workspace root: bundle target not selected")
	}
	return fmt.Sprintf("~/.bundle/%s/%s", bundleName, bundleTarget), nil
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

//spec:rewrite workspace.root_path
func rootPath(expandedRootPath string) string {
	return withWorkspacePrefix(expandedRootPath)
}

// Recorded before variable resolution: a path that only happens to end in the resolved name and
// target does not count.
//
//spec:output RootPathIsNameTargetScoped
//spec:arg root workspace.root_path@raw
func rootPathIsNameTargetScoped(root string) bool {
	return root == "" || strings.HasSuffix(strings.TrimSuffix(root, "/"), "${bundle.name}/${bundle.target}")
}

//spec:default workspace.file_path
func defaultFilePath(expandedRootPath string, immutableFolder bool) string {
	if immutableFolder {
		return resources.SnapshotFullPathRef + "/files"
	}
	return path.Join(expandedRootPath, "files")
}

//spec:default workspace.artifact_path
func defaultArtifactPath(expandedRootPath string, immutableFolder bool) string {
	if immutableFolder {
		return resources.SnapshotFullPathRef + "/artifacts"
	}
	return path.Join(expandedRootPath, "artifacts")
}

//spec:default workspace.resource_path
func defaultResourcePath(expandedRootPath string) string {
	return path.Join(expandedRootPath, "resources")
}

//spec:default workspace.state_path
func defaultStatePath(expandedRootPath string) string {
	return path.Join(expandedRootPath, "state")
}

//spec:rewrite workspace.{file_path, artifact_path, resource_path, state_path}
func workspacePath(value string) string {
	return withWorkspacePrefix(value)
}

func withWorkspacePrefix(p string) string {
	if !strings.HasPrefix(p, "/") || strings.HasPrefix(p, "/Workspace/") || strings.HasPrefix(p, "/Volumes/") {
		return p
	}
	return "/Workspace" + p
}
