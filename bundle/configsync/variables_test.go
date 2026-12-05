package configsync

import (
	"testing"

	"github.com/databricks/cli/libs/dyn"
	"github.com/stretchr/testify/assert"
)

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

// TestRestoreCompoundInterpolation covers the template alignment algorithm.
// End-to-end coverage (pure ref match, sibling match, non-sequence skip, etc.)
// lives in acceptance/bundle/config-remote-sync/resolve_variables.
func TestRestoreCompoundInterpolation(t *testing.T) {
	resolved := dyn.V(map[string]dyn.Value{
		"variables": dyn.V(map[string]dyn.Value{
			"host": dyn.V(map[string]dyn.Value{"value": dyn.V("dev-sql.example.com")}),
			"port": dyn.V(map[string]dyn.Value{"value": dyn.V("1433")}),
			"db":   dyn.V(map[string]dyn.Value{"value": dyn.V("analytics_dev")}),
			"acct": dyn.V(map[string]dyn.Value{"value": dyn.V("acct")}),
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
		),
		"resources", m("jobs", m("shared", m("name", "job"))),
		"artifacts", m("whl", m("path", ".")),
		"targets", m(
			"dev", m(
				"variables", m(
					"cfg", m("default", m("bucket", "dev", "dev_bucket", "dev-only")),
					"from_file", m("default", m("bucket", "dev")),
				),
				"resources", m("jobs", m("dev_only", job, "everywhere", job, "shared", m("tags", m("env", "dev")))),
				"artifacts", m("dev_whl", m("path", ".")),
			),
			"prod", m(
				"variables", m("cfg", m("default", m("bucket", "prod"))),
				"resources", m("jobs", m("everywhere", job)),
			),
			"staging", m("resources", m("jobs", m("everywhere", job))),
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
			reference: "variables.from_file.default.bucket",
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
