package direct

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/bundle/direct/dresources"
	"github.com/databricks/cli/bundle/direct/dstate"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/dyn/dynvar"
	"github.com/databricks/cli/libs/structs/structaccess"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/databricks-sdk-go"
)

type parentResourceID struct {
	resourceType string
	id           string
}

func parentIDsEqual(rule dresources.ParentResourceRule, left, right string) bool {
	if rule.IDPrefix {
		return strings.EqualFold(left, right)
	}
	return left == right
}

func ValidateFormerParents(ctx context.Context, deployment *DeploymentBundle, client *databricks.WorkspaceClient, plan *deployplan.Plan) error {
	if err := deployment.init(client); err != nil {
		return err
	}
	database := &deployment.StateDB.Data
	for key, entry := range plan.Plan {
		for _, dependency := range entry.DependsOn {
			if dependency.Kind != deployplan.FormerParentDependencyKind {
				continue
			}
			adapter, err := deployment.getAdapterForKey(key)
			if err != nil {
				return err
			}
			saved, exists := database.State[key]
			parent, parentExists := database.State[dependency.Node]
			if !exists || saved.ID == "" || !parentExists || parent.ID == "" {
				return fmt.Errorf("%s: former parent identity is not recorded", key)
			}
			state, err := parseState(adapter.StateType(), saved.State)
			if err != nil {
				return fmt.Errorf("%s: interpreting state: %w", key, err)
			}
			matched := false
			for _, rule := range adapter.ResourceConfig().ParentResources {
				if rule.ResourceType != config.GetResourceTypeFromKey(dependency.Node) || dependency.Label != deployplan.ParentDependencyPrefix+rule.Field.String() {
					continue
				}
				oldID, err := rule.ParentID(saved.ID, state)
				if err != nil {
					return fmt.Errorf("%s: identifying recorded parent: %w", key, err)
				}
				if !parentIDsEqual(rule, oldID, parent.ID) {
					continue
				}
				if entry.ID != "" {
					actualParent, err := rule.ParentID(entry.ID, state)
					if err != nil || !parentIDsEqual(rule, actualParent, oldID) {
						return fmt.Errorf("%s: planned resource identity does not match former parent", key)
					}
				}
				moving, err := parentChanged(deployment, plan, rule, adapter, entry, database, dependency.Node, oldID)
				if err != nil {
					return fmt.Errorf("%s: identifying desired parent: %w", key, err)
				}
				matched = moving
				if matched {
					break
				}
			}
			if !matched {
				return fmt.Errorf("%s: former parent does not match recorded and desired identities", key)
			}
		}
	}
	return nil
}

func addParentDependencies(deployment *DeploymentBundle, plan *deployplan.Plan, db *dstate.Database) error {
	byID := make(map[parentResourceID][]string)
	for _, key := range slices.Sorted(maps.Keys(db.State)) {
		entry := db.State[key]
		if entry.ID != "" && plan.Plan[key] != nil {
			resourceType := config.GetResourceTypeFromKey(key)
			id := parentResourceID{resourceType, entry.ID}
			if resourceType == "schemas" {
				id.id = strings.ToLower(id.id)
			}
			byID[id] = append(byID[id], key)
		}
	}

	for _, key := range slices.Sorted(maps.Keys(plan.Plan)) {
		entry := plan.Plan[key]
		entry.DependsOn = slices.DeleteFunc(entry.DependsOn, func(dep deployplan.DependsOnEntry) bool {
			return strings.HasPrefix(dep.Label, deployplan.ParentDependencyPrefix)
		})
		saved, ok := db.State[key]
		if !ok || saved.ID == "" {
			continue
		}
		adapter, err := deployment.getAdapterForKey(key)
		if err != nil {
			return err
		}
		rules := adapter.ResourceConfig().ParentResources
		if len(rules) == 0 {
			continue
		}
		state, err := parseState(adapter.StateType(), saved.State)
		if err != nil {
			return fmt.Errorf("%s: interpreting state: %w", key, err)
		}
		if entry.Action != deployplan.Delete && entry.NewState != nil {
			for _, rule := range rules {
				if err := addDesiredParentDependency(deployment, plan, key, rule, adapter, entry); err != nil {
					return fmt.Errorf("%s: identifying new parent: %w", key, err)
				}
			}
		}
		for _, rule := range rules {
			id, err := rule.ParentID(saved.ID, state)
			if err != nil {
				return fmt.Errorf("%s: identifying parent: %w", key, err)
			}
			lookupID := id
			if rule.IDPrefix && rule.ResourceType == "schemas" {
				lookupID = strings.ToLower(lookupID)
			}
			for _, parent := range byID[parentResourceID{rule.ResourceType, lookupID}] {
				moving, err := parentChanged(deployment, plan, rule, adapter, entry, db, parent, id)
				if err != nil {
					return fmt.Errorf("%s: identifying desired parent: %w", key, err)
				}
				kind := ""
				if moving {
					kind = deployplan.FormerParentDependencyKind
				}
				dep := deployplan.DependsOnEntry{Node: parent, Label: deployplan.ParentDependencyPrefix + rule.Field.String(), Kind: kind}
				if !slices.Contains(entry.DependsOn, dep) {
					entry.DependsOn = append(entry.DependsOn, dep)
				}
			}
		}
		slices.SortFunc(entry.DependsOn, func(left, right deployplan.DependsOnEntry) int {
			if left.Node != right.Node {
				return strings.Compare(left.Node, right.Node)
			}
			return strings.Compare(left.Label, right.Label)
		})
	}
	return nil
}

func addDesiredParentDependency(deployment *DeploymentBundle, plan *deployplan.Plan, key string, rule dresources.ParentResourceRule, adapter *dresources.Adapter, entry *deployplan.PlanEntry) error {
	desired, err := entry.NewState.ToStructVar(adapter.StateType())
	if err != nil {
		return err
	}
	var targetID string
	if rule.IDPrefix {
		resourceID, err := desiredResourceID(deployment, plan, key)
		if err != nil || resourceID == "" {
			return err
		}
		targetID, err = rule.ParentID(resourceID, desired.Value)
		if err != nil {
			return err
		}
	} else {
		if _, unresolved := desired.Refs[rule.Field.String()]; unresolved {
			return nil
		}
		value, err := structaccess.Get(desired.Value, rule.Field)
		if err != nil {
			return err
		}
		targetID, _ = value.(string)
	}
	if targetID == "" {
		return nil
	}
	for _, target := range slices.Sorted(maps.Keys(plan.Plan)) {
		if config.GetResourceTypeFromKey(target) != rule.ResourceType || plan.Plan[target].Action == deployplan.Delete {
			continue
		}
		id, err := desiredResourceID(deployment, plan, target)
		if err != nil {
			return err
		}
		if id == "" || !parentIDsEqual(rule, id, targetID) {
			continue
		}
		dependency := deployplan.DependsOnEntry{Node: target, Label: deployplan.ParentDependencyPrefix + rule.Field.String()}
		if !slices.Contains(entry.DependsOn, dependency) {
			entry.DependsOn = append(entry.DependsOn, dependency)
		}
	}
	return nil
}

func removeMovedFormerParents(adapter *dresources.Adapter, entry *deployplan.PlanEntry, savedID string, savedState any) error {
	if entry.ID == "" {
		return nil
	}
	for _, rule := range adapter.ResourceConfig().ParentResources {
		oldParent, err := rule.ParentID(savedID, savedState)
		if err != nil {
			return err
		}
		movedParent, err := rule.ParentID(entry.ID, savedState)
		if err != nil {
			return err
		}
		if !parentIDsEqual(rule, oldParent, movedParent) {
			entry.DependsOn = slices.DeleteFunc(entry.DependsOn, func(dependency deployplan.DependsOnEntry) bool {
				return dependency.Kind == deployplan.FormerParentDependencyKind && dependency.Label == deployplan.ParentDependencyPrefix+rule.Field.String()
			})
		}
	}
	return nil
}

func parentChanged(deployment *DeploymentBundle, plan *deployplan.Plan, rule dresources.ParentResourceRule, adapter *dresources.Adapter, entry *deployplan.PlanEntry, db *dstate.Database, oldParent, oldID string) (bool, error) {
	if entry.Action == deployplan.Delete || entry.NewState == nil {
		return false, nil
	}
	desired, err := entry.NewState.ToStructVar(adapter.StateType())
	if err != nil {
		return false, err
	}
	if reference, ok := desired.Refs[rule.Field.String()]; ok {
		ref, ok := dynvar.NewRef(dyn.V(reference))
		if !ok {
			return false, nil
		}
		var targetID string
		for _, referencePath := range ref.References() {
			path, err := structpath.ParsePath(referencePath)
			if err != nil || path.Len() < 4 {
				continue
			}
			target, _ := splitResourcePath(path)
			if config.GetResourceTypeFromKey(target) != rule.ResourceType {
				continue
			}
			if targetID != "" {
				return false, nil
			}
			parent, exists := db.State[target]
			if exists && parent.ID != "" {
				targetID = parent.ID
				continue
			}
			targetID, err = desiredResourceID(deployment, plan, target)
			if err != nil {
				return false, err
			}
		}
		return targetID != "" && !parentIDsEqual(rule, targetID, oldID), nil
	}
	if rule.IDPrefix && adapter.HasIDFromState() && !hasUnresolvedIDField(adapter, desired) {
		id, err := adapter.IDFromState(desired.Value)
		if err != nil {
			return false, err
		}
		parentID, err := rule.ParentID(id, desired.Value)
		if err != nil {
			return false, err
		}
		return parentIdentityChanged(deployment, plan, rule, oldParent, oldID, parentID)
	}
	value, err := structaccess.Get(desired.Value, rule.Field)
	if err != nil || value == nil {
		return false, err
	}
	id, ok := value.(string)
	if !ok || id == "" {
		return false, nil
	}
	if rule.IDPrefix {
		if rule.Field.String() != "name" {
			return false, nil
		}
		id, err = rule.ParentID(id, desired.Value)
		if err != nil {
			return false, err
		}
	}
	return parentIdentityChanged(deployment, plan, rule, oldParent, oldID, id)
}

func parentIdentityChanged(deployment *DeploymentBundle, plan *deployplan.Plan, rule dresources.ParentResourceRule, oldParent, oldID, desiredID string) (bool, error) {
	if parentIDsEqual(rule, desiredID, oldID) {
		return false, nil
	}
	if plan.Plan[oldParent].Action == deployplan.Delete || plan.Plan[oldParent].Action == deployplan.Skip {
		return true, nil
	}
	oldDesiredID, err := desiredResourceID(deployment, plan, oldParent)
	if err != nil {
		return false, err
	}
	return oldDesiredID != "" && !parentIDsEqual(rule, oldDesiredID, desiredID), nil
}

func desiredResourceID(deployment *DeploymentBundle, plan *deployplan.Plan, key string) (string, error) {
	entry := plan.Plan[key]
	if entry == nil || entry.NewState == nil {
		return "", nil
	}
	adapter, err := deployment.getAdapterForKey(key)
	if err != nil {
		return "", err
	}
	state, err := entry.NewState.ToStructVar(adapter.StateType())
	if err != nil || hasUnresolvedIDField(adapter, state) {
		return "", err
	}
	if adapter.HasIDFromState() {
		return adapter.IDFromState(state.Value)
	}
	fields := adapter.ResourceConfig().ProvidedIDRules()
	if len(fields) != 1 {
		return "", nil
	}
	field, err := structpath.ParsePath(fields[0].Field.String())
	if err != nil {
		return "", err
	}
	value, err := structaccess.Get(state.Value, field)
	if err != nil {
		return "", err
	}
	id, _ := value.(string)
	return id, nil
}

func addParentRecreates(deployment *DeploymentBundle, entry *deployplan.PlanEntry, saved, desired, remote any) error {
	for _, dep := range entry.DependsOn {
		if dep.Kind == deployplan.FormerParentDependencyKind {
			continue
		}
		field, isParent := strings.CutPrefix(dep.Label, deployplan.ParentDependencyPrefix)
		if !isParent {
			continue
		}
		parent, err := deployment.Plan.ReadLockEntry(dep.Node)
		if err != nil {
			return err
		}
		action := parent.Action
		deployment.Plan.ReadUnlockEntry(dep.Node)
		if action != deployplan.Recreate && action != deployplan.Create {
			continue
		}
		if change := entry.Changes[field]; change != nil && change.Action == deployplan.Recreate {
			continue
		}
		path, err := structpath.ParsePath(field)
		if err != nil {
			return err
		}
		oldValue, err := structaccess.Get(saved, path)
		if err != nil {
			return err
		}
		newValue, err := structaccess.Get(desired, path)
		if err != nil {
			return err
		}
		remoteValue, err := structaccess.Get(remote, path)
		if err != nil {
			return err
		}
		entry.Changes[field] = &deployplan.ChangeDesc{
			Action: deployplan.Recreate,
			Reason: deployplan.ReasonParentRecreated,
			Old:    oldValue,
			New:    newValue,
			Remote: remoteValue,
		}
	}
	return nil
}
