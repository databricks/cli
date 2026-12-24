package direct

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/databricks-sdk-go"
)

// ucContainerGroups are the resource types whose rename moves the Unity Catalog objects in them;
// their IDs are full names that prefix the full names of what they contain.
var ucContainerGroups = []string{"catalogs", "schemas"}

// CheckRenamesMoveOnlySelected rejects a plan narrowed by --select that renames a parent other
// deployed resources follow, such as a schema with volumes in it, while leaving them out. The
// backend moves them with the parent, but their state would keep the old ID: a later deploy that
// removes one from the config finds nothing at that ID and drops it from the state, leaving it
// behind in the workspace.
// StateDB must already be open for read before calling this function.
// remakePlan words the advice for a saved plan narrowed when it was made, which only making the
// plan again can fix.
func (b *DeploymentBundle) CheckRenamesMoveOnlySelected(client *databricks.WorkspaceClient, plan *deployplan.Plan, remakePlan bool) error {
	b.StateDB.AssertOpenedForRead()
	if err := b.init(client); err != nil {
		return err
	}
	state := b.StateDB.Data.State

	// The old full names of the renamed containers, outermost first, so that a resource in a
	// renamed catalog is blamed on the catalog and not on the schema that follows it.
	var renamed []string
	for key, entry := range plan.Plan {
		if entry.ChangesID && slices.Contains(ucContainerGroups, config.GetResourceTypeFromKey(key)) && state[key].ID != "" && !onlyCaseChanges(entry) {
			renamed = append(renamed, key)
		}
	}
	slices.SortFunc(renamed, func(a, b string) int {
		return strings.Compare(strings.ToLower(state[a].ID), strings.ToLower(state[b].ID))
	})

	moved := map[string][]string{}
	for _, key := range slices.Sorted(maps.Keys(state)) {
		if _, inPlan := plan.Plan[key]; inPlan {
			continue
		}
		adapter, err := b.getAdapterForKey(key)
		if err != nil {
			return err
		}
		// Only these are addressed by a full name that starts with their parent's. Others in a
		// schema, such as synced tables and vector search indexes, are not re-keyed by a full
		// deploy either.
		if len(adapter.ResourceConfig().ParentIDFields) == 0 {
			continue
		}
		for _, parent := range renamed {
			// UC names are case-insensitive, and a resource re-keyed after a rename keeps the case
			// of the config while its parent's ID is the backend's lowercased name.
			if strings.HasPrefix(strings.ToLower(state[key].ID), strings.ToLower(state[parent].ID)+".") {
				parent = strings.TrimPrefix(parent, "resources.")
				moved[parent] = append(moved[parent], strings.TrimPrefix(key, "resources."))
				break
			}
		}
	}

	var errs []string
	for _, parent := range slices.Sorted(maps.Keys(moved)) {
		children := moved[parent]
		pronoun := "it"
		if len(children) > 1 {
			pronoun = "them"
		}
		advice := fmt.Sprintf("but --select leaves %s out; add %s to --select, or deploy without --select", pronoun, pronoun)
		if remakePlan {
			advice = fmt.Sprintf("but the plan leaves %s out; make the plan again with %s in --select, or without --select", pronoun, pronoun)
		}
		errs = append(errs, fmt.Sprintf("renaming %s moves %s with it, %s", parent, strings.Join(children, ", "), advice))
	}
	if len(errs) == 0 {
		return nil
	}
	return errors.New(strings.Join(errs, "\n"))
}

// onlyCaseChanges reports whether every change that gives entry a new ID only changes the case of
// a name, which moves nothing in Unity Catalog.
func onlyCaseChanges(entry *deployplan.PlanEntry) bool {
	found := false
	for _, change := range entry.Changes {
		if !change.ChangesID {
			continue
		}
		oldName, oldOK := change.Old.(string)
		newName, newOK := change.New.(string)
		if !oldOK || !newOK || !strings.EqualFold(oldName, newName) {
			return false
		}
		found = true
	}
	return found
}
