package generate

import (
	"path"
	"strings"
)

// ensureWorkspacePrefix returns the /Workspace form of a workspace path; "/Users/x" and
// "/Workspace/Users/x" name the same object. The Genie GET API strips the prefix from
// parent_path, and re-adding it makes the generated config match the convention used
// in hand-written bundles and in deployment state (mirrors the equivalent helper in
// bundle/direct/dresources/dashboard.go).
func ensureWorkspacePrefix(parentPath string) string {
	if parentPath == "/Workspace" || strings.HasPrefix(parentPath, "/Workspace/") {
		return parentPath
	}
	return path.Join("/Workspace", parentPath)
}
