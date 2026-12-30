package validate

import (
	"context"
	"fmt"
	"slices"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/bundle/direct"
	"github.com/databricks/cli/bundle/direct/dstate"
	"github.com/databricks/cli/bundle/libraries"
	"github.com/databricks/cli/bundle/trampoline"
	"github.com/databricks/cli/libs/dagrun"
	"github.com/databricks/cli/libs/diag"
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
// and planned for deletion). Without the state, validate only warns when all of those read the id:
// it cannot tell a resource that was never defined from one still deployed, whose id references a
// deploy with --select accepts. The plan rejects them too, but only after deploy has uploaded the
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
	missing := direct.FindMissingReferenceTargets(&b.Config, plan)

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
		d[0].Locations = f.Locations
		d[0].Paths = []*structpath.PathNode{f.Path}
		diags = append(diags, d...)
	}

	missing = slices.DeleteFunc(missing, func(f direct.MissingReferenceTarget) bool {
		// The plan does not see the references the wrapper moves, so they neither fail it nor
		// make the id references fail it.
		if beforeWheelWrapper && f.Path != nil && isInWheelTask(f.Path) && mayBeWrapped(b, f.Path) {
			return true
		}
		// Deploy adds the immutable-folder snapshot to the config after this check.
		return f.Target == resources.SnapshotKey && b.IsImmutableFolder()
	})
	severity := diag.Error
	switch {
	case !slices.ContainsFunc(missing, direct.MissingReferenceTarget.FailsPlan):
		missing = referencesToDeletedAfterSelect(ctx, b, plan, missing)
	case !m.afterBuild && !slices.ContainsFunc(missing, func(f direct.MissingReferenceTarget) bool { return !f.ID }):
		// Validate plans without the state, so it cannot tell a resource that was never defined,
		// which every plan rejects, from one removed from the config but still deployed, whose id
		// references a deploy with a --select that leaves them out accepts. Warn about both.
		severity = diag.Warning
	}
	for _, f := range missing {
		summary := f.Err.Error()
		if severity == diag.Warning {
			summary += fmt.Sprintf("; plan and deploy fail on it unless %s is still deployed and --select leaves %s out", f.Target, f.Node)
		}
		d := diag.Diagnostics{{Severity: severity, Summary: summary}}
		if f.Path != nil && (!m.afterBuild || !reorderedByBuild(b, f.Path)) {
			d[0].Locations = f.Locations
			d[0].Paths = []*structpath.PathNode{f.Path}
		}
		diags = append(diags, d...)
	}
	return diags
}

// reorderedByBuild reports whether path is in a list that a step before the plan rebuilds from the
// typed config, so its entries no longer line up with their locations in the files: secret scope
// ACLs (SecretScopeFixups deduplicates and sorts them) and, with the python wheel wrapper, job task
// libraries (the wrapper drops the wheel libraries of the tasks it wraps).
func reorderedByBuild(b *bundle.Bundle, path *structpath.PathNode) bool {
	nodes := path.AsSlice()
	key := func(i int) string {
		if i >= len(nodes) {
			return ""
		}
		k, _ := nodes[i].StringKey()
		return k
	}
	if len(nodes) < 4 || key(0) != "resources" {
		return false
	}
	switch key(1) {
	case "secret_scopes":
		return key(3) == "permissions"
	case "jobs":
		wrapper := b.Config.Experimental != nil && config.IsExplicitlyEnabled(b.Config.Experimental.PythonWheelWrapper)
		return wrapper && len(nodes) >= 6 && key(3) == "tasks" && key(5) == "libraries"
	}
	return false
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
	if path, err := structpath.ParseKey(node); err == nil {
		diags[0].Locations = b.Config.GetLocationsOf(path)
		diags[0].Paths = []*structpath.PathNode{path}
	}
	return diags
}

// isInWheelTask reports whether path is in a job task field that the python wheel wrapper moves out
// of the tasks it wraps.
func isInWheelTask(path *structpath.PathNode) bool {
	if path.Len() < 6 || path.KeyAt(0) != "resources" || path.KeyAt(1) != "jobs" || path.KeyAt(3) != "tasks" {
		return false
	}
	return trampoline.IsMovedTaskField(path.SkipPrefix(5))
}

// mayBeWrapped reports whether the python wheel wrapper may wrap the job task at path. The wrapper
// decides after the build, which may upload a local library to the workspace, so a Python wheel
// task with a local library may be wrapped too.
func mayBeWrapped(b *bundle.Bundle, path *structpath.PathNode) bool {
	index, _ := path.AsSlice()[4].Index()
	task := b.Config.Resources.Jobs[path.KeyAt(2)].Tasks[index]
	return trampoline.WrapsTask(task) || (task.PythonWheelTask != nil && libraries.IsTaskWithLocalLibraries(task))
}
