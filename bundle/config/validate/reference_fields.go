package validate

import (
	"context"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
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
// references between resources and in lifecycle.depends_on: a dependency cycle, and references to
// resource fields that do not exist, such as ${resources.volumes.bar.non_existent}. The plan
// rejects them too, but only after deploy has uploaded the files. Both checks share one offline
// plan (see direct.PlanOffline).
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
		d[0].Locations = b.Config.GetLocationsOf(f.Path)
		d[0].Paths = []*structpath.PathNode{f.Path}
		diags = append(diags, d...)
	}
	return diags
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
func isInWheelTask(path *structpath.PathNode) bool {
	segs := path.AsSlice()
	if len(segs) < 6 || segKey(segs[0]) != "resources" || segKey(segs[1]) != "jobs" || segKey(segs[3]) != "tasks" {
		return false
	}
	if _, ok := segs[4].Index(); !ok {
		return false
	}
	return trampoline.IsMovedTaskField(segs[5:])
}

func segKey(n *structpath.PathNode) string {
	key, _ := n.StringKey()
	return key
}

// mayBeWrapped reports whether the python wheel wrapper may wrap the job task at path. The wrapper
// decides after the build, which may upload a local library to the workspace, so a Python wheel
// task with a local library may be wrapped too.
func mayBeWrapped(b *bundle.Bundle, path *structpath.PathNode) bool {
	segs := path.AsSlice()
	index, _ := segs[4].Index()
	task := b.Config.Resources.Jobs[segKey(segs[2])].Tasks[index]
	return trampoline.WrapsTask(task) || (task.PythonWheelTask != nil && libraries.IsTaskWithLocalLibraries(task))
}
