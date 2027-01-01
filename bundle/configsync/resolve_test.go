package configsync

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/mutator"
	"github.com/databricks/cli/bundle/config/mutator/resourcemutator"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/logdiag"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/databricks-sdk-go/service/iam"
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

func TestIsInheritedRunAsPath(t *testing.T) {
	tests := []struct {
		resourceKey string
		fieldPath   string
		want        bool
	}{
		{"resources.jobs.my_job", "run_as", true},
		{"resources.jobs.my_job", "run_as.user_name", true},
		{"resources.jobs.job with spaces", "run_as.user_name", true},
		{"resources.jobs.job.with.dots", "run_as.service_principal_name", true},
		{"resources.alerts.my_alert", "run_as", true},
		{"resources.alerts.my_alert", "run_as.user_name", true},
		{"resources.alerts.alert with spaces", "run_as.service_principal_name", true},
		{"resources.jobs.my_job", "run_as_user_name", false},
		{"resources.jobs.my_job", "tags['dev']", false},
		{"resources.pipelines.my_pipeline", "run_as.user_name", false},
		{"resources.clusters.my_cluster", "run_as.user_name", false},
	}
	for _, tt := range tests {
		assert.Equal(t, tt.want, isInheritedRunAsPath(tt.resourceKey, tt.fieldPath), "%s / %s", tt.resourceKey, tt.fieldPath)
	}
}

func TestResolveChanges_InheritedRunAsSwitch(t *testing.T) {
	tests := []struct {
		name        string
		yamlContent string
		resourceKey string
	}{
		{
			name: "alert inherits bundle run_as",
			yamlContent: `bundle:
  name: test
run_as:
  user_name: user@example.com
resources:
  alerts:
    my_alert:
      display_name: My Alert
`,
			resourceKey: "resources.alerts.my_alert",
		},
		{
			name: "quoted job key inherits bundle run_as",
			yamlContent: `bundle:
  name: test
run_as:
  user_name: user@example.com
resources:
  jobs:
    "job with spaces":
      name: Spaced Job
`,
			resourceKey: "resources.jobs.job with spaces",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := logdiag.InitContext(t.Context())
			tmpDir := t.TempDir()
			require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "databricks.yml"), []byte(tt.yamlContent), 0o644))

			b, err := bundle.Load(ctx, tmpDir)
			require.NoError(t, err)
			mutator.DefaultMutators(ctx, b)
			require.NoError(t, b.Config.MarkMutatorEntry(ctx))
			b.Config.Workspace.CurrentUser = &config.User{User: &iam.User{UserName: "user@example.com"}}
			require.NoError(t, b.Config.MarkMutatorExit(ctx))
			bundle.ApplySeqContext(ctx, b, resourcemutator.SetRunAs())
			require.False(t, logdiag.HasError(ctx))

			changes := Changes{
				tt.resourceKey: ResourceChanges{
					"run_as.user_name":              {Operation: OperationRemove},
					"run_as.service_principal_name": {Operation: OperationAdd, Value: "11111111-2222-3333-4444-555555555555"},
				},
			}

			preResolved, _ := LoadPreResolvedConfig(ctx, b)
			fieldChanges, skippedResources, skipped, err := ResolveChanges(ctx, b, changes, preResolved, nil)
			require.NoError(t, err)
			assert.Empty(t, skippedResources)
			assert.Zero(t, skipped)
			assert.Len(t, fieldChanges, 1)
			assert.Equal(t, OperationRemove, changes[tt.resourceKey]["run_as.user_name"].Operation)
		})
	}

	t.Run("alert inherited run_as removal without replacement reports partial", func(t *testing.T) {
		ctx := logdiag.InitContext(t.Context())
		tmpDir := t.TempDir()
		yamlContent := `bundle:
  name: test
run_as:
  user_name: user@example.com
resources:
  alerts:
    my_alert:
      display_name: My Alert
`
		require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "databricks.yml"), []byte(yamlContent), 0o644))

		b, err := bundle.Load(ctx, tmpDir)
		require.NoError(t, err)
		mutator.DefaultMutators(ctx, b)
		require.NoError(t, b.Config.MarkMutatorEntry(ctx))
		b.Config.Workspace.CurrentUser = &config.User{User: &iam.User{UserName: "user@example.com"}}
		require.NoError(t, b.Config.MarkMutatorExit(ctx))
		bundle.ApplySeqContext(ctx, b, resourcemutator.SetRunAs())
		require.False(t, logdiag.HasError(ctx))

		resourceKey := "resources.alerts.my_alert"
		changes := Changes{
			resourceKey: ResourceChanges{
				"run_as": {Operation: OperationRemove},
			},
		}

		preResolved, _ := LoadPreResolvedConfig(ctx, b)
		fieldChanges, skippedResources, skipped, err := ResolveChanges(ctx, b, changes, preResolved, nil)
		require.NoError(t, err)
		assert.Empty(t, fieldChanges)
		assert.Equal(t, []SkippedChange{{ResourceKey: resourceKey, Reason: SkipReasonUnappliedChanges}}, skippedResources)
		assert.Equal(t, 1, skipped)
		assert.Equal(t, OperationSkip, changes[resourceKey]["run_as"].Operation)
	})
}

func TestResolveChanges_ListLeftWholeKeepsInheritedRunAsCount(t *testing.T) {
	ctx := logdiag.InitContext(t.Context())
	tmpDir := t.TempDir()
	yamlContent := `bundle:
  name: test
run_as:
  user_name: user@example.com
resources:
  jobs:
    my_job:
      name: My Job
`
	require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "databricks.yml"), []byte(yamlContent), 0o644))

	b, err := bundle.Load(ctx, tmpDir)
	require.NoError(t, err)
	mutator.DefaultMutators(ctx, b)
	require.NoError(t, b.Config.MarkMutatorEntry(ctx))
	b.Config.Workspace.CurrentUser = &config.User{User: &iam.User{UserName: "user@example.com"}}
	require.NoError(t, b.Config.MarkMutatorExit(ctx))
	bundle.ApplySeqContext(ctx, b, resourcemutator.SetRunAs())
	require.False(t, logdiag.HasError(ctx))

	resourceKey := "resources.jobs.my_job"
	changes := Changes{
		resourceKey: ResourceChanges{
			"run_as": {Operation: OperationRemove},
			"triggers": {Operation: OperationReplace, elements: []elementChange{
				{path: "triggers[0]", change: &ConfigChangeDesc{Operation: OperationRemove, dropsConfigOnlyFields: true}},
			}},
		},
	}

	preResolved, _ := LoadPreResolvedConfig(ctx, b)
	fieldChanges, _, skipped, err := ResolveChanges(ctx, b, changes, preResolved, nil)
	require.NoError(t, err)
	assert.Empty(t, fieldChanges)
	assert.Equal(t, 2, skipped)
	assert.Equal(t, OperationSkip, changes[resourceKey]["run_as"].Operation)
	assert.Equal(t, OperationSkip, changes[resourceKey]["triggers"].Operation)
}

func TestResolveChanges_RemovedDefaultReportedAsUnapplied(t *testing.T) {
	ctx := logdiag.InitContext(t.Context())
	tmpDir := t.TempDir()

	yamlContent := `bundle:
  name: test
resources:
  jobs:
    "job with spaces":
      name: Spaced Job
`
	require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "databricks.yml"), []byte(yamlContent), 0o644))

	b, err := bundle.Load(ctx, tmpDir)
	require.NoError(t, err)
	mutator.DefaultMutators(ctx, b)

	resourceKey := "resources.jobs.job with spaces"
	changes := Changes{
		resourceKey: ResourceChanges{
			"tags['dev']": {Operation: OperationRemove},
		},
	}

	preResolved, _ := LoadPreResolvedConfig(ctx, b)
	_, skippedResources, skipped, err := ResolveChanges(ctx, b, changes, preResolved, nil)
	require.NoError(t, err)
	assert.Equal(t, []SkippedChange{{ResourceKey: resourceKey, Reason: SkipReasonUnappliedChanges}}, skippedResources)
	assert.Equal(t, 1, skipped)
	assert.Equal(t, OperationSkip, changes[resourceKey]["tags['dev']"].Operation)
}

func TestResolveChanges_SkippedUnderWrittenRemoval(t *testing.T) {
	yamlContent := `bundle:
  name: test
variables:
  spark_conf:
    default:
      spark.a: "1"
resources:
  jobs:
    my_job:
      name: My Job
      tasks:
        - task_key: main
          libraries:
            - whl: ./dist/pkg.whl
          new_cluster:
            spark_conf: ${var.spark_conf}
        - task_key: other
          libraries:
            - whl: ./dist/other.whl
`
	loadBundle := func(t *testing.T) (*bundle.Bundle, dyn.Value) {
		t.Helper()
		ctx := logdiag.InitContext(t.Context())
		tmpDir := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "databricks.yml"), []byte(yamlContent), 0o644))
		b, err := bundle.Load(ctx, tmpDir)
		require.NoError(t, err)
		mutator.DefaultMutators(ctx, b)
		preResolved, _ := LoadPreResolvedConfig(ctx, b)
		return b, preResolved
	}

	t.Run("deleted task covers its skipped unresolved library", func(t *testing.T) {
		b, preResolved := loadBundle(t)
		unresolved := []dyn.Path{dyn.MustPathFromString("resources.jobs.my_job.tasks[0].libraries")}
		changes := Changes{
			"resources.jobs.my_job": ResourceChanges{
				"tasks[task_key='main']":                  {Operation: OperationRemove},
				"tasks[task_key='main'].libraries[0].whl": {Operation: OperationRemove},
			},
		}
		_, skippedResources, skipped, err := ResolveChanges(logdiag.InitContext(t.Context()), b, changes, preResolved, unresolved)
		require.NoError(t, err)
		assert.Empty(t, skippedResources)
		assert.Equal(t, 1, skipped)
		assert.Equal(t, OperationRemove, changes["resources.jobs.my_job"]["tasks[task_key='main']"].Operation)
		assert.Equal(t, OperationSkip, changes["resources.jobs.my_job"]["tasks[task_key='main'].libraries[0].whl"].Operation)
	})

	t.Run("sibling unresolved library still reports partial", func(t *testing.T) {
		b, preResolved := loadBundle(t)
		unresolved := []dyn.Path{
			dyn.MustPathFromString("resources.jobs.my_job.tasks[0].libraries"),
			dyn.MustPathFromString("resources.jobs.my_job.tasks[1].libraries"),
		}
		changes := Changes{
			"resources.jobs.my_job": ResourceChanges{
				"tasks[task_key='main']":                   {Operation: OperationRemove},
				"tasks[task_key='main'].libraries[0].whl":  {Operation: OperationRemove},
				"tasks[task_key='other'].libraries[0].whl": {Operation: OperationReplace, Value: "/remote/other.whl"},
			},
		}
		_, skippedResources, _, err := ResolveChanges(logdiag.InitContext(t.Context()), b, changes, preResolved, unresolved)
		require.NoError(t, err)
		assert.Equal(t, []SkippedChange{{ResourceKey: "resources.jobs.my_job", Reason: SkipReasonUnappliedChanges}}, skippedResources)
	})

	t.Run("renamed task does not suppress skipped child", func(t *testing.T) {
		b, preResolved := loadBundle(t)
		changes := Changes{
			"resources.jobs.my_job": ResourceChanges{
				"tasks[task_key='main']": {Operation: OperationRemove},
				"tasks[task_key='renamed']": {
					Operation: OperationAdd,
					Value: map[string]any{
						"task_key":    "renamed",
						"libraries":   []any{map[string]any{"whl": "./dist/pkg.whl"}},
						"new_cluster": map[string]any{"spark_conf": "${var.spark_conf}"},
					},
				},
				"tasks[task_key='main'].new_cluster.spark_conf['spark.b']": {Operation: OperationAdd, Value: "2"},
			},
		}
		fieldChanges, skippedResources, _, err := ResolveChanges(logdiag.InitContext(t.Context()), b, changes, preResolved, nil)
		require.NoError(t, err)
		require.Len(t, fieldChanges, 1)
		assert.Equal(t, OperationReplace, fieldChanges[0].Change.Operation)
		assert.Equal(t, "renamed", fieldChanges[0].Change.Value)
		assert.Equal(t, []SkippedChange{{ResourceKey: "resources.jobs.my_job", Reason: SkipReasonUnappliedChanges}}, skippedResources)
	})
}

// TestResolveChanges_UnwritableRemovalUnderWrittenRemoval writes a removal from the target's
// override whose child removal, through an alias, cannot be written: removing the parent
// removes the child with it, so the resource is not left unapplied.
func TestResolveChanges_UnwritableRemovalUnderWrittenRemoval(t *testing.T) {
	ctx := logdiag.InitContext(t.Context())
	tmpDir := t.TempDir()
	yamlContent := `bundle:
  name: test
resources:
  jobs:
    base_job:
      name: Base
      notification_settings: &settings
        no_alert_for_skipped_runs: true
targets:
  dev:
    resources:
      jobs:
        alias_job:
          name: Alias
          notification_settings: *settings
`
	require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "databricks.yml"), []byte(yamlContent), 0o644))
	b, err := bundle.Load(ctx, tmpDir)
	require.NoError(t, err)
	mutator.DefaultMutators(ctx, b)
	bundle.ApplyContext(ctx, b, mutator.SelectTarget("dev"))
	require.False(t, logdiag.HasError(ctx))

	resourceKey := "resources.jobs.alias_job"
	changes := Changes{
		resourceKey: ResourceChanges{
			"notification_settings":                           {Operation: OperationRemove},
			"notification_settings.no_alert_for_skipped_runs": {Operation: OperationRemove},
		},
	}
	preResolved, _ := LoadPreResolvedConfig(ctx, b)
	fieldChanges, skippedResources, skipped, err := ResolveChanges(ctx, b, changes, preResolved, nil)
	require.NoError(t, err)
	assert.Empty(t, skippedResources)
	assert.Equal(t, 1, skipped)
	assert.Equal(t, OperationSkip, changes[resourceKey]["notification_settings.no_alert_for_skipped_runs"].Operation)
	require.Len(t, fieldChanges, 1)
	assert.Equal(t, OperationRemove, fieldChanges[0].Change.Operation)
	assert.Equal(t, "targets.dev.resources.jobs.alias_job.notification_settings", fieldChanges[0].WritePath)
}

// TestResolveChanges_SelectedJSONWithSurrogatePair fences that resolving reads a .json
// file as loading does: a surrogate pair escape elsewhere in the file still lets a
// replace of a key the target overrides go to that override.
func TestResolveChanges_SelectedJSONWithSurrogatePair(t *testing.T) {
	for name, description := range map[string]string{"plain": "rocket", "surrogate pair": `\ud83d\ude80`} {
		t.Run(name, func(t *testing.T) {
			ctx := logdiag.InitContext(t.Context())
			file := filepath.Join(t.TempDir(), "custom.json")
			content := `{"bundle": {"name": "test"}, "resources": {"jobs": {"job": {"name": "Top", "description": "` + description + `"}}}, "targets": {"dev": {"resources": {"jobs": {"job": {"name": "Dev"}}}}}}`
			require.NoError(t, os.WriteFile(file, []byte(content), 0o644))
			b, err := bundle.Load(ctx, file)
			require.NoError(t, err)
			mutator.DefaultMutators(ctx, b)
			bundle.ApplyContext(ctx, b, mutator.SelectTarget("dev"))
			require.False(t, logdiag.HasError(ctx))

			changes := Changes{"resources.jobs.job": ResourceChanges{"name": {Operation: OperationReplace, Value: "Renamed"}}}
			preResolved, _ := LoadPreResolvedConfig(ctx, b)
			fieldChanges, _, _, err := ResolveChanges(ctx, b, changes, preResolved, nil)
			require.NoError(t, err)
			require.Len(t, fieldChanges, 1)
			assert.Equal(t, "targets.dev.resources.jobs.job.name", fieldChanges[0].WritePath)
		})
	}
}
