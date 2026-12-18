package sql

import (
	"regexp"
	"strings"
	"testing"

	"github.com/databricks/cli/bundle/sql/metricview"
	"github.com/databricks/cli/libs/testserver/testsql"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const lifecycleSpec = `version: "1.1"
source: SELECT 'costs $$5' AS label, * FROM orders
comment: Orders in $
future_field:
  nested: [1, 2]
dimensions:
  - name: label
    expr: label
    comment: Label
measures:
  - name: total
    expr: SUM(amount)
    comment: Total
`

func TestMetricViewLifecycle(t *testing.T) {
	ctx := t.Context()
	api, _ := newTestAPI(t)

	require.NoError(t, CreateMetricView(ctx, api, "wh", "main", "sales", "mv", MetricViewSpec{Spec: lifecycleSpec}))
	require.Len(t, api.requests, 1)
	stmt := api.requests[0].Statement
	assert.True(t, strings.HasPrefix(stmt, "CREATE VIEW `main`.`sales`.`mv` WITH METRICS LANGUAGE YAML AS $$\n"), stmt)
	assert.Equal(t, 4, strings.Count(stmt, "$"), "only the dollar quotes may hold a dollar sign")
	assert.Equal(t, "main", api.requests[0].Catalog)
	assert.Equal(t, "sales", api.requests[0].Schema)
	api.statements()

	d, err := Read(ctx, api, "wh", "main", "sales", "mv", TableTypeMetricView)
	require.NoError(t, err)
	assert.Equal(t, TableTypeMetricView, d.Type)
	assert.Equal(t, "Orders in $", d.Comment)
	assert.Equal(t, []Column{
		{
			Name:    "label",
			Comment: "Label",
		},
		{
			Name:    "total",
			Comment: "Total",
		},
	}, d.Columns)
	equal, err := metricview.Equal(lifecycleSpec, d.ViewText, metricview.EqualOptions{})
	require.NoError(t, err)
	assert.True(t, equal, "view_text:\n%s", d.ViewText)

	// CREATE VIEW never replaces an existing view.
	err = CreateMetricView(ctx, api, "wh", "main", "sales", "mv", MetricViewSpec{Spec: lifecycleSpec})
	assert.ErrorContains(t, err, "TABLE_OR_VIEW_ALREADY_EXISTS")
	api.statements()

	// The new definition drops both comments. ALTER VIEW keeps comments the
	// definition omits, so they are cleared explicitly.
	desired := `version: "1.1"
source: SELECT 'costs $$5' AS label, * FROM orders
future_field:
  nested: [1, 2]
dimensions:
  - name: label
    expr: label
measures:
  - name: total
    expr: SUM(amount)
`
	removed := metricview.RemovedColumnComments(d.ViewText, desired)
	assert.Equal(t, []string{"label", "total"}, removed)
	require.NoError(t, AlterMetricView(ctx, api, "wh", "main", "sales", "mv", MetricViewSpec{Spec: desired}, MetricViewAlterOptions{
		UpdateComment:       true,
		ClearColumnComments: removed,
	}))
	statements := api.statements()
	require.Len(t, statements, 2)
	assert.True(t, strings.HasPrefix(statements[0], "ALTER VIEW `main`.`sales`.`mv` AS $$\n"), statements[0])
	assert.Equal(t, 2, strings.Count(statements[0], `comment: ""`))
	assert.Equal(t, "COMMENT ON TABLE `main`.`sales`.`mv` IS NULL", statements[1])

	d, err = Read(ctx, api, "wh", "main", "sales", "mv", TableTypeMetricView)
	require.NoError(t, err)
	assert.Empty(t, d.Comment)
	assert.Equal(t, []Column{
		{
			Name: "label",
		},
		{
			Name: "total",
		},
	}, d.Columns)
	equal, err = metricview.Equal(desired, d.ViewText, metricview.EqualOptions{})
	require.NoError(t, err)
	assert.True(t, equal, "view_text:\n%s", d.ViewText)

	require.NoError(t, Drop(ctx, api, "wh", "main", "sales", "mv", TableTypeMetricView))
}

func TestCreateMetricViewWithComment(t *testing.T) {
	ctx := t.Context()
	api, _ := newTestAPI(t)
	spec := MetricViewSpec{
		Comment: "It's orders",
		Spec:    "version: \"1.1\"\nsource: orders\nmeasures:\n  - name: total\n    expr: SUM(amount)\n    comment: Total\n",
	}
	require.NoError(t, CreateMetricView(ctx, api, "wh", "main", "sales", "mv", spec))
	stmt := api.statements()[0]
	assert.True(t, strings.HasPrefix(stmt, "CREATE VIEW `main`.`sales`.`mv` COMMENT 'It\\'s orders' WITH METRICS LANGUAGE YAML AS $$\n"), stmt)

	d, err := Read(ctx, api, "wh", "main", "sales", "mv", TableTypeMetricView)
	require.NoError(t, err)
	assert.Equal(t, "It's orders", d.Comment)
	assert.Equal(t, []Column{
		{
			Name:    "total",
			Comment: "Total",
		},
	}, d.Columns)
	equal, err := metricview.Equal(spec.Spec, d.ViewText, metricview.EqualOptions{
		IgnoreTopLevelComment: true,
	})
	require.NoError(t, err)
	assert.True(t, equal)
	api.statements()

	// ALTER VIEW keeps the view comment, which is set with COMMENT ON, and the
	// column comments that the definition holds.
	spec.Comment = "Changed"
	require.NoError(t, AlterMetricView(ctx, api, "wh", "main", "sales", "mv", spec, MetricViewAlterOptions{
		UpdateComment: true,
	}))
	statements := api.statements()
	require.Len(t, statements, 2)
	assert.True(t, strings.HasPrefix(statements[0], "ALTER VIEW `main`.`sales`.`mv` AS $$\n"), statements[0])
	assert.Equal(t, "COMMENT ON TABLE `main`.`sales`.`mv` IS 'Changed'", statements[1])

	d, err = Read(ctx, api, "wh", "main", "sales", "mv", TableTypeMetricView)
	require.NoError(t, err)
	assert.Equal(t, "Changed", d.Comment)
	assert.Equal(t, []Column{
		{
			Name:    "total",
			Comment: "Total",
		},
	}, d.Columns)
}

// Versions below 1.1 reject column comments, so AlterMetricView does not
// clear them through the definition.
func TestAlterMetricViewOldVersionSkipsColumnComments(t *testing.T) {
	for _, version := range []string{"0.1", "1.0"} {
		t.Run(version, func(t *testing.T) {
			ctx := t.Context()
			api, _ := newTestAPI(t)
			spec := MetricViewSpec{Spec: "version: " + version + "\nsource: orders\nmeasures:\n  - name: total\n    expr: SUM(amount)\n"}
			require.NoError(t, CreateMetricView(ctx, api, "wh", "main", "sales", "mv", spec))
			api.statements()

			require.NoError(t, AlterMetricView(ctx, api, "wh", "main", "sales", "mv", spec, MetricViewAlterOptions{
				ClearColumnComments: []string{"total"},
			}))
			statements := api.statements()
			require.Len(t, statements, 1)
			assert.NotContains(t, statements[0], "comment")
			assert.Contains(t, statements[0], "version: "+version+"\n")
		})
	}
}

func TestMetricViewRejectsInvalidSpec(t *testing.T) {
	ctx := t.Context()
	api, _ := newTestAPI(t)
	spec := MetricViewSpec{Spec: "version: 1.1\nmaterialization:\n  dry_run: true\n"}
	err := CreateMetricView(ctx, api, "wh", "main", "sales", "mv", spec)
	assert.EqualError(t, err, "materialization.dry_run is supported only for temporary metric views")
	err = AlterMetricView(ctx, api, "wh", "main", "sales", "mv", spec, MetricViewAlterOptions{})
	assert.EqualError(t, err, "materialization.dry_run is supported only for temporary metric views")
	assert.Empty(t, api.requests)
}

func TestAlterMetricViewStopsOnFailure(t *testing.T) {
	ctx := t.Context()
	api, server := newTestAPI(t)
	server.HandleSQLPattern(regexp.MustCompile(`^ALTER VIEW `), func(testsql.Request) testsql.Result {
		return testsql.Result{Error: &testsql.Error{Message: "boom"}}
	})
	err := AlterMetricView(ctx, api, "wh", "main", "sales", "mv", MetricViewSpec{Spec: "version: \"1.1\"\nsource: t\n"}, MetricViewAlterOptions{
		UpdateComment: true,
	})
	assert.ErrorContains(t, err, "boom")
	assert.Len(t, api.statements(), 1)
}

// CREATE VIEW sets the properties of a metric view after the language clause,
// and ALTER VIEW ... AS and RENAME TO keep them.
func TestMetricViewProperties(t *testing.T) {
	ctx := t.Context()
	api, _ := newTestAPI(t)
	spec := MetricViewSpec{
		Comment: "Orders",
		Properties: map[string]string{
			"team": "sales",
			"flag": "",
		},
		Spec: "version: \"1.1\"\nsource: orders\nmeasures:\n  - name: total\n    expr: SUM(amount)\n",
	}
	require.NoError(t, CreateMetricView(ctx, api, "wh", "main", "sales", "mv", spec))
	stmt := api.statements()[0]
	assert.True(t, strings.HasPrefix(stmt, "CREATE VIEW `main`.`sales`.`mv` COMMENT 'Orders' WITH METRICS LANGUAGE YAML"+
		" TBLPROPERTIES ('flag' = '', 'team' = 'sales') AS $$\n"), stmt)

	d, err := Read(ctx, api, "wh", "main", "sales", "mv", TableTypeMetricView)
	require.NoError(t, err)
	assert.Equal(t, "sales", d.TableProperties["team"])
	assert.Empty(t, d.TableProperties["flag"])
	// The backend adds properties of its own.
	assert.Equal(t, "orders", d.TableProperties["metric_view.from.name"])
	api.statements()

	spec.Comment = ""
	spec.Properties = nil
	spec.Spec = "version: \"1.1\"\nsource: orders\nmeasures:\n  - name: total\n    expr: SUM(price)\n"
	require.NoError(t, AlterMetricView(ctx, api, "wh", "main", "sales", "mv", spec, MetricViewAlterOptions{}))
	require.NoError(t, Rename(ctx, api, "wh", "main", "sales", "mv", "renamed"))
	statements := api.statements()
	require.Len(t, statements, 2)
	assert.NotContains(t, statements[0], "TBLPROPERTIES")

	d, err = Read(ctx, api, "wh", "main", "sales", "renamed", TableTypeMetricView)
	require.NoError(t, err)
	assert.Equal(t, "sales", d.TableProperties["team"])
	assert.Contains(t, d.TableProperties, "flag")
	assert.Contains(t, d.ViewText, "SUM(price)")
}

func TestAlterMetricViewRejectsProperties(t *testing.T) {
	ctx := t.Context()
	api, _ := newTestAPI(t)
	err := AlterMetricView(ctx, api, "wh", "main", "sales", "mv", MetricViewSpec{
		Properties: map[string]string{"team": "sales"},
		Spec:       "version: \"1.1\"\nsource: orders\n",
	}, MetricViewAlterOptions{})
	assert.EqualError(t, err, "AlterMetricView does not change table properties; use SetViewProperties and UnsetViewProperties")
	assert.Empty(t, api.requests)
}

func TestAlterMetricViewRejectsCommentWithoutUpdateComment(t *testing.T) {
	ctx := t.Context()
	api, _ := newTestAPI(t)
	err := AlterMetricView(ctx, api, "wh", "main", "sales", "mv", MetricViewSpec{
		Comment: "Orders",
		Spec:    "version: \"1.1\"\nsource: orders\n",
	}, MetricViewAlterOptions{})
	assert.EqualError(t, err, "AlterMetricView ignores MetricViewSpec.Comment unless UpdateComment is set")
	assert.Empty(t, api.requests)
}

func TestAlterMetricViewRejectsSpecCommentWithUpdateComment(t *testing.T) {
	ctx := t.Context()
	api, _ := newTestAPI(t)
	err := AlterMetricView(ctx, api, "wh", "main", "sales", "mv", MetricViewSpec{
		Spec: "version: \"1.1\"\nsource: orders\ncomment: Orders\n",
	}, MetricViewAlterOptions{UpdateComment: true})
	assert.EqualError(t, err, "AlterMetricView with UpdateComment does not accept a top-level comment in spec; pass the comment in MetricViewSpec.Comment instead")
	assert.Empty(t, api.requests)
}

func TestCreateMetricViewRejectsDualComment(t *testing.T) {
	ctx := t.Context()
	api, _ := newTestAPI(t)
	err := CreateMetricView(ctx, api, "wh", "main", "sales", "mv", MetricViewSpec{
		Comment: "Header",
		Spec:    "version: \"1.1\"\nsource: orders\ncomment: Body\n",
	})
	assert.EqualError(t, err, "CreateMetricView does not accept both MetricViewSpec.Comment and a top-level comment in spec; pass the comment in only one place")
	assert.Empty(t, api.requests)
}

func TestCreateMetricViewRejectsReservedProperties(t *testing.T) {
	ctx := t.Context()
	api, _ := newTestAPI(t)
	err := CreateMetricView(ctx, api, "wh", "main", "sales", "mv", MetricViewSpec{
		Properties: map[string]string{
			"metric_view.from.name": "x",
		},
		Spec: "version: \"1.1\"\nsource: orders\n",
	})
	assert.ErrorContains(t, err, `table property "metric_view.from.name" is reserved`)
	assert.Empty(t, api.requests)
}
