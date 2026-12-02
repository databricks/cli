package configsync

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config/mutator"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/logdiag"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestResolveSelectors_NoSelectors(t *testing.T) {
	ctx := logdiag.InitContext(t.Context())
	tmpDir := t.TempDir()

	yamlContent := `resources:
  jobs:
    test_job:
      name: "Test Job"
`
	yamlPath := filepath.Join(tmpDir, "databricks.yml")
	err := os.WriteFile(yamlPath, []byte(yamlContent), 0o644)
	require.NoError(t, err)

	b, err := bundle.Load(ctx, tmpDir)
	require.NoError(t, err)

	mutator.DefaultMutators(ctx, b)

	result, err := resolveSelectors("resources.jobs.test_job.name", b, OperationReplace)
	require.NoError(t, err)
	assert.Equal(t, "resources.jobs.test_job.name", result.path.String())
}

func TestResolveSelectors_NumericIndices(t *testing.T) {
	ctx := logdiag.InitContext(t.Context())
	tmpDir := t.TempDir()

	yamlContent := `resources:
  jobs:
    test_job:
      tasks:
        - task_key: "task1"
        - task_key: "task2"
`
	yamlPath := filepath.Join(tmpDir, "databricks.yml")
	err := os.WriteFile(yamlPath, []byte(yamlContent), 0o644)
	require.NoError(t, err)

	b, err := bundle.Load(ctx, tmpDir)
	require.NoError(t, err)

	mutator.DefaultMutators(ctx, b)

	result, err := resolveSelectors("resources.jobs.test_job.tasks[0].task_key", b, OperationReplace)
	require.NoError(t, err)
	assert.Equal(t, "resources.jobs.test_job.tasks[0].task_key", result.path.String())

	result, err = resolveSelectors("resources.jobs.test_job.tasks[1].task_key", b, OperationReplace)
	require.NoError(t, err)
	assert.Equal(t, "resources.jobs.test_job.tasks[1].task_key", result.path.String())
}

func TestResolveSelectors_KeyValueSelector(t *testing.T) {
	ctx := logdiag.InitContext(t.Context())
	tmpDir := t.TempDir()

	yamlContent := `resources:
  jobs:
    test_job:
      tasks:
        - task_key: "setup"
          notebook_task:
            notebook_path: "/setup"
        - task_key: "main"
          notebook_task:
            notebook_path: "/main"
`
	yamlPath := filepath.Join(tmpDir, "databricks.yml")
	err := os.WriteFile(yamlPath, []byte(yamlContent), 0o644)
	require.NoError(t, err)

	b, err := bundle.Load(ctx, tmpDir)
	require.NoError(t, err)

	mutator.DefaultMutators(ctx, b)

	result, err := resolveSelectors("resources.jobs.test_job.tasks[task_key='main'].notebook_task.notebook_path", b, OperationReplace)
	require.NoError(t, err)
	assert.Equal(t, "resources.jobs.test_job.tasks[1].notebook_task.notebook_path", result.path.String())

	result, err = resolveSelectors("resources.jobs.test_job.tasks[task_key='setup'].notebook_task.notebook_path", b, OperationReplace)
	require.NoError(t, err)
	assert.Equal(t, "resources.jobs.test_job.tasks[0].notebook_task.notebook_path", result.path.String())
}

func TestResolveSelectors_SelectorNotFound(t *testing.T) {
	ctx := logdiag.InitContext(t.Context())
	tmpDir := t.TempDir()

	yamlContent := `resources:
  jobs:
    test_job:
      tasks:
        - task_key: "setup"
          notebook_task:
            notebook_path: "/setup"
`
	yamlPath := filepath.Join(tmpDir, "databricks.yml")
	err := os.WriteFile(yamlPath, []byte(yamlContent), 0o644)
	require.NoError(t, err)

	b, err := bundle.Load(ctx, tmpDir)
	require.NoError(t, err)

	mutator.DefaultMutators(ctx, b)

	_, err = resolveSelectors("resources.jobs.test_job.tasks[task_key='nonexistent'].notebook_task.notebook_path", b, OperationReplace)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "no array element found with task_key='nonexistent'")
}

func TestResolveSelectors_SelectorOnNonArray(t *testing.T) {
	ctx := cmdio.MockDiscard(logdiag.InitContext(t.Context()))
	tmpDir := t.TempDir()

	yamlContent := `resources:
		jobs:
			test_job:
      	name: "Test Job"
`
	yamlPath := filepath.Join(tmpDir, "databricks.yml")
	err := os.WriteFile(yamlPath, []byte(yamlContent), 0o644)
	require.NoError(t, err)

	b, err := bundle.Load(ctx, tmpDir)
	require.NoError(t, err)

	mutator.DefaultMutators(ctx, b)

	_, err = resolveSelectors("resources.jobs.test_job[task_key='main'].name", b, OperationReplace)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "cannot apply [task_key='main'] selector to non-array value")
}

func TestResolveSelectors_NestedSelectors(t *testing.T) {
	ctx := logdiag.InitContext(t.Context())
	tmpDir := t.TempDir()

	yamlContent := `resources:
  jobs:
    test_job:
      tasks:
        - task_key: "setup"
          libraries:
            - pypi:
                package: "pandas"
        - task_key: "main"
          libraries:
            - pypi:
                package: "numpy"
`
	yamlPath := filepath.Join(tmpDir, "databricks.yml")
	err := os.WriteFile(yamlPath, []byte(yamlContent), 0o644)
	require.NoError(t, err)

	b, err := bundle.Load(ctx, tmpDir)
	require.NoError(t, err)

	mutator.DefaultMutators(ctx, b)

	result, err := resolveSelectors("resources.jobs.test_job.tasks[task_key='main'].libraries[0].pypi.package", b, OperationReplace)
	require.NoError(t, err)
	assert.Equal(t, "resources.jobs.test_job.tasks[1].libraries[0].pypi.package", result.path.String())
}

func TestResolveSelectors_WildcardNotSupported(t *testing.T) {
	ctx := logdiag.InitContext(t.Context())
	tmpDir := t.TempDir()

	yamlContent := `resources:
  jobs:
    test_job:
      tasks:
        - task_key: "task1"
          notebook_task:
            notebook_path: "/notebook"
`
	yamlPath := filepath.Join(tmpDir, "databricks.yml")
	err := os.WriteFile(yamlPath, []byte(yamlContent), 0o644)
	require.NoError(t, err)

	b, err := bundle.Load(ctx, tmpDir)
	require.NoError(t, err)

	mutator.DefaultMutators(ctx, b)

	_, err = resolveSelectors("resources.jobs.test_job.tasks.*.task_key", b, OperationReplace)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "wildcards not allowed in path")
}

func TestTouchesFields(t *testing.T) {
	fields := []dyn.Path{
		dyn.MustPathFromString("resources.jobs.job.tasks[0].libraries"),
		dyn.MustPathFromString("resources.clusters.cluster.libraries"),
	}

	tests := []struct {
		path      string
		operation OperationType
		want      bool
	}{
		{
			path:      "resources.jobs.job.tasks[0].libraries[0].whl",
			operation: OperationReplace,
			want:      true,
		},
		{
			path:      "resources.jobs.job.tasks[0].libraries",
			operation: OperationReplace,
			want:      true,
		},
		{
			path:      "resources.jobs.job.tasks[0].libraries",
			operation: OperationRemove,
			want:      true,
		},
		// A cluster's libraries are matched by their path, so an unresolved one shows up
		// as a removed element and an added one.
		{
			path:      "resources.clusters.cluster.libraries[0]",
			operation: OperationRemove,
			want:      true,
		},
		{
			path:      "resources.clusters.cluster.libraries[*]",
			operation: OperationAdd,
			want:      true,
		},
		{
			path:      "resources.jobs.job.tasks[0]",
			operation: OperationReplace,
			want:      true,
		},
		{
			path:      "resources.jobs.job.tasks[0]",
			operation: OperationRemove,
			want:      false,
		},
		{
			path:      "resources.jobs.job.tasks[*]",
			operation: OperationAdd,
			want:      false,
		},
		{
			path:      "resources.jobs.job.tasks[1].libraries[0].whl",
			operation: OperationReplace,
			want:      false,
		},
		{
			path:      "resources.jobs.job.max_concurrent_runs",
			operation: OperationReplace,
			want:      false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.path+" "+string(tt.operation), func(t *testing.T) {
			path, err := structpath.ParsePattern(tt.path)
			require.NoError(t, err)
			assert.Equal(t, tt.want, touchesFields(fields, path, tt.operation))
		})
	}
}

func TestHeldKeyChangeFollowedBy(t *testing.T) {
	held := heldKeyChange{keyField: "task_key", oldKey: "main", newKeys: []string{"renamed"}}
	env := heldKeyChange{keyField: "environment_key", oldKey: "default", newKeys: []string{"gpu"}}

	tests := []struct {
		held   heldKeyChange
		path   string
		change ConfigChangeDesc
		want   bool
	}{
		{held, "tasks[task_key='after'].depends_on[task_key='main']", ConfigChangeDesc{Operation: OperationRemove}, true},
		{held, "tasks[task_key='after'].depends_on[task_key='renamed']", ConfigChangeDesc{Operation: OperationAdd}, true},
		{held, "tasks[task_key='after'].depends_on[task_key='other']", ConfigChangeDesc{Operation: OperationAdd}, false},
		{held, "tasks[task_key='after'].depends_on[task_key='renamed']", ConfigChangeDesc{Operation: OperationRemove}, false},
		{env, "tasks[task_key='after'].environment_key", ConfigChangeDesc{Operation: OperationReplace, Value: "gpu"}, true},
		{env, "tasks[task_key='after'].environment_key", ConfigChangeDesc{Operation: OperationReplace, Value: "cpu"}, false},
		{env, "tasks[task_key='after'].job_cluster_key", ConfigChangeDesc{Operation: OperationReplace, Value: "gpu"}, false},
	}
	for _, tt := range tests {
		t.Run(tt.path+" "+string(tt.change.Operation), func(t *testing.T) {
			assert.Equal(t, tt.want, tt.held.followedBy(tt.path, &tt.change))
		})
	}
}
