package rules

import (
	"fmt"
	"path"
	"strings"

	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/libs/diag"
)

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
