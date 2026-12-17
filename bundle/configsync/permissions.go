package configsync

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"sync"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/mutator"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/bundle/direct/dresources"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/iamutil"
	"github.com/databricks/cli/libs/logdiag"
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
func addPermissionsChanges(ctx context.Context, changes Changes, b *bundle.Bundle, plan *deployplan.Plan, remote map[string][]dresources.StatePermission, source dyn.Value) ([]SkippedChange, error) {
	var skipped []SkippedChange
	for resourceKey, entry := range plan.Plan {
		unapplied, err := addDeclaredPermissionsChanges(ctx, changes, b, resourceKey, entry, true, source)
		if err != nil {
			return nil, err
		}
		skipped = append(skipped, unapplied...)
	}

	currentUser := currentUserName(b)
	for resourceKey, permissions := range remote {
		if entry := plan.Plan[resourceKey+".permissions"]; entry != nil && entry.Action == deployplan.Create {
			unapplied, err := addUndeployedPermissionsChanges(ctx, changes, b, resourceKey, permissions, source)
			if err != nil {
				return nil, err
			}
			skipped = append(skipped, unapplied...)
			continue
		}

		permissions = withoutCurrentUserDefaults(slices.Clone(permissions), currentUser, config.GetResourceTypeFromKey(resourceKey))
		if len(permissions) == 0 {
			continue
		}
		value, err := normalizeValue(permissions)
		if err != nil {
			return nil, fmt.Errorf("failed to compute config change for %s: %w", resourceKey, err)
		}
		changes.set(resourceKey, "permissions", &ConfigChangeDesc{
			Operation: OperationAdd,
			Value:     value,
		})
	}
	return skipped, nil
}

// addDeclaredPermissionsChanges turns the plan's changes to a resource's permissions into
// changes of its permissions field, e.g. "[user_name='a'].level" becomes
// "permissions[user_name='a'].level". Only entries written in the resource's config are changed:
// the ones FixPermissions or bundle-level permissions add have no YAML node to write to.
// deployed reports whether the plan's Old is the deployed state; permissions never deployed have none.
// source is the config as the files declare it, see sourceConfig.
func addDeclaredPermissionsChanges(ctx context.Context, changes Changes, b *bundle.Bundle, resourceKey string, entry *deployplan.PlanEntry, deployed bool, source dyn.Value) ([]SkippedChange, error) {
	if _, ok := entry.RemoteState.(*dresources.PermissionsState); !ok {
		return nil, nil
	}
	declared := declaredPrincipals(ctx, b, resourceKey, source)
	if len(declared) == 0 {
		return nil, nil
	}
	parentKey := strings.TrimSuffix(resourceKey, ".permissions")
	ambiguous := make(map[string][]string)

	for path, changeDesc := range entry.Changes {
		node, err := structpath.ParsePath(path)
		if err != nil {
			return nil, fmt.Errorf("failed to parse path %s: %w", path, err)
		}
		nodes := node.AsSlice()
		if len(nodes) == 0 {
			// The remote ACL has no direct entries left, so the change covers the whole list.
			if changeDesc.Action != deployplan.Skip {
				for key, selectors := range declared {
					if len(selectors) > 1 {
						if !deployed || !structdiff.IsEqual(changeDesc.Old, changeDesc.Remote) {
							ambiguous[key] = selectors
						}
						continue
					}
					changes.set(parentKey, "permissions"+selectors[0], &ConfigChangeDesc{Operation: OperationRemove})
				}
			}
			continue
		}
		if _, _, ok := nodes[0].KeyValue(); !ok {
			continue
		}
		selectors, isDeclared := declared[nodes[0].String()]
		if changeDesc.New != nil && !isDeclared {
			continue
		}
		if isDeclared && len(selectors) == 1 {
			path = selectors[0] + strings.TrimPrefix(path, nodes[0].String())
		}

		fieldPath := "permissions" + path
		change, err := convertPlanChange(parentKey, fieldPath, changeDesc, "", b.Config.Presets.NamePrefix, false)
		if err != nil {
			return nil, fmt.Errorf("failed to compute config change for path %s: %w", resourceKey+"."+path, err)
		}
		if change == nil {
			continue
		}
		change.remoteUnchanged = deployed && structdiff.IsEqual(changeDesc.Old, changeDesc.Remote)
		if len(selectors) > 1 {
			if !change.remoteUnchanged {
				ambiguous[nodes[0].String()] = selectors
			}
			continue
		}
		changes.set(parentKey, fieldPath, change)
	}

	var skipped []SkippedChange
	for _, key := range slices.Sorted(maps.Keys(ambiguous)) {
		selectors := slices.Clone(ambiguous[key])
		slices.Sort(selectors)
		skipped = append(skipped, SkippedChange{ResourceKey: parentKey, Reason: SkipReasonAmbiguousPermissions, Entries: selectors})
	}
	return skipped, nil
}

// addUndeployedPermissionsChanges compares the remote ACL of a deployed resource with the
// permissions its config declares but that were never deployed, e.g. after an import was saved.
// The plan creates those without reading the ACL, and creating them replaces it, so a grant made
// since would be dropped by the next deploy.
func addUndeployedPermissionsChanges(ctx context.Context, changes Changes, b *bundle.Bundle, resourceKey string, remote []dresources.StatePermission, source dyn.Value) ([]SkippedChange, error) {
	permissionsKey := resourceKey + ".permissions"
	sv, ok := b.DeploymentBundle.StateCache.Load(permissionsKey)
	if !ok {
		return nil, fmt.Errorf("no config state for %s", permissionsKey)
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
		return nil, fmt.Errorf("failed to compare permissions of %s: %w", resourceKey, err)
	}

	entry := &deployplan.PlanEntry{RemoteState: remoteState, Changes: make(deployplan.Changes)}
	for _, ch := range diff {
		entry.Changes[ch.Path.String()] = &deployplan.ChangeDesc{Action: deployplan.Update, New: ch.New, Remote: ch.Old}
	}
	return addDeclaredPermissionsChanges(ctx, changes, b, permissionsKey, entry, false, source)
}

// declaredPrincipals maps plan selectors to selectors in the resource's config.
// Entries added by mutators have no location. A principal declared more than once in the files
// has one entry in b.Config, since FixPermissions merges identical ones; source, the config as the
// files declare it, gives back each declaration.
func declaredPrincipals(ctx context.Context, b *bundle.Bundle, resourceKey string, source dyn.Value) map[string][]string {
	path, err := dyn.NewPathFromString(resourceKey)
	if err != nil {
		return nil
	}
	permissions, _ := dyn.GetByPath(b.Config.Value(), path)
	sequence, _ := permissions.AsSequence()
	sourcePermissions, _ := dyn.GetByPath(source, path)
	sourceSequence, _ := sourcePermissions.AsSequence()
	declarations := make(map[string]int)
	for _, permission := range sourceSequence {
		for _, selector := range principalSelectors(permission) {
			declarations[selector]++
		}
	}
	result := make(map[string][]string)
	for _, permission := range sequence {
		if permission.Location().File == "" {
			continue
		}
		for _, key := range []string{"user_name", "service_principal_name", "group_name"} {
			if value, ok := permission.Get(key).AsString(); ok && value != "" {
				selector := structpath.NewKeyValue(nil, key, value).String()
				if ref, ok := resources.ServicePrincipalApplicationIDReference(value); ok {
					resource := ref[:3].String()
					entry := b.DeploymentBundle.Plan.Plan[resource]
					var resolved any
					var err error
					if entry != nil && entry.Action == deployplan.Skip {
						// The plan drops the new state of unchanged resources after resolving references.
						resolved, err = lookupDeployedField(b, resource, "application_id")
					} else if path, parseErr := structpath.ParsePath(ref.String()); parseErr == nil {
						resolved, err = b.DeploymentBundle.LookupReferencePreDeploy(ctx, path)
					}
					if name, ok := resolved.(string); err == nil && ok && name != "" {
						value = name
					}
				}
				planKey := key
				// The plan keys a UUID user name under service_principal_name.
				if key == "user_name" && iamutil.IsServicePrincipalName(value) {
					planKey = "service_principal_name"
				}
				planSelector := structpath.NewKeyValue(nil, planKey, value).String()
				for range max(declarations[selector], 1) {
					result[planSelector] = append(result[planSelector], selector)
				}
			}
		}
	}
	return result
}

// principalSelectors returns the selectors of the principal a permission entry names, as written
// in the config, e.g. "[user_name='a']".
func principalSelectors(permission dyn.Value) []string {
	var selectors []string
	for _, key := range []string{"user_name", "service_principal_name", "group_name"} {
		if value, ok := permission.Get(key).AsString(); ok && value != "" {
			selectors = append(selectors, structpath.NewKeyValue(nil, key, value).String())
		}
	}
	return selectors
}

// sourceConfig returns the config as the files declare it: before FixPermissions merges identical
// permission entries, and before variables resolve. It is dyn.NilValue when the plan has no
// permissions or the bundle has no files, so the files are read only when they matter.
func sourceConfig(ctx context.Context, b *bundle.Bundle, plan *deployplan.Plan) dyn.Value {
	if b.BundleRoot == nil || !slices.ContainsFunc(slices.Collect(maps.Keys(plan.Plan)), func(key string) bool {
		return strings.HasSuffix(key, ".permissions")
	}) {
		return dyn.NilValue
	}
	// The diagnostics repeat those of the load that produced b, so they are collected and dropped.
	loadCtx := logdiag.IsolatedContext(ctx)
	logdiag.SetCollect(loadCtx, true)
	fresh := &bundle.Bundle{BundleRootPath: b.BundleRootPath, BundleRoot: b.BundleRoot}
	mutator.DefaultMutators(loadCtx, fresh)
	if target := b.Config.Bundle.Target; target != "" {
		if _, ok := fresh.Config.Targets[target]; ok {
			bundle.ApplyContext(loadCtx, fresh, mutator.SelectTarget(target))
		}
	}
	logdiag.FlushCollected(loadCtx)
	return fresh.Config.Value()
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
