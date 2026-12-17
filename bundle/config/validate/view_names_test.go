package validate

import (
	"testing"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestViewNames(t *testing.T) {
	tests := []struct {
		name      string
		yaml      string
		summaries []string
	}{
		{
			name: "valid and distinct",
			yaml: `
resources:
  views:
    a: {catalog_name: main, schema_name: s, name: a}
  metric_views:
    b: {catalog_name: main, schema_name: s, name: b}
`,
		},
		{
			name: "references are checked for blanks and dots at deploy time",
			yaml: `
resources:
  views:
    a: {catalog_name: main, schema_name: "${var.blank}", name: a}
    b: {catalog_name: main, schema_name: "${var.dotted}", name: a}
`,
		},
		{
			name: "duplicates in the same schema of the bundle",
			yaml: `
resources:
  views:
    a: {catalog_name: "${resources.catalogs.c.name}", schema_name: "${resources.schemas.s.name}", name: Orders}
  metric_views:
    b: {catalog_name: "${resources.catalogs.c.name}", schema_name: "${resources.schemas.s.name}", name: orders}
`,
			summaries: []string{
				`metric view "b" has the same full name "${resources.catalogs.c.name}.${resources.schemas.s.name}.orders" as view "a"`,
			},
		},
		{
			name: "same name in different schemas of the bundle",
			yaml: `
resources:
  views:
    a: {catalog_name: main, schema_name: "${resources.schemas.s.name}", name: orders}
    b: {catalog_name: main, schema_name: "${resources.schemas.t.name}", name: orders}
`,
		},
		{
			name: "references that differ in case name different resources",
			yaml: `
resources:
  views:
    a: {catalog_name: main, schema_name: "${resources.schemas.S.name}", name: orders}
    b: {catalog_name: main, schema_name: "${resources.schemas.s.name}", name: orders}
`,
		},
		{
			name: "empty, blank, and dotted parts",
			yaml: `
resources:
  views:
    a: {catalog_name: "", schema_name: " ", name: a.b}
`,
			summaries: []string{
				"view catalog_name must not be empty",
				"view schema_name must not be empty",
				`view name "a.b" must not contain a dot`,
			},
		},
		{
			name: "omitted parts are left to the required check",
			yaml: `
resources:
  metric_views:
    a: {name: a}
`,
		},
		{
			name: "duplicates across views and metric views, in any case",
			yaml: `
resources:
  views:
    a: {catalog_name: main, schema_name: s, name: Orders}
  metric_views:
    b: {catalog_name: MAIN, schema_name: s, name: orders}
`,
			summaries: []string{
				`metric view "b" has the same full name "MAIN.s.orders" as view "a"`,
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r, diags := config.LoadFromBytes("databricks.yml", []byte(tc.yaml))
			require.NoError(t, diags.Error())
			b := &bundle.Bundle{Config: *r}

			diags = bundle.Apply(t.Context(), b, ViewNames())
			var summaries []string
			for _, d := range diags {
				summaries = append(summaries, d.Summary)
			}
			assert.Equal(t, tc.summaries, summaries)
		})
	}
}
