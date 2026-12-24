package direct

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/libs/structs/structaccess"
	"github.com/databricks/cli/libs/structs/structdiff"
	"github.com/databricks/databricks-sdk-go"
)

// CheckRenamesMoveOnlySelected rejects a plan narrowed by --select that renames a parent other
// deployed resources follow, such as a schema with volumes in it, while leaving them out. The
// backend moves them with the parent, but their state would keep the old ID: a later deploy that
// removes one from the config finds nothing at that ID and drops it from the state, leaving it
// behind in the workspace.
// StateDB must already be open for read before calling this function.
func (b *DeploymentBundle) CheckRenamesMoveOnlySelected(client *databricks.WorkspaceClient, plan *deployplan.Plan) error {
	b.StateDB.AssertOpenedForRead()
	if err := b.init(client); err != nil {
		return err
	}

	moved := map[string][]string{}
	for _, key := range slices.Sorted(maps.Keys(b.StateDB.Data.State)) {
		if _, inPlan := plan.Plan[key]; inPlan {
			continue
		}
		parent, err := b.movingParent(plan, key)
		if err != nil {
			return fmt.Errorf("%s: %w", key, err)
		}
		if parent != "" {
			parent = strings.TrimPrefix(parent, "resources.")
			moved[parent] = append(moved[parent], strings.TrimPrefix(key, "resources."))
		}
	}

	var errs []string
	for _, parent := range slices.Sorted(maps.Keys(moved)) {
		children := moved[parent]
		pronoun := "it"
		if len(children) > 1 {
			pronoun = "them"
		}
		errs = append(errs, fmt.Sprintf("renaming %s moves %s with it, but --select leaves %s out; add %s to --select, or deploy without --select",
			parent, strings.Join(children, ", "), pronoun, pronoun))
	}
	if len(errs) == 0 {
		return nil
	}
	return errors.New(strings.Join(errs, "\n"))
}

// movingParent returns the parent whose rename in plan moves the deployed resource key, or "".
// Like the backend, it goes by the fields that place the resource under its parent
// (parent_id_fields): the resource moves when one holds the parent's old name.
func (b *DeploymentBundle) movingParent(plan *deployplan.Plan, key string) (string, error) {
	adapter, err := b.getAdapterForKey(key)
	if err != nil {
		return "", err
	}
	rules := adapter.ResourceConfig().ParentIDFields
	if len(rules) == 0 {
		return "", nil
	}
	entry := b.StateDB.Data.State[key]
	var savedState any
	for _, dep := range entry.DependsOn {
		parent := plan.Plan[dep.Node]
		if parent == nil || !parent.ChangesID {
			continue
		}
		if savedState == nil {
			savedState, err = parseState(adapter.StateType(), entry.State)
			if err != nil {
				return "", fmt.Errorf("interpreting state: %w", err)
			}
		}
		for _, rule := range rules {
			value, err := structaccess.GetByString(savedState, rule.Field.String())
			if err != nil {
				return "", err
			}
			for _, change := range parent.Changes {
				if change.ChangesID && structdiff.IsEqual(value, change.Old) {
					return dep.Node, nil
				}
			}
		}
	}
	return "", nil
}
