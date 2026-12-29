package configsync

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config/mutator"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/logdiag"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestHoldsLocalLibraryEnvironmentDependencies(t *testing.T) {
	for _, tc := range []struct {
		dep      string
		expected bool
	}{
		{
			dep:      "./dist/test.whl",
			expected: true,
		},
		{
			dep:      " azure-communication-email==1.0.0b1",
			expected: false,
		},
		{
			dep:      "com.databricks:spark-xml_2.12:0.17.0",
			expected: false,
		},
	} {
		deps := dyn.V([]dyn.Value{dyn.V("requests==2.32.0"), dyn.V(tc.dep)})
		assert.Equal(t, tc.expected, holdsLocalLibrary(deps), tc.dep)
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
  pipelines:
    my_pipeline:
      environment:
        dependencies:
          - ./dist/pkg.whl
  clusters:
    my_cluster:
      libraries:
        - whl: ./dist/pkg.whl
`
	tests := []struct {
		name        string
		resourceKey string
		fieldPath   string
		change      ConfigChangeDesc
		dropped     bool
	}{
		{
			name:        "rebuilt task library",
			resourceKey: "resources.jobs.my_job",
			fieldPath:   "tasks[task_key='main'].libraries[0].whl",
			change:      ConfigChangeDesc{Operation: OperationReplace, Value: "/Workspace/deployed.whl", remoteUnchanged: true},
			dropped:     true,
		},
		{
			name:        "task library replaced in the workspace",
			resourceKey: "resources.jobs.my_job",
			fieldPath:   "tasks[task_key='main'].libraries[0].whl",
			change:      ConfigChangeDesc{Operation: OperationReplace, Value: "/Workspace/Shared/other.whl"},
		},
		{
			name:        "library list with more built wheels",
			resourceKey: "resources.jobs.my_job",
			fieldPath:   "tasks[task_key='main'].libraries",
			change:      ConfigChangeDesc{Operation: OperationReplace, remoteUnchanged: true},
			dropped:     true,
		},
		// The whole task holds the library, so writing it would write the deployed path.
		{
			name:        "task holding a rebuilt library",
			resourceKey: "resources.jobs.my_job",
			fieldPath:   "tasks[task_key='main']",
			change:      ConfigChangeDesc{Operation: OperationReplace, remoteUnchanged: true},
			dropped:     true,
		},
		// A local edit the last deploy did not include is still written back.
		{
			name:        "field outside the libraries",
			resourceKey: "resources.jobs.my_job",
			fieldPath:   "max_concurrent_runs",
			change:      ConfigChangeDesc{Operation: OperationReplace, Value: 1, remoteUnchanged: true},
		},
		{
			name:        "rebuilt jar",
			resourceKey: "resources.jobs.my_job",
			fieldPath:   "tasks[task_key='jar'].libraries[0].jar",
			change:      ConfigChangeDesc{Operation: OperationReplace, Value: "/Workspace/deployed.jar", remoteUnchanged: true},
			dropped:     true,
		},
		{
			name:        "library the config writes as a workspace path",
			resourceKey: "resources.jobs.my_job",
			fieldPath:   "tasks[task_key='remote'].libraries[0].whl",
			change:      ConfigChangeDesc{Operation: OperationReplace, Value: "/Workspace/Shared/old.whl", remoteUnchanged: true},
		},
		{
			name:        "rebuilt for_each_task library",
			resourceKey: "resources.jobs.my_job",
			fieldPath:   "tasks[task_key='each'].for_each_task.task.libraries[0].whl",
			change:      ConfigChangeDesc{Operation: OperationReplace, Value: "/Workspace/deployed.whl", remoteUnchanged: true},
			dropped:     true,
		},
		{
			name:        "rebuilt environment dependency",
			resourceKey: "resources.jobs.my_job",
			fieldPath:   "environments[environment_key='default'].spec.dependencies[1]",
			change:      ConfigChangeDesc{Operation: OperationReplace, Value: "/Workspace/deployed.whl", remoteUnchanged: true},
			dropped:     true,
		},
		{
			name:        "rebuilt pipeline environment dependency",
			resourceKey: "resources.pipelines.my_pipeline",
			fieldPath:   "environment.dependencies[0]",
			change:      ConfigChangeDesc{Operation: OperationReplace, Value: "/Workspace/deployed.whl", remoteUnchanged: true},
			dropped:     true,
		},
		// A cluster's libraries are matched by their path, so a rebuilt one shows up as
		// the built library removed and the deployed one added.
		{
			name:        "built cluster library",
			resourceKey: "resources.clusters.my_cluster",
			fieldPath:   "libraries[whl='./dist/pkg.whl']",
			change:      ConfigChangeDesc{Operation: OperationRemove, remoteUnchanged: true},
			dropped:     true,
		},
		{
			name:        "deployed cluster library",
			resourceKey: "resources.clusters.my_cluster",
			fieldPath:   "libraries[whl='/Workspace/deployed.whl']",
			change:      ConfigChangeDesc{Operation: OperationAdd, Value: map[string]any{"whl": "/Workspace/deployed.whl"}, remoteUnchanged: true},
			dropped:     true,
		},
		// ResolveChanges reports a path that does not resolve.
		{
			name:        "task missing from the config",
			resourceKey: "resources.jobs.my_job",
			fieldPath:   "tasks[task_key='missing'].libraries[0].whl",
			change:      ConfigChangeDesc{Operation: OperationReplace, Value: "/Workspace/deployed.whl", remoteUnchanged: true},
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
			change := tt.change
			changes := Changes{
				tt.resourceKey: ResourceChanges{tt.fieldPath: &change},
			}
			DropRebuiltLibraries(b, changes, fields)
			if tt.dropped {
				assert.NotContains(t, changes, tt.resourceKey)
			} else {
				assert.Contains(t, changes[tt.resourceKey], tt.fieldPath)
			}
		})
	}
}

func TestDropRebuiltLibrariesKeepsOtherChanges(t *testing.T) {
	ctx := logdiag.InitContext(t.Context())
	tmpDir := t.TempDir()
	yamlContent := `bundle:
  name: test
resources:
  jobs:
    my_job:
      max_concurrent_runs: 1
      tasks:
        - task_key: main
          libraries:
            - whl: ./dist/pkg.whl
`
	require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "databricks.yml"), []byte(yamlContent), 0o644))
	b, err := bundle.Load(ctx, tmpDir)
	require.NoError(t, err)
	mutator.DefaultMutators(ctx, b)

	maxConcurrentRuns := &ConfigChangeDesc{Operation: OperationReplace, Value: 5}
	changes := Changes{
		"resources.jobs.my_job": ResourceChanges{
			"max_concurrent_runs":                     maxConcurrentRuns,
			"tasks[task_key='main'].libraries[0].whl": {Operation: OperationReplace, Value: "/Workspace/deployed.whl", remoteUnchanged: true},
		},
	}
	DropRebuiltLibraries(b, changes, LocalLibraryFields(b))
	assert.Equal(t, Changes{"resources.jobs.my_job": ResourceChanges{"max_concurrent_runs": maxConcurrentRuns}}, changes)
}
