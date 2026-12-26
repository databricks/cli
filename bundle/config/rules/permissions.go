package rules

import (
	"fmt"

	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/bundle/libraries"
	"github.com/databricks/cli/bundle/permissions"
	"github.com/databricks/cli/libs/diag"
)

// A bundle root in /Workspace/Shared is readable and writable by all workspace users, unless the
// top-level permissions give CAN_MANAGE to the users group. The root path is read as the rules of
// workspace.go left it, not as they found it.
//
//spec:check
//spec:arg rootPath workspace.root_path@raw
//spec:arg bundlePermissions permissions
func sharedRootPermissions(rootPath string, bundlePermissions []resources.Permission) diag.Diagnostics {
	if !libraries.IsWorkspaceSharedPath(rootPath) {
		return nil
	}
	for _, p := range bundlePermissions {
		if p.GroupName == "users" && p.Level == permissions.CAN_MANAGE {
			return nil
		}
	}
	return diag.Diagnostics{{
		Severity: diag.Warning,
		Summary:  fmt.Sprintf("the bundle root path %s is writable by all workspace users", rootPath),
		Detail:   "The bundle is configured to use /Workspace/Shared, which will give read/write access to all users. If this is intentional, add CAN_MANAGE for 'group_name: users' permission to your bundle configuration. If the deployment should be restricted, move it to a restricted folder such as /Workspace/Users/<username or principal name>. For more information, see https://docs.databricks.com/dev-tools/bundles/faqs#move-off-shared",
	}}
}
