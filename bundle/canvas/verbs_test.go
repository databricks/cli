package canvas

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/libs/dyn"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestVerbRulesNameResourceTypes(t *testing.T) {
	supported := config.SupportedResources()
	for _, rule := range verbRules {
		for _, typ := range rule.Types {
			assert.Contains(t, supported, typ, "the rule for %s names %s, which is not a resource type", rule.Field, typ)
		}
	}
}

func TestVerbFor(t *testing.T) {
	app := map[string]any{
		"resources": []any{
			map[string]any{"name": "warehouse", "sql_warehouse": map[string]any{"id": "x", "permission": "CAN_USE"}},
			map[string]any{"name": "token", "secret": map[string]any{"scope": "x", "key": "k", "permission": "WRITE"}},
			map[string]any{"name": "settings", "secret": map[string]any{"scope": "x", "key": "k", "permission": "READ"}},
			map[string]any{"name": "nightly", "job": map[string]any{"id": "x", "permission": "CAN_VIEW"}},
			map[string]any{"name": "table", "uc_securable": map[string]any{"securable_full_name": "x", "permission": "MODIFY"}},
		},
	}

	for _, tc := range []struct {
		typ      string
		resource any
		field    string
		want     pageVerb
	}{
		{"jobs", nil, "tasks[0].run_job_task.job_id", pageVerb{Verb: "triggers"}},
		{"jobs", nil, "tasks[2].pipeline_task.pipeline_id", pageVerb{Verb: "runs"}},
		{"jobs", nil, "tasks[1].sql_task.warehouse_id", pageVerb{Verb: "runs on"}},
		{"jobs", nil, "permissions[0].service_principal_name", pageVerb{Verb: "grants access to"}},
		{"volumes", nil, "schema_name", pageVerb{Verb: "in"}},
		{"pipelines", nil, "schema", pageVerb{Verb: "writes to"}},
		// A rule for one type does not apply to another.
		{"dashboards", nil, "schema", pageVerb{Verb: "uses", Generic: true}},
		{"apps", app, "resources[0].sql_warehouse.id", pageVerb{Verb: "queries"}},
		{"apps", app, "resources[1].secret.scope", pageVerb{Verb: "writes"}},
		{"apps", app, "resources[2].secret.scope", pageVerb{Verb: "reads"}},
		{"apps", app, "resources[3].job.id", pageVerb{Verb: "views"}},
		{"apps", app, "resources[4].uc_securable.securable_full_name", pageVerb{Verb: "writes"}},
		{"jobs", nil, "parameters[0].default", pageVerb{Verb: "references", Generic: true}},
		{"jobs", nil, "tasks[0].notebook_task.base_parameters.schema", pageVerb{Verb: "references", Generic: true}},
		{"jobs", nil, "tasks[0].libraries[0].whl", pageVerb{Verb: "uses", Generic: true}},
	} {
		t.Run(tc.typ+"."+tc.field, func(t *testing.T) {
			assert.Equal(t, tc.want, verbFor(tc.typ, tc.resource, dyn.MustPathFromString(tc.field)))
		})
	}
}

func TestPageEmbedsTheVerbOfEveryReferenceFromAResource(t *testing.T) {
	bundle := map[string]any{
		"resources": map[string]any{
			"jobs": map[string]any{
				"nightly": map[string]any{"tasks": []any{map[string]any{"task_key": "refresh"}}},
			},
		},
		"__references": map[string]any{
			"resources": map[string]any{
				"resources.pipelines.ingest": []any{"resources.jobs.nightly.tasks[0].pipeline_task.pipeline_id"},
				"resources.schemas.sales":    []any{"resources.jobs.nightly.parameters[0].default", "variables.schema.default"},
			},
		},
	}

	var buf bytes.Buffer
	require.NoError(t, Render(&buf, Data{Bundle: bundle}))

	var got struct{ Verbs map[string]pageVerb }
	require.NoError(t, json.Unmarshal([]byte(embeddedData(t, buf.String())), &got))
	assert.Equal(t, map[string]pageVerb{
		"resources.jobs.nightly.tasks[0].pipeline_task.pipeline_id": {Verb: "runs"},
		"resources.jobs.nightly.parameters[0].default":              {Verb: "references", Generic: true},
	}, got.Verbs)
}
