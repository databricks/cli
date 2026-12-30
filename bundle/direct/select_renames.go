package direct

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/bundle/direct/dstate"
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
	changesID := false
	for key, entry := range plan.Plan {
		if !entry.ChangesID || state[key].ID == "" {
			continue
		}
		changesID = true
		// A rename that only changes case counts too: the resources left out would keep names in
		// the old case, which the next full deploy sees as a new parent and recreates them.
		if slices.Contains(ucContainerGroups, config.GetResourceTypeFromKey(key)) {
			renamed = append(renamed, key)
		}
	}
	if !changesID {
		return nil
	}
	slices.SortFunc(renamed, func(a, b string) int {
		return strings.Compare(strings.ToLower(state[a].ID), strings.ToLower(state[b].ID))
	})

	moved := map[string][]string{}
	hasGrants := false
	for _, key := range slices.Sorted(maps.Keys(state)) {
		if _, inPlan := plan.Plan[key]; inPlan {
			continue
		}
		// Grants are re-keyed with their resource. Only selecting the resource itself brings
		// them into the plan; one pulled in as a dependency comes without them.
		// By type, not by key: a volume can be named grants.
		isGrants := strings.HasSuffix(config.GetResourceTypeFromKey(key), ".grants")
		var subject string
		if isGrants {
			subject = strings.TrimSuffix(key, ".grants")
		} else {
			subject = key
		}
		var parent string
		if entry, ok := plan.Plan[subject]; isGrants && ok && entry.ChangesID {
			// Any resource the plan gives a new ID, such as a renamed volume, takes its grants along.
			parent = subject
		} else {
			var err error
			parent, err = b.movingParent(state, renamed, subject)
			if err != nil {
				return err
			}
		}
		if parent == "" {
			continue
		}
		item := strings.TrimPrefix(subject, "resources.")
		if isGrants {
			item = "the grants of " + item
			hasGrants = true
		}
		parent = strings.TrimPrefix(parent, "resources.")
		moved[parent] = append(moved[parent], item)
	}

	var errs []string
	for _, parent := range slices.Sorted(maps.Keys(moved)) {
		children := moved[parent]
		pronoun := "it"
		if len(children) > 1 || strings.HasPrefix(children[0], "the grants of ") {
			pronoun = "them"
		}
		advice := fmt.Sprintf("but --select leaves %s out; add %s to --select, or deploy without --select", pronoun, pronoun)
		if hasGrants {
			advice += " (selecting a resource brings its grants)"
		}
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

// movingParent returns the renamed container that moves the deployed resource key: key itself, or
// the outermost one its full name is under. It returns "" when nothing moves it.
func (b *DeploymentBundle) movingParent(state map[string]dstate.ResourceEntry, renamed []string, key string) (string, error) {
	if slices.Contains(renamed, key) {
		return key, nil
	}
	entry, ok := state[key]
	if !ok || len(renamed) == 0 {
		return "", nil
	}
	adapter, err := b.getAdapterForKey(key)
	if err != nil {
		return "", err
	}
	// Only these are addressed by a full name that starts with their parent's. Others in a
	// schema, such as synced tables, are not re-keyed by a full deploy either.
	if cfg := adapter.ResourceConfig(); len(cfg.ParentIDFields) == 0 && len(cfg.FullNameIDFields) == 0 {
		return "", nil
	}
	for _, parent := range renamed {
		// UC names are case-insensitive, and a resource re-keyed after a rename keeps the case
		// of the config while its parent's ID is the backend's lowercased name.
		if strings.HasPrefix(strings.ToLower(entry.ID), strings.ToLower(state[parent].ID)+".") {
			return parent, nil
		}
	}
	return "", nil
}
