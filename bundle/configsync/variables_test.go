package configsync

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config/mutator"
	"github.com/databricks/cli/bundle/config/mutator/resourcemutator"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/logdiag"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestLoadPreResolvedConfig_SelectedConfigFile fences that the reload reads the selected
// configuration file, not the databricks.yml next to it.
func TestLoadPreResolvedConfig_SelectedConfigFile(t *testing.T) {
	ctx := logdiag.InitContext(t.Context())
	tmpDir := t.TempDir()
	other := "bundle:\n  name: other\nresources:\n  jobs:\n    job:\n      name: other\n"
	require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "databricks.yml"), []byte(other), 0o644))
	selected := "bundle:\n  name: selected\nvariables:\n  name:\n    default: selected\nresources:\n  jobs:\n    job:\n      name: ${var.name}\n"
	require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "custom.yml"), []byte(selected), 0o644))

	b, err := bundle.Load(ctx, filepath.Join(tmpDir, "custom.yml"))
	require.NoError(t, err)
	mutator.DefaultMutators(ctx, b)
	require.False(t, logdiag.HasError(ctx))

	merged, _ := LoadPreResolvedConfig(ctx, b)
	name, err := dyn.GetByPath(merged, dyn.MustPathFromString("resources.jobs.job.name"))
	require.NoError(t, err)
	assert.Equal(t, "${var.name}", name.MustString())
}

// TestRestoreOriginalRefs_HardcodedFieldNotRewritten fences the Replace safety
// invariant: a hardcoded leaf must never be rewritten to a variable reference
// just because the remote value coincidentally matches a variable elsewhere.
func TestRestoreOriginalRefs_HardcodedFieldNotRewritten(t *testing.T) {
	preResolved := dyn.V("us-east-1")
	resolved := dyn.V(map[string]dyn.Value{
		"variables": dyn.V(map[string]dyn.Value{
			"region": dyn.V(map[string]dyn.Value{"value": dyn.V("main")}),
		}),
	})
	// Even though "main" matches ${var.region}, restoreOriginalRefs must NOT
	// rewrite it — the original was hardcoded.
	result := restoreOriginalRefs("main", preResolved, resolved, &RestoreStats{})
	assert.Equal(t, "main", result)
}

// TestRestoreFromSiblings_ValueMatchesVariableButDifferentPath fences the Add
// false-positive guard: a new leaf's value matching a variable at a DIFFERENT
// relative path in a sibling must not trigger restoration.
func TestRestoreFromSiblings_ValueMatchesVariableButDifferentPath(t *testing.T) {
	// Sibling uses ${var.retry_count}=5 at .max_retries. New element has
	// .min_retry_interval=5 — coincidental match at a DIFFERENT relative path.
	siblings := []dyn.Value{
		dyn.V(map[string]dyn.Value{
			"task_key":    dyn.V("main"),
			"max_retries": dyn.V("${var.retry_count}"),
		}),
	}
	resolved := dyn.V(map[string]dyn.Value{
		"variables": dyn.V(map[string]dyn.Value{
			"retry_count": dyn.V(map[string]dyn.Value{"value": dyn.V(int64(5))}),
		}),
	})
	value := map[string]any{
		"task_key":           "other",
		"min_retry_interval": int64(5),
	}
	result := restoreFromSiblings(value, siblings, resolved, &RestoreStats{}).(map[string]any)
	assert.Equal(t, "other", result["task_key"])
	assert.Equal(t, int64(5), result["min_retry_interval"])
}

// TestRestoreFromSiblings_AmbiguousAcrossSiblings fences the multi-variable
// same-value rule: when two siblings use different variables at the same
// relative path that both resolve to the same value, restoration is skipped.
func TestRestoreFromSiblings_AmbiguousAcrossSiblings(t *testing.T) {
	siblings := []dyn.Value{
		dyn.V(map[string]dyn.Value{"default": dyn.V("${var.landing_schema}")}),
		dyn.V(map[string]dyn.Value{"default": dyn.V("${var.curated_schema}")}),
	}
	resolved := dyn.V(map[string]dyn.Value{
		"variables": dyn.V(map[string]dyn.Value{
			"landing_schema": dyn.V(map[string]dyn.Value{"value": dyn.V("raw_data")}),
			"curated_schema": dyn.V(map[string]dyn.Value{"value": dyn.V("raw_data")}),
		}),
	})
	value := map[string]any{"default": "raw_data"}
	result := restoreFromSiblings(value, siblings, resolved, &RestoreStats{}).(map[string]any)
	assert.Equal(t, "raw_data", result["default"])
}

// TestRestoreFromSiblings_CompoundCandidatesAgree restores an added value that
// two sibling templates agree on, which main missed by corrupting one of them.
func TestRestoreFromSiblings_CompoundCandidatesAgree(t *testing.T) {
	siblings := []dyn.Value{
		dyn.V(map[string]dyn.Value{"default": dyn.V("${var.acct}-${var.tier}")}),
		dyn.V(map[string]dyn.Value{"default": dyn.V("${var.acct}-old")}),
	}
	resolved := dyn.V(map[string]dyn.Value{
		"variables": dyn.V(map[string]dyn.Value{
			"acct": dyn.V(map[string]dyn.Value{"value": dyn.V("acct")}),
			"tier": dyn.V(map[string]dyn.Value{"value": dyn.V("acc")}),
		}),
	})
	value := map[string]any{"default": "acct-v2"}
	result := restoreFromSiblings(value, siblings, resolved, &RestoreStats{}).(map[string]any)
	assert.Equal(t, "${var.acct}-v2", result["default"])
}

// TestRestoreFromSiblings_PureAndCompoundCandidatesDisagree keeps an added
// value literal when it equals one sibling's variable and also fits another
// sibling's template: the two candidates disagree, as with two pure references.
func TestRestoreFromSiblings_PureAndCompoundCandidatesDisagree(t *testing.T) {
	resolved := dyn.V(map[string]dyn.Value{
		"variables": dyn.V(map[string]dyn.Value{
			"whole": dyn.V(map[string]dyn.Value{"value": dyn.V("acct-v2")}),
			"acct":  dyn.V(map[string]dyn.Value{"value": dyn.V("acct")}),
			"brace": dyn.V(map[string]dyn.Value{"value": dyn.V("{")}),
		}),
	})
	for _, other := range []string{"${var.acct}-${var.brace}", "${var.acct}-old"} {
		t.Run(other, func(t *testing.T) {
			siblings := []dyn.Value{
				dyn.V(map[string]dyn.Value{"default": dyn.V("${var.whole}")}),
				dyn.V(map[string]dyn.Value{"default": dyn.V(other)}),
			}
			value := map[string]any{"default": "acct-v2"}
			result := restoreFromSiblings(value, siblings, resolved, &RestoreStats{}).(map[string]any)
			assert.Equal(t, "acct-v2", result["default"])
		})
	}
}

// TestRestoreCompoundInterpolation covers the template alignment algorithm.
// End-to-end coverage (pure ref match, sibling match, non-sequence skip, etc.)
// lives in acceptance/bundle/config-remote-sync/resolve_variables.
func TestRestoreCompoundInterpolation(t *testing.T) {
	resolved := dyn.V(map[string]dyn.Value{
		"variables": dyn.V(map[string]dyn.Value{
			"host":     dyn.V(map[string]dyn.Value{"value": dyn.V("dev-sql.example.com")}),
			"port":     dyn.V(map[string]dyn.Value{"value": dyn.V("1433")}),
			"db":       dyn.V(map[string]dyn.Value{"value": dyn.V("analytics_dev")}),
			"acct":     dyn.V(map[string]dyn.Value{"value": dyn.V("acct")}),
			"tier":     dyn.V(map[string]dyn.Value{"value": dyn.V("acc")}),
			"env":      dyn.V(map[string]dyn.Value{"value": dyn.V("dev")}),
			"brace":    dyn.V(map[string]dyn.Value{"value": dyn.V("{")}),
			"a":        dyn.V(map[string]dyn.Value{"value": dyn.V("x$")}),
			"b":        dyn.V(map[string]dyn.Value{"value": dyn.V("y")}),
			"currency": dyn.V(map[string]dyn.Value{"value": dyn.V("$")}),
		}),
	})

	tests := []struct {
		name     string
		template string
		remote   string
		want     string
	}{
		{
			name:     "suffix change",
			template: "/mnt/${var.acct}/raw/landing",
			remote:   "/mnt/acct/raw/landing_v2",
			want:     "/mnt/${var.acct}/raw/landing_v2",
		},
		{
			name:     "partial variable change preserves others",
			template: "jdbc:sqlserver://${var.host}:${var.port};database=${var.db}",
			remote:   "jdbc:sqlserver://dev-sql.example.com:5432;database=analytics_dev",
			want:     "jdbc:sqlserver://${var.host}:5432;database=${var.db}",
		},
		{
			name:     "value is not matched inside a reference restored before it",
			template: "${var.acct}-${var.tier}",
			remote:   "acct-acc-v2",
			want:     "${var.acct}-${var.tier}-v2",
		},
		{
			name:     "value that only shows up inside a restored reference stays literal",
			template: "${var.acct}-${var.tier}",
			remote:   "acct-v2",
			want:     "${var.acct}-v2",
		},
		{
			name:     "variable used twice",
			template: "${var.env}-${var.env}",
			remote:   "dev-dev-v2",
			want:     "${var.env}-${var.env}-v2",
		},
		{
			name:     "reference after a literal dollar sign is not written",
			template: "${var.env}-${var.brace}",
			remote:   "dev-${1}",
			want:     "${var.env}-${1}",
		},
		{
			name:     "dropping an escaped reference can escape the next one",
			template: "${var.a}${var.b}",
			remote:   "$x$y",
			want:     "$x$y",
		},
		{
			name:     "dollar sign supplied by a later reference",
			template: "${var.acct}${var.currency}",
			remote:   "$acct",
			want:     "${var.currency}${var.acct}",
		},
		{
			name:     "dollar sign supplied by an earlier reference",
			template: "${var.currency}${var.acct}",
			remote:   "$acct",
			want:     "${var.currency}${var.acct}",
		},
		{
			name:     "completely unrelated value falls back to hardcoded",
			template: "${var.acct}-phi-encryption-key",
			remote:   "master-encryption-key-v2",
			want:     "master-encryption-key-v2",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := restoreOriginalRefs(tt.remote, dyn.V(tt.template), resolved, &RestoreStats{})
			assert.Equal(t, tt.want, result)
		})
	}
}

func TestExistsInEveryTarget(t *testing.T) {
	m := func(kv ...any) dyn.Value {
		out := map[string]dyn.Value{}
		for i := 0; i < len(kv); i += 2 {
			v, ok := kv[i+1].(dyn.Value)
			if !ok {
				v = dyn.V(kv[i+1])
			}
			out[kv[i].(string)] = v
		}
		return dyn.V(out)
	}
	job := m("name", "job")
	unselected := m(
		"variables", m(
			"region", m("default", "us-west-1"),
			"cfg", m("default", m("bucket", "shared")),
			"from_file", m("type", "complex"),
			"alias", m("type", "complex", "default", "${var.cfg}"),
			"nested_alias", m("type", "complex", "default", m("storage", "${var.cfg}")),
			"outer", m("type", "complex", "default", m("inner", "${var.cfg}")),
			"sub_alias", m("type", "complex", "default", "${var.outer.inner}"),
			"dev_src", m("type", "complex", "default", m("bucket", "dev", "dev_only", "x")),
			"prod_src", m("type", "complex", "default", m("bucket", "prod")),
			"per_target_alias", m("type", "complex", "default", "${var.dev_src}"),
			"via_file", m("type", "complex", "default", "${var.from_file}"),
			"via_file_default", m("type", "complex", "default", "${variables.from_file.default}"),
			"lookup_var", m("default", m("bucket", "shared")),
			"scalar_alias", m("default", "${workspace.host}"),
			"cycle_a", m("type", "complex", "default", "${var.cycle_b}"),
			"cycle_b", m("type", "complex", "default", "${var.cycle_a}"),
			"undeclared_alias", m("type", "complex", "default", "${var.missing}"),
		),
		"resources", m("jobs", m("shared", m("name", "job"))),
		"artifacts", m("whl", m("path", ".")),
		"targets", m(
			"dev", m(
				"variables", m(
					"cfg", m("default", m("bucket", "dev", "dev_bucket", "dev-only")),
					"from_file", m("default", m("bucket", "dev")),
					"scalar_alias", m("default", m("foo", "dev")),
				),
				"resources", m("jobs", m("dev_only", job, "everywhere", job, "shared", m("tags", m("env", "dev")))),
				"artifacts", m("dev_whl", m("path", ".")),
			),
			"prod", m(
				"variables", m(
					"cfg", m("default", m("bucket", "prod")),
					"per_target_alias", m("default", "${var.prod_src}"),
					"lookup_var", m("lookup", m("cluster", "shared")),
				),
				"resources", m("jobs", m("everywhere", job)),
			),
			"staging", m(
				"variables", m("per_target_alias", m("default", "${var.prod_src}")),
				"resources", m("jobs", m("everywhere", job)),
			),
		),
	)

	tests := []struct {
		reference string
		want      bool
	}{
		{
			reference: "var.region",
			want:      true,
		},
		{
			reference: "var.cfg.bucket",
			want:      true,
		},
		{
			reference: "var.cfg.dev_bucket",
		},
		{
			reference: "variables.cfg.value.bucket",
			want:      true,
		},
		{
			reference: "variables.cfg.value.dev_bucket",
		},
		{
			reference: "variables.cfg.default.dev_bucket",
		},
		// Only dev has a value in the configuration; the others take theirs from the
		// variable overrides file.
		{
			reference: "var.from_file.bucket",
			want:      true,
		},
		{
			reference: "var.from_file.dev_bucket",
		},
		{
			reference: "variables.cfg.default",
			want:      true,
		},
		{
			reference: "variables.from_file.default",
		},
		{
			reference: "variables.from_file.default.bucket",
		},
		{
			reference: "var.alias.bucket",
			want:      true,
		},
		{
			reference: "variables.alias.value.bucket",
			want:      true,
		},
		{
			reference: "variables.alias.default.bucket",
			want:      true,
		},
		{
			reference: "var.alias.dev_bucket",
		},
		{
			reference: "var.nested_alias.storage.bucket",
			want:      true,
		},
		{
			reference: "var.nested_alias.storage.dev_bucket",
		},
		{
			reference: "var.sub_alias.bucket",
			want:      true,
		},
		{
			reference: "var.sub_alias.dev_bucket",
		},
		{
			reference: "var.per_target_alias.bucket",
			want:      true,
		},
		{
			reference: "var.per_target_alias.dev_only",
		},
		{
			reference: "var.via_file.bucket",
			want:      true,
		},
		{
			reference: "variables.via_file.default.bucket",
			want:      true,
		},
		{
			reference: "var.via_file.dev_bucket",
		},
		{
			reference: "var.via_file_default.bucket",
		},
		{
			reference: "var.lookup_var.bucket",
		},
		{
			reference: "var.scalar_alias.foo",
		},
		{
			reference: "var.cycle_a.bucket",
		},
		{
			reference: "var.undeclared_alias.bucket",
		},
		{
			reference: "resources.jobs.shared.id",
			want:      true,
		},
		{
			reference: "resources.jobs.everywhere.id",
			want:      true,
		},
		{
			reference: "resources.jobs.dev_only.id",
		},
		{
			reference: "resources.jobs.shared.name",
			want:      true,
		},
		{
			reference: "resources.jobs.shared.tags.env",
		},
		// Defined outside the configuration, such as by Python code.
		{
			reference: "resources.jobs.from_python.id",
			want:      true,
		},
		{
			reference: "artifacts.whl.path",
			want:      true,
		},
		{
			reference: "artifacts.dev_whl.files[0].remote_path",
		},
		{
			reference: "artifacts.inferred.files[0].remote_path",
			want:      true,
		},
		{
			reference: "bundle.target",
			want:      true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.reference, func(t *testing.T) {
			assert.Equal(t, tt.want, existsInEveryTarget(tt.reference, unselected))
		})
	}
}

func TestWritesToOverride(t *testing.T) {
	assert.True(t, writesToOverride(FieldChange{WritePath: "targets.dev.resources.jobs.foo.tasks[1]"}))
	assert.True(t, writesToOverride(FieldChange{WritePath: "targets['dev.eu'].resources.jobs.foo.tasks[1]"}))
	assert.False(t, writesToOverride(FieldChange{WritePath: "resources.jobs.foo.tasks[1]"}))
	// An unrouted change is tried at the top level first.
	assert.False(t, writesToOverride(FieldChange{WritePath: "resources.jobs.foo.tasks[1]", AltWritePath: "targets.dev.resources.jobs.foo.tasks[1]"}))
}

func TestWithoutTargetScopedReferences(t *testing.T) {
	unselected := dyn.V(map[string]dyn.Value{
		"variables": dyn.V(map[string]dyn.Value{
			"region": dyn.V(map[string]dyn.Value{"default": dyn.V("us-west-1")}),
			"cfg":    dyn.V(map[string]dyn.Value{"default": dyn.V(map[string]dyn.Value{})}),
		}),
		"targets": dyn.V(map[string]dyn.Value{"dev": dyn.V(map[string]dyn.Value{}), "prod": dyn.V(map[string]dyn.Value{})}),
	})
	sibling := dyn.V(map[string]dyn.Value{
		"path":    dyn.V("/mnt/${var.cfg.dev_bucket}/x"),
		"deps":    dyn.V([]dyn.Value{dyn.V("${var.cfg.dev_dep}"), dyn.V("${var.region}")}),
		"scratch": dyn.V("${var.cfg.dev_bucket}/${bundle.target}"),
		"job_id":  dyn.V("${resources.jobs.from_python.id}"),
	})
	resolved := dyn.V(map[string]dyn.Value{
		"bundle": dyn.V(map[string]dyn.Value{"target": dyn.V("dev")}),
		"variables": dyn.V(map[string]dyn.Value{
			"region": dyn.V(map[string]dyn.Value{"value": dyn.V("us-west-1")}),
			"cfg":    dyn.V(map[string]dyn.Value{"value": dyn.V(map[string]dyn.Value{"dev_bucket": dyn.V("dev-bucket"), "dev_dep": dyn.V("d")})}),
		}),
		"resources": dyn.V(map[string]dyn.Value{
			"jobs": dyn.V(map[string]dyn.Value{"from_python": dyn.V(map[string]dyn.Value{"id": dyn.V("123")})}),
		}),
	})

	siblings := withoutTargetScopedReferences([]dyn.Value{sibling}, unselected)
	value := map[string]any{"path": "/mnt/dev-bucket/x", "deps": []any{"d", "us-west-1"}, "scratch": "dev-bucket/dev", "job_id": "123"}
	result := restoreFromSiblings(value, siblings, resolved, &RestoreStats{}).(map[string]any)

	assert.Equal(t, "/mnt/dev-bucket/x", result["path"])
	assert.Equal(t, []any{"d", "${var.region}"}, result["deps"])
	// Restoring only ${bundle.target} would place it at the first "dev", inside dev-bucket.
	assert.Equal(t, "dev-bucket/dev", result["scratch"])
	// A resource defined outside the configuration, such as by Python code.
	assert.Equal(t, "${resources.jobs.from_python.id}", result["job_id"])
}

func TestRestoreVariableReferences_TransitiveComplexVariable(t *testing.T) {
	ctx := logdiag.InitContext(t.Context())
	tmpDir := t.TempDir()

	yamlContent := `bundle:
  name: transitive-var-test

variables:
  source:
    type: complex
    default:
      bucket: dev-bucket
      dev_only: dev-scratch
  cfg:
    type: complex
    default: ${var.source}

resources:
  jobs:
    my_job:
      name: test-job
      tasks:
        - task_key: main
          notebook_task:
            notebook_path: /notebook
            base_parameters:
              bucket: ${var.cfg.bucket}

targets:
  dev:
    resources:
      jobs:
        my_job:
          tasks:
            - task_key: dev_task
              notebook_task:
                notebook_path: /notebook
                base_parameters:
                  scratch: ${var.cfg.dev_only}
  prod:
    variables:
      source:
        bucket: prod-bucket
`
	yamlPath := filepath.Join(tmpDir, "databricks.yml")
	require.NoError(t, os.WriteFile(yamlPath, []byte(yamlContent), 0o644))

	loadTarget := func(target string) *bundle.Bundle {
		t.Helper()
		tCtx := logdiag.InitContext(t.Context())
		b, err := bundle.Load(tCtx, tmpDir)
		require.NoError(t, err)
		mutator.DefaultMutators(tCtx, b)
		require.False(t, logdiag.HasError(tCtx), "DefaultMutators failed for target %s", target)
		diags := bundle.ApplySeq(tCtx, b,
			mutator.SelectTarget(target),
			mutator.SetVariables(),
			mutator.ResolveVariableReferencesWithoutResources(),
			mutator.ResolveVariableReferencesOnlyResources(),
		)
		require.NoError(t, diags.Error(), "resolving target %s failed", target)
		return b
	}

	devBundle := loadTarget("dev")
	preResolved, unselected := LoadPreResolvedConfig(ctx, devBundle)

	changes := Changes{
		"resources.jobs.my_job": ResourceChanges{
			"tasks[task_key='copy']": &ConfigChangeDesc{
				Operation: OperationAdd,
				Value: map[string]any{
					"task_key": "copy",
					"notebook_task": map[string]any{
						"notebook_path": "/notebook",
						"base_parameters": map[string]any{
							"bucket":  "dev-bucket",
							"scratch": "dev-scratch",
						},
					},
				},
			},
		},
	}

	fieldChanges, skippedResources, skipped, err := ResolveChanges(ctx, devBundle, changes, preResolved, nil)
	require.NoError(t, err)
	require.Empty(t, skippedResources)
	require.Empty(t, skipped)

	require.NoError(t, RestoreVariableReferences(ctx, devBundle, fieldChanges, preResolved, unselected, nil))

	fileChanges, err := ApplyChangesToYAML(ctx, devBundle, fieldChanges)
	require.NoError(t, err)
	require.Len(t, fileChanges, 1)
	assert.Equal(t, 2, strings.Count(fileChanges[0].ModifiedContent, "bucket: ${var.cfg.bucket}"))
	assert.Contains(t, fileChanges[0].ModifiedContent, "scratch: dev-scratch")
	require.NoError(t, os.WriteFile(yamlPath, []byte(fileChanges[0].ModifiedContent), 0o644))

	prodBundle := loadTarget("prod")
	prodJob := prodBundle.Config.Resources.Jobs["my_job"]
	require.NotNil(t, prodJob)

	var foundCopy bool
	var copyBucket, copyScratch string
	for _, task := range prodJob.Tasks {
		switch task.TaskKey {
		case "main":
			assert.Equal(t, "prod-bucket", task.NotebookTask.BaseParameters["bucket"])
		case "copy":
			foundCopy = true
			copyBucket = task.NotebookTask.BaseParameters["bucket"]
			copyScratch = task.NotebookTask.BaseParameters["scratch"]
		}
	}
	require.True(t, foundCopy, "copy task not found in prod bundle")
	assert.Equal(t, "prod-bucket", copyBucket)
	assert.Equal(t, "dev-scratch", copyScratch)
}

// syncTaskChanges resolves and restores changes on a bundle loaded from yamlContent as
// deploy loads it, and returns each change's value by its merged path and the number of
// changes left unapplied. extra is appended to the changes ResolveChanges returns.
func syncTaskChanges(t *testing.T, yamlContent, target string, changes Changes, mutators []bundle.Mutator, extra ...FieldChange) (map[string]any, int) {
	ctx := logdiag.InitContext(t.Context())
	tmpDir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "databricks.yml"), []byte(yamlContent), 0o644))

	b, err := bundle.Load(ctx, tmpDir)
	require.NoError(t, err)
	mutator.DefaultMutators(ctx, b)
	if target != "" {
		bundle.ApplyContext(ctx, b, mutator.SelectTarget(target))
	}
	bundle.ApplySeqContext(ctx, b, append([]bundle.Mutator{
		mutator.SetVariables(),
		mutator.ResolveVariableReferencesWithoutResources(),
		mutator.ResolveVariableReferencesOnlyResources(),
		resourcemutator.MergeJobTasks(),
	}, mutators...)...)
	require.False(t, logdiag.HasError(ctx))

	preResolved, unselected := LoadPreResolvedConfig(ctx, b)
	fieldChanges, _, skipped, err := ResolveChanges(ctx, b, changes, preResolved, nil)
	require.NoError(t, err)
	fieldChanges = append(fieldChanges, extra...)
	require.NoError(t, RestoreVariableReferences(ctx, b, fieldChanges, preResolved, unselected, nil))

	values := map[string]any{}
	for _, fc := range fieldChanges {
		values[fc.originalPath] = fc.Change.Value
	}
	return values, skipped
}

// TestRestoreVariableReferences_TaskKeyReference fences a task whose key is a reference: it
// sorts first in the file and last once resolved, so each change reads the references of its
// own task, found by source location, not those of the task at its position in the file.
func TestRestoreVariableReferences_TaskKeyReference(t *testing.T) {
	yamlContent := `bundle:
  name: task-key-reference-test

variables:
  late:
    default: z
  disabled:
    default: true
  renamed:
    default: k2
  cluster:
    type: complex
    default:
      num_workers: 1

resources:
  jobs:
    my_job:
      tasks:
        - task_key: k
          disabled: false
          new_cluster:
            num_workers: 1
        - task_key: ${var.late}
          disabled: ${var.disabled}
          new_cluster: ${var.cluster}
`
	changes := Changes{
		"resources.jobs.my_job": ResourceChanges{
			"tasks[task_key='k'].disabled":                {Operation: OperationReplace, Value: true},
			"tasks[task_key='k'].new_cluster.num_workers": {Operation: OperationReplace, Value: int64(2)},
			"tasks[task_key='z'].disabled":                {Operation: OperationReplace, Value: true},
			"tasks[task_key='z'].new_cluster.num_workers": {Operation: OperationReplace, Value: int64(2)},
		},
	}
	// A rename of k to k2, the value of var.renamed, as renameKeyChange writes it.
	rename := FieldChange{
		Change:       &ConfigChangeDesc{Operation: OperationReplace, Value: "k2"},
		originalPath: "resources.jobs.my_job.tasks[0].task_key",
	}

	values, skipped := syncTaskChanges(t, yamlContent, "", changes, nil, rename)
	assert.Equal(t, map[string]any{
		"resources.jobs.my_job.tasks[0].disabled":                true,
		"resources.jobs.my_job.tasks[0].new_cluster.num_workers": int64(2),
		"resources.jobs.my_job.tasks[0].task_key":                "k2",
		"resources.jobs.my_job.tasks[1].disabled":                "${var.disabled}",
	}, values)
	// z's new_cluster is written as ${var.cluster}, so its num_workers is left unapplied.
	assert.Equal(t, 1, skipped)
}

// TestResolveChanges_ClearedFieldOfTaskKeyReference fences a field OverrideCompute clears
// on every task: the change on each task replaces the declaration of its own task.
func TestResolveChanges_ClearedFieldOfTaskKeyReference(t *testing.T) {
	yamlContent := `bundle:
  name: cleared-field-test
  cluster_id: 0101-000000-override

variables:
  late:
    default: z
  cluster:
    type: complex
    default:
      num_workers: 1

resources:
  jobs:
    my_job:
      tasks:
        - task_key: k
          new_cluster:
            num_workers: 1
        - task_key: ${var.late}
          new_cluster: ${var.cluster}
`
	newCluster := func() map[string]any { return map[string]any{"num_workers": int64(2)} }
	changes := Changes{
		"resources.jobs.my_job": ResourceChanges{
			"tasks[task_key='k'].new_cluster": {Operation: OperationAdd, Value: newCluster()},
			"tasks[task_key='z'].new_cluster": {Operation: OperationAdd, Value: newCluster()},
		},
	}

	values, skipped := syncTaskChanges(t, yamlContent, "", changes, []bundle.Mutator{resourcemutator.OverrideCompute()})
	assert.Equal(t, map[string]any{
		"resources.jobs.my_job.tasks[0].new_cluster": newCluster(),
	}, values)
	assert.Equal(t, OperationReplace, changes["resources.jobs.my_job"]["tasks[task_key='k'].new_cluster"].Operation)
	// z's new_cluster is written as ${var.cluster}, which a map cannot replace.
	assert.Equal(t, 1, skipped)
}

// TestRestoreVariableReferences_TaskMergedOnceResolved fences a task whose definitions only
// merge once their keys are resolved: the reload holds them apart, and the task reads the
// references of both.
func TestRestoreVariableReferences_TaskMergedOnceResolved(t *testing.T) {
	yamlContent := `bundle:
  name: merged-once-resolved-test

variables:
  late:
    default: z
  root:
    default: /root
  disabled:
    default: true

resources:
  jobs:
    my_job:
      tasks:
        - task_key: z
          notebook_task:
            notebook_path: ${var.root}/old

targets:
  dev:
    resources:
      jobs:
        my_job:
          tasks:
            - task_key: ${var.late}
              disabled: ${var.disabled}
`
	changes := Changes{
		"resources.jobs.my_job": ResourceChanges{
			"tasks[task_key='z'].notebook_task.notebook_path": {Operation: OperationReplace, Value: "/root/new"},
			"tasks[task_key='z'].disabled":                    {Operation: OperationReplace, Value: true},
		},
	}

	values, skipped := syncTaskChanges(t, yamlContent, "dev", changes, nil)
	assert.Equal(t, map[string]any{
		"resources.jobs.my_job.tasks[0].notebook_task.notebook_path": "${var.root}/new",
		"resources.jobs.my_job.tasks[0].disabled":                    "${var.disabled}",
	}, values)
	assert.Zero(t, skipped)
}

// TestResolveChanges_TargetOverrideOfComplexVariable fences a target override merged into a
// complex variable's value: the merged fields are located in the variable's default, which
// every target reads, so a remote edit of them is left unapplied.
func TestResolveChanges_TargetOverrideOfComplexVariable(t *testing.T) {
	yamlContent := `bundle:
  name: complex-variable-override-test

variables:
  cluster:
    type: complex
    default:
      spark_version: 15.4.x-scala2.12
      num_workers: 1

resources:
  clusters:
    c: ${var.cluster}

targets:
  dev:
    resources:
      clusters:
        c:
          num_workers: 2
`
	changes := Changes{
		"resources.clusters.c": ResourceChanges{
			"spark_version": &ConfigChangeDesc{
				Operation: OperationReplace,
				Value:     "16.4.x-scala2.12",
			},
		},
	}
	values, skipped := syncTaskChanges(t, yamlContent, "dev", changes, nil)
	assert.Empty(t, values)
	assert.Equal(t, 1, skipped)
}
