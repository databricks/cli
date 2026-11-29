package permissions

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/iamutil"
	"github.com/databricks/cli/libs/set"
	"github.com/databricks/databricks-sdk-go/service/iam"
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
	if len(b.Config.Permissions) == 0 {
		// Only warn if there is an explicit top-level permissions section
		return nil
	}

	canManageBundle, _, groupsUnknown := analyzeBundlePermissions(b)
	if canManageBundle {
		return nil
	}

	// A CAN_MANAGE grant to a group may apply through groups that could not be read, so
	// suggesting the identity could be wrong. The groups are unknown whether this command read
	// them or a cached read of an earlier command failed; the populate step logs only a read
	// made by this command.
	if groupsUnknown {
		return nil
	}

	me := b.Config.Workspace.CurrentUser.User
	identityType := "user_name"
	if iamutil.IsServicePrincipal(me) {
		identityType = "service_principal_name"
	}

	return diag.Diagnostics{{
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
	}}
}

// analyzeBundlePermissions analyzes the top-level permissions of the bundle.
// This permission set is important since it determines the permissions of the
// target workspace folder.
//
// Returns:
//   - canManageBundle: true if the current user or one of their groups can manage the bundle resources.
//   - assistance: advice on who to contact as to manage this project
//   - groupsUnknown: true when canManageBundle is false only because a CAN_MANAGE entry names a
//     group that could not be matched, since the current user's groups could not be read. The
//     answer is then unknown, not "not listed".
func analyzeBundlePermissions(b *bundle.Bundle) (canManageBundle bool, assistance string, groupsUnknown bool) {
	otherManagers := set.NewSet[string]()
	if b.Config.RunAs != nil && b.Config.RunAs.UserName != "" && b.Config.RunAs.UserName != b.Config.Workspace.CurrentUser.UserName {
		// The run_as user is another human that could be contacted
		// about this bundle.
		otherManagers.Add(b.Config.RunAs.UserName)
	}

	currentUser := b.Config.Workspace.CurrentUser.UserName
	for _, p := range b.Config.Permissions {
		if p.Level != CAN_MANAGE {
			continue
		}

		if p.UserName == currentUser || p.ServicePrincipalName == currentUser {
			canManageBundle = true
			continue
		}

		if p.GroupName != "" && isMemberOfGroup(b, p.GroupName) {
			canManageBundle = true
			continue
		}
		if p.GroupName != "" && b.CurrentUserGroupsUnknown {
			groupsUnknown = true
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

	if canManageBundle {
		groupsUnknown = false
	}
	assistance = "For assistance, contact the owners of this project."
	if otherManagers.Size() > 0 {
		list := otherManagers.Values()
		slices.Sort(list)
		assistance = fmt.Sprintf(
			"For assistance, users or groups with appropriate permissions may include: %s.",
			strings.Join(list, ", "),
		)
	}
	return canManageBundle, assistance, groupsUnknown
}

// isMemberOfGroup reports whether the current user belongs to the group named name,
// by matching the name against the groups read in PopulateCurrentUser.
func isMemberOfGroup(b *bundle.Bundle, name string) bool {
	return slices.ContainsFunc(b.Config.Workspace.CurrentUser.Groups, func(g iam.ComplexValue) bool {
		return g.Display == name
	})
}
