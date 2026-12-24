package resourcemutator

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/iamutil"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/databricks-sdk-go/service/iam"
)

type secretScopeFixups struct{}

func SecretScopeFixups() bundle.Mutator {
	return &secretScopeFixups{}
}

func (m *secretScopeFixups) Name() string {
	return "SecretScopeFixups"
}

func addManageForCurrentUser(scope *resources.SecretScope, currentUser *iam.User) {
	// Check if current user already has a permission configured
	for _, perm := range scope.Permissions {
		if (perm.UserName == currentUser.UserName || perm.ServicePrincipalName == currentUser.UserName) && perm.Level == resources.SecretScopePermissionLevelManage {
			return
		}
	}

	acl := resources.SecretScopePermission{
		Level: resources.SecretScopePermissionLevelManage,
	}
	if iamutil.IsServicePrincipal(currentUser) {
		acl.ServicePrincipalName = currentUser.UserName
	} else {
		acl.UserName = currentUser.UserName
	}
	scope.Permissions = append(scope.Permissions, acl)
}

// If a principal has multiple permissions configured, only retain the highest level.
// MANAGE > WRITE > READ. It returns, for each permission it keeps, the index it had.
func collapsePermissions(scope *resources.SecretScope) ([]int, error) {
	// The index of the highest permission for each principal
	principalPermissions := make(map[string]int)

	// Define permission hierarchy
	permissionRank := map[resources.SecretScopePermissionLevel]int{
		resources.SecretScopePermissionLevelRead:   1,
		resources.SecretScopePermissionLevelWrite:  2,
		resources.SecretScopePermissionLevelManage: 3,
	}

	// Process all permissions and keep the highest level for each principal
	for i, perm := range scope.Permissions {
		// Validate permission level
		if _, ok := permissionRank[perm.Level]; !ok {
			return nil, fmt.Errorf("unknown permission level %q for secret scope", perm.Level)
		}

		// Add a prefix to retain the original principal type. In practice collisions here should
		// be rare, if any. But adding the prefix is defensive.
		var principal string
		if perm.UserName != "" {
			principal = "user:" + perm.UserName
		} else if perm.GroupName != "" {
			principal = "group:" + perm.GroupName
		} else if perm.ServicePrincipalName != "" {
			principal = "sp:" + perm.ServicePrincipalName
		} else {
			return nil, fmt.Errorf("missing principal in permissions for secret scope %q", scope.Name)
		}

		existing, exists := principalPermissions[principal]
		if !exists || permissionRank[perm.Level] > permissionRank[scope.Permissions[existing].Level] {
			principalPermissions[principal] = i
		}
	}

	// Rebuild the permissions list with deduplicated entries
	kept := slices.Collect(maps.Values(principalPermissions))

	// Sort to convert the map back to a list with a deterministic order.
	slices.SortFunc(kept, func(i, j int) int {
		a, b := scope.Permissions[i], scope.Permissions[j]
		var principalA string
		switch {
		case a.UserName != "":
			principalA = "user:" + a.UserName
		case a.ServicePrincipalName != "":
			principalA = "sp:" + a.ServicePrincipalName
		case a.GroupName != "":
			principalA = "group:" + a.GroupName
		}

		var principalB string
		switch {
		case b.UserName != "":
			principalB = "user:" + b.UserName
		case b.ServicePrincipalName != "":
			principalB = "sp:" + b.ServicePrincipalName
		case b.GroupName != "":
			principalB = "group:" + b.GroupName
		}

		return strings.Compare(principalA, principalB)
	})

	newPermissions := make([]resources.SecretScopePermission, len(kept))
	for i, k := range kept {
		newPermissions[i] = scope.Permissions[k]
	}
	scope.Permissions = newPermissions
	return kept, nil
}

func (m *secretScopeFixups) Apply(ctx context.Context, b *bundle.Bundle) diag.Diagnostics {
	// Permissions in the config are authoritative, so the deployer's MANAGE is added to them:
	// without it, deploy would revoke the deployer's own access (a new scope gets a MANAGE
	// ACL for its creator).
	//
	// A scope without permissions in the config is left alone: no MANAGE is added, so it has no
	// permissions node and deploy leaves its ACLs as they are, as it does for other resources.
	for key, scope := range b.Config.Resources.SecretScopes {
		if scope == nil {
			continue
		}
		if len(scope.Permissions) == 0 {
			// An empty list (`permissions: []` in YAML) would otherwise still plan a
			// permissions node, and an empty ACL list revokes every ACL, the deployer's MANAGE too.
			scope.Permissions = nil
			continue
		}

		currentUser := b.Config.Workspace.CurrentUser.User

		addManageForCurrentUser(scope, currentUser)
		kept, err := collapsePermissions(scope)
		if err != nil {
			return diag.Diagnostics{
				{
					Severity:  diag.Error,
					Summary:   "Failed to collapse permissions for secret scope",
					Detail:    err.Error(),
					Paths:     structpath.NewPathSlice("resources", "secret_scopes", key),
					Locations: []diag.Location{b.Config.GetLocationOf(structpath.NewPath(nil, "resources", "secret_scopes", key))},
				},
			}
		}
		// Keep the locations of each kept entry; the deployer's added MANAGE has none.
		sources := make([][]int, len(kept))
		for i, k := range kept {
			sources[i] = []int{k}
		}
		b.Config.UpdateSequence(structpath.NewPath(nil, "resources", "secret_scopes", key, "permissions"), sources)
	}

	return nil
}
