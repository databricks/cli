package dresources

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/libs/dyn/dynvar"
	"github.com/databricks/cli/libs/structs/structvar"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/service/workspace"
)

type ResourceSecretScopeAcls struct {
	client *databricks.WorkspaceClient
}

type SecretScopeAclsState struct {
	ScopeName string              `json:"scope_name"`
	Acls      []workspace.AclItem `json:"acls,omitempty"`
}

func (*ResourceSecretScopeAcls) New(client *databricks.WorkspaceClient) *ResourceSecretScopeAcls {
	return &ResourceSecretScopeAcls{client: client}
}

func (*ResourceSecretScopeAcls) PrepareState(s *SecretScopeAclsState) *SecretScopeAclsState {
	return s
}

// NormalizeResolvedState keeps the highest level for each principal, as collapsePermissions
// does on the configuration. The duplicates left for it are one name listed under more than one
// of user_name, group_name and service_principal_name, and a reference that resolves to a name
// already listed.
func (*ResourceSecretScopeAcls) NormalizeResolvedState(state *SecretScopeAclsState, _ []deployplan.DependsOnEntry) *SecretScopeAclsState {
	levels := resources.SecretScopePermissionLevel("").Values()
	indices := make(map[string]int, len(state.Acls))
	acls := make([]workspace.AclItem, 0, len(state.Acls))
	for _, acl := range state.Acls {
		index, exists := indices[acl.Principal]
		if !exists {
			indices[acl.Principal] = len(acls)
			acls = append(acls, acl)
		} else if slices.Index(levels, resources.SecretScopePermissionLevel(acl.Permission)) > slices.Index(levels, resources.SecretScopePermissionLevel(acls[index].Permission)) {
			acls[index] = acl
		}
	}
	result := *state
	result.Acls = acls
	return &result
}

func (*ResourceSecretScopeAcls) PrepareInputConfig(inputConfig *[]resources.SecretScopePermission, resourceKey string) (*structvar.StructVar, error) {
	baseNode, ok := strings.CutSuffix(resourceKey, ".permissions")
	if !ok {
		return nil, fmt.Errorf("internal error: node %q does not end with .permissions", resourceKey)
	}

	refs := map[string]string{
		"scope_name": "${" + baseNode + ".name}",
	}

	acls := make([]workspace.AclItem, 0, len(*inputConfig))
	for i, elem := range *inputConfig {
		acl := workspace.AclItem{
			Permission: workspace.AclPermission(elem.Level),
			Principal:  "",
		}
		if elem.UserName != "" {
			acl.Principal = elem.UserName
		} else if elem.GroupName != "" {
			acl.Principal = elem.GroupName
		} else if elem.ServicePrincipalName != "" {
			acl.Principal = elem.ServicePrincipalName
		}
		// The config's principal fields map onto the state's single "principal" field, so
		// the planner cannot find references in them by path; register them here.
		if dynvar.ContainsVariableReference(acl.Principal) {
			refs[fmt.Sprintf("acls[%d].principal", i)] = acl.Principal
		}
		acls = append(acls, acl)
	}

	return &structvar.StructVar{
		Value: &SecretScopeAclsState{
			ScopeName: "", // Always a reference, defined in refs above
			Acls:      acls,
		},
		Refs: refs,
	}, nil
}

func aclItemKey(x workspace.AclItem) (string, string) {
	return "principal", x.Principal
}

func (*ResourceSecretScopeAcls) KeyedSlices() map[string]any {
	return map[string]any{
		"acls": aclItemKey,
	}
}

func (r *ResourceSecretScopeAcls) DoRead(ctx context.Context, id string) (*SecretScopeAclsState, error) {
	// id is the scope name
	currentAcls, err := r.client.Secrets.ListAclsAll(ctx, workspace.ListAclsRequest{
		Scope: id,
	})
	if err != nil {
		return nil, err
	}

	return &SecretScopeAclsState{
		ScopeName: id,
		Acls:      currentAcls,
	}, nil
}

func (r *ResourceSecretScopeAcls) DoCreate(ctx context.Context, state *SecretScopeAclsState) (string, *SecretScopeAclsState, error) {
	err := r.setACLs(ctx, state.ScopeName, state.Acls)
	if err != nil {
		// setACLs reads the current ACLs and puts or deletes only the ones that differ, so
		// repeating it after a failed request is safe.
		return "", nil, retrySafe(err)
	}
	return state.ScopeName, nil, nil
}

// We implement DoUpdateWithId to ensure that the updated ID gets recorded in state.
func (r *ResourceSecretScopeAcls) DoUpdateWithID(ctx context.Context, id string, state *SecretScopeAclsState, _ *PlanEntry) (string, *SecretScopeAclsState, error) {
	err := r.setACLs(ctx, state.ScopeName, state.Acls)
	if err != nil {
		return "", nil, err
	}
	return state.ScopeName, nil, nil
}

func (r *ResourceSecretScopeAcls) DoUpdate(ctx context.Context, id string, state *SecretScopeAclsState, entry *PlanEntry) (*SecretScopeAclsState, error) {
	_, _, err := r.DoUpdateWithID(ctx, id, state, entry)
	return nil, err
}

// ResourceSecretScopeAcls intentionally implements no DoDelete: removing ACLs is a
// no-op, to match the behavior for permissions and grants. Deleting the resource is a
// state-only cleanup (see PlanEntry.StateOnly).

// setACLs reconciles the desired ACLs with the current state
func (r *ResourceSecretScopeAcls) setACLs(ctx context.Context, scopeName string, desiredAcls []workspace.AclItem) error {
	// Get current ACLs
	currentAcls, err := r.client.Secrets.ListAclsAll(ctx, workspace.ListAclsRequest{
		Scope: scopeName,
	})
	if err != nil {
		return fmt.Errorf("failed to list current ACLs: %w", err)
	}

	// Build maps for reconciliation
	desired := make(map[string]workspace.AclPermission)
	for _, perm := range desiredAcls {
		desired[perm.Principal] = perm.Permission
	}

	current := make(map[string]workspace.AclPermission)
	for _, acl := range currentAcls {
		current[acl.Principal] = acl.Permission
	}

	// Collect operations to perform in parallel
	var toSet []workspace.PutAcl
	var toDelete []workspace.DeleteAcl

	// Find ACLs to set (new or changed)
	for principal, permission := range desired {
		if currentPerm, exists := current[principal]; !exists || currentPerm != permission {
			toSet = append(toSet, workspace.PutAcl{
				Scope:      scopeName,
				Principal:  principal,
				Permission: permission,
			})
		}
	}

	// Find ACLs to delete
	for principal := range current {
		if _, exists := desired[principal]; !exists {
			toDelete = append(toDelete, workspace.DeleteAcl{
				Scope:     scopeName,
				Principal: principal,
			})
		}
	}

	// Set ACLs. The service returns inconsistent results for parallel API calls. That's why we do them sequentially
	// here to maintain correctness.
	for _, acl := range toSet {
		err := r.client.Secrets.PutAcl(ctx, acl)
		if err != nil {
			return fmt.Errorf("failed to set ACL %v for principal %q: %w", acl, acl.Principal, err)
		}
	}

	// Delete ACLs
	for _, acl := range toDelete {
		err := r.client.Secrets.DeleteAcl(ctx, acl)
		// Ignore not found errors for ACLs.
		if errors.Is(err, apierr.ErrNotFound) {
			continue
		}
		if err != nil {
			return fmt.Errorf("failed to delete ACL %v for principal %q: %w", acl, acl.Principal, err)
		}
	}

	return nil
}
