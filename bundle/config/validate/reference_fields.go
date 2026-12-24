package validate

import (
	"context"
	"slices"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/bundle/direct"
	"github.com/databricks/cli/bundle/direct/dstate"
	"github.com/databricks/cli/bundle/libraries"
	"github.com/databricks/cli/bundle/trampoline"
	"github.com/databricks/cli/libs/dagrun"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/structs/structpath"
)

type planReferences struct {
	bundle.RO
	afterBuild bool
}

// PlanReferences rejects, for "bundle validate", which runs no build, what the plan rejects in the
// references between resources and in lifecycle.depends_on: a dependency cycle, references to
// resource fields that do not exist, such as ${resources.volumes.bar.non_existent}, and references
// to resources that are not in the config (for plan and deploy, also to resources removed from it
// and planned for deletion). The plan rejects them too, but only after deploy has uploaded the
// files. All checks share one offline plan (see direct.PlanOffline).
func PlanReferences() bundle.ReadOnlyMutator {
	return &planReferences{}
}

// PlanReferencesAfterBuild is [PlanReferences] for plan and deploy, run after every step that
// changes the config before the plan, so it checks the same config as the plan. The build has
// already applied the python wheel wrapper, so it skips no wheel tasks, and it plans against the
// open state, which also covers resources kept only because they are in state.
func PlanReferencesAfterBuild() bundle.ReadOnlyMutator {
	return &planReferences{afterBuild: true}
}

func (*planReferences) Name() string {
	return "validate:plan_references"
}

func (m *planReferences) Apply(ctx context.Context, b *bundle.Bundle) diag.Diagnostics {
	// The python wheel wrapper moves the wheel tasks it wraps and their wheel libraries, and the
	// references in them, out of the job during the build, so before the build the config can have
	// references, and cycles through them, that the plan does not see.
	beforeWheelWrapper := !m.afterBuild && b.Config.Experimental != nil && config.IsExplicitlyEnabled(b.Config.Experimental.PythonWheelWrapper)

	// Plan and deploy have the state open: the plan includes the resources in it even when they are
	// empty, and resolves their references.
	var db *dstate.Database
	if m.afterBuild {
		db = &b.DeploymentBundle.StateDB.Data
	}
	plan := direct.PlanOffline(ctx, &b.Config, db)

	// Before DetectDependencyCycle, which drops the edges to missing resources from the plan.
	missing, err := direct.FindMissingReferenceTargets(&b.Config, plan)
	if err != nil {
		return diag.FromErr(err)
	}

	found, err := direct.FindUnknownReferenceFields(&b.Config, plan)
	if err != nil {
		return diag.FromErr(err)
	}

	var diags diag.Diagnostics
	if !beforeWheelWrapper {
		diags = append(diags, cycleDiags(b, direct.DetectDependencyCycle(plan))...)
	}
	for _, f := range found {
		if beforeWheelWrapper && isInWheelTask(f.Path) && mayBeWrapped(b, f.Path) {
			continue
		}
		d := diag.Errorf("cannot resolve %q: %s", "${"+f.Reference+"}", f.Err)
		d[0].Locations = f.Value.Locations()
		d[0].Paths = dyn.ToStructPaths(f.Path)
		diags = append(diags, d...)
	}

	// The plan does not see the references the wrapper moves, so they neither fail it nor make the
	// id references fail it.
	if beforeWheelWrapper {
		missing = slices.DeleteFunc(missing, func(f direct.MissingReferenceTarget) bool {
			return len(f.Path) > 0 && isInWheelTask(f.Path) && mayBeWrapped(b, f.Path)
		})
	}
	failsPlan := slices.ContainsFunc(missing, direct.MissingReferenceTarget.FailsPlan)
	switch {
	case !failsPlan:
		missing = referencesToDeletedAfterSelect(ctx, b, plan, missing)
	case !m.afterBuild && !slices.ContainsFunc(missing, func(f direct.MissingReferenceTarget) bool { return !f.ID }):
		// Validate plans without the state, so a resource removed from the config but still in the
		// state looks undefined. Only id references to it would be left: the plan accepts those,
		// and a deploy with a --select that leaves them out succeeds, so leave them to the plan.
		missing = nil
	}
	for _, f := range missing {
		d := diag.Errorf("%s", f.Err)
		if len(f.Path) > 0 {
			d[0].Locations = f.Value.Locations()
			d[0].Paths = dyn.ToStructPaths(f.Path)
		}
		diags = append(diags, d...)
	}
	return diags
}

// referencesToDeletedAfterSelect returns the id references to deleted resources in missing that
// the plan accepts and [deployplan.Plan.CheckReferencesToDeleted] rejects once the deploy filters
// the plan by --select. It filters plan.
func referencesToDeletedAfterSelect(ctx context.Context, b *bundle.Bundle, plan *deployplan.Plan, missing []direct.MissingReferenceTarget) []direct.MissingReferenceTarget {
	if len(missing) == 0 {
		return nil
	}
	if len(b.Select) > 0 {
		if err := plan.FilterToSelected(ctx, b.Select); err != nil {
			return nil // the deploy reports a bad selector
		}
	}
	var result []direct.MissingReferenceTarget
	for _, f := range missing {
		node, target := plan.Plan[f.Node], plan.Plan[f.Target]
		if node != nil && node.Action != deployplan.Delete && target != nil && target.Action == deployplan.Delete {
			result = append(result, f)
		}
	}
	return result
}

func cycleDiags(b *bundle.Bundle, cycle *dagrun.CycleError) diag.Diagnostics {
	if cycle == nil {
		return nil
	}
	diags := diag.Errorf("%s", cycle.Error())
	// Point at the resource the message names first: the one holding the reference that starts
	// the cycle (in a cycle of one, Nodes[0] refers to itself).
	node := cycle.Nodes[min(1, len(cycle.Nodes)-1)]
	if path, err := structpath.ParsePath(node); err == nil {
		diags[0].Locations = b.Config.GetLocationsOf(path)
		diags[0].Paths = []*structpath.PathNode{path}
	}
	return diags
}

// isInWheelTask reports whether path is in a job task field that the python wheel wrapper moves out
// of the tasks it wraps.
func isInWheelTask(path dyn.Path) bool {
	if len(path) < 6 || path[0].Key() != "resources" || path[1].Key() != "jobs" || path[3].Key() != "tasks" {
		return false
	}
	return trampoline.IsMovedTaskField(path[5:])
}

// mayBeWrapped reports whether the python wheel wrapper may wrap the job task at path. The wrapper
// decides after the build, which may upload a local library to the workspace, so a Python wheel
// task with a local library may be wrapped too.
func mayBeWrapped(b *bundle.Bundle, path dyn.Path) bool {
	task := b.Config.Resources.Jobs[path[2].Key()].Tasks[path[4].Index()]
	return trampoline.WrapsTask(task) || (task.PythonWheelTask != nil && libraries.IsTaskWithLocalLibraries(task))
}
