package direct

import (
	"fmt"
	"slices"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/bundle/direct/dstate"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/dyn/convert"
	"github.com/databricks/cli/libs/dyn/dynvar"
	"github.com/databricks/cli/libs/dyn/jsonloader"
)

var resourcesPrefix = dyn.MustPathFromString("resources")

// ValidateServicePrincipalPermissionReferences rejects top-level grants to bundle principals
// that are not declared in the config. An unresolved application ID for a declared resource
// is deferred until that resource is created; a missing resource can never resolve.
func ValidateServicePrincipalPermissionReferences(cfg *config.Root) error {
	for i, permission := range cfg.Permissions {
		key, undefined := resources.UndefinedServicePrincipalReference(cfg.Resources.ServicePrincipals, permission.ServicePrincipalName)
		if undefined {
			return fmt.Errorf("permissions[%d] references undefined service principal %q", i, key)
		}
	}
	return nil
}

// ResolveConfigAgainstState resolves ${resources.*} references within the resource at
// target so its runner ("bundle run") sees concrete values rather than references. For a
// reference resources.<group>.<name>.<field>, the value is taken from that resource's
// persisted state (the source of truth after deploy) when available, falling back to
// the config for anything not in state. Non-resource references are left untouched, and
// references that resolve to neither are left as-is rather than failing the command.
//
// Only the target resource is resolved: its runner is the sole consumer of resolved
// config, so resolving other resources is unnecessary work. It is also unsafe — an
// unrelated resource may reference a resource that was never deployed, whose ${...}.id
// falls back to an empty config string and then fails int type-checking.
//
// The state DB holds fields like the immutable snapshot's full_path that never reach the
// config, so it must be open.
func (b *DeploymentBundle) ResolveConfigAgainstState(cfg *config.Root, target dyn.Path) error {
	return cfg.Mutate(func(root dyn.Value) (dyn.Value, error) {
		// Fall back to the fully-normalized config so references to fields that are
		// implied (not explicitly set) still resolve.
		normalized, _ := convert.Normalize(cfg, root, convert.IncludeMissingFields)

		return dyn.MapByPath(root, target, func(_ dyn.Path, resource dyn.Value) (dyn.Value, error) {
			return dynvar.Resolve(resource, func(path dyn.Path) (dyn.Value, error) {
				if !path.HasPrefix(resourcesPrefix) {
					return dyn.InvalidValue, dynvar.ErrSkipResolution
				}
				if v, ok := b.lookupStateField(path); ok {
					return v, nil
				}
				v, err := dyn.GetByPath(normalized, path)
				if err != nil {
					return dyn.InvalidValue, dynvar.ErrSkipResolution
				}
				return v, nil
			})
		})
	})
}

// lookupStateField returns the value at resources.<group>.<name>.<field...> from the
// resource's persisted state, if that resource is in state and holds the field.
func (b *DeploymentBundle) lookupStateField(path dyn.Path) (dyn.Value, bool) {
	if len(path) < 4 || path[0].Key() != "resources" {
		return dyn.InvalidValue, false
	}
	resourceKey := "resources." + path[1].Key() + "." + path[2].Key()
	entry, ok := b.StateDB.GetResourceEntry(resourceKey)
	if !ok || len(entry.State) == 0 {
		return dyn.InvalidValue, false
	}
	return lookupStateEntryField(entry, resourceKey, path)
}

func lookupStateEntryField(entry dstate.ResourceEntry, resourceKey string, path dyn.Path) (dyn.Value, bool) {
	stateVal, err := jsonloader.LoadJSON(entry.State, resourceKey)
	if err != nil {
		return dyn.InvalidValue, false
	}
	fieldVal, err := dyn.GetByPath(stateVal, path[3:])
	if err != nil || !fieldVal.IsValid() {
		return dyn.InvalidValue, false
	}
	return fieldVal, true
}

// ResolveServicePrincipalPermissions partitions folder permissions by availability in state.
func (b *DeploymentBundle) ResolveServicePrincipalPermissions(perms []resources.Permission) (ready, deferred []resources.Permission) {
	return resolveServicePrincipalPermissions(perms, func(path dyn.Path) (dyn.Value, bool) {
		if !b.StateDB.IsOpen() {
			return dyn.InvalidValue, false
		}
		return b.lookupStateField(path)
	})
}

// ResolveServicePrincipalPermissionsFromData resolves against finalized deployment state.
func ResolveServicePrincipalPermissionsFromData(data dstate.Database, perms []resources.Permission) (ready, deferred []resources.Permission) {
	return resolveServicePrincipalPermissions(perms, func(path dyn.Path) (dyn.Value, bool) {
		key := "resources." + path[1].Key() + "." + path[2].Key()
		entry, ok := data.State[key]
		if !ok || len(entry.State) == 0 {
			return dyn.InvalidValue, false
		}
		return lookupStateEntryField(entry, key, path)
	})
}

// WithoutMissingPrincipals drops the folder-grant entries of the principals that the
// pre-apply grant found missing while the deployment state still holds the ID of the
// principal that was gone: a deploy that leaves such a principal out of the plan cannot
// grant it, and granting it again would fail the deploy. A recreate gives the resource a
// new ID, so its grant stays.
func WithoutMissingPrincipals(perms []resources.Permission, missing map[string]string, data dstate.Database) []resources.Permission {
	if len(missing) == 0 {
		return perms
	}
	return slices.DeleteFunc(slices.Clone(perms), func(p resources.Permission) bool {
		path, ok := resources.ServicePrincipalApplicationIDReference(p.ServicePrincipalName)
		if !ok {
			return false
		}
		key := path[:3].String()
		deletedID, found := missing[key]
		entry, ok := data.State[key]
		return found && ok && entry.ID == deletedID
	})
}

func resolveServicePrincipalPermissions(perms []resources.Permission, lookup func(dyn.Path) (dyn.Value, bool)) (ready, deferred []resources.Permission) {
	for _, p := range perms {
		path, ok := resources.ServicePrincipalApplicationIDReference(p.ServicePrincipalName)
		if ok {
			value, found := lookup(path)
			name, isString := value.AsString()
			if !found || !isString || name == "" {
				deferred = append(deferred, p)
				continue
			}
			p.ServicePrincipalName = name
		}
		ready = append(ready, p)
	}
	return ready, deferred
}
