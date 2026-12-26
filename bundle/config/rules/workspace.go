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
	"github.com/databricks/cli/libs/tags"
	"github.com/databricks/databricks-sdk-go"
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

//spec:default workspace.current_user
func defaultCurrentUser(currentUser *config.User) *config.User {
	return currentUser
}

// Tagging is configured where the current user is read: that is where the workspace client is
// known to work.
//
//spec:output Tagging
//spec:arg user workspace.current_user@raw
func tagging(user *config.User, workspaceClient func() (*databricks.WorkspaceClient, error)) (tags.Cloud, bool) {
	if user != nil {
		return nil, false
	}
	w, err := workspaceClient()
	if err != nil {
		return nil, false
	}
	return tags.ForCloud(w.Config), true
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
