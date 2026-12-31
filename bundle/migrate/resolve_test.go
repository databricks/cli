package migrate_test

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/databricks/cli/bundle/migrate"
	"github.com/databricks/cli/libs/safeerr"
	"github.com/databricks/cli/libs/structs/structaccess"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// state with src job having int and bool fields set, a null description and no tasks.
func testState() migrate.TFStateAttrs {
	return migrate.TFStateAttrs{
		"databricks_job": {
			"src": json.RawMessage(`{
				"id": "111",
				"max_concurrent_runs": 4,
				"always_running": true,
				"description": null,
				"task": []
			}`),
			"dst": json.RawMessage(`{
				"id": "222",
				"max_concurrent_runs": 4,
				"always_running": true,
				"task": []
			}`),
		},
	}
}

// TestResolveFieldRefInt proves that when Method B (template evaluation) wins for
// an int field, the returned string value is still usable: structaccess.Set must
// parse it back to int and not error.
func TestResolveFieldRefInt(t *testing.T) {
	state := testState()
	// Remove dst from state so Method A fails and Method B must be used.
	delete(state["databricks_job"], "dst")

	fieldPath, err := structpath.ParsePath("max_concurrent_runs")
	require.NoError(t, err)

	value, _, err := migrate.ResolveFieldRef(t.Context(), state, "jobs", "dst", fieldPath,
		"${resources.jobs.src.max_concurrent_runs}", "")
	require.NoError(t, err)

	// Method B succeeds: returns string "4". Verify Set converts it to int.
	type target struct {
		MaxConcurrentRuns int `json:"max_concurrent_runs"`
	}
	s := &target{}
	err = structaccess.Set(s, fieldPath, value)
	assert.NoError(t, err, "Set should parse string %q into int field", value)
	assert.Equal(t, 4, s.MaxConcurrentRuns)
}

// TestResolveFieldRefBool is the same for a bool field.
func TestResolveFieldRefBool(t *testing.T) {
	state := testState()
	delete(state["databricks_job"], "dst")

	fieldPath, err := structpath.ParsePath("always_running")
	require.NoError(t, err)

	value, _, err := migrate.ResolveFieldRef(t.Context(), state, "jobs", "dst", fieldPath,
		"${resources.jobs.src.always_running}", "")
	require.NoError(t, err)

	type target struct {
		AlwaysRunning bool `json:"always_running"`
	}
	s := &target{}
	err = structaccess.Set(s, fieldPath, value)
	assert.NoError(t, err, "Set should parse string %q into bool field", value)
	assert.True(t, s.AlwaysRunning)
}

// TestResolveFieldRefNotDeployed checks which failures mean "not deployed yet" (the caller records
// the field as unset) and which stay errors.
func TestResolveFieldRefNotDeployed(t *testing.T) {
	tests := []struct {
		name        string
		field       string
		template    string
		notDeployed bool
	}{
		{
			name:        "source and referenced fields in new tasks",
			field:       "tasks[0].description",
			template:    "${resources.jobs.src.tasks[0].task_key}",
			notDeployed: true,
		},
		{
			name:        "source field in a new task, referenced resource not in state",
			field:       "tasks[0].description",
			template:    "${resources.jobs.missing.name}",
			notDeployed: true,
		},
		{
			name:     "source field in a new task, terraform-style reference",
			field:    "tasks[0].description",
			template: "${databricks_job.src.name}",
		},
		{
			name:        "source field in a new task, referenced field not in terraform",
			field:       "tasks[0].description",
			template:    "${resources.jobs.src.creator_user_name}",
			notDeployed: true,
		},
		{
			name:     "source key missing, referenced field missing",
			field:    "health.rules[0].metric",
			template: "${resources.jobs.src.tasks[0].task_key}",
		},
		{
			name:     "source field in a new task, missing field before a terraform-style reference",
			field:    "tasks[0].description",
			template: "${resources.jobs.src.tasks[0].task_key}-${databricks_job.src.name}",
		},
		{
			name:     "source field in a new task, terraform-style reference before a missing field",
			field:    "tasks[0].description",
			template: "${databricks_job.src.name}-${resources.jobs.src.tasks[0].task_key}",
		},
		{
			name:     "source field in a new task, missing field before a reference through a scalar",
			field:    "tasks[0].description",
			template: "${resources.jobs.src.tasks[0].task_key}-${resources.jobs.src.max_concurrent_runs.x}",
		},
		{
			name:        "source field in a new task, referenced field null in terraform",
			field:       "tasks[0].description",
			template:    "${resources.jobs.src.description}",
			notDeployed: true,
		},
		{
			name:        "source key missing, referenced field null in terraform",
			field:       "description",
			template:    "team ${resources.jobs.src.description}",
			notDeployed: true,
		},
		{
			name:     "source field in a new task, reference through a scalar",
			field:    "tasks[0].description",
			template: "${resources.jobs.src.max_concurrent_runs.x}",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			fieldPath, err := structpath.ParsePath(tc.field)
			require.NoError(t, err)

			_, _, err = migrate.ResolveFieldRef(t.Context(), testState(), "jobs", "dst", fieldPath, tc.template, "")
			require.Error(t, err)
			assert.Equal(t, tc.notDeployed, errors.Is(err, migrate.ErrFieldNotDeployed), err.Error())
		})
	}
}

// A reference to a value that is null in terraform is newer than the last deploy, so the deployed
// value of the field is kept, not the template formatted with "<nil>".
func TestResolveFieldRefNullReferenceKeepsDeployedValue(t *testing.T) {
	fieldPath, err := structpath.ParsePath("max_concurrent_runs")
	require.NoError(t, err)

	value, warned, err := migrate.ResolveFieldRef(t.Context(), testState(), "jobs", "dst", fieldPath,
		"${resources.jobs.src.description}", "")
	require.NoError(t, err)
	assert.False(t, warned)
	assert.Equal(t, json.Number("4"), value)
}

// A field of a new task that refers to a deployed, non-null value still resolves through method B.
func TestResolveFieldRefNewTaskReferencesDeployedValue(t *testing.T) {
	fieldPath, err := structpath.ParsePath("tasks[0].description")
	require.NoError(t, err)

	value, _, err := migrate.ResolveFieldRef(t.Context(), testState(), "jobs", "dst", fieldPath, "${resources.jobs.src.max_concurrent_runs}", "")
	require.NoError(t, err)
	assert.Equal(t, "4", value)
}

// A pure reference to a whole map or list resolves to the value deployed on the source resource,
// which may differ from the referenced one when the reference was added since the last deploy.
func TestResolveFieldRefPureMapOrListReference(t *testing.T) {
	const tagsRef = "${resources.jobs.src.tags}"
	const onFailureRef = "${resources.jobs.src.email_notifications.on_failure}"
	tests := []struct {
		name     string
		src      string
		dst      string
		field    string
		template string
		want     any
		warning  bool
	}{
		{
			name:     "map same as referenced",
			src:      `{"id": "111", "tags": {"team": "analytics"}}`,
			dst:      `{"id": "222", "tags": {"team": "analytics"}}`,
			field:    "tags",
			template: tagsRef,
			want:     map[string]any{"team": "analytics"},
		},
		{
			name:     "map different from referenced",
			src:      `{"id": "111", "tags": {"team": "analytics"}}`,
			dst:      `{"id": "222", "tags": {"team": "x"}}`,
			field:    "tags",
			template: tagsRef,
			want:     map[string]any{"team": "x"},
			warning:  true,
		},
		{
			name:     "map not deployed",
			src:      `{"id": "111", "tags": {"team": "analytics"}}`,
			dst:      `{"id": "222", "tags": null}`,
			field:    "tags",
			template: tagsRef,
			want:     nil,
			warning:  true,
		},
		{
			name:     "map not readable from the source resource",
			src:      `{"id": "111", "tags": {"team": "analytics"}}`,
			dst:      `{"id": "222"}`,
			field:    "tags",
			template: tagsRef,
			want:     map[string]any{"team": "analytics"},
		},
		{
			name:     "referenced map null",
			src:      `{"id": "111", "tags": null}`,
			dst:      `{"id": "222", "tags": {"team": "x"}}`,
			field:    "tags",
			template: tagsRef,
			want:     map[string]any{"team": "x"},
			warning:  true,
		},
		{
			name:     "referenced list null, deployed list empty",
			src:      `{"id": "111", "email_notifications": [{"on_failure": null}]}`,
			dst:      `{"id": "222", "email_notifications": [{"on_failure": []}]}`,
			field:    "email_notifications.on_failure",
			template: onFailureRef,
			want:     []any{},
			warning:  true,
		},
		{
			name:     "referenced list null, deployed list short",
			src:      `{"id": "111", "email_notifications": [{"on_failure": null}]}`,
			dst:      `{"id": "222", "email_notifications": [{"on_failure": ["a"]}]}`,
			field:    "email_notifications.on_failure",
			template: onFailureRef,
			want:     []any{"a"},
			warning:  true,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			state := migrate.TFStateAttrs{
				"databricks_job": {
					"src": json.RawMessage(tc.src),
					"dst": json.RawMessage(tc.dst),
				},
			}
			fieldPath, err := structpath.ParsePath(tc.field)
			require.NoError(t, err)

			value, warned, err := migrate.ResolveFieldRef(t.Context(), state, "jobs", "dst", fieldPath, tc.template, "")
			require.NoError(t, err)
			assert.Equal(t, tc.want, value)
			assert.Equal(t, tc.warning, warned)
		})
	}
}

// A reference to a value that is null in the terraform state was not deployed by terraform. When the
// source field cannot be read from the deployed resource either (terraform has no such field, or
// stores it under another name), the field is recorded as unset, so the first plan sets it.
func TestResolveFieldRefNullReferenceFieldNotInTerraform(t *testing.T) {
	tests := []struct {
		name     string
		field    string
		template string
	}{
		{name: "map", field: "tags", template: "${resources.jobs.src.tags}"},
		{name: "list", field: "email_notifications.on_failure", template: "${resources.jobs.src.email_notifications.on_failure}"},
		{name: "string", field: "description", template: "${resources.jobs.src.description}"},
		{name: "string in a template", field: "description", template: "team ${resources.jobs.src.description}"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			state := migrate.TFStateAttrs{
				"databricks_job": {
					"src": json.RawMessage(`{"id": "111", "tags": null, "description": null, "email_notifications": [{"on_failure": null}]}`),
					"dst": json.RawMessage(`{"id": "222"}`),
				},
			}
			fieldPath, err := structpath.ParsePath(tc.field)
			require.NoError(t, err)

			value, _, err := migrate.ResolveFieldRef(t.Context(), state, "jobs", "dst", fieldPath, tc.template, "")
			assert.ErrorIs(t, err, migrate.ErrFieldNotDeployed, "value %#v", value)
		})
	}
}

// A malformed reference fails the migration with a safe message that names the failure, without the
// reference itself, so telemetry tells the three apart.
func TestResolveFieldRefMalformedReferenceSafeError(t *testing.T) {
	const methodA = "jobs.%s field %s: method A: %q: key not found; method B: "
	tests := []struct {
		name     string
		template string
		wantSafe string
	}{
		{
			name:     "unparsable path",
			template: "${resources.jobs.src.tasks[99999999999999999999999].x}",
			wantSafe: methodA + "cannot parse reference path %q: %w",
		},
		{
			name:     "too short",
			template: "${resources.jobs.src}",
			wantSafe: methodA + "unexpected reference format (too short): %q",
		},
		{
			name:     "not a resource",
			template: "${var.foo.bar.baz}",
			wantSafe: methodA + "unexpected reference format (expected resources.*): %q",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			fieldPath, err := structpath.ParsePath("description")
			require.NoError(t, err)

			_, _, err = migrate.ResolveFieldRef(t.Context(), testState(), "jobs", "dst", fieldPath, tc.template, "")
			require.Error(t, err)
			assert.Equal(t, tc.wantSafe, safeerr.SafeError(err), err.Error())
		})
	}
}
