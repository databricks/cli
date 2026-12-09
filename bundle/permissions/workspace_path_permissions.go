package permissions

import (
	"fmt"
	"strings"

	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/iamutil"
	"github.com/databricks/databricks-sdk-go/service/iam"
	"github.com/databricks/databricks-sdk-go/service/workspace"
)

type WorkspacePathPermissions struct {
	Path        string
	Permissions []resources.Permission
}

func ObjectAclToResourcePermissions(path string, acl []workspace.WorkspaceObjectAccessControlResponse) *WorkspacePathPermissions {
	var permissions []resources.Permission
	for _, a := range acl {
		// Skip the admin group because it's added to all resources by default.
		if a.GroupName == "admins" {
			continue
		}

		// Find the highest permission level for this principal (handles inherited + explicit permissions)
		var highestLevel iam.PermissionLevel
		for _, pl := range a.AllPermissions {
			level := iam.PermissionLevel(convertWorkspaceObjectPermissionLevel(pl.PermissionLevel))
			if resources.GetLevelScore(string(level)) > resources.GetLevelScore(string(highestLevel)) {
				highestLevel = level
			}
		}

		if highestLevel != "" {
			permissions = append(permissions, resources.Permission{
				Level:                highestLevel,
				GroupName:            a.GroupName,
				UserName:             a.UserName,
				ServicePrincipalName: a.ServicePrincipalName,
			})
		}
	}

	return &WorkspacePathPermissions{Permissions: permissions, Path: path}
}

func (p WorkspacePathPermissions) Compare(perms []resources.Permission) diag.Diagnostics {
	var diags diag.Diagnostics

	// Check the permissions in the workspace and see if they are all set in the bundle.
	ok, missing := containsAll(p.Permissions, perms)
	if !ok {
		diags = diags.Append(diag.Diagnostic{
			Severity: diag.Warning,
			Summary:  "workspace folder has permissions not configured in bundle",
			Detail: fmt.Sprintf(
				"The following permissions apply to the workspace folder at %q "+
					"but are not configured in the bundle:\n%s\n"+
					"Add them to your bundle permissions or remove them from the folder.\n"+
					"See https://docs.databricks.com/dev-tools/bundles/permissions",
				p.Path, toString(missing)),
		})
	}

	return diags
}

// UndeclaredWriters returns the principals with write access to the workspace folder
// (CAN_EDIT or higher — the access needed to deploy the bundle) that are not declared
// in perms with at least that level. In practice CAN_MANAGE is the only declarable
// level that grants write access, so such principals must be declared with CAN_MANAGE.
// Read-only folder access does not need to be declared.
func (p WorkspacePathPermissions) UndeclaredWriters(perms []resources.Permission) []resources.Permission {
	var writers []resources.Permission
	for _, wp := range p.Permissions {
		if resources.GetLevelScore(string(wp.Level)) >= resources.GetLevelScore(resources.CAN_EDIT) {
			writers = append(writers, wp)
		}
	}
	_, missing := containsAll(writers, perms)
	return missing
}

// samePrincipal checks if two permissions refer to the same user/group/service principal.
func samePrincipal(a, b resources.Permission) bool {
	if a.ServicePrincipalName == "" && iamutil.IsServicePrincipalName(a.UserName) {
		a.ServicePrincipalName, a.UserName = a.UserName, ""
	}
	if b.ServicePrincipalName == "" && iamutil.IsServicePrincipalName(b.UserName) {
		b.ServicePrincipalName, b.UserName = b.UserName, ""
	}
	return a.UserName == b.UserName &&
		a.GroupName == b.GroupName &&
		a.ServicePrincipalName == b.ServicePrincipalName
}

// containsAll checks if all permissions in permA (workspace) are accounted for in permB (bundle).
// A workspace permission is considered accounted for if the bundle has the same principal
// with an equal or higher permission level.
func containsAll(permA, permB []resources.Permission) (bool, []resources.Permission) {
	var missing []resources.Permission
	for _, a := range permA {
		found := false
		for _, b := range permB {
			if samePrincipal(a, b) && resources.GetLevelScore(string(b.Level)) >= resources.GetLevelScore(string(a.Level)) {
				found = true
				break
			}
		}
		if !found {
			missing = append(missing, a)
		}
	}
	return len(missing) == 0, missing
}

// convertWorkspaceObjectPermissionLevel converts matching object permission levels to bundle ones.
// If there is no matching permission level, it returns permission level as is, for example, CAN_EDIT.
func convertWorkspaceObjectPermissionLevel(level workspace.WorkspaceObjectPermissionLevel) string {
	switch level {
	case workspace.WorkspaceObjectPermissionLevelCanRead:
		return CAN_VIEW
	default:
		return string(level)
	}
}

func toString(p []resources.Permission) string {
	var sb strings.Builder
	for _, perm := range p {
		fmt.Fprintf(&sb, "- %s\n", perm.String())
	}
	return sb.String()
}
