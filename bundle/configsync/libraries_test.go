package configsync

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/mutator"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/libs/logdiag"
	"github.com/databricks/cli/libs/structs/structdiff"
	"github.com/databricks/databricks-sdk-go/service/compute"
	"github.com/databricks/databricks-sdk-go/service/jobs"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLocalLibraryFieldsEnvironmentDependencies(t *testing.T) {
	for _, tc := range []struct {
		dep      string
		expected []string
	}{
		{
			dep:      "./dist/test.whl",
			expected: []string{"resources.jobs.job.environments[0].spec.dependencies"},
		},
		{
			dep: " azure-communication-email==1.0.0b1",
		},
		{
			dep: "com.databricks:spark-xml_2.12:0.17.0",
		},
	} {
		job := &resources.Job{}
		job.Environments = []jobs.JobEnvironment{{
			EnvironmentKey: "env",
			Spec:           &compute.Environment{Dependencies: []string{"requests==2.32.0", tc.dep}},
		}}
		b := &bundle.Bundle{Config: config.Root{Resources: config.Resources{Jobs: map[string]*resources.Job{"job": job}}}}

		var got []string
		for _, p := range LocalLibraryFields(b) {
			got = append(got, p.String())
		}
		assert.Equal(t, tc.expected, got, tc.dep)
	}
}

func TestDropRebuiltLibraries(t *testing.T) {
	yamlContent := `bundle:
  name: test
resources:
  jobs:
    my_job:
      max_concurrent_runs: 1
      environments:
        - environment_key: default
          spec:
            dependencies:
              - requests==2.32.0
              - ./dist/pkg.whl
      tasks:
        - task_key: main
          libraries:
            - whl: ./dist/pkg.whl
            - pypi:
                package: requests
        - task_key: two
          libraries:
            - whl: ./dist/pkg.whl
            - whl: ./dist/other.whl
        - task_key: jar
          libraries:
            - jar: ./target/app.jar
        - task_key: remote
          libraries:
            - whl: /Workspace/Shared/pkg.whl
        - task_key: each
          for_each_task:
            inputs: "[1]"
            task:
              task_key: inner
              libraries:
                - whl: ./dist/pkg.whl
        - task_key: ai
          ai_runtime_task:
            code_source_path: ./code.tgz
        - task_key: each_ai
          for_each_task:
            inputs: "[1]"
            task:
              task_key: inner
              ai_runtime_task:
                code_source_path: ./code.tgz
  pipelines:
    my_pipeline:
      environment:
        dependencies:
          - ./dist/pkg.whl
      testing:
        environment:
          dependencies:
            - ./dist/pkg.whl
  clusters:
    my_cluster:
      libraries:
        - whl: ./dist/pkg.whl
        - whl: ./dist/other.whl
        - jar: /Workspace/Shared/lib.jar
`
	// The config is not built, so ./dist/pkg.whl stands for the path of the library the
	// build points it at.
	deployedLibraries := []compute.Library{
		{Whl: "deployed.whl"},
		{Pypi: &compute.PythonPyPiLibrary{Package: "requests"}},
	}
	builtLibraries := []compute.Library{{Whl: "./dist/pkg.whl"}, deployedLibraries[1]}
	// Without artifacts_dynamic_version, the build points the library at the path it was
	// deployed with, in the bundle's upload directory.
	uploadedWheel := "/Workspace/artifacts/.internal/pkg.whl"
	uploadedLibraries := []compute.Library{{Whl: uploadedWheel}, deployedLibraries[1]}
	// The build uploads each library it rebuilds to the upload directory, so the deployed wheels
	// of a cluster's rebuilt libraries are there.
	deployedWheel := "/Workspace/artifacts/.internal/deployed.whl"
	deployedOtherWheel := "/Workspace/artifacts/.internal/deployed_other.whl"
	deployedWheelKey := "libraries[whl='" + deployedWheel + "']"
	deployedOtherWheelKey := "libraries[whl='" + deployedOtherWheel + "']"
	numpy := compute.Library{Pypi: &compute.PythonPyPiLibrary{Package: "numpy"}}
	tests := []struct {
		name        string
		resourceKey string
		// plan holds the deployed (Old) and remote values of each path the plan compared.
		plan deployplan.Changes
		// changes holds the operation of each change ExtractChanges reports.
		changes map[string]OperationType
		kept    []string
		// marked holds the kept changes left for ResolveChanges to skip.
		marked []string
	}{
		{
			name:        "rebuilt task library",
			resourceKey: "resources.jobs.my_job",
			plan: deployplan.Changes{
				"tasks[task_key='main'].libraries[0].whl": {Old: "deployed.whl", Remote: "deployed.whl"},
			},
			changes: map[string]OperationType{"tasks[task_key='main'].libraries[0].whl": OperationReplace},
		},
		{
			name:        "rebuilt task library next to a remote edit",
			resourceKey: "resources.jobs.my_job",
			plan: deployplan.Changes{
				"max_concurrent_runs":                     {Old: 1, Remote: 5},
				"tasks[task_key='main'].libraries[0].whl": {Old: "deployed.whl", Remote: "deployed.whl"},
			},
			changes: map[string]OperationType{
				"max_concurrent_runs":                     OperationReplace,
				"tasks[task_key='main'].libraries[0].whl": OperationReplace,
			},
			kept: []string{"max_concurrent_runs"},
		},
		{
			name:        "task library replaced in the workspace",
			resourceKey: "resources.jobs.my_job",
			plan: deployplan.Changes{
				"tasks[task_key='main'].libraries[0].whl": {Old: "deployed.whl", Remote: "other.whl"},
			},
			changes: map[string]OperationType{"tasks[task_key='main'].libraries[0].whl": OperationReplace},
			kept:    []string{"tasks[task_key='main'].libraries[0].whl"},
		},
		// Task libraries are compared by position, so an edit to another one leaves the
		// rebuilt one where it was.
		{
			name:        "other task library edited in the workspace",
			resourceKey: "resources.jobs.my_job",
			plan: deployplan.Changes{
				"tasks[task_key='main'].libraries[0].whl":          {Old: "deployed.whl", Remote: "deployed.whl"},
				"tasks[task_key='main'].libraries[1].pypi.package": {Old: "requests", Remote: "numpy"},
			},
			changes: map[string]OperationType{
				"tasks[task_key='main'].libraries[0].whl":          OperationReplace,
				"tasks[task_key='main'].libraries[1].pypi.package": OperationReplace,
			},
			kept: []string{"tasks[task_key='main'].libraries[1].pypi.package"},
		},
		{
			name:        "other task library replaced by another kind in the workspace",
			resourceKey: "resources.jobs.my_job",
			plan: deployplan.Changes{
				"tasks[task_key='main'].libraries[0].whl":  {Old: "deployed.whl", Remote: "deployed.whl"},
				"tasks[task_key='main'].libraries[1].pypi": {Old: deployedLibraries[1].Pypi},
				"tasks[task_key='main'].libraries[1].maven": {
					Old:    (*compute.MavenLibrary)(nil),
					Remote: &compute.MavenLibrary{Coordinates: "org.example:lib:1.0"},
				},
			},
			changes: map[string]OperationType{
				"tasks[task_key='main'].libraries[0].whl":   OperationReplace,
				"tasks[task_key='main'].libraries[1].pypi":  OperationRemove,
				"tasks[task_key='main'].libraries[1].maven": OperationAdd,
			},
			kept: []string{"tasks[task_key='main'].libraries[1].pypi", "tasks[task_key='main'].libraries[1].maven"},
		},
		{
			name:        "library list with more built wheels",
			resourceKey: "resources.jobs.my_job",
			plan: deployplan.Changes{
				"tasks[task_key='main'].libraries": {Old: "deployed list", Remote: "deployed list"},
			},
			changes: map[string]OperationType{"tasks[task_key='main'].libraries": OperationReplace},
		},
		// The plan compares a list that changed length as a whole, so the remote list holds the
		// deployed path next to the added library.
		{
			name:        "library added next to a rebuilt task library",
			resourceKey: "resources.jobs.my_job",
			plan: deployplan.Changes{
				"tasks[task_key='main'].libraries": {
					Old:    deployedLibraries,
					New:    builtLibraries,
					Remote: append(slices.Clone(deployedLibraries), numpy),
				},
				"tasks[task_key='main'].libraries[0].whl": {Old: "deployed.whl", Remote: "deployed.whl"},
			},
			changes: map[string]OperationType{
				"tasks[task_key='main'].libraries":        OperationReplace,
				"tasks[task_key='main'].libraries[0].whl": OperationReplace,
			},
			kept:   []string{"tasks[task_key='main'].libraries"},
			marked: []string{"tasks[task_key='main'].libraries"},
		},
		{
			name:        "library removed next to a rebuilt task library",
			resourceKey: "resources.jobs.my_job",
			plan: deployplan.Changes{
				"tasks[task_key='main'].libraries": {
					Old:    deployedLibraries,
					New:    builtLibraries,
					Remote: deployedLibraries[:1],
				},
				"tasks[task_key='main'].libraries[0].whl": {Old: "deployed.whl", New: "./dist/pkg.whl", Remote: "deployed.whl"},
			},
			changes: map[string]OperationType{
				"tasks[task_key='main'].libraries":        OperationReplace,
				"tasks[task_key='main'].libraries[0].whl": OperationReplace,
			},
			kept:   []string{"tasks[task_key='main'].libraries"},
			marked: []string{"tasks[task_key='main'].libraries"},
		},
		{
			name:        "task library removed next to an added library",
			resourceKey: "resources.jobs.my_job",
			plan: deployplan.Changes{
				"tasks[task_key='main'].libraries": {
					Old:    deployedLibraries,
					New:    builtLibraries,
					Remote: []compute.Library{deployedLibraries[1], numpy},
				},
			},
			changes: map[string]OperationType{"tasks[task_key='main'].libraries": OperationReplace},
			kept:    []string{"tasks[task_key='main'].libraries"},
		},
		// The remote list still holds the deployed path of the library that was not removed.
		{
			name:        "one of two rebuilt task libraries removed in the workspace",
			resourceKey: "resources.jobs.my_job",
			plan: deployplan.Changes{
				"tasks[task_key='two'].libraries": {
					Old:    []compute.Library{{Whl: "deployed.whl"}, {Whl: "deployed_other.whl"}},
					New:    []compute.Library{{Whl: "./dist/pkg.whl"}, {Whl: "./dist/other.whl"}},
					Remote: []compute.Library{{Whl: "deployed_other.whl"}},
				},
				"tasks[task_key='two'].libraries[0].whl": {Old: "deployed.whl", New: "./dist/pkg.whl", Remote: "deployed_other.whl"},
				"tasks[task_key='two'].libraries[1].whl": {Old: "deployed_other.whl", New: "./dist/other.whl"},
			},
			changes: map[string]OperationType{
				"tasks[task_key='two'].libraries":        OperationReplace,
				"tasks[task_key='two'].libraries[0].whl": OperationReplace,
				"tasks[task_key='two'].libraries[1].whl": OperationRemove,
			},
			kept: []string{
				"tasks[task_key='two'].libraries",
				"tasks[task_key='two'].libraries[0].whl",
				"tasks[task_key='two'].libraries[1].whl",
			},
			marked: []string{
				"tasks[task_key='two'].libraries",
				"tasks[task_key='two'].libraries[0].whl",
				"tasks[task_key='two'].libraries[1].whl",
			},
		},
		{
			name:        "library added next to a task library that keeps its upload path",
			resourceKey: "resources.jobs.my_job",
			plan: deployplan.Changes{
				"tasks[task_key='main'].libraries": {
					Old:    uploadedLibraries,
					New:    uploadedLibraries,
					Remote: append(slices.Clone(uploadedLibraries), numpy),
				},
			},
			changes: map[string]OperationType{"tasks[task_key='main'].libraries": OperationReplace},
			kept:    []string{"tasks[task_key='main'].libraries"},
			marked:  []string{"tasks[task_key='main'].libraries"},
		},
		{
			name:        "library removed next to a task library that keeps its upload path",
			resourceKey: "resources.jobs.my_job",
			plan: deployplan.Changes{
				"tasks[task_key='main'].libraries": {
					Old:    uploadedLibraries,
					New:    uploadedLibraries,
					Remote: uploadedLibraries[:1],
				},
			},
			changes: map[string]OperationType{"tasks[task_key='main'].libraries": OperationReplace},
			kept:    []string{"tasks[task_key='main'].libraries"},
			marked:  []string{"tasks[task_key='main'].libraries"},
		},
		{
			name:        "task library that keeps its upload path removed next to an added library",
			resourceKey: "resources.jobs.my_job",
			plan: deployplan.Changes{
				"tasks[task_key='main'].libraries": {
					Old:    uploadedLibraries,
					New:    uploadedLibraries,
					Remote: []compute.Library{uploadedLibraries[1], numpy},
				},
			},
			changes: map[string]OperationType{"tasks[task_key='main'].libraries": OperationReplace},
			kept:    []string{"tasks[task_key='main'].libraries"},
		},
		{
			name:        "library added to a list without a local library",
			resourceKey: "resources.jobs.my_job",
			plan: deployplan.Changes{
				"tasks[task_key='remote'].libraries": {
					Old:    []compute.Library{{Whl: "/Workspace/Shared/pkg.whl"}},
					Remote: []compute.Library{{Whl: "/Workspace/Shared/pkg.whl"}, numpy},
				},
			},
			changes: map[string]OperationType{"tasks[task_key='remote'].libraries": OperationReplace},
			kept:    []string{"tasks[task_key='remote'].libraries"},
		},
		// The whole task holds the library, so writing it would write the deployed path.
		{
			name:        "task holding a rebuilt library",
			resourceKey: "resources.jobs.my_job",
			plan: deployplan.Changes{
				"tasks[task_key='main']": {Old: "deployed task", Remote: "deployed task"},
			},
			changes: map[string]OperationType{"tasks[task_key='main']": OperationReplace},
		},
		// A local edit the last deploy did not include is still written back.
		{
			name:        "field outside the libraries",
			resourceKey: "resources.jobs.my_job",
			plan: deployplan.Changes{
				"max_concurrent_runs": {Old: 1, Remote: 1},
			},
			changes: map[string]OperationType{"max_concurrent_runs": OperationReplace},
			kept:    []string{"max_concurrent_runs"},
		},
		{
			name:        "rebuilt jar",
			resourceKey: "resources.jobs.my_job",
			plan: deployplan.Changes{
				"tasks[task_key='jar'].libraries[0].jar": {Old: "deployed.jar", Remote: "deployed.jar"},
			},
			changes: map[string]OperationType{"tasks[task_key='jar'].libraries[0].jar": OperationReplace},
		},
		{
			name:        "library the config writes as a workspace path",
			resourceKey: "resources.jobs.my_job",
			plan: deployplan.Changes{
				"tasks[task_key='remote'].libraries[0].whl": {Old: "old.whl", Remote: "old.whl"},
			},
			changes: map[string]OperationType{"tasks[task_key='remote'].libraries[0].whl": OperationReplace},
			kept:    []string{"tasks[task_key='remote'].libraries[0].whl"},
		},
		{
			name:        "rebuilt for_each_task library",
			resourceKey: "resources.jobs.my_job",
			plan: deployplan.Changes{
				"tasks[task_key='each'].for_each_task.task.libraries[0].whl": {Old: "deployed.whl", Remote: "deployed.whl"},
			},
			changes: map[string]OperationType{"tasks[task_key='each'].for_each_task.task.libraries[0].whl": OperationReplace},
		},
		{
			name:        "rebuilt ai_runtime_task code source",
			resourceKey: "resources.jobs.my_job",
			plan: deployplan.Changes{
				"tasks[task_key='ai'].ai_runtime_task.code_source_path": {Old: "deployed.tgz", Remote: "deployed.tgz"},
			},
			changes: map[string]OperationType{"tasks[task_key='ai'].ai_runtime_task.code_source_path": OperationReplace},
		},
		{
			name:        "rebuilt for_each_task ai_runtime_task code source",
			resourceKey: "resources.jobs.my_job",
			plan: deployplan.Changes{
				"tasks[task_key='each_ai'].for_each_task.task.ai_runtime_task.code_source_path": {Old: "deployed.tgz", Remote: "deployed.tgz"},
			},
			changes: map[string]OperationType{"tasks[task_key='each_ai'].for_each_task.task.ai_runtime_task.code_source_path": OperationReplace},
		},
		{
			name:        "rebuilt environment dependency",
			resourceKey: "resources.jobs.my_job",
			plan: deployplan.Changes{
				"environments[environment_key='default'].spec.dependencies[1]": {Old: "deployed.whl", Remote: "deployed.whl"},
			},
			changes: map[string]OperationType{"environments[environment_key='default'].spec.dependencies[1]": OperationReplace},
		},
		{
			name:        "dependency added next to a rebuilt one",
			resourceKey: "resources.jobs.my_job",
			plan: deployplan.Changes{
				"environments[environment_key='default'].spec.dependencies": {
					Old:    []string{"requests==2.32.0", "deployed.whl"},
					New:    []string{"requests==2.32.0", "./dist/pkg.whl"},
					Remote: []string{"requests==2.32.0", "deployed.whl", "numpy"},
				},
				"environments[environment_key='default'].spec.dependencies[1]": {Old: "deployed.whl", Remote: "deployed.whl"},
			},
			changes: map[string]OperationType{
				"environments[environment_key='default'].spec.dependencies":    OperationReplace,
				"environments[environment_key='default'].spec.dependencies[1]": OperationReplace,
			},
			kept:   []string{"environments[environment_key='default'].spec.dependencies"},
			marked: []string{"environments[environment_key='default'].spec.dependencies"},
		},
		{
			name:        "dependency added next to one that keeps its upload path",
			resourceKey: "resources.jobs.my_job",
			plan: deployplan.Changes{
				"environments[environment_key='default'].spec.dependencies": {
					Old:    []string{"requests==2.32.0", uploadedWheel},
					New:    []string{"requests==2.32.0", uploadedWheel},
					Remote: []string{"requests==2.32.0", uploadedWheel, "numpy"},
				},
			},
			changes: map[string]OperationType{"environments[environment_key='default'].spec.dependencies": OperationReplace},
			kept:    []string{"environments[environment_key='default'].spec.dependencies"},
			marked:  []string{"environments[environment_key='default'].spec.dependencies"},
		},
		// The rebuilt dependency moves up a position in the remote list, so the plan compares
		// its deployed path with nothing.
		{
			name:        "dependency removed next to a rebuilt one",
			resourceKey: "resources.jobs.my_job",
			plan: deployplan.Changes{
				"environments[environment_key='default'].spec.dependencies": {
					Old:    []string{"requests==2.32.0", "deployed.whl"},
					New:    []string{"requests==2.32.0", "./dist/pkg.whl"},
					Remote: []string{"deployed.whl"},
				},
				"environments[environment_key='default'].spec.dependencies[1]": {Old: "deployed.whl", New: "./dist/pkg.whl"},
			},
			changes: map[string]OperationType{
				"environments[environment_key='default'].spec.dependencies":    OperationReplace,
				"environments[environment_key='default'].spec.dependencies[1]": OperationRemove,
			},
			kept: []string{
				"environments[environment_key='default'].spec.dependencies",
				"environments[environment_key='default'].spec.dependencies[1]",
			},
			marked: []string{
				"environments[environment_key='default'].spec.dependencies",
				"environments[environment_key='default'].spec.dependencies[1]",
			},
		},
		{
			name:        "rebuilt pipeline environment dependency",
			resourceKey: "resources.pipelines.my_pipeline",
			plan: deployplan.Changes{
				"environment.dependencies[0]": {Old: "deployed.whl", Remote: "deployed.whl"},
			},
			changes: map[string]OperationType{"environment.dependencies[0]": OperationReplace},
		},
		{
			name:        "rebuilt pipeline testing environment dependency",
			resourceKey: "resources.pipelines.my_pipeline",
			plan: deployplan.Changes{
				"testing.environment.dependencies[0]": {Old: "deployed.whl", Remote: "deployed.whl"},
			},
			changes: map[string]OperationType{"testing.environment.dependencies[0]": OperationReplace},
		},
		// A cluster's libraries are keyed by their path, so a rebuilt one shows up as the
		// built library removed and the deployed one added.
		{
			name:        "rebuilt cluster library",
			resourceKey: "resources.clusters.my_cluster",
			plan: deployplan.Changes{
				"libraries[whl='./dist/pkg.whl']": {},
				deployedWheelKey:                  {Old: deployedWheel, Remote: deployedWheel},
			},
			changes: map[string]OperationType{
				"libraries[whl='./dist/pkg.whl']": OperationRemove,
				deployedWheelKey:                  OperationAdd,
			},
		},
		// The added library is its own change, which is written without the rebuilt one.
		{
			name:        "library added to a cluster with a rebuilt library",
			resourceKey: "resources.clusters.my_cluster",
			plan: deployplan.Changes{
				"libraries[whl='./dist/pkg.whl']": {},
				deployedWheelKey:                  {Old: deployedWheel, Remote: deployedWheel},
				"libraries[pypi='numpy;']":        {Remote: numpy},
			},
			changes: map[string]OperationType{
				"libraries[whl='./dist/pkg.whl']": OperationRemove,
				deployedWheelKey:                  OperationAdd,
				"libraries[pypi='numpy;']":        OperationAdd,
			},
			kept: []string{"libraries[pypi='numpy;']"},
		},
		{
			name:        "library removed from a cluster with a rebuilt library",
			resourceKey: "resources.clusters.my_cluster",
			plan: deployplan.Changes{
				"libraries[whl='./dist/pkg.whl']":            {},
				deployedWheelKey:                             {Old: deployedWheel, Remote: deployedWheel},
				"libraries[jar='/Workspace/Shared/lib.jar']": {Old: "/Workspace/Shared/lib.jar", New: "/Workspace/Shared/lib.jar"},
			},
			changes: map[string]OperationType{
				"libraries[whl='./dist/pkg.whl']":            OperationRemove,
				deployedWheelKey:                             OperationAdd,
				"libraries[jar='/Workspace/Shared/lib.jar']": OperationRemove,
			},
			kept: []string{"libraries[jar='/Workspace/Shared/lib.jar']"},
		},
		// Until the next deploy, the state still holds a removal written back by an earlier
		// sync. The build keeps a library's kind, so a jar cannot be the rebuilt wheel.
		{
			name:        "cluster library removal written back before a deploy",
			resourceKey: "resources.clusters.my_cluster",
			plan: deployplan.Changes{
				"libraries[whl='./dist/pkg.whl']":            {},
				deployedWheelKey:                             {Old: deployedWheel, Remote: deployedWheel},
				"libraries[jar='/Workspace/Shared/lib.jar']": {Old: "/Workspace/Shared/lib.jar"},
			},
			changes: map[string]OperationType{
				"libraries[whl='./dist/pkg.whl']": OperationRemove,
				deployedWheelKey:                  OperationAdd,
			},
		},
		// A removed wheel has the kind of the rebuilt one, but it is not in the upload directory,
		// so it was not rebuilt.
		{
			name:        "cluster wheel removal written back before a deploy",
			resourceKey: "resources.clusters.my_cluster",
			plan: deployplan.Changes{
				"libraries[whl='./dist/pkg.whl']":            {},
				deployedWheelKey:                             {Old: deployedWheel, Remote: deployedWheel},
				"libraries[whl='/Workspace/Shared/lib.whl']": {Old: "/Workspace/Shared/lib.whl"},
			},
			changes: map[string]OperationType{
				"libraries[whl='./dist/pkg.whl']": OperationRemove,
				deployedWheelKey:                  OperationAdd,
			},
		},
		// The workspace keeps a deployed wheel removed from the config, so, as with two rebuilt
		// wheels, the changes are marked.
		{
			name:        "rebuilt cluster library removed in the workspace next to a wheel removed from the config",
			resourceKey: "resources.clusters.my_cluster",
			plan: deployplan.Changes{
				"libraries[whl='./dist/pkg.whl']":          {},
				deployedWheelKey:                           {Old: deployedWheel},
				"libraries[whl='/Workspace/Shared/x.whl']": {Old: "/Workspace/Shared/x.whl", Remote: "/Workspace/Shared/x.whl"},
			},
			changes: map[string]OperationType{
				"libraries[whl='./dist/pkg.whl']":          OperationRemove,
				"libraries[whl='/Workspace/Shared/x.whl']": OperationAdd,
			},
			kept: []string{
				"libraries[whl='./dist/pkg.whl']",
				"libraries[whl='/Workspace/Shared/x.whl']",
			},
			marked: []string{
				"libraries[whl='./dist/pkg.whl']",
				"libraries[whl='/Workspace/Shared/x.whl']",
			},
		},
		// The other rebuilt library was removed from the config and not deployed, so the workspace
		// keeps its deployed element. The keys cannot tell this from the other library removed in
		// both places and the rebuilt one kept.
		{
			name:        "rebuilt cluster library removed in the workspace next to a rebuilt one removed from the config",
			resourceKey: "resources.clusters.my_cluster",
			plan: deployplan.Changes{
				"libraries[whl='./dist/pkg.whl']": {},
				deployedWheelKey:                  {Old: deployedWheel},
				deployedOtherWheelKey:             {Old: deployedOtherWheel, Remote: deployedOtherWheel},
			},
			changes: map[string]OperationType{
				"libraries[whl='./dist/pkg.whl']": OperationRemove,
				deployedOtherWheelKey:             OperationAdd,
			},
			kept: []string{
				"libraries[whl='./dist/pkg.whl']",
				deployedOtherWheelKey,
			},
			marked: []string{
				"libraries[whl='./dist/pkg.whl']",
				deployedOtherWheelKey,
			},
		},
		// The keys do not say which built library replaced the deployed one that is left.
		{
			name:        "one of two rebuilt cluster libraries removed in the workspace",
			resourceKey: "resources.clusters.my_cluster",
			plan: deployplan.Changes{
				"libraries[whl='./dist/pkg.whl']":   {},
				"libraries[whl='./dist/other.whl']": {},
				deployedWheelKey:                    {Old: deployedWheel},
				deployedOtherWheelKey:               {Old: deployedOtherWheel, Remote: deployedOtherWheel},
			},
			changes: map[string]OperationType{
				"libraries[whl='./dist/pkg.whl']":   OperationRemove,
				"libraries[whl='./dist/other.whl']": OperationRemove,
				deployedOtherWheelKey:               OperationAdd,
			},
			kept: []string{
				"libraries[whl='./dist/pkg.whl']",
				"libraries[whl='./dist/other.whl']",
				deployedOtherWheelKey,
			},
			marked: []string{
				"libraries[whl='./dist/pkg.whl']",
				"libraries[whl='./dist/other.whl']",
				deployedOtherWheelKey,
			},
		},
		// The deployed library is gone from the remote as from the config, so the plan skips it
		// and only the removal of the built one is reported.
		{
			name:        "cluster library removed in the workspace",
			resourceKey: "resources.clusters.my_cluster",
			plan: deployplan.Changes{
				"libraries[whl='./dist/pkg.whl']": {},
				deployedWheelKey:                  {Old: deployedWheel},
			},
			changes: map[string]OperationType{"libraries[whl='./dist/pkg.whl']": OperationRemove},
			kept:    []string{"libraries[whl='./dist/pkg.whl']"},
		},
		{
			name:        "cluster library replaced in the workspace",
			resourceKey: "resources.clusters.my_cluster",
			plan: deployplan.Changes{
				"libraries[whl='./dist/pkg.whl']": {},
				deployedWheelKey:                  {Old: deployedWheel},
				"libraries[whl='other.whl']":      {Remote: "other.whl"},
			},
			changes: map[string]OperationType{
				"libraries[whl='./dist/pkg.whl']": OperationRemove,
				"libraries[whl='other.whl']":      OperationAdd,
			},
			kept: []string{"libraries[whl='./dist/pkg.whl']", "libraries[whl='other.whl']"},
		},
		// ResolveChanges reports a path that does not resolve.
		{
			name:        "task missing from the config",
			resourceKey: "resources.jobs.my_job",
			plan: deployplan.Changes{
				"tasks[task_key='missing'].libraries[0].whl": {Old: "deployed.whl", Remote: "deployed.whl"},
			},
			changes: map[string]OperationType{"tasks[task_key='missing'].libraries[0].whl": OperationReplace},
			kept:    []string{"tasks[task_key='missing'].libraries[0].whl"},
		},
	}

	ctx := logdiag.InitContext(t.Context())
	tmpDir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "databricks.yml"), []byte(yamlContent), 0o644))
	b, err := bundle.Load(ctx, tmpDir)
	require.NoError(t, err)
	mutator.DefaultMutators(ctx, b)
	fields := LocalLibraryFields(b)

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			plan := &deployplan.Plan{Plan: map[string]*deployplan.PlanEntry{
				tt.resourceKey: {Changes: tt.plan},
			}}
			resourceChanges := ResourceChanges{}
			for fieldPath, operation := range tt.changes {
				// As ExtractChanges sets it.
				remoteUnchanged := structdiff.IsEqual(tt.plan[fieldPath].Old, tt.plan[fieldPath].Remote)
				resourceChanges[fieldPath] = &ConfigChangeDesc{Operation: operation, remoteUnchanged: remoteUnchanged}
			}
			changes := Changes{tt.resourceKey: resourceChanges}

			DropRebuiltLibraries(b, plan, changes, fields)

			if len(tt.kept) == 0 {
				assert.NotContains(t, changes, tt.resourceKey)
				return
			}
			var kept, marked []string
			for fieldPath, change := range changes[tt.resourceKey] {
				kept = append(kept, fieldPath)
				if change.holdsRebuiltLibrary {
					marked = append(marked, fieldPath)
					// A marked change loses a remote edit, so ResolveChanges must report it.
					assert.False(t, change.remoteUnchanged, "%s is left unapplied without a report", fieldPath)
				}
			}
			assert.ElementsMatch(t, tt.kept, kept)
			assert.ElementsMatch(t, tt.marked, marked)
		})
	}
}
