package direct

import (
	"fmt"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/bundle/terraform_dabs_map"
	"github.com/databricks/cli/libs/structs/structaccess"
	"github.com/databricks/cli/libs/structs/structpath"
)

// FilterToExcluded filters the plan while protecting references held by excluded resources.
func (b *DeploymentBundle) FilterToExcluded(excluded []string) error {
	invalidated := make(map[string][]deployplan.DependsOnEntry)
	for key, planned := range b.Plan.Plan {
		if planned.Gone || planned.Action == deployplan.Create {
			continue
		}
		stored, ok := b.StateDB.GetResourceEntry(key)
		if !ok {
			continue
		}
		for _, dep := range stored.DependsOn {
			broken, err := b.referenceInvalidated(dep)
			if err != nil {
				return fmt.Errorf("checking deployed reference from %s: %w", key, err)
			}
			if broken {
				invalidated[key] = append(invalidated[key], dep)
			}
		}
	}
	return b.Plan.FilterToExcluded(excluded, invalidated)
}

func (b *DeploymentBundle) referenceInvalidated(dep deployplan.DependsOnEntry) (bool, error) {
	entry := b.Plan.Plan[dep.Node]
	if entry == nil || dep.Label == deployplan.LifecycleDependsOnLabel || dep.Node == resources.SnapshotKey {
		return false, nil
	}
	switch entry.Action {
	case deployplan.Create, deployplan.Skip:
		return false, nil
	case deployplan.Update:
		if entry.StateOnly {
			return false, nil
		}
	case deployplan.Delete:
		return !entry.IsStateOnly(), nil
	case deployplan.Recreate:
		return true, nil
	default:
	}
	target, field, ok, err := pureRefTarget(dep.Label)
	if err != nil {
		return false, err
	}
	if !ok || target != dep.Node {
		return true, nil
	}
	field, err = terraform_dabs_map.TerraformPathToDABs(config.GetResourceTypeFromKey(dep.Node), field)
	if err != nil {
		return false, err
	}
	if field.String() == "id" {
		return !entry.Action.KeepsID(), nil
	}
	adapter, err := b.getAdapterForKey(dep.Node)
	if err != nil {
		return false, err
	}
	if adapter.IsInternalIDField(field) {
		return false, nil
	}
	if entry.Action == deployplan.UpdateWithID {
		return true, nil
	}
	if adapter.FieldTriggersRecreate(field) || adapter.FieldIsStableOutput(field) {
		return false, nil
	}
	if structaccess.ValidatePath(adapter.StateType(), field) != nil {
		return true, nil //nolint:nilerr // An output absent from state cannot be proven stable.
	}
	// Diff paths use keyed list entries, while references use positional indices.
	for _, node := range field.AsSlice() {
		if _, indexed := node.Index(); indexed {
			field = node.Parent()
			break
		}
	}
	for path, change := range entry.Changes {
		if change.Action == deployplan.Skip {
			continue
		}
		changed, err := structpath.ParsePath(path)
		if err != nil {
			return false, err
		}
		if changed.HasPrefix(field) || field.HasPrefix(changed) {
			return true, nil
		}
	}
	return false, nil
}
