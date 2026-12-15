package testserver

import (
	"encoding/json"
	"maps"
	"strings"
	"testing"
	"time"

	"github.com/databricks/cli/libs/testserver/testsql"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/service/catalog"
	"github.com/databricks/databricks-sdk-go/service/sql"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	tvName      = "`main`.`analytics`.`orders_v`"
	tvMVName    = "`main`.`analytics`.`orders_kpis`"
	tvMeasures  = "measures:\n  - name: total\n    expr: COUNT(1)\n"
	tvMVBody    = "version: \"1.1\"\nsource: samples.tpch.orders\ncomment: Orders\n" + tvMeasures
	tvMVCreate  = "CREATE VIEW " + tvMVName + " WITH METRICS LANGUAGE YAML AS $$\n" + tvMVBody + "$$"
	tvCreate    = "CREATE VIEW " + tvName + " (`id` COMMENT 'Order ID', `amount`) COMMENT 'It\\'s orders' WITH SCHEMA TYPE EVOLUTION TBLPROPERTIES ('a' = '1', 'b' = 'x\\ny') AS SELECT id, amount FROM orders"
	tvReplace   = "CREATE OR REPLACE VIEW " + tvName + " AS SELECT 1"
	tvLookupSQL = "SELECT table_type, created, created_by FROM `main`.information_schema.tables WHERE table_catalog = :catalog AND table_schema = :schema AND table_name = :name"
)

// newViewHandler returns a handler whose view matchers run every statement
// against one store, as TestUser.
func newViewHandler() (*testsql.Handler, *viewStore) {
	h := testsql.New()
	s := newViewStore()
	registerViewSQL(h, func(testsql.Request) (viewCaller, bool) {
		return viewCaller{
			views:    s,
			userName: TestUser.UserName,
		}, true
	})
	return h, s
}

func tvSubmit(t *testing.T, h *testsql.Handler, stmt string, params ...sql.StatementParameterListItem) *sql.StatementResponse {
	t.Helper()
	// A non-"0s" wait timeout with no polls yields the terminal response.
	resp := h.Submit(t.Context(), stmt, "10s", params)
	require.NotNil(t, resp.Status)
	return resp
}

func tvSucceed(t *testing.T, h *testsql.Handler, stmt string, params ...sql.StatementParameterListItem) [][]string {
	t.Helper()
	resp := tvSubmit(t, h, stmt, params...)
	require.Equal(t, sql.StatementStateSucceeded, resp.Status.State, "statement failed: %v", resp.Status.Error)
	if resp.Result == nil {
		return nil
	}
	return resp.Result.DataArray
}

func tvFail(t *testing.T, h *testsql.Handler, stmt string) string {
	t.Helper()
	resp := tvSubmit(t, h, stmt)
	require.Equal(t, sql.StatementStateFailed, resp.Status.State)
	return resp.Status.Error.Message
}

func tvParams(catalog, schema, name string) []sql.StatementParameterListItem {
	return []sql.StatementParameterListItem{
		{
			Name:  "catalog",
			Value: catalog,
		},
		{
			Name:  "schema",
			Value: schema,
		},
		{
			Name:  "name",
			Value: name,
		},
	}
}

// tvLookup returns the table_type that information_schema reports, or "".
func tvLookup(t *testing.T, h *testsql.Handler, schema, name string) string {
	t.Helper()
	rows := tvSucceed(t, h, tvLookupSQL, tvParams("main", schema, name)...)
	if len(rows) == 0 {
		return ""
	}
	return rows[0][0]
}

func tvDescribe(t *testing.T, h *testsql.Handler, name string) describeView {
	t.Helper()
	rows := tvSucceed(t, h, "DESCRIBE TABLE EXTENDED "+name+" AS JSON")
	require.Len(t, rows, 1)
	var d describeView
	require.NoError(t, json.Unmarshal([]byte(rows[0][0]), &d))
	return d
}

func TestViewPatternsCompile(t *testing.T) {
	assert.NotNil(t, viewPatterns().create)
}

func TestRegularViewCreateAndDescribe(t *testing.T) {
	h, _ := newViewHandler()
	tvSucceed(t, h, tvCreate)

	d := tvDescribe(t, h, tvName)
	assert.Equal(t, tableTypeView, d.Type)
	assert.Equal(t, "It's orders", d.Comment)
	assert.Equal(t, "SELECT id, amount FROM orders", d.ViewText)
	assert.Equal(t, []describeColumn{
		{
			Name:    "id",
			Comment: "Order ID",
		},
		{
			Name: "amount",
		},
	}, d.Columns)
	assert.Equal(t, "TYPE EVOLUTION", d.SchemaMode)
	assert.Equal(t, map[string]string{"a": "1", "b": "x\ny"}, d.TableProperties)
	assert.Equal(t, viewDescribeCreatedBy, d.CreatedBy)
	assert.Equal(t, tableTypeView, tvLookup(t, h, "analytics", "orders_v"))

	assert.Contains(t, tvFail(t, h, tvCreate), "TABLE_OR_VIEW_ALREADY_EXISTS")
}

func TestRegularViewDefaultSchemaMode(t *testing.T) {
	h, _ := newViewHandler()
	tvSucceed(t, h, "CREATE VIEW "+tvName+" AS SELECT 1")
	d := tvDescribe(t, h, tvName)
	assert.Equal(t, defaultViewSchemaMode, d.SchemaMode)
	assert.Empty(t, d.Columns)
	assert.Empty(t, d.TableProperties)
}

// CREATE OR REPLACE VIEW keeps the creation metadata, and the comment when
// it sets none.
func TestRegularViewCreateOrReplaceKeepsCreationAndComment(t *testing.T) {
	h, s := newViewHandler()
	tvSucceed(t, h, tvCreate)
	before := s.views[viewKey{"main", "analytics", "orders_v"}]

	tvSucceed(t, h, tvReplace)
	after := s.views[viewKey{"main", "analytics", "orders_v"}]
	assert.Equal(t, before.createdTime, after.createdTime)
	assert.Equal(t, before.createdBy, after.createdBy)

	d := tvDescribe(t, h, tvName)
	assert.Equal(t, "SELECT 1", d.ViewText)
	assert.Equal(t, "It's orders", d.Comment)
	assert.Empty(t, d.Columns)
	assert.Equal(t, defaultViewSchemaMode, d.SchemaMode)
	assert.Empty(t, d.TableProperties)

	tvSucceed(t, h, "CREATE OR REPLACE VIEW "+tvName+" COMMENT 'New' AS SELECT 2")
	assert.Equal(t, "New", tvDescribe(t, h, tvName).Comment)
}

// The backend stores a query without the comments and semicolons around it.
func TestRegularViewStoresTrimmedQuery(t *testing.T) {
	h, _ := newViewHandler()
	tvSucceed(t, h, "CREATE VIEW "+tvName+" AS /* lead */ SELECT 'a;b' AS x; -- trail")
	assert.Equal(t, "SELECT 'a;b' AS x", tvDescribe(t, h, tvName).ViewText)

	assert.Contains(t, tvFail(t, h, "CREATE VIEW `main`.`analytics`.`empty` AS -- nothing"), "PARSE_SYNTAX_ERROR")
}

// ALTER VIEW ... AS replaces the query of an ordinary view and keeps its
// comment, schema binding, and properties.
func TestRegularViewAlter(t *testing.T) {
	h, _ := newViewHandler()
	tvSucceed(t, h, tvCreate)
	tvSucceed(t, h, "ALTER VIEW "+tvName+" AS SELECT 2; -- new")

	d := tvDescribe(t, h, tvName)
	assert.Equal(t, "SELECT 2", d.ViewText)
	assert.Equal(t, "It's orders", d.Comment)
	assert.Equal(t, "TYPE EVOLUTION", d.SchemaMode)
	assert.Equal(t, map[string]string{"a": "1", "b": "x\ny"}, d.TableProperties)
	assert.Empty(t, d.Columns)

	assert.Contains(t, tvFail(t, h, "ALTER VIEW "+tvName+" AS -- nothing"), "PARSE_SYNTAX_ERROR")
}

func TestViewComment(t *testing.T) {
	for _, stmt := range []string{"COMMENT ON TABLE ", "COMMENT ON VIEW "} {
		t.Run(stmt, func(t *testing.T) {
			h, _ := newViewHandler()
			tvSucceed(t, h, tvCreate)
			tvSucceed(t, h, stmt+tvName+" IS 'new'")
			assert.Equal(t, "new", tvDescribe(t, h, tvName).Comment)
			tvSucceed(t, h, stmt+tvName+" IS NULL")
			assert.Empty(t, tvDescribe(t, h, tvName).Comment)
			assert.Contains(t, tvFail(t, h, stmt+"`main`.`analytics`.`missing` IS NULL"), "TABLE_OR_VIEW_NOT_FOUND")
		})
	}
}

func TestColumnComment(t *testing.T) {
	tests := []struct {
		name   string
		create string
		view   string
		column string
		stmt   string
		want   string
	}{
		{
			name:   "regular set",
			create: tvCreate,
			view:   tvName,
			column: "amount",
			stmt:   "IS 'Amount'",
			want:   "Amount",
		},
		{
			name:   "regular null clears",
			create: tvCreate,
			view:   tvName,
			column: "id",
			stmt:   "IS NULL",
			want:   "",
		},
		{
			name:   "regular empty clears",
			create: tvCreate,
			view:   tvName,
			column: "id",
			stmt:   "IS ''",
			want:   "",
		},
		{
			name:   "metric view null keeps",
			create: "CREATE VIEW " + tvMVName + " WITH METRICS LANGUAGE YAML AS $$\nversion: \"1.1\"\nsource: t\nmeasures:\n  - name: total\n    expr: COUNT(1)\n    comment: Count\n$$",
			view:   tvMVName,
			column: "total",
			stmt:   "IS NULL",
			want:   "Count",
		},
		{
			name:   "metric view empty clears",
			create: "CREATE VIEW " + tvMVName + " WITH METRICS LANGUAGE YAML AS $$\nversion: \"1.1\"\nsource: t\nmeasures:\n  - name: total\n    expr: COUNT(1)\n    comment: Count\n$$",
			view:   tvMVName,
			column: "total",
			stmt:   "IS ''",
			want:   "",
		},
		{
			name:   "metric view set",
			create: tvMVCreate,
			view:   tvMVName,
			column: "TOTAL",
			stmt:   "IS 'Total'",
			want:   "Total",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			h, _ := newViewHandler()
			tvSucceed(t, h, tc.create)
			tvSucceed(t, h, "COMMENT ON COLUMN "+tc.view+".`"+tc.column+"` "+tc.stmt)
			var got string
			for _, c := range tvDescribe(t, h, tc.view).Columns {
				if strings.EqualFold(c.Name, tc.column) {
					got = c.Comment
				}
			}
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestColumnCommentUnknownColumn(t *testing.T) {
	h, _ := newViewHandler()
	tvSucceed(t, h, tvCreate)
	assert.Contains(t, tvFail(t, h, "COMMENT ON COLUMN "+tvName+".`nope` IS 'x'"), "UNRESOLVED_COLUMN")
}

func TestMetricViewCreateAndDescribe(t *testing.T) {
	h, _ := newViewHandler()
	tvSucceed(t, h, tvMVCreate)

	d := tvDescribe(t, h, tvMVName)
	assert.Equal(t, tableTypeMetricView, d.Type)
	assert.Equal(t, "Orders", d.Comment)
	assert.Equal(t, tvMVBody, d.ViewText)
	assert.Equal(t, []describeColumn{{Name: "total"}}, d.Columns)
	assert.Empty(t, d.SchemaMode)
	assert.Equal(t, tableTypeMetricView, tvLookup(t, h, "analytics", "orders_kpis"))
	assert.Contains(t, tvFail(t, h, tvMVCreate), "TABLE_OR_VIEW_ALREADY_EXISTS")
}

func TestMetricViewCreateWithHeader(t *testing.T) {
	h, _ := newViewHandler()
	tvSucceed(t, h, "CREATE VIEW "+tvMVName+" (`total` COMMENT 'Header') COMMENT 'View' WITH METRICS LANGUAGE YAML AS $$\n"+tvMVBody+"$$")
	d := tvDescribe(t, h, tvMVName)
	assert.Equal(t, "View", d.Comment)
	assert.Equal(t, []describeColumn{
		{
			Name:    "total",
			Comment: "Header",
		},
	}, d.Columns)
	assert.Contains(t, d.ViewText, "comment: View\n")
	assert.Contains(t, d.ViewText, "comment: Header\n")

	msg := tvFail(t, h, "CREATE VIEW `main`.`analytics`.`other` (`a`, `b`) WITH METRICS LANGUAGE YAML AS $$\n"+tvMVBody+"$$")
	assert.Contains(t, msg, "CREATE_VIEW_COLUMN_ARITY_MISMATCH")
}

func TestMetricViewDescribeNormalizes(t *testing.T) {
	h, _ := newViewHandler()
	body := "version: \"1.1\"\nsource: \"SELECT '\\u0024\\u0024' AS a\"\nfields:\n  - name: d\n    expr: d\nmeasures:\n  - name: m\n    expr: SUM(x)\n    window:\n      - order: d\n        range: current\n"
	tvSucceed(t, h, "CREATE VIEW "+tvMVName+" WITH METRICS LANGUAGE YAML AS $$\n"+body+"$$")
	text := tvDescribe(t, h, tvMVName).ViewText
	assert.Contains(t, text, "SELECT '$$' AS a")
	assert.Contains(t, text, "dimensions:\n")
	assert.NotContains(t, text, "fields:")
	assert.Contains(t, text, "semiadditive: last")
}

func TestMetricViewOldVersionIsVerbatim(t *testing.T) {
	h, _ := newViewHandler()
	body := "version: 0.1\nsource: t\nmeasures:\n    - name: total\n      expr: COUNT(1)\n"
	tvSucceed(t, h, "CREATE VIEW "+tvMVName+" WITH METRICS LANGUAGE YAML AS $$\n"+body+"$$")
	assert.Equal(t, body, tvDescribe(t, h, tvMVName).ViewText)

	msg := tvFail(t, h, "CREATE OR REPLACE VIEW "+tvMVName+" WITH METRICS LANGUAGE YAML AS $$\nversion: 1.0\ncomment: x\nsource: t\n$$")
	assert.Contains(t, msg, "comment requires version 1.1")
}

func TestMetricViewCreateRejectsInvalid(t *testing.T) {
	tests := []struct {
		name string
		stmt string
		want string
	}{
		{
			name: "missing version",
			stmt: "CREATE VIEW " + tvMVName + " WITH METRICS LANGUAGE YAML AS $$\nsource: t\n$$",
			want: "unsupported version",
		},
		{
			name: "null version",
			stmt: "CREATE VIEW " + tvMVName + " WITH METRICS LANGUAGE YAML AS $$\nversion: ~\nsource: t\n$$",
			want: "unsupported version",
		},
		{
			name: "cyclic alias",
			stmt: "CREATE VIEW " + tvMVName + " WITH METRICS LANGUAGE YAML AS $$\nversion: \"1.1\"\nloop: &l\n  - *l\n$$",
			want: "cyclic alias",
		},
		{
			name: "not a mapping",
			stmt: "CREATE VIEW " + tvMVName + " WITH METRICS LANGUAGE YAML AS $$\n- a\n$$",
			want: "expected a mapping",
		},
		{
			name: "not dollar quoted",
			stmt: "CREATE VIEW " + tvMVName + " WITH METRICS LANGUAGE YAML AS 'x'",
			want: "PARSE_SYNTAX_ERROR",
		},
		{
			name: "schema binding",
			stmt: "CREATE VIEW " + tvMVName + " WITH SCHEMA BINDING WITH METRICS LANGUAGE YAML AS $$\n" + tvMVBody + "$$",
			want: "PARSE_SYNTAX_ERROR",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			h, _ := newViewHandler()
			assert.Contains(t, tvFail(t, h, tc.stmt), tc.want)
		})
	}
}

// The fake accepts versions it does not know, so that tests can use them.
func TestMetricViewFutureVersion(t *testing.T) {
	h, _ := newViewHandler()
	tvSucceed(t, h, "CREATE VIEW "+tvMVName+" WITH METRICS LANGUAGE YAML AS $$\nversion: 9.9\nsource: t\nfuture_field: x\ncomment: C\n$$")
	d := tvDescribe(t, h, tvMVName)
	assert.Equal(t, "C", d.Comment)
	assert.Contains(t, d.ViewText, "future_field: x\n")
}

// Aliases in a definition are read as their targets, and a null comment is
// no comment.
func TestMetricViewAliases(t *testing.T) {
	h, _ := newViewHandler()
	body := "version: \"1.1\"\nsource: &src orders\ncomment: ~\n" +
		"future_measures: &ms\n  - name: total\n    expr: COUNT(1)\n    comment: &c Total\n" +
		"dimensions:\n  - name: *src\n    expr: o\n    comment: *c\n  - name: other\n    expr: x\n    comment: null\n" +
		"measures: *ms\n"
	tvSucceed(t, h, "CREATE VIEW "+tvMVName+" WITH METRICS LANGUAGE YAML AS $$\n"+body+"$$")
	d := tvDescribe(t, h, tvMVName)
	assert.Empty(t, d.Comment)
	assert.Equal(t, []describeColumn{
		{
			Name:    "orders",
			Comment: "Total",
		},
		{
			Name: "other",
		},
		{
			Name:    "total",
			Comment: "Total",
		},
	}, d.Columns)
	assert.NotContains(t, d.ViewText, "*")
	assert.NotContains(t, d.ViewText, "&")

	// A non-sequence column list has no columns.
	tvSucceed(t, h, "CREATE OR REPLACE VIEW "+tvMVName+" WITH METRICS LANGUAGE YAML AS $$\nversion: \"1.1\"\nsource: t\nmeasures: {total: COUNT(1)}\n$$")
	assert.Empty(t, tvDescribe(t, h, tvMVName).Columns)
}

func TestMetricViewAlterRetainsComments(t *testing.T) {
	h, _ := newViewHandler()
	body := "version: \"1.1\"\nsource: t\ncomment: View\nmeasures:\n  - name: a\n    expr: COUNT(1)\n    comment: A\n  - name: b\n    expr: COUNT(2)\n    comment: B\n"
	tvSucceed(t, h, "CREATE VIEW "+tvMVName+" WITH METRICS LANGUAGE YAML AS $$\n"+body+"$$")

	// The new body omits the view comment and a's comment, and clears b's.
	altered := "version: \"1.1\"\nsource: t2\nmeasures:\n  - name: a\n    expr: COUNT(1)\n  - name: b\n    expr: COUNT(2)\n    comment: \"\"\n  - name: c\n    expr: COUNT(3)\n"
	tvSucceed(t, h, "ALTER VIEW "+tvMVName+" AS $$\n"+altered+"$$")

	d := tvDescribe(t, h, tvMVName)
	assert.Equal(t, "View", d.Comment)
	assert.Equal(t, []describeColumn{
		{
			Name:    "a",
			Comment: "A",
		},
		{
			Name: "b",
		},
		{
			Name: "c",
		},
	}, d.Columns)
	assert.Contains(t, d.ViewText, "source: t2\n")

	tvSucceed(t, h, tvCreate)
	assert.Contains(t, tvFail(t, h, "ALTER VIEW "+tvName+" AS $$\n"+altered+"$$"), "EXPECT_METRIC_VIEW")
	assert.Contains(t, tvFail(t, h, "ALTER VIEW `main`.`analytics`.`missing` AS $$\n"+altered+"$$"), "TABLE_OR_VIEW_NOT_FOUND")
}

func TestViewRename(t *testing.T) {
	h, _ := newViewHandler()
	tvSucceed(t, h, tvCreate)
	tvSucceed(t, h, tvMVCreate)

	assert.Contains(t, tvFail(t, h, "ALTER VIEW "+tvName+" RENAME TO "+tvMVName), "TABLE_OR_VIEW_ALREADY_EXISTS")
	assert.Contains(t, tvFail(t, h, "ALTER VIEW "+tvName+" RENAME TO `main`.`other`.`x`"), "CANNOT_RENAME_ACROSS_SCHEMA")

	tvSucceed(t, h, "ALTER VIEW "+tvName+" RENAME TO `main`.`analytics`.`renamed`")
	assert.Empty(t, tvLookup(t, h, "analytics", "orders_v"))
	assert.Equal(t, tableTypeView, tvLookup(t, h, "analytics", "renamed"))
	assert.Equal(t, "It's orders", tvDescribe(t, h, "`main`.`analytics`.`renamed`").Comment)
}

func TestViewDrop(t *testing.T) {
	h, _ := newViewHandler()
	assert.Contains(t, tvFail(t, h, "DROP VIEW "+tvName), "TABLE_OR_VIEW_NOT_FOUND")
	tvSucceed(t, h, "DROP VIEW IF EXISTS "+tvName)

	tvSucceed(t, h, tvCreate)
	tvSucceed(t, h, tvMVCreate)
	tvSucceed(t, h, "DROP VIEW "+tvName)
	tvSucceed(t, h, "DROP VIEW IF EXISTS "+tvMVName)
	assert.Empty(t, tvLookup(t, h, "analytics", "orders_v"))
	assert.Empty(t, tvLookup(t, h, "analytics", "orders_kpis"))
}

func TestViewLookup(t *testing.T) {
	h, _ := newViewHandler()
	tvSucceed(t, h, tvCreate)

	rows := tvSucceed(t, h, tvLookupSQL, tvParams("main", "analytics", "orders_v")...)
	require.Len(t, rows, 1)
	assert.Equal(t, tableTypeView, rows[0][0])
	created := rows[0][1]
	_, err := time.Parse(viewCreatedLayout, created)
	assert.NoError(t, err)
	assert.Equal(t, TestUser.UserName, rows[0][2])

	// The comparisons are case-sensitive, and each catalog lists only its own
	// objects.
	assert.Empty(t, tvSucceed(t, h, tvLookupSQL, tvParams("main", "Analytics", "orders_v")...))
	other := strings.Replace(tvLookupSQL, "`main`", "`other`", 1)
	assert.Empty(t, tvSucceed(t, h, other, tvParams("main", "analytics", "orders_v")...))

	rows = tvSucceed(t, h, "SELECT created_by FROM `main`.information_schema.tables WHERE table_catalog = :catalog AND table_schema = :schema AND table_name = :name", tvParams("main", "analytics", "orders_v")...)
	assert.Equal(t, [][]string{{TestUser.UserName}}, rows)

	// The system catalog's information_schema lists every catalog's objects.
	system := strings.Replace(tvLookupSQL, "`main`", "system", 1)
	assert.Equal(t, [][]string{{tableTypeView, created, TestUser.UserName}}, tvSucceed(t, h, system, tvParams("main", "analytics", "orders_v")...))
	assert.Empty(t, tvSucceed(t, h, system, tvParams("other", "analytics", "orders_v")...))

	assert.Contains(t, tvFail(t, h, tvLookupSQL), "UNBOUND_SQL_PARAMETER")
	assert.Contains(t, tvFail(t, h, "SELECT owner FROM `main`.information_schema.tables WHERE table_catalog = :catalog AND table_schema = :schema AND table_name = :name"), "UNRESOLVED_COLUMN")
}

func TestViewMoveParent(t *testing.T) {
	h, s := newViewHandler()
	tvSucceed(t, h, tvCreate)
	tvSucceed(t, h, tvMVCreate)

	s.moveParent("main", "Analytics", "main", "Sales")
	assert.Empty(t, tvLookup(t, h, "analytics", "orders_v"))
	assert.Equal(t, tableTypeView, tvLookup(t, h, "sales", "orders_v"))
	assert.Equal(t, tableTypeMetricView, tvLookup(t, h, "sales", "orders_kpis"))

	s.moveParent("main", "", "other", "")
	assert.Empty(t, tvLookup(t, h, "sales", "orders_v"))
	_, ok := s.views[viewKey{"other", "sales", "orders_v"}]
	assert.True(t, ok)
	_, ok = s.views[viewKey{"other", "sales", "orders_kpis"}]
	assert.True(t, ok)
}

func TestUnquoteStringLiteral(t *testing.T) {
	assert.Empty(t, unquoteStringLiteral(""))
	assert.Equal(t, "it's a\\b\nc\rd\te", unquoteStringLiteral(`'it\'s a\\b\nc\rd\te'`))
	assert.Equal(t, "xq", unquoteStringLiteral(`'\x\q'`))
}

// viewWorkspace returns a workspace client for token on server, with a
// helper that runs a statement on it.
func viewWorkspace(t *testing.T, server *Server, token string) (*databricks.WorkspaceClient, func(stmt string, params ...sql.StatementParameterListItem) *sql.StatementResponse) {
	t.Helper()
	w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: token})
	require.NoError(t, err)
	return w, func(stmt string, params ...sql.StatementParameterListItem) *sql.StatementResponse {
		t.Helper()
		resp, err := w.StatementExecution.ExecuteStatement(t.Context(), sql.ExecuteStatementRequest{
			Statement:   stmt,
			WaitTimeout: "10s",
			Parameters:  params,
		})
		require.NoError(t, err)
		require.NotNil(t, resp.Status)
		return resp
	}
}

// succeeded returns the rows of a statement that must have succeeded.
func succeeded(t *testing.T, resp *sql.StatementResponse) [][]string {
	t.Helper()
	require.Equal(t, sql.StatementStateSucceeded, resp.Status.State, "statement failed: %v", resp.Status.Error)
	if resp.Result == nil {
		return nil
	}
	return resp.Result.DataArray
}

// The tables API reports a view that the SQL fake holds, as bundle deployment
// bind checks, and the default table info for any other name. Views move with
// a renamed schema or catalog.
func TestViewTablesAPI(t *testing.T) {
	server := New(t)
	AddDefaultHandlers(server)
	w, run := viewWorkspace(t, server, "testtoken")
	ctx := t.Context()

	succeeded(t, run("CREATE VIEW `main`.`s`.`v` AS SELECT 1"))
	succeeded(t, run("CREATE VIEW `main`.`s`.`mv` WITH METRICS LANGUAGE YAML AS $$\n"+tvMVBody+"$$"))

	info, err := w.Tables.Get(ctx, catalog.GetTableRequest{FullName: "main.s.V"})
	require.NoError(t, err)
	assert.Equal(t, "main.s.v", info.FullName)
	assert.Equal(t, catalog.TableTypeView, info.TableType)
	assert.Equal(t, TestUser.UserName, info.CreatedBy)
	assert.NotZero(t, info.CreatedAt)

	info, err = w.Tables.Get(ctx, catalog.GetTableRequest{FullName: "main.s.mv"})
	require.NoError(t, err)
	assert.Equal(t, catalog.TableTypeMetricView, info.TableType)
	assert.Equal(t, "Orders", info.Comment)

	info, err = w.Tables.Get(ctx, catalog.GetTableRequest{FullName: "main.s.t"})
	require.NoError(t, err)
	assert.Equal(t, "main.s.t", info.FullName)
	assert.Empty(t, info.TableType)

	_, err = w.Catalogs.Create(ctx, catalog.CreateCatalog{Name: "main"})
	require.NoError(t, err)
	_, err = w.Schemas.Create(ctx, catalog.CreateSchema{CatalogName: "main", Name: "s"})
	require.NoError(t, err)
	_, err = w.Schemas.Update(ctx, catalog.UpdateSchema{FullName: "main.s", NewName: "s2"})
	require.NoError(t, err)
	info, err = w.Tables.Get(ctx, catalog.GetTableRequest{FullName: "main.s2.v"})
	require.NoError(t, err)
	assert.Equal(t, catalog.TableTypeView, info.TableType)

	_, err = w.Catalogs.Update(ctx, catalog.UpdateCatalog{Name: "main", NewName: "main2"})
	require.NoError(t, err)
	info, err = w.Tables.Get(ctx, catalog.GetTableRequest{FullName: "main2.s2.mv"})
	require.NoError(t, err)
	assert.Equal(t, catalog.TableTypeMetricView, info.TableType)
}

// Each workspace has its own views, and a view records the user or service
// principal that created it.
func TestViewWorkspaceIsolation(t *testing.T) {
	server := New(t)
	AddDefaultHandlers(server)
	_, runA := viewWorkspace(t, server, "workspace-a")
	_, runB := viewWorkspace(t, server, "workspace-b")
	_, runSP := viewWorkspace(t, server, ServicePrincipalTokenPrefix+"workspace-a")

	succeeded(t, runA("CREATE VIEW "+tvName+" AS SELECT 1"))
	assert.Empty(t, succeeded(t, runB(tvLookupSQL, tvParams("main", "analytics", "orders_v")...)))
	assert.Equal(t, sql.StatementStateFailed, runB("DESCRIBE TABLE EXTENDED "+tvName+" AS JSON").Status.State)
	succeeded(t, runB("CREATE VIEW "+tvName+" AS SELECT 2"))

	// A service principal token of workspace A shares its views.
	succeeded(t, runSP("CREATE VIEW "+tvMVName+" WITH METRICS LANGUAGE YAML AS $$\n"+tvMVBody+"$$"))
	assert.Equal(t, [][]string{{tableTypeView, TestUser.UserName}}, succeeded(t, runA(
		"SELECT table_type, created_by FROM system.information_schema.tables WHERE table_catalog = :catalog AND table_schema = :schema AND table_name = :name",
		tvParams("main", "analytics", "orders_v")...)))
	assert.Equal(t, [][]string{{tableTypeMetricView, TestUserSP.UserName}}, succeeded(t, runA(
		"SELECT table_type, created_by FROM system.information_schema.tables WHERE table_catalog = :catalog AND table_schema = :schema AND table_name = :name",
		tvParams("main", "analytics", "orders_kpis")...)))
}

// Deleting a schema or catalog with force deletes its views, as Unity Catalog
// does.
func TestViewForcedParentDelete(t *testing.T) {
	server := New(t)
	AddDefaultHandlers(server)
	w, run := viewWorkspace(t, server, "testtoken")
	ctx := t.Context()

	_, err := w.Catalogs.Create(ctx, catalog.CreateCatalog{Name: "main"})
	require.NoError(t, err)
	for _, schema := range []string{"analytics", "other"} {
		_, err = w.Schemas.Create(ctx, catalog.CreateSchema{CatalogName: "main", Name: schema})
		require.NoError(t, err)
	}
	succeeded(t, run("CREATE VIEW "+tvName+" AS SELECT 1"))
	succeeded(t, run("CREATE VIEW `main`.`other`.`v` AS SELECT 1"))

	require.NoError(t, w.Schemas.Delete(ctx, catalog.DeleteSchemaRequest{FullName: "main.analytics", Force: true}))
	assert.Empty(t, succeeded(t, run(tvLookupSQL, tvParams("main", "analytics", "orders_v")...)))
	assert.Len(t, succeeded(t, run(tvLookupSQL, tvParams("main", "other", "v")...)), 1)

	require.NoError(t, w.Catalogs.Delete(ctx, catalog.DeleteCatalogRequest{Name: "main", Force: true}))
	assert.Empty(t, succeeded(t, run(tvLookupSQL, tvParams("main", "other", "v")...)))
}

// A metric view takes TBLPROPERTIES after the language clause, and DESCRIBE
// reports them next to the properties the backend sets.
func TestMetricViewCreateWithProperties(t *testing.T) {
	h, _ := newViewHandler()
	tvSucceed(t, h, "CREATE VIEW "+tvMVName+" COMMENT 'View' WITH METRICS LANGUAGE YAML TBLPROPERTIES ('team' = 'sales', 'flag' = '') AS $$\n"+tvMVBody+"$$")
	d := tvDescribe(t, h, tvMVName)
	assert.Equal(t, "View", d.Comment)
	assert.Equal(t, map[string]string{
		"flag":                     "",
		"metric_view.from.name":    "samples.tpch.orders",
		"metric_view.from.type":    "asset",
		"metric_view.json_version": "1",
		"team":                     "sales",
	}, d.TableProperties)

	msg := tvFail(t, h, "CREATE VIEW `main`.`analytics`.`other` TBLPROPERTIES ('a' = 'b') WITH METRICS LANGUAGE YAML AS $$\n"+tvMVBody+"$$")
	assert.Contains(t, msg, "PARSE_SYNTAX_ERROR")
}

func TestMetricViewDescribeSystemProperties(t *testing.T) {
	h, _ := newViewHandler()
	tvSucceed(t, h, "CREATE VIEW "+tvMVName+" WITH METRICS LANGUAGE YAML AS $$\nversion: \"1.1\"\nsource: SELECT * FROM t\n$$")
	assert.Equal(t, map[string]string{
		"metric_view.from.name":    "SELECT * FROM t",
		"metric_view.from.type":    "sql",
		"metric_view.json_version": "1",
	}, tvDescribe(t, h, tvMVName).TableProperties)
}

// A regular view takes TBLPROPERTIES only before AS, without a language
// clause.
func TestRegularViewRejectsTrailingProperties(t *testing.T) {
	h, _ := newViewHandler()
	msg := tvFail(t, h, "CREATE VIEW "+tvName+" TBLPROPERTIES ('a' = 'b') TBLPROPERTIES ('c' = 'd') AS SELECT 1")
	assert.Contains(t, msg, "PARSE_SYNTAX_ERROR")
}

// SET and UNSET TBLPROPERTIES change the properties of either view type in
// place, and ALTER VIEW ... AS and RENAME TO keep them.
func TestViewSetAndUnsetProperties(t *testing.T) {
	tests := []struct {
		name   string
		create string
		alter  string
		system map[string]string
	}{
		{
			name:   "view",
			create: "CREATE VIEW " + tvName + " TBLPROPERTIES ('oob' = 'kept') AS SELECT 1",
			alter:  "ALTER VIEW " + tvName + " AS SELECT 2",
			system: map[string]string{},
		},
		{
			name:   "metric view",
			create: "CREATE VIEW " + tvName + " WITH METRICS LANGUAGE YAML TBLPROPERTIES ('oob' = 'kept') AS $$\n" + tvMVBody + "$$",
			alter:  "ALTER VIEW " + tvName + " AS $$\nversion: \"1.1\"\nsource: samples.tpch.orders\n" + tvMeasures + "$$",
			system: map[string]string{
				"metric_view.from.name":    "samples.tpch.orders",
				"metric_view.from.type":    "asset",
				"metric_view.json_version": "1",
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			h, _ := newViewHandler()
			tvSucceed(t, h, tc.create)
			want := func(props map[string]string) map[string]string {
				out := maps.Clone(tc.system)
				maps.Copy(out, props)
				return out
			}

			tvSucceed(t, h, "ALTER VIEW "+tvName+" SET TBLPROPERTIES ('team' = 'it\\'s sales', 'flag' = '')")
			assert.Equal(t, want(map[string]string{
				"oob":  "kept",
				"team": "it's sales",
				"flag": "",
			}), tvDescribe(t, h, tvName).TableProperties)

			// The backend does not reject reserved keys.
			tvSucceed(t, h, "ALTER VIEW "+tvName+" SET TBLPROPERTIES ('metric_view.custom' = 'x')")
			tvSucceed(t, h, "ALTER VIEW "+tvName+" UNSET TBLPROPERTIES IF EXISTS ('metric_view.custom', 'flag', 'missing')")
			assert.Equal(t, want(map[string]string{
				"oob":  "kept",
				"team": "it's sales",
			}), tvDescribe(t, h, tvName).TableProperties)

			// Without IF EXISTS, a missing key fails and removes nothing.
			msg := tvFail(t, h, "ALTER VIEW "+tvName+" UNSET TBLPROPERTIES ('team', 'missing')")
			assert.Contains(t, msg, "UNSET_NONEXISTENT_PROPERTIES")
			tvSucceed(t, h, "ALTER VIEW "+tvName+" UNSET TBLPROPERTIES ('oob')")
			assert.Equal(t, want(map[string]string{
				"team": "it's sales",
			}), tvDescribe(t, h, tvName).TableProperties)

			tvSucceed(t, h, tc.alter)
			tvSucceed(t, h, "ALTER VIEW "+tvName+" RENAME TO `main`.`analytics`.`renamed`")
			assert.Equal(t, want(map[string]string{
				"team": "it's sales",
			}), tvDescribe(t, h, "`main`.`analytics`.`renamed`").TableProperties)

			assert.Contains(t, tvFail(t, h, "ALTER VIEW "+tvName+" SET TBLPROPERTIES ('a' = 'b')"), "TABLE_OR_VIEW_NOT_FOUND")
			assert.Contains(t, tvFail(t, h, "ALTER VIEW "+tvName+" UNSET TBLPROPERTIES IF EXISTS ('a')"), "TABLE_OR_VIEW_NOT_FOUND")
		})
	}
}
