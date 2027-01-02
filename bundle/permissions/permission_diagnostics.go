package permissions

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"strings"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/bundle/libraries"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/iamutil"
	"github.com/databricks/cli/libs/set"
	"github.com/databricks/cli/libs/structs/structaccess"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/cli/libs/structs/structwalk"
)

type permissionDiagnostics struct{}

const (
	CAN_MANAGE = "CAN_MANAGE"
	CAN_VIEW   = "CAN_VIEW"
	CAN_RUN    = "CAN_RUN"
)

func PermissionDiagnostics() bundle.Mutator {
	return &permissionDiagnostics{}
}

func (m *permissionDiagnostics) Name() string {
	return "CheckPermissions"
}

func (m *permissionDiagnostics) Apply(ctx context.Context, b *bundle.Bundle) diag.Diagnostics {
	diags := servicePrincipalPermissionFieldDiagnostics(b).Extend(runAsAccessDiagnostics(b)).Extend(immutablePrincipalPermissionDiagnostics(b))
	// Top-level access recommendations require a permissions block.
	if len(b.Config.Permissions) == 0 {
		return diags
	}

	canManageBundle, _ := analyzeBundlePermissions(b)
	if canManageBundle || bundlePrincipalMayBeDeployer(b) {
		return diags
	}

	me := b.Config.Workspace.CurrentUser.User
	identityType := "user_name"
	if iamutil.IsServicePrincipal(me) {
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
			b.Config.Workspace.CurrentUser.UserName,
			identityType,
			b.Config.Workspace.CurrentUser.UserName,
		),
		Locations: []diag.Location{b.Config.GetLocation("permissions")},
		ID:        diag.PermissionNotIncluded,
	})
}

// An unresolved bundle principal may be the deployer; the state is not open here.
func bundlePrincipalMayBeDeployer(b *bundle.Bundle) bool {
	if !iamutil.IsServicePrincipal(b.Config.Workspace.CurrentUser.User) {
		return false
	}
	for _, permission := range b.Config.Permissions {
		if permission.Level != CAN_MANAGE {
			continue
		}
		path, ok := resources.ServicePrincipalApplicationIDReference(permission.ServicePrincipalName)
		if !ok {
			continue
		}
		principal, ok := b.Config.Resources.ServicePrincipals[path[2].Key()]
		if !ok || principal == nil {
			continue
		}
		id := principal.ApplicationId
		if id == "" || structpath.IsPureReference(id) || id == b.Config.Workspace.CurrentUser.UserName {
			return true
		}
	}
	return false
}

func runAsAccessDiagnostics(b *bundle.Bundle) diag.Diagnostics {
	runAs := b.Config.RunAs
	if runAs == nil {
		return nil
	}

	identityType, identity := "user_name", runAs.UserName
	if runAs.ServicePrincipalName != "" {
		identityType, identity = "service_principal_name", runAs.ServicePrincipalName
	} else if runAs.GroupName != "" {
		identityType, identity = "group_name", runAs.GroupName
	}

	if identityType != "group_name" && identity == b.Config.Workspace.CurrentUser.UserName {
		return nil
	}

	if b.IsSourceLinkedDeployment() {
		return diag.Diagnostics{{
			Severity:  diag.Warning,
			Summary:   fmt.Sprintf("run_as identity %q may not be able to read source-linked files", identity),
			Detail:    "Source-linked deployments read files from the source workspace folder. Grant the run_as identity CAN_READ access to that folder; top-level bundle permissions do not manage source-linked files.",
			Locations: []diag.Location{b.Config.GetLocation("run_as")},
		}}
	}
	if libraries.IsWorkspaceSharedPath(b.Config.Workspace.FilePath) {
		return diag.Diagnostics{{
			Severity:  diag.Warning,
			Summary:   fmt.Sprintf("run_as identity %q may not be able to read files in /Workspace/Shared", identity),
			Detail:    fmt.Sprintf("Check that the run_as identity has CAN_READ access to %s. Top-level bundle permissions do not manage files in /Workspace/Shared.", b.Config.Workspace.FilePath),
			Locations: []diag.Location{b.Config.GetLocation("run_as")},
		}}
	}

	runAsPermission := resources.Permission{
		UserName:             runAs.UserName,
		ServicePrincipalName: runAs.ServicePrincipalName,
		GroupName:            runAs.GroupName,
	}
	for _, permission := range b.Config.Permissions {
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
		Locations: []diag.Location{b.Config.GetLocation("run_as")},
	}}
}

func servicePrincipalPermissionFieldDiagnostics(b *bundle.Bundle) diag.Diagnostics {
	var diags diag.Diagnostics
	check := func(field, identity string, path *structpath.PathNode) {
		if _, ok := resources.ServicePrincipalApplicationIDReference(identity); ok {
			diags = append(diags, diag.Diagnostic{
				Severity:  diag.Error,
				Summary:   field + " cannot reference a service principal defined in this bundle",
				Detail:    "Use service_principal_name to reference a service principal defined in this bundle.",
				Locations: b.Config.GetLocationsOf(path),
				Paths:     []*structpath.PathNode{path},
			})
		}
	}
	for i, permission := range b.Config.Permissions {
		path := structpath.NewPath(nil, "permissions", i)
		check("user_name", permission.UserName, path)
		check("group_name", permission.GroupName, path)
		if key, undefined := resources.UndefinedServicePrincipalReference(b.Config.Resources.ServicePrincipals, permission.ServicePrincipalName); undefined {
			diags = append(diags, diag.Diagnostic{
				Severity:  diag.Error,
				Summary:   fmt.Sprintf("permissions references undefined service principal %q", key),
				Locations: b.Config.GetLocationsOf(path),
				Paths:     []*structpath.PathNode{path},
			})
		}
	}

	err := structwalk.Walk(&b.Config.Resources, func(path *structpath.PathNode, value any, _ *reflect.StructField) {
		parts := path.AsSlice()
		if len(parts) != 5 {
			return
		}
		resourceType, isResourceType := parts[0].StringKey()
		resourceKey, isResourceKey := parts[1].StringKey()
		permissionField, _ := parts[2].StringKey()
		index, isIndex := parts[3].Index()
		field, _ := parts[4].StringKey()
		if !isResourceType || !isResourceKey || !isIndex || permissionField != "permissions" || (field != "user_name" && field != "group_name") {
			return
		}
		identity, ok := value.(string)
		if !ok {
			return
		}
		if _, ok := resources.ServicePrincipalApplicationIDReference(identity); !ok {
			return
		}
		entry, err := structaccess.Get(&b.Config.Resources, path.Parent())
		if err != nil {
			diags = diags.Extend(diag.FromErr(err))
			return
		}
		user, _ := structaccess.GetByString(entry, "user_name")
		group, _ := structaccess.GetByString(entry, "group_name")
		principal, _ := structaccess.GetByString(entry, "service_principal_name")
		permission := resources.Permission{}
		permission.UserName, _ = user.(string)
		permission.GroupName, _ = group.(string)
		permission.ServicePrincipalName, _ = principal.(string)
		if isBundlePermissionCopy(b.Config.Permissions, permission) {
			return
		}
		check(field, identity, structpath.NewPath(nil, "resources", resourceType, resourceKey, "permissions", index))
	})
	return diags.Extend(diag.FromErr(err))
}

// ApplyBundlePermissions copies top-level grants before permission diagnostics run. The
// copy is recognized by its principal alone: a resource entry that names the same
// principal as a top-level grant is its copy, at whatever level the resource converts the
// grant to.
func isBundlePermissionCopy(topLevel []resources.Permission, value resources.Permission) bool {
	for _, permission := range topLevel {
		if permission.UserName == value.UserName && permission.GroupName == value.GroupName && permission.ServicePrincipalName == value.ServicePrincipalName {
			return true
		}
	}
	return false
}

func immutablePrincipalPermissionDiagnostics(b *bundle.Bundle) diag.Diagnostics {
	if !b.IsImmutableFolder() {
		return nil
	}
	var diags diag.Diagnostics
	for i, permission := range b.Config.Permissions {
		if _, ok := resources.ServicePrincipalApplicationIDReference(permission.ServicePrincipalName); ok {
			diags = diags.Append(diag.Diagnostic{
				Severity:  diag.Error,
				Summary:   "top-level permissions cannot reference a service principal defined in this bundle when immutable sync is enabled",
				Detail:    "Use an existing service principal's application ID, or grant folder access outside the bundle.",
				Locations: []diag.Location{b.Config.GetLocation(fmt.Sprintf("permissions[%d]", i))},
			})
		}
	}
	return diags
}

// analyzeBundlePermissions analyzes the top-level permissions of the bundle.
// This permission set is important since it determines the permissions of the
// target workspace folder.
//
// Returns:
// - canManageBundle: true if the current user or one of their groups can manage the bundle resources.
// - assistance: advice on who to contact as to manage this project
func analyzeBundlePermissions(b *bundle.Bundle) (bool, string) {
	canManageBundle := false
	otherManagers := set.NewSet[string]()
	if b.Config.RunAs != nil && b.Config.RunAs.UserName != "" && b.Config.RunAs.UserName != b.Config.Workspace.CurrentUser.UserName {
		// The run_as user is another human that could be contacted
		// about this bundle.
		otherManagers.Add(b.Config.RunAs.UserName)
	}

	currentUser := b.Config.Workspace.CurrentUser.UserName
	targetPermissions := b.Config.Permissions
	for _, p := range targetPermissions {
		if p.Level != CAN_MANAGE {
			continue
		}

		if p.UserName == currentUser || p.ServicePrincipalName == currentUser {
			canManageBundle = true
			continue
		}

		if isGroupOfCurrentUser(b, p.GroupName) {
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

func isGroupOfCurrentUser(b *bundle.Bundle, groupName string) bool {
	currentUserGroups := b.Config.Workspace.CurrentUser.Groups

	for _, g := range currentUserGroups {
		if g.Display == groupName {
			return true
		}
	}
	return false
}
