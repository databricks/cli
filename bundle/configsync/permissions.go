package configsync

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/mutator/resourcemutator"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/bundle/direct/dresources"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/iamutil"
	"github.com/databricks/cli/libs/retry"
	"github.com/databricks/cli/libs/structs/structaccess"
	"github.com/databricks/cli/libs/structs/structdiff"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/service/iam"
	"golang.org/x/sync/errgroup"
)

const permissionsReadLimit = 10

// addPermissionsChanges adds remote permission changes to the permissions field of their
// resource: per principal where the config declares permissions, and as a whole for deployed
// resources that declare none. remote holds the ACLs read by readRemotePermissions.
func addPermissionsChanges(changes Changes, b *bundle.Bundle, plan *deployplan.Plan, remote map[string][]dresources.StatePermission) error {
	for resourceKey, entry := range plan.Plan {
		if err := addDeclaredPermissionsChanges(changes, b, resourceKey, entry, true); err != nil {
			return err
		}
	}

	currentUser := currentUserName(b)
	for resourceKey, permissions := range remote {
		if entry := plan.Plan[resourceKey+".permissions"]; entry != nil && entry.Action == deployplan.Create {
			if err := addUndeployedPermissionsChanges(changes, b, resourceKey, permissions); err != nil {
				return err
			}
			continue
		}

		permissions = withoutCurrentUserDefaults(slices.Clone(permissions), currentUser, config.GetResourceTypeFromKey(resourceKey))
		if len(permissions) == 0 {
			continue
		}
		value, err := normalizeValue(permissions)
		if err != nil {
			return fmt.Errorf("failed to compute config change for %s: %w", resourceKey, err)
		}
		changes.set(resourceKey, "permissions", &ConfigChangeDesc{
			Operation: OperationAdd,
			Value:     value,
		})
	}
	return nil
}

// addDeclaredPermissionsChanges turns the plan's changes to a resource's permissions into
// changes of its permissions field, e.g. "[user_name='a'].level" becomes
// "permissions[user_name='a'].level". Only entries written in the resource's config are changed:
// the ones FixPermissions or bundle-level permissions add have no YAML node to write to.
// deployed reports whether the plan's Old is the deployed state; permissions never deployed have none.
func addDeclaredPermissionsChanges(changes Changes, b *bundle.Bundle, resourceKey string, entry *deployplan.PlanEntry, deployed bool) error {
	if _, ok := entry.RemoteState.(*dresources.PermissionsState); !ok {
		return nil
	}
	declared := declaredPrincipals(b, resourceKey)
	if len(declared) == 0 {
		return nil
	}
	parentKey := strings.TrimSuffix(resourceKey, ".permissions")

	for path, changeDesc := range entry.Changes {
		node, err := structpath.ParsePath(path)
		if err != nil {
			return fmt.Errorf("failed to parse path %s: %w", path, err)
		}
		nodes := node.AsSlice()
		if len(nodes) == 0 {
			// The remote ACL has no direct entries left, so the change covers the whole list.
			if changeDesc.CallsBackend() {
				for _, selector := range declared {
					changes.set(parentKey, "permissions"+selector, &ConfigChangeDesc{Operation: OperationRemove})
				}
			}
			continue
		}
		if _, _, ok := nodes[0].KeyValue(); !ok {
			continue
		}
		selector, isDeclared := declared[nodes[0].String()]
		if changeDesc.New != nil && !isDeclared {
			continue
		}
		if isDeclared {
			path = selector + strings.TrimPrefix(path, nodes[0].String())
		}

		fieldPath := "permissions" + path
		change, err := convertPlanChange(parentKey, fieldPath, changeDesc, "", b.Config.Presets.NamePrefix, false)
		if err != nil {
			return fmt.Errorf("failed to compute config change for path %s: %w", resourceKey+"."+path, err)
		}
		if change != nil {
			change.remoteUnchanged = deployed && structdiff.IsEqual(changeDesc.Old, changeDesc.Remote)
			changes.set(parentKey, fieldPath, change)
		}
	}
	return nil
}

// addUndeployedPermissionsChanges compares the remote ACL of a deployed resource with the
// permissions its config declares but that were never deployed, e.g. after an import was saved.
// The plan creates those without reading the ACL, and creating them replaces it, so a grant made
// since would be dropped by the next deploy.
func addUndeployedPermissionsChanges(changes Changes, b *bundle.Bundle, resourceKey string, remote []dresources.StatePermission) error {
	permissionsKey := resourceKey + ".permissions"
	sv, ok := b.DeploymentBundle.StateCache.Load(permissionsKey)
	if !ok {
		return fmt.Errorf("no config state for %s", permissionsKey)
	}
	local := sv.Value.(*dresources.PermissionsState)
	// Without an entry for the current user, their default grants would be imported as new principals.
	currentUser := currentUserName(b)
	if !slices.ContainsFunc(local.EmbeddedSlice, func(p dresources.StatePermission) bool { return isCurrentUserPermission(p, currentUser) }) {
		remote = withoutCurrentUserDefaults(slices.Clone(remote), currentUser, config.GetResourceTypeFromKey(resourceKey))
	}
	remoteState := &dresources.PermissionsState{ObjectID: local.ObjectID, EmbeddedSlice: remote}
	adapter := b.DeploymentBundle.Adapters[config.GetResourceTypeFromKey(permissionsKey)]
	diff, err := structdiff.GetStructDiff(remoteState, local, adapter.KeyedSlices())
	if err != nil {
		return fmt.Errorf("failed to compare permissions of %s: %w", resourceKey, err)
	}

	entry := &deployplan.PlanEntry{RemoteState: remoteState, Changes: make(deployplan.Changes)}
	for _, ch := range diff {
		entry.Changes[ch.Path.String()] = &deployplan.ChangeDesc{Action: deployplan.Update, New: ch.New, Remote: ch.Old}
	}
	return addDeclaredPermissionsChanges(changes, b, permissionsKey, entry, false)
}

// declaredPrincipals maps plan selectors to selectors in the resource's config.
// Entries added by mutators have no location.
func declaredPrincipals(b *bundle.Bundle, resourceKey string) map[string]string {
	path, err := dyn.NewPathFromString(resourceKey)
	if err != nil {
		return nil
	}
	permissions, _ := dyn.GetByPath(b.Config.Value(), path)
	sequence, _ := permissions.AsSequence()
	result := make(map[string]string)
	for _, permission := range sequence {
		if permission.Location().File == "" {
			continue
		}
		for _, key := range []string{"user_name", "service_principal_name", "group_name"} {
			if value, ok := permission.Get(key).AsString(); ok && value != "" {
				selector := structpath.NewKeyValue(nil, key, value).String()
				planKey := key
				// The plan keys a UUID user name under service_principal_name.
				if key == "user_name" && iamutil.IsServicePrincipalName(value) {
					planKey = "service_principal_name"
				}
				planSelector := structpath.NewKeyValue(nil, planKey, value).String()
				result[planSelector] = selector
			}
		}
	}
	return result
}

// duplicateDeclarationsReason returns why a change to a principal's permission is left unapplied
// when the resource declares that principal more than once, or "" when it can be written.
// FixPermissions merges the declarations into the one with the highest level, and only that one
// is written to, so a removal or a lower level would be undone by the others on the next deploy.
// The declarations are read from the files, since FixPermissions drops all but one.
func duplicateDeclarationsReason(b *bundle.Bundle, blocks *blockResolver, resourceKey, fieldPath string, change *ConfigChangeDesc) string {
	if blocks == nil {
		return ""
	}
	node, err := structpath.ParsePath(fieldPath)
	if err != nil {
		return ""
	}
	nodes := node.AsSlice()
	if len(nodes) < 2 {
		return ""
	}
	if key, ok := nodes[0].StringKey(); !ok || key != "permissions" {
		return ""
	}
	key, value, ok := nodes[1].KeyValue()
	if !ok {
		return ""
	}
	principal := resourcemutator.PermissionPrincipal(dyn.V(map[string]dyn.Value{key: dyn.V(value)}))
	if principal == "" {
		return ""
	}
	newLevel := ""
	if len(nodes) == 3 && change.Operation != OperationRemove {
		if field, ok := nodes[2].StringKey(); ok && field == "level" {
			newLevel, _ = change.Value.(string)
		}
	}

	var permissionsPath *structpath.PatternNode
	for _, part := range strings.SplitN(resourceKey, ".", 3) {
		permissionsPath = structpath.NewPatternStringKey(permissionsPath, part)
	}
	permissionsPath = structpath.NewPatternStringKey(permissionsPath, "permissions")

	var declarations []string
	outranking := 0
	for _, block := range blocks.sortedBlocks() {
		permissions, _ := preResolvedValueAt(blocks.blocks[block], blocks.candidatePath(block, permissionsPath))
		sequence, _ := permissions.AsSequence()
		for _, permission := range sequence {
			if resourcemutator.PermissionPrincipal(permission) != principal {
				continue
			}
			location := permission.Location()
			if rel, err := filepath.Rel(b.BundleRootPath, location.File); err == nil {
				location.File = rel
			}
			declarations = append(declarations, location.String())
			level, _ := permission.Get("level").AsString()
			if newLevel == "" || resources.CompareLevels(level, newLevel) > 0 {
				outranking++
			}
		}
	}
	if len(declarations) < 2 {
		return ""
	}
	// The level is written to the declaration with the highest one, so it takes effect unless
	// another declaration also outranks it.
	if newLevel != "" && outranking <= 1 {
		return ""
	}
	return fmt.Sprintf("the principal is declared %d times in permissions (%s); keep one declaration", len(declarations), strings.Join(declarations, ", "))
}

func (c Changes) set(resourceKey, fieldPath string, change *ConfigChangeDesc) {
	if c[resourceKey] == nil {
		c[resourceKey] = make(ResourceChanges)
	}
	c[resourceKey][fieldPath] = change
}

// readRemotePermissions reads the remote permissions of deployed resources whose ACL the plan
// does not read, keyed by resource. Those that declare no permissions are imported as a whole:
// the current ACL cannot tell grants made before the deployment from the ones made since. A
// resource whose ACL cannot be read is returned as skipped, so the rest of the sync still goes
// through.
func readRemotePermissions(ctx context.Context, b *bundle.Bundle, plan *deployplan.Plan) (map[string][]dresources.StatePermission, []SkippedChange) {
	var mu sync.Mutex
	var g errgroup.Group
	g.SetLimit(permissionsReadLimit)
	result := make(map[string][]dresources.StatePermission)
	var skipped []SkippedChange

	for resourceKey, adapter := range unreadPermissionsAdapters(b, plan) {
		g.Go(func() error {
			permissions, err := readPermissions(ctx, b, adapter, resourceKey)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				skipped = append(skipped, permissionsReadSkip(resourceKey, err))
				return nil
			}
			result[resourceKey] = permissions
			return nil
		})
	}

	_ = g.Wait()
	slices.SortFunc(skipped, func(a, b SkippedChange) int { return strings.Compare(a.ResourceKey, b.ResourceKey) })
	return result, skipped
}

// permissionsReadSkip reports a resource whose ACL could not be read. A user who can deploy a
// resource is not necessarily allowed to read its ACL.
func permissionsReadSkip(resourceKey string, err error) SkippedChange {
	reason := SkipReasonPermissionsReadFailed
	if errors.Is(err, apierr.ErrPermissionDenied) {
		reason = SkipReasonPermissionsPermissionDenied
	}
	return SkippedChange{ResourceKey: resourceKey, Reason: reason, Error: err.Error()}
}

// unreadPermissionsAdapters returns the permissions adapter of every deployed resource whose
// config declares no permissions, or declares permissions that were never deployed. A state-only
// permissions entry is deleted on the next deploy without changing the ACL, so it does not count.
func unreadPermissionsAdapters(b *bundle.Bundle, plan *deployplan.Plan) map[string]*dresources.Adapter {
	result := make(map[string]*dresources.Adapter)
	for resourceKey, entry := range plan.Plan {
		if isPermissionsOrGrantsSubResource(resourceKey) || !entry.KeepsID() {
			continue
		}
		permissionsKey := resourceKey + ".permissions"
		if permissions := plan.Plan[permissionsKey]; permissions != nil && permissions.Action != deployplan.Delete && permissions.Action != deployplan.Create {
			continue
		}
		adapter := b.DeploymentBundle.Adapters[config.GetResourceTypeFromKey(permissionsKey)]
		if adapter != nil && adapter.RemoteType() == reflect.TypeFor[*dresources.PermissionsState]() {
			result[resourceKey] = adapter
		}
	}
	return result
}

func readPermissions(ctx context.Context, b *bundle.Bundle, adapter *dresources.Adapter, resourceKey string) ([]dresources.StatePermission, error) {
	sv, err := adapter.PrepareInputConfig([]dresources.StatePermission{}, resourceKey+".permissions")
	if err != nil {
		return nil, err
	}
	// The object ID references a field of the resource, e.g. "/jobs/${resources.jobs.foo.id}". It is
	// resolved here by key, since a key with e.g. spaces does not parse as a reference.
	objectID := sv.Refs["object_id"]
	objectType, field, ok := strings.Cut(objectID, "${"+resourceKey+".")
	field, hasSuffix := strings.CutSuffix(field, "}")
	if !ok || !hasSuffix {
		return nil, fmt.Errorf("unexpected object_id %q", objectID)
	}
	value, err := lookupDeployedField(b, resourceKey, field)
	if err != nil {
		return nil, fmt.Errorf("resolving %s.%s: %w", resourceKey, field, err)
	}

	id := objectType + fmt.Sprint(value)
	remote, err := retry.With(ctx, retry.IsTransientRead, func(ctx context.Context) (any, error) {
		return adapter.DoRead(ctx, id)
	})
	if err != nil {
		return nil, err
	}
	return remote.(*dresources.PermissionsState).EmbeddedSlice, nil
}

// lookupDeployedField reads a field of a deployed resource, such as the ID its permissions are
// keyed by. The plan drops the new state of unchanged resources, so other fields come from the
// remote state it read.
func lookupDeployedField(b *bundle.Bundle, resourceKey, field string) (any, error) {
	if field == "id" {
		return b.DeploymentBundle.StateDB.GetResourceID(resourceKey), nil
	}
	path, err := structpath.ParsePath(field)
	if err != nil {
		return nil, err
	}
	remote, ok := b.DeploymentBundle.RemoteStateCache.Load(resourceKey)
	if !ok {
		return nil, fmt.Errorf("no remote state for %s", resourceKey)
	}
	return structaccess.Get(remote, path)
}

// withoutCurrentUserDefaults drops the current user's grants that exist without being declared.
// For most resources these are IS_OWNER and CAN_MANAGE, one of which FixPermissions adds on
// deploy; another principal's IS_OWNER is kept, so a transferred owner stays the owner after the
// next deploy. For a cluster policy it is the CAN_USE the backend grants its creator: only admins
// create policies and admins can use every policy, so the grant is never needed in the config.
func withoutCurrentUserDefaults(permissions []dresources.StatePermission, currentUser, resourceType string) []dresources.StatePermission {
	return slices.DeleteFunc(permissions, func(p dresources.StatePermission) bool {
		if !isCurrentUserPermission(p, currentUser) {
			return false
		}
		if resourceType == "cluster_policies" {
			return p.Level == iam.PermissionLevelCanUse
		}
		return p.Level == iam.PermissionLevelIsOwner || p.Level == iam.PermissionLevelCanManage
	})
}

func isCurrentUserPermission(p dresources.StatePermission, currentUser string) bool {
	return currentUser != "" && (p.UserName == currentUser || p.ServicePrincipalName == currentUser)
}

func currentUserName(b *bundle.Bundle) string {
	if b.Config.Workspace.CurrentUser == nil {
		return ""
	}
	return b.Config.Workspace.CurrentUser.UserName
}
