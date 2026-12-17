package resourcemutator_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/mutator"
	"github.com/databricks/cli/bundle/config/mutator/resourcemutator"
	"github.com/databricks/cli/libs/vfs"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// loadViewBundle loads the resources section yaml into a bundle whose sync
// root is dir.
func loadViewBundle(t *testing.T, dir, yaml string) *bundle.Bundle {
	r, diags := config.LoadFromBytes(filepath.Join(dir, "databricks.yml"), []byte(yaml))
	require.NoError(t, diags.Error())
	return &bundle.Bundle{
		SyncRootPath:   dir,
		BundleRootPath: dir,
		SyncRoot:       vfs.MustNew(dir),
		Config:         *r,
	}
}

func TestConfigureViewDefinitions(t *testing.T) {
	tests := []struct {
		name string
		yaml string
		// resolve resolves variables between the two mutators, as
		// applyNormalizeMutators does.
		resolve       bool
		files         map[string]string
		wantQuery     string
		wantSpec      any
		wantComment   string
		wantErr       string
		wantNormalize string
	}{
		{
			name: "inline query",
			yaml: `
resources:
  views:
    v: {catalog_name: main, schema_name: s, name: v, warehouse_id: w, query: "SELECT 1;"}
`,
			wantQuery: "SELECT 1;",
		},
		{
			name: "query from file",
			yaml: `
resources:
  views:
    v: {catalog_name: main, schema_name: s, name: v, file_path: q.sql}
`,
			files: map[string]string{
				"q.sql": "-- orders\nSELECT * FROM ${var.table}\n",
			},
			wantQuery: "-- orders\nSELECT * FROM ${var.table}\n",
		},
		{
			name: "query and file_path",
			yaml: `
resources:
  views:
    v: {catalog_name: main, schema_name: s, name: v, query: SELECT 1, file_path: q.sql}
`,
			wantErr: "query and file_path are mutually exclusive; set only one",
		},
		{
			name: "neither query nor file_path",
			yaml: `
resources:
  views:
    v: {catalog_name: main, schema_name: s, name: v}
`,
			wantErr: "one of query or file_path is required",
		},
		{
			name: "missing file",
			yaml: `
resources:
  views:
    v: {catalog_name: main, schema_name: s, name: v, file_path: missing.sql}
`,
			wantErr: "failed to read view query from file_path missing.sql",
		},
		{
			name: "file that is not UTF-8",
			yaml: `
resources:
  views:
    v: {catalog_name: main, schema_name: s, name: v, file_path: q.sql}
`,
			files: map[string]string{
				"q.sql": "SELECT '\xff'",
			},
			wantErr: "the file is not valid UTF-8",
		},
		{
			name: "file_path with a resource reference",
			yaml: `
resources:
  views:
    v: {catalog_name: main, schema_name: s, name: v, file_path: "${resources.schemas.s.name}.sql"}
`,
			wantErr: "must not contain a resource reference",
		},
		{
			name: "sensitive variable in a query file",
			yaml: `
variables:
  token: {default: x, sensitive: true}
resources:
  views:
    v: {catalog_name: main, schema_name: s, name: v, file_path: q.sql}
`,
			files: map[string]string{
				"q.sql": "SELECT '${var.token}'",
			},
			wantErr: `The variable "token" is sensitive`,
		},
		{
			name: "inline spec string is kept verbatim",
			yaml: `
resources:
  metric_views:
    m:
      catalog_name: main
      schema_name: s
      name: m
      spec: |
        version: 1.1   # unquoted
        source: t
`,
			wantSpec: "version: 1.1   # unquoted\nsource: t\n",
		},
		{
			name: "inline spec mapping keeps keys in order and scalar types",
			yaml: `
resources:
  metric_views:
    m:
      catalog_name: main
      schema_name: s
      name: m
      spec:
        version: 1.0
        source: t
        unknown_field: {enabled: true, count: 3, nothing: null}
        dimensions:
          - name: "1"
            expr: a
`,
			wantSpec: "version: 1.0\nsource: t\nunknown_field:\n  enabled: true\n  count: 3\n  nothing: null\ndimensions:\n  - name: \"1\"\n    expr: a\n",
		},
		{
			name: "spec from file",
			yaml: `
resources:
  metric_views:
    m: {catalog_name: main, schema_name: s, name: m, file_path: m.metricview.yaml}
`,
			files: map[string]string{
				"m.metricview.yaml": "version: 1.1\nsource: ${var.table}\n",
			},
			wantSpec: "version: 1.1\nsource: ${var.table}\n",
		},
		{
			name: "spec of another kind",
			yaml: `
resources:
  metric_views:
    m: {catalog_name: main, schema_name: s, name: m, spec: [a]}
`,
			wantNormalize: "spec must be a YAML string or mapping, found sequence",
		},
		{
			name: "scalar spec",
			yaml: `
resources:
  metric_views:
    m: {catalog_name: main, schema_name: s, name: m, spec: 4}
`,
			wantNormalize: "spec must be a YAML string or mapping, found int",
		},
		{
			name: "variables in an inline mapping are quoted as YAML requires",
			yaml: `
variables:
  desc: {default: "Revenue #1 metric"}
  label: {default: "Sales: Q1"}
resources:
  metric_views:
    m:
      catalog_name: main
      schema_name: s
      name: m
      spec:
        version: 1.1
        source: t
        measures:
          - name: revenue
            expr: SUM(x)
            comment: ${var.desc}
            display_name: ${var.label}
`,
			resolve:  true,
			wantSpec: "version: 1.1\nsource: t\nmeasures:\n  - name: revenue\n    expr: SUM(x)\n    comment: 'Revenue #1 metric'\n    display_name: 'Sales: Q1'\n",
		},
		{
			name: "spec from a complex variable",
			yaml: `
variables:
  my_spec:
    type: complex
    default:
      version: 1.1
      source: t
      comment: Order metrics
resources:
  metric_views:
    m: {catalog_name: main, schema_name: s, name: m, spec: "${var.my_spec}"}
`,
			resolve:     true,
			wantSpec:    "version: 1.1\nsource: t\n",
			wantComment: "Order metrics",
		},
		{
			name: "sensitive variable in a key of an inline mapping",
			yaml: `
variables:
  token: {default: x, sensitive: true}
resources:
  metric_views:
    m:
      catalog_name: main
      schema_name: s
      name: m
      spec:
        version: 1.1
        source: t
        unknown_field: {"${var.token}": 1}
`,
			wantErr: `The variable "token" is sensitive`,
		},
		{
			name: "file_path with a variable that is not resolved yet",
			yaml: `
variables:
  qfile: {default: q.sql}
resources:
  views:
    v: {catalog_name: main, schema_name: s, name: v, file_path: "${var.qfile}"}
`,
			files: map[string]string{
				"q.sql": "SELECT 1",
			},
			wantQuery: "SELECT 1",
		},
		{
			name: "view file_path normalizes CRLF",
			yaml: `
resources:
  views:
    v: {catalog_name: main, schema_name: s, name: v, file_path: q.sql}
`,
			files: map[string]string{
				"q.sql": "SELECT 1\r\nFROM t\r\n",
			},
			wantQuery: "SELECT 1\nFROM t\n",
		},
		{
			name: "metric_view file_path normalizes CRLF with comments",
			yaml: `
resources:
  metric_views:
    m: {catalog_name: main, schema_name: s, name: m, file_path: m.yaml}
`,
			files: map[string]string{
				"m.yaml": "# top comment\r\nversion: 1.1\r\ncomment: Orders\r\n# mid comment\r\nsource: t\r\n",
			},
			wantSpec:    "# top comment\nversion: 1.1\n# mid comment\nsource: t\n",
			wantComment: "Orders",
		},
		{
			name: "spec and file_path",
			yaml: `
resources:
  metric_views:
    m: {catalog_name: main, schema_name: s, name: m, spec: "version: 1.1", file_path: m.yaml}
`,
			wantErr: "spec and file_path are mutually exclusive; set only one",
		},
		{
			name: "metric_view inline mapping quotes deploy-time resource references",
			yaml: `
resources:
  metric_views:
    m:
      catalog_name: main
      schema_name: s
      name: m
      spec:
        version: 1.1
        source: ${resources.views.orders.id}
        display_name: ${resources.schemas.s.comment}
`,
			wantSpec: "version: 1.1\nsource: \"${resources.views.orders.id}\"\ndisplay_name: \"${resources.schemas.s.comment}\"\n",
		},
		{
			name: "top-level comment is moved to the resource",
			yaml: `
resources:
  metric_views:
    m:
      catalog_name: main
      schema_name: s
      name: m
      spec: {version: 1.1, comment: Order metrics, source: t}
`,
			wantSpec:    "version: 1.1\nsource: t\n",
			wantComment: "Order metrics",
		},
		{
			name: "comment in both places",
			yaml: `
resources:
  metric_views:
    m:
      catalog_name: main
      schema_name: s
      name: m
      comment: Header
      spec: {version: 1.1, comment: Order metrics, source: t}
`,
			wantNormalize: "comment is set both on the metric_views resource and inside spec; set it in only one place",
		},
		{
			name: "empty comment and a comment inside spec",
			yaml: `
resources:
  metric_views:
    m:
      catalog_name: main
      schema_name: s
      name: m
      comment: ""
      spec: {version: 1.1, comment: Order metrics, source: t}
`,
			wantNormalize: "comment is set both on the metric_views resource and inside spec; set it in only one place",
		},
		{
			name: "invalid definition with a resource reference",
			yaml: `
resources:
  metric_views:
    m:
      catalog_name: main
      schema_name: s
      name: m
      spec: "version: 1.1\nsource: ${resources.schemas.s.name}.t\nmaterialization: {mode: relaxed, dry_run: true, materialized_views: []}\n"
`,
			wantNormalize: "invalid metric view definition",
		},
		{
			name: "duplicate key in an inline definition",
			yaml: `
resources:
  metric_views:
    m:
      catalog_name: main
      schema_name: s
      name: m
      spec: "version: 1.1\nsource: a\nsource: b\n"
`,
			wantNormalize: "invalid metric view definition",
		},
		{
			name: "empty query",
			yaml: `
resources:
  views:
    v: {catalog_name: main, schema_name: s, name: v, query: "-- nothing\n;"}
`,
			wantNormalize: "view query must not be empty",
		},
		{
			name: "unknown schema binding",
			yaml: `
resources:
  views:
    v: {catalog_name: main, schema_name: s, name: v, query: SELECT 1, schema_binding: loose}
`,
			wantNormalize: `unknown schema_binding "loose"`,
		},
		{
			name: "schema binding in another spelling",
			yaml: `
resources:
  views:
    v: {catalog_name: main, schema_name: s, name: v, query: SELECT 1, schema_binding: type_evolution}
`,
			wantQuery: "SELECT 1",
		},
		{
			name: "empty column name",
			yaml: `
resources:
  views:
    v: {catalog_name: main, schema_name: s, name: v, query: SELECT 1, columns: [{name: " "}]}
`,
			wantNormalize: "view column name must not be empty",
		},
		{
			name: "view properties",
			yaml: `
resources:
  views:
    v: {catalog_name: main, schema_name: s, name: v, query: SELECT 1, properties: {team: sales, flag: "", "${resources.schemas.s.name}": x}}
`,
			wantQuery: "SELECT 1",
		},
		{
			name: "reserved view property",
			yaml: `
resources:
  views:
    v: {catalog_name: main, schema_name: s, name: v, query: SELECT 1, properties: {team: sales, View.Foo: x}}
`,
			wantNormalize: `table property "View.Foo" is reserved`,
		},
		{
			name: "empty view property key",
			yaml: `
resources:
  views:
    v: {catalog_name: main, schema_name: s, name: v, query: SELECT 1, properties: {"": x}}
`,
			wantNormalize: "table property key must not be empty",
		},
		{
			name: "metric view properties",
			yaml: `
resources:
  metric_views:
    m: {catalog_name: main, schema_name: s, name: m, spec: "version: 1.1\nsource: a\n", properties: {team: sales}}
`,
			wantSpec: "version: 1.1\nsource: a\n",
		},
		{
			name: "reserved metric view property",
			yaml: `
resources:
  metric_views:
    m: {catalog_name: main, schema_name: s, name: m, spec: "version: 1.1\nsource: a\n", properties: {metric_view.from.name: x}}
`,
			wantNormalize: `table property "metric_view.from.name" is reserved`,
		},
		{
			name: "metric view comment property",
			yaml: `
resources:
  metric_views:
    m: {catalog_name: main, schema_name: s, name: m, spec: "version: 1.1\nsource: a\n", properties: {comment: x}}
`,
			wantNormalize: `table property "comment" is reserved`,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			for name, contents := range tc.files {
				require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(contents), 0o600))
			}
			b := loadViewBundle(t, dir, tc.yaml)

			diags := bundle.Apply(t.Context(), b, mutator.SetVariables())
			require.NoError(t, diags.Error())

			diags = bundle.Apply(t.Context(), b, resourcemutator.ConfigureViewDefinitions())
			if tc.wantErr != "" {
				assert.ErrorContains(t, diags.Error(), tc.wantErr)
				return
			}
			require.NoError(t, diags.Error())

			if tc.resolve {
				diags = bundle.Apply(t.Context(), b, mutator.ResolveVariableReferencesOnlyResources())
				require.NoError(t, diags.Error())
			}

			diags = bundle.Apply(t.Context(), b, resourcemutator.NormalizeViewDefinitions())
			if tc.wantNormalize != "" {
				assert.ErrorContains(t, diags.Error(), tc.wantNormalize)
				return
			}
			require.NoError(t, diags.Error())

			if v, ok := b.Config.Resources.Views["v"]; ok {
				assert.Equal(t, tc.wantQuery, v.Query)
				assert.Empty(t, v.FilePath)
			}
			if m, ok := b.Config.Resources.MetricViews["m"]; ok {
				assert.Equal(t, tc.wantSpec, m.Spec)
				assert.Equal(t, tc.wantComment, m.Comment)
				assert.Empty(t, m.FilePath)
			}
		})
	}
}
