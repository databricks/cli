package permissions

import (
	"fmt"
	"slices"
	"strings"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/bundle/libraries"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/iamutil"
	"github.com/databricks/cli/libs/set"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/databricks-sdk-go/service/jobs"
)

const (
	CAN_MANAGE = "CAN_MANAGE"
	CAN_VIEW   = "CAN_VIEW"
	CAN_RUN    = "CAN_RUN"
)

// Diagnostics recommends that the top-level permissions name the deploying identity, or one of its
// groups, with CAN_MANAGE, and warns when the run_as identity may not read what is deployed.
// sourceLinked: the deployment reads its files from the source folder. The diagnostics have paths
// (run_as, permissions) and no locations.
func Diagnostics(bundlePermissions []resources.Permission, runAs *jobs.JobRunAs, user *config.User, sourceLinked bool, filePath string) diag.Diagnostics {
	diags := runAsAccessDiagnostics(bundlePermissions, runAs, user, sourceLinked, filePath)
	if len(bundlePermissions) == 0 {
		return diags
	}
	if canManageBundle, _ := analyzePermissions(bundlePermissions, runAs, user); canManageBundle {
		return diags
	}
	identityType := "user_name"
	if iamutil.IsServicePrincipal(user.User) {
		identityType = "service_principal_name"
	}
	return diags.Append(diag.Diagnostic{
		Severity: diag.Recommendation,
		Summary: fmt.Sprintf("permissions section should explicitly include the current deployment identity '%s' or one of its groups\n"+
			"If it is not included, CAN_MANAGE permissions are only applied if the present identity is used to deploy.\n\n"+
			"Consider using a adding a top-level permissions section such as the following:\n\n"+
			"  permissions:\n"+
			"    - %s: %s\n"+
			"      level: CAN_MANAGE\n\n"+
			"See https://docs.databricks.com/dev-tools/bundles/permissions.html to learn more about permission configuration.",
			user.UserName,
			identityType,
			user.UserName,
		),
		Paths: []*structpath.PathNode{structpath.NewPath(nil, "permissions")},
		ID:    diag.PermissionNotIncluded,
	})
}

func runAsAccessDiagnostics(bundlePermissions []resources.Permission, runAs *jobs.JobRunAs, user *config.User, sourceLinked bool, filePath string) diag.Diagnostics {
	if runAs == nil {
		return nil
	}

	identityType, identity := "user_name", runAs.UserName
	if runAs.ServicePrincipalName != "" {
		identityType, identity = "service_principal_name", runAs.ServicePrincipalName
	} else if runAs.GroupName != "" {
		identityType, identity = "group_name", runAs.GroupName
	}

	if identityType != "group_name" && identity == user.UserName {
		return nil
	}

	if sourceLinked {
		return diag.Diagnostics{{
			Severity: diag.Warning,
			Summary:  fmt.Sprintf("run_as identity %q may not be able to read source-linked files", identity),
			Detail:   "Source-linked deployments read files from the source workspace folder. Grant the run_as identity CAN_READ access to that folder; top-level bundle permissions do not manage source-linked files.",
			Paths:    []*structpath.PathNode{structpath.NewPath(nil, "run_as")},
		}}
	}
	if libraries.IsWorkspaceSharedPath(filePath) {
		return diag.Diagnostics{{
			Severity: diag.Warning,
			Summary:  fmt.Sprintf("run_as identity %q may not be able to read files in /Workspace/Shared", identity),
			Detail:   fmt.Sprintf("Check that the run_as identity has CAN_READ access to %s. Top-level bundle permissions do not manage files in /Workspace/Shared.", filePath),
			Paths:    []*structpath.PathNode{structpath.NewPath(nil, "run_as")},
		}}
	}

	runAsPermission := resources.Permission{
		UserName:             runAs.UserName,
		ServicePrincipalName: runAs.ServicePrincipalName,
		GroupName:            runAs.GroupName,
	}
	for _, permission := range bundlePermissions {
		if samePrincipal(permission, runAsPermission) {
			return nil
		}
	}

	return diag.Diagnostics{{
		Severity: diag.Warning,
		Summary:  fmt.Sprintf("run_as identity %q is not in bundle top-level permissions", identity),
		Detail: fmt.Sprintf("Add a top-level permission so this identity can access deployed files and resources:\n"+
			"  permissions:\n"+
			"    - %s: %s\n"+
			"      level: CAN_VIEW", identityType, identity),
		Paths: []*structpath.PathNode{structpath.NewPath(nil, "run_as")},
	}}
}

// analyzeBundlePermissions analyzes the top-level permissions of the bundle.
// This permission set is important since it determines the permissions of the
// target workspace folder.
//
// Returns:
// - canManageBundle: true if the current user or one of their groups can manage the bundle resources.
// - assistance: advice on who to contact as to manage this project
func analyzeBundlePermissions(b *bundle.Bundle) (bool, string) {
	return analyzePermissions(b.Config.Permissions, b.Config.RunAs, b.Config.Workspace.CurrentUser)
}

func analyzePermissions(targetPermissions []resources.Permission, runAs *jobs.JobRunAs, user *config.User) (bool, string) {
	canManageBundle := false
	otherManagers := set.NewSet[string]()
	if runAs != nil && runAs.UserName != "" && runAs.UserName != user.UserName {
		// The run_as user is another human that could be contacted
		// about this bundle.
		otherManagers.Add(runAs.UserName)
	}

	currentUser := user.UserName
	for _, p := range targetPermissions {
		if p.Level != CAN_MANAGE {
			continue
		}

		if p.UserName == currentUser || p.ServicePrincipalName == currentUser {
			canManageBundle = true
			continue
		}

		if isGroupOf(user, p.GroupName) {
			canManageBundle = true
			continue
		}

		// Permission doesn't apply to current user; add to otherManagers
		otherManager := p.UserName
		if otherManager == "" {
			otherManager = p.GroupName
		}
		if otherManager == "" {
			// Skip service principals
			continue
		}
		otherManagers.Add(otherManager)
	}

	assistance := "For assistance, contact the owners of this project."
	if otherManagers.Size() > 0 {
		list := otherManagers.Values()
		slices.Sort(list)
		assistance = fmt.Sprintf(
			"For assistance, users or groups with appropriate permissions may include: %s.",
			strings.Join(list, ", "),
		)
	}
	return canManageBundle, assistance
}

func isGroupOf(user *config.User, groupName string) bool {
	currentUserGroups := user.Groups

	for _, g := range currentUserGroups {
		if g.Display == groupName {
			return true
		}
	}
	return false
}
