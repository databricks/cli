package validate

import (
	"fmt"
	"testing"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/databricks-sdk-go/service/compute"
	"github.com/databricks/databricks-sdk-go/service/jobs"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestIsInWheelTask(t *testing.T) {
	for path, want := range map[string]bool{
		"resources.jobs.a.tasks[0].python_wheel_task.parameters[0]": true,
		"resources.jobs.a.tasks[0].libraries[1].whl":                true,
		"resources.jobs.a.tasks[0].libraries[1].pypi.package":       false,
		"resources.jobs.a.tasks[0].notebook_task.base_parameters.x": false,
		"resources.jobs.a.name":                                     false,
		"resources.pipelines.a.libraries[0].whl":                    false,
	} {
		t.Run(path, func(t *testing.T) {
			assert.Equal(t, want, isInWheelTask(dyn.MustPathFromString(path)))
		})
	}
}

// The wrapper wraps only a task with a python_wheel_task and a workspace library; a local library
// may become one once the build uploads it.
func TestMayBeWrapped(t *testing.T) {
	wheel := &jobs.PythonWheelTask{PackageName: "p", EntryPoint: "e"}
	tasks := []jobs.Task{
		{TaskKey: "workspace_whl", PythonWheelTask: wheel, Libraries: []compute.Library{{Whl: "/Workspace/Shared/p.whl"}}},
		{TaskKey: "local_whl", PythonWheelTask: wheel, Libraries: []compute.Library{{Whl: "./dist/p.whl"}}},
		{TaskKey: "volumes_whl", PythonWheelTask: wheel, Libraries: []compute.Library{{Whl: "/Volumes/main/default/v/p.whl"}}},
		{TaskKey: "notebook", NotebookTask: &jobs.NotebookTask{NotebookPath: "/n"}, Libraries: []compute.Library{{Whl: "/Workspace/Shared/p.whl"}}},
	}
	b := &bundle.Bundle{Config: config.Root{Resources: config.Resources{Jobs: map[string]*resources.Job{
		"a": {JobSettings: jobs.JobSettings{Name: "a", Tasks: tasks}},
	}}}}

	for i, want := range []bool{true, true, false, false} {
		t.Run(tasks[i].TaskKey, func(t *testing.T) {
			path := dyn.NewPath(dyn.Key("resources"), dyn.Key("jobs"), dyn.Key("a"), dyn.Key("tasks"), dyn.Index(i), dyn.Key("python_wheel_task"))
			assert.Equal(t, want, mayBeWrapped(b, path))
		})
	}
}

// A reference the python wheel wrapper moves out of the job is not seen by the plan, so it does not
// turn the warning about an id reference to a missing resource into an error.
func TestPlanReferencesWrappedReferenceDoesNotFailIDReferences(t *testing.T) {
	root, diags := config.LoadFromBytes("databricks.yml", []byte(`
experimental:
  python_wheel_wrapper: true
resources:
  jobs:
    wrapped:
      name: wrapped
      tasks:
        - task_key: t
          python_wheel_task:
            package_name: p
            entry_point: e
            parameters: ["${resources.jobs.gone.name}"]
          libraries: [{whl: /Workspace/Shared/p.whl}]
    by_id: {name: "${resources.jobs.gone.id}"}
`))
	require.Empty(t, diags)
	b := &bundle.Bundle{Config: *root}

	diags = PlanReferences().Apply(t.Context(), b)
	assert.False(t, diags.HasError(), diags)
	require.Len(t, diags, 1)
	assert.Contains(t, diags[0].Summary, "${resources.jobs.gone.id}")
}

func planReferencesDiags(t *testing.T, yaml string) diag.Diagnostics {
	root, diags := config.LoadFromBytes("databricks.yml", []byte(yaml))
	require.Empty(t, diags)
	return PlanReferences().Apply(t.Context(), &bundle.Bundle{Config: *root})
}

// Deploy adds the immutable-folder snapshot to the config only in an immutable bundle, after the
// check; in any other bundle the plan rejects a reference to it.
func TestPlanReferencesSnapshotReference(t *testing.T) {
	job := `
resources:
  jobs:
    a: {name: "${resources.internal_immutable_snapshots.immutable.full_path}"}
`
	assert.Empty(t, planReferencesDiags(t, "workspace: {sync_mode: immutable}\n"+job))

	// Only the snapshot itself is exempt, not a misspelled key.
	diags := planReferencesDiags(t, `
workspace: {sync_mode: immutable}
resources:
  jobs:
    a: {name: "${resources.internal_immutable_snapshots.immutabl.full_path}"}
`)
	require.Len(t, diags, 1)
	assert.Equal(t, diag.Error, diags[0].Severity)

	diags = planReferencesDiags(t, job)
	require.Len(t, diags, 1)
	assert.Equal(t, diag.Error, diags[0].Severity)
	assert.Contains(t, diags[0].Summary, "refers to resources.internal_immutable_snapshots.immutable, which is not defined")
}

// Without the state, validate cannot tell a never-defined resource from a removed one whose id
// references a deploy with --select accepts, so it warns about id-only references.
func TestPlanReferencesIDOnlyReferencesWarn(t *testing.T) {
	diags := planReferencesDiags(t, `
resources:
  jobs:
    a: {name: "${resources.jobs.gone.id}"}
`)
	require.Len(t, diags, 1)
	assert.Equal(t, diag.Warning, diags[0].Severity)
	assert.Contains(t, diags[0].Summary, "${resources.jobs.gone.id} refers to resources.jobs.gone, which is not defined")
	assert.NotEmpty(t, diags[0].Locations)
}

// After the build, secret scope ACLs and, with the python wheel wrapper, job task libraries no
// longer line up with their locations in the files, so plan and deploy report references in them
// without one; every other reference keeps its location, and none is dropped.
func TestPlanReferencesAfterBuildOmitsReorderedLocations(t *testing.T) {
	const acl = "resources.secret_scopes.s.permissions[0].user_name"
	const name = "resources.jobs.a.name"
	const param = "resources.jobs.a.tasks[0].notebook_task.base_parameters.p"
	const library = "resources.jobs.a.tasks[0].libraries[0].pypi.package"
	all := []string{acl, name, param, library}

	for _, tc := range []struct {
		wrapper    bool
		afterBuild bool
		located    []string
	}{
		{wrapper: false, afterBuild: false, located: all},
		{wrapper: false, afterBuild: true, located: []string{name, param, library}},
		{wrapper: true, afterBuild: false, located: all},
		{wrapper: true, afterBuild: true, located: []string{name, param}},
	} {
		t.Run(fmt.Sprintf("wrapper=%v/afterBuild=%v", tc.wrapper, tc.afterBuild), func(t *testing.T) {
			root, diags := config.LoadFromBytes("databricks.yml", []byte(fmt.Sprintf(`
experimental:
  python_wheel_wrapper: %v
resources:
  secret_scopes:
    s:
      name: s
      permissions:
        - {level: READ, user_name: "${resources.jobs.gone.name}"}
  jobs:
    a:
      name: "${resources.jobs.gone.name}"
      tasks:
        - task_key: t
          notebook_task:
            notebook_path: /n
            base_parameters: {p: "${resources.jobs.gone.name}"}
          libraries: [{pypi: {package: "${resources.jobs.gone.name}"}}]
`, tc.wrapper)))
			require.Empty(t, diags)

			m := PlanReferences()
			if tc.afterBuild {
				m = PlanReferencesAfterBuild()
			}
			diags = m.Apply(t.Context(), &bundle.Bundle{Config: *root})

			// One error per reference, located or not.
			require.Len(t, diags, len(all))
			var located []string
			for _, d := range diags {
				require.Equal(t, diag.Error, d.Severity, d.Summary)
				if len(d.Locations) > 0 {
					require.Len(t, d.Paths, 1)
					located = append(located, d.Paths[0].String())
				}
			}
			assert.ElementsMatch(t, tc.located, located)
		})
	}
}
