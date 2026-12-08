package direct

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/bundle/direct/dstate"
	"github.com/databricks/cli/libs/structs/structaccess"
	"github.com/databricks/cli/libs/structs/structpath"
)

type parentResourceID struct {
	resourceType string
	id           string
}

func (deployment *DeploymentBundle) addParentDependencies(plan *deployplan.Plan, db *dstate.Database) error {
	byID := make(map[parentResourceID][]string)
	for _, key := range slices.Sorted(maps.Keys(db.State)) {
		entry := db.State[key]
		if entry.ID != "" && plan.Plan[key] != nil {
			id := parentResourceID{config.GetResourceTypeFromKey(key), entry.ID}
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
		for _, rule := range rules {
			id, err := rule.ParentID(saved.ID, state)
			if err != nil {
				return fmt.Errorf("%s: identifying parent: %w", key, err)
			}
			for _, parent := range byID[parentResourceID{rule.ResourceType, id}] {
				dep := deployplan.DependsOnEntry{Node: parent, Label: deployplan.ParentDependencyPrefix + rule.Field.String()}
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

func (deployment *DeploymentBundle) addParentRecreates(entry *deployplan.PlanEntry, saved, desired, remote any) error {
	for _, dep := range entry.DependsOn {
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
