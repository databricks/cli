package direct

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/databricks/cli/bundle/deployplan"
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
		adapter, err := b.getAdapterForKey(key)
		if err != nil {
			return err
		}
		// Only these follow a parent's rename (see addParentMoves).
		if !adapter.HasIDFromState() {
			continue
		}
		for _, dep := range b.StateDB.Data.State[key].DependsOn {
			renamed, err := renamesWith(plan, dep)
			if err != nil {
				return fmt.Errorf("%s: %w", key, err)
			}
			if renamed {
				moved[dep.Node] = append(moved[dep.Node], key)
				break
			}
		}
	}

	var errs []string
	for _, parent := range slices.Sorted(maps.Keys(moved)) {
		errs = append(errs, fmt.Sprintf("renaming %s moves %s, which --select leaves out; add them to --select, or deploy without --select",
			parent, strings.Join(moved[parent], ", ")))
	}
	if len(errs) == 0 {
		return nil
	}
	return errors.New(strings.Join(errs, "\n"))
}

// renamesWith reports whether dep refers to a field of its parent that the plan changes in a way
// that gives the parent a new ID.
func renamesWith(plan *deployplan.Plan, dep deployplan.DependsOnEntry) (bool, error) {
	parent := plan.Plan[dep.Node]
	if parent == nil || !parent.ChangesID {
		return false, nil
	}
	_, field, pure, err := pureRefTarget(dep.Label)
	if err != nil || !pure {
		return false, err
	}
	change := parent.Changes[field.String()]
	return change != nil && change.ChangesID, nil
}
