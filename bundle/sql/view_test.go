package sql

import (
	"context"
	"testing"
	"time"

	"github.com/databricks/cli/libs/testserver"
	"github.com/databricks/cli/libs/testserver/testsql"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/apierr"
	dbsql "github.com/databricks/databricks-sdk-go/service/sql"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// recordingAPI records the requests it submits.
type recordingAPI struct {
	dbsql.StatementExecutionInterface
	requests []dbsql.ExecuteStatementRequest
}

func (r *recordingAPI) ExecuteStatement(ctx context.Context, req dbsql.ExecuteStatementRequest) (*dbsql.StatementResponse, error) {
	r.requests = append(r.requests, req)
	return r.StatementExecutionInterface.ExecuteStatement(ctx, req)
}

// statements returns the statements submitted since the last call.
func (r *recordingAPI) statements() []string {
	var out []string
	for _, req := range r.requests {
		out = append(out, req.Statement)
	}
	r.requests = nil
	return out
}

// newTestAPI returns a statement execution client for a testserver with the
// default handlers. The view handlers are fallbacks, so the returned server's
// HandleSQL overrides them.
func newTestAPI(t *testing.T) (*recordingAPI, *testserver.Server) {
	t.Helper()
	server := testserver.New(t)
	testserver.AddDefaultHandlers(server)
	w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "token"})
	require.NoError(t, err)
	return &recordingAPI{StatementExecutionInterface: w.StatementExecution}, server
}

const testLookup = "SELECT table_type, created, created_by FROM system.information_schema.tables" +
	" WHERE table_catalog = :catalog AND table_schema = :schema AND table_name = :name"

func TestQuoteFullName(t *testing.T) {
	assert.Equal(t, "`main`.`sales`.`orders`", quoteFullName("main", "sales", "orders"))
	assert.Equal(t, "`ca``t`.`it's`.`a.b`", quoteFullName("ca`t", "it's", "a.b"))
}

func TestQuoteStringLiteral(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "plain",
			in:   "orders",
			want: `'orders'`,
		},
		{
			name: "empty",
			in:   "",
			want: `''`,
		},
		{
			name: "single quote",
			in:   "it's",
			want: `'it\'s'`,
		},
		{
			name: "backslash",
			in:   `a\b`,
			want: `'a\\b'`,
		},
		{
			name: "backslash before quote",
			in:   `\'`,
			want: `'\\\''`,
		},
		{
			name: "line breaks",
			in:   "a\nb\r\nc",
			want: `'a\nb\r\nc'`,
		},
		{
			name: "double quote and dollar",
			in:   `"$$"`,
			want: `'"$$"'`,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, quoteStringLiteral(tc.in))
		})
	}
}

func TestColumnList(t *testing.T) {
	assert.Empty(t, columnList(nil))
	assert.Equal(t, " (`id` COMMENT 'Order\\'s ID', `a``b`)", columnList([]Column{
		{
			Name:    "id",
			Comment: "Order's ID",
		},
		{
			Name: "a`b",
		},
	}))
}

func TestReadMissing(t *testing.T) {
	ctx := t.Context()
	api, _ := newTestAPI(t)
	_, err := Read(ctx, api, "wh", "main", "sales", "missing", TableTypeView)
	assert.ErrorIs(t, err, apierr.ErrNotFound)
	assert.Equal(t, []string{testLookup}, api.statements())
}

// The system catalog's information_schema reports no rows for an object in a
// catalog that does not exist, rather than failing.
func TestReadMissingCatalog(t *testing.T) {
	ctx := t.Context()
	api, _ := newTestAPI(t)
	_, err := Read(ctx, api, "wh", "missing", "sales", "v", TableTypeView)
	assert.ErrorIs(t, err, apierr.ErrNotFound)
	err = Drop(ctx, api, "wh", "missing", "sales", "v", TableTypeView)
	assert.ErrorIs(t, err, apierr.ErrNotFound)
	assert.Equal(t, []string{testLookup, testLookup}, api.statements())
}

func TestReadLowercasesLookupParameters(t *testing.T) {
	ctx := t.Context()
	api, _ := newTestAPI(t)
	_, err := Read(ctx, api, "wh", "Main", "SALES", "Orders", TableTypeView)
	assert.ErrorIs(t, err, apierr.ErrNotFound)
	require.Len(t, api.requests, 1)
	assert.Equal(t, []dbsql.StatementParameterListItem{
		{
			Name:  "catalog",
			Value: "main",
		},
		{
			Name:  "schema",
			Value: "sales",
		},
		{
			Name:  "name",
			Value: "orders",
		},
	}, api.requests[0].Parameters)
}

func TestReadTypeMismatch(t *testing.T) {
	ctx := t.Context()
	api, _ := newTestAPI(t)
	require.NoError(t, CreateRegularView(ctx, api, "wh", "main", "sales", "v", RegularViewSpec{Query: "SELECT 1"}))

	_, err := Read(ctx, api, "wh", "main", "sales", "v", TableTypeMetricView)
	assert.EqualError(t, err, "`main`.`sales`.`v` exists as \"VIEW\", expected \"METRIC_VIEW\"")
}

// Another session can replace the object between the lookup and DESCRIBE.
func TestReadDescribeTypeMismatch(t *testing.T) {
	ctx := t.Context()
	api, server := newTestAPI(t)
	server.HandleSQL(testLookup, func(testsql.Request) testsql.Result {
		return testsql.Result{Columns: []string{"table_type", "created", "created_by"}, Rows: [][]string{{"VIEW", "", ""}}}
	})
	server.HandleSQL("DESCRIBE TABLE EXTENDED `main`.`sales`.`v` AS JSON", func(testsql.Request) testsql.Result {
		return testsql.Result{Columns: []string{"json_metadata"}, Rows: [][]string{{`{"type":"METRIC_VIEW"}`}}}
	})
	_, err := Read(ctx, api, "wh", "main", "sales", "v", TableTypeView)
	assert.EqualError(t, err, "`main`.`sales`.`v` exists as \"METRIC_VIEW\", expected \"VIEW\"")
}

// Another session can drop the view, or its schema or catalog, between the
// lookup and DESCRIBE.
func TestReadDroppedDuringDescribe(t *testing.T) {
	tests := []struct {
		name     string
		sqlState string
		message  string
	}{
		{
			name:     "view",
			sqlState: "42P01",
			message:  "[TABLE_OR_VIEW_NOT_FOUND] The table or view `main`.`sales`.`v` cannot be found.",
		},
		{
			name:     "schema",
			sqlState: "42704",
			message:  "[SCHEMA_NOT_FOUND] The schema `main`.`sales` cannot be found.",
		},
		{
			name:     "catalog",
			sqlState: "42P08",
			message:  "[CATALOG_NOT_FOUND] The catalog `main` cannot be found.",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			api, server := newTestAPI(t)
			server.HandleSQL(testLookup, func(testsql.Request) testsql.Result {
				return testsql.Result{Columns: []string{"table_type", "created", "created_by"}, Rows: [][]string{{"VIEW", "", ""}}}
			})
			server.HandleSQL("DESCRIBE TABLE EXTENDED `main`.`sales`.`v` AS JSON", func(testsql.Request) testsql.Result {
				return testsql.Result{Error: &testsql.Error{SQLState: tc.sqlState, Message: tc.message}}
			})
			_, err := Read(ctx, api, "wh", "main", "sales", "v", TableTypeView)
			assert.ErrorIs(t, err, apierr.ErrNotFound)
		})
	}
}

// Other DESCRIBE failures are returned as they are.
func TestReadDescribeFailure(t *testing.T) {
	ctx := t.Context()
	api, server := newTestAPI(t)
	server.HandleSQL(testLookup, func(testsql.Request) testsql.Result {
		return testsql.Result{Columns: []string{"table_type", "created", "created_by"}, Rows: [][]string{{"VIEW", "", ""}}}
	})
	server.HandleSQL("DESCRIBE TABLE EXTENDED `main`.`sales`.`v` AS JSON", func(testsql.Request) testsql.Result {
		return testsql.Result{Error: &testsql.Error{SQLState: "42501", Message: "[INSUFFICIENT_PERMISSIONS] Insufficient privileges."}}
	})
	_, err := Read(ctx, api, "wh", "main", "sales", "v", TableTypeView)
	assert.ErrorContains(t, err, "INSUFFICIENT_PERMISSIONS")
	assert.NotErrorIs(t, err, apierr.ErrNotFound)
}

func TestReadInvalidDescribeOutput(t *testing.T) {
	ctx := t.Context()
	api, server := newTestAPI(t)
	server.HandleSQL(testLookup, func(testsql.Request) testsql.Result {
		return testsql.Result{Columns: []string{"table_type", "created", "created_by"}, Rows: [][]string{{"VIEW", "", ""}}}
	})
	server.HandleSQL("DESCRIBE TABLE EXTENDED `main`.`sales`.`v` AS JSON", func(testsql.Request) testsql.Result {
		return testsql.Result{Columns: []string{"json_metadata"}, Rows: [][]string{{"not json"}}}
	})
	_, err := Read(ctx, api, "wh", "main", "sales", "v", TableTypeView)
	assert.ErrorContains(t, err, "parse DESCRIBE output of `main`.`sales`.`v`")
}

func TestReadShortLookupRow(t *testing.T) {
	ctx := t.Context()
	api, server := newTestAPI(t)
	server.HandleSQL(testLookup, func(testsql.Request) testsql.Result {
		return testsql.Result{Columns: []string{"table_type"}, Rows: [][]string{{"VIEW"}}}
	})
	_, err := Read(ctx, api, "wh", "main", "sales", "v", TableTypeView)
	assert.EqualError(t, err, "information_schema.tables returned 1 columns for `main`.`sales`.`v`, expected 3")
}

// The creation metadata comes from information_schema, which names the Unity
// Catalog principal, rather than from DESCRIBE, which names the engine.
func TestReadTakesCreationFromInformationSchema(t *testing.T) {
	ctx := t.Context()
	api, _ := newTestAPI(t)
	require.NoError(t, CreateRegularView(ctx, api, "wh", "main", "sales", "v", RegularViewSpec{Query: "SELECT 1"}))

	d, err := Read(ctx, api, "wh", "main", "sales", "v", TableTypeView)
	require.NoError(t, err)
	assert.Equal(t, testserver.TestUser.UserName, d.CreatedBy)
	_, err = time.Parse("2006-01-02T15:04:05.000Z", d.CreatedTime)
	assert.NoError(t, err)
}

func TestRename(t *testing.T) {
	ctx := t.Context()
	api, _ := newTestAPI(t)
	require.NoError(t, CreateRegularView(ctx, api, "wh", "main", "sales", "a", RegularViewSpec{Query: "SELECT 1"}))
	require.NoError(t, CreateRegularView(ctx, api, "wh", "main", "sales", "b", RegularViewSpec{Query: "SELECT 2"}))
	api.statements()

	require.NoError(t, Rename(ctx, api, "wh", "main", "sales", "a", "c"))
	assert.Equal(t, []string{"ALTER VIEW `main`.`sales`.`a` RENAME TO `main`.`sales`.`c`"}, api.statements())
	_, err := Read(ctx, api, "wh", "main", "sales", "a", TableTypeView)
	assert.ErrorIs(t, err, apierr.ErrNotFound)
	d, err := Read(ctx, api, "wh", "main", "sales", "c", TableTypeView)
	require.NoError(t, err)
	assert.Equal(t, "SELECT 1", d.ViewText)

	err = Rename(ctx, api, "wh", "main", "sales", "c", "b")
	assert.ErrorContains(t, err, "TABLE_OR_VIEW_ALREADY_EXISTS")
}

func TestDrop(t *testing.T) {
	ctx := t.Context()
	api, _ := newTestAPI(t)
	require.NoError(t, CreateRegularView(ctx, api, "wh", "main", "sales", "v", RegularViewSpec{Query: "SELECT 1"}))
	api.statements()

	err := Drop(ctx, api, "wh", "main", "sales", "v", TableTypeMetricView)
	assert.EqualError(t, err, "refusing to drop `main`.`sales`.`v`: exists as \"VIEW\", expected \"METRIC_VIEW\"")
	assert.Equal(t, []string{testLookup}, api.statements())

	require.NoError(t, Drop(ctx, api, "wh", "main", "sales", "v", TableTypeView))
	assert.Equal(t, []string{testLookup, "DROP VIEW `main`.`sales`.`v`"}, api.statements())

	// A missing view is reported without issuing DROP VIEW.
	err = Drop(ctx, api, "wh", "main", "sales", "v", TableTypeView)
	assert.ErrorIs(t, err, apierr.ErrNotFound)
	assert.Equal(t, []string{testLookup}, api.statements())
}

// Another session can drop the view between the lookup and DROP VIEW.
func TestDropConcurrentDelete(t *testing.T) {
	ctx := t.Context()
	api, server := newTestAPI(t)
	server.HandleSQL(testLookup, func(testsql.Request) testsql.Result {
		return testsql.Result{Columns: []string{"table_type", "created", "created_by"}, Rows: [][]string{{"VIEW", "", ""}}}
	})
	server.HandleSQL("DROP VIEW `main`.`sales`.`v`", func(testsql.Request) testsql.Result {
		return testsql.Result{Error: &testsql.Error{
			SQLState: "42P01",
			Message:  "[TABLE_OR_VIEW_NOT_FOUND] The table or view `main`.`sales`.`v` cannot be found.",
		}}
	})
	err := Drop(ctx, api, "wh", "main", "sales", "v", TableTypeView)
	assert.ErrorIs(t, err, apierr.ErrNotFound)
}

func TestSetViewComment(t *testing.T) {
	ctx := t.Context()
	api, _ := newTestAPI(t)
	require.NoError(t, CreateRegularView(ctx, api, "wh", "main", "sales", "v", RegularViewSpec{Query: "SELECT 1"}))
	api.statements()

	require.NoError(t, SetViewComment(ctx, api, "wh", "main", "sales", "v", "it's new"))
	require.NoError(t, SetViewComment(ctx, api, "wh", "main", "sales", "v", ""))
	assert.Equal(t, []string{
		"COMMENT ON TABLE `main`.`sales`.`v` IS 'it\\'s new'",
		"COMMENT ON TABLE `main`.`sales`.`v` IS NULL",
	}, api.statements())

	d, err := Read(ctx, api, "wh", "main", "sales", "v", TableTypeView)
	require.NoError(t, err)
	assert.Empty(t, d.Comment)
}

func TestSetColumnComment(t *testing.T) {
	tests := []struct {
		name         string
		comment      string
		isMetricView bool
		want         string
	}{
		{
			name:    "set",
			comment: "Order ID",
			want:    "COMMENT ON COLUMN `main`.`sales`.`v`.`id` IS 'Order ID'",
		},
		{
			name: "clear on view",
			want: "COMMENT ON COLUMN `main`.`sales`.`v`.`id` IS NULL",
		},
		{
			name:         "clear on metric view",
			isMetricView: true,
			want:         "COMMENT ON COLUMN `main`.`sales`.`v`.`id` IS ''",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			api, server := newTestAPI(t)
			server.HandleSQL(tc.want, func(testsql.Request) testsql.Result { return testsql.Result{} })
			require.NoError(t, SetColumnComment(ctx, api, "wh", "main", "sales", "v", "id", tc.comment, tc.isMetricView))
			assert.Equal(t, []string{tc.want}, api.statements())
		})
	}
}

func TestIsSystemProperty(t *testing.T) {
	tests := []struct {
		key  string
		want bool
	}{
		{
			key:  "metric_view.from.name",
			want: true,
		},
		{
			key:  "Metric_View.custom",
			want: true,
		},
		{
			key:  "view.query.out.col.0",
			want: true,
		},
		{
			key:  "spark.sql.ansi.enabled",
			want: true,
		},
		{
			key:  "spark.internal.materialized_view.last_update.end_time",
			want: true,
		},
		{
			key:  "spark.internalx",
			want: false,
		},
		{
			key:  "comment",
			want: true,
		},
		{
			key:  "OWNER",
			want: true,
		},
		{
			key:  "transient_lastDdlTime",
			want: true,
		},
		{
			key:  "team",
			want: false,
		},
		{
			key:  "metric_view",
			want: false,
		},
		{
			key:  "comments",
			want: false,
		},
		{
			key:  "my.view.flag",
			want: false,
		},
	}
	for _, tc := range tests {
		t.Run(tc.key, func(t *testing.T) {
			assert.Equal(t, tc.want, IsSystemProperty(tc.key))
		})
	}
}

func TestValidateProperties(t *testing.T) {
	tests := []struct {
		name    string
		props   map[string]string
		wantErr string
	}{
		{
			name: "none",
		},
		{
			name: "user keys",
			props: map[string]string{
				"team":  "sales",
				"flag":  "",
				"a.b.c": "x",
			},
		},
		{
			name: "empty key",
			props: map[string]string{
				"": "x",
			},
			wantErr: "table property key must not be empty",
		},
		{
			name: "metric view key",
			props: map[string]string{
				"team":               "sales",
				"metric_view.custom": "x",
			},
			wantErr: `table property "metric_view.custom" is reserved`,
		},
		{
			name: "view key in another case",
			props: map[string]string{
				"View.Foo": "x",
			},
			wantErr: `table property "View.Foo" is reserved`,
		},
		{
			name: "comment",
			props: map[string]string{
				"comment": "x",
			},
			wantErr: `table property "comment" is reserved`,
		},
		{
			name: "owner",
			props: map[string]string{
				"owner": "x",
			},
			wantErr: `table property "owner" is reserved`,
		},
		{
			name: "first in sorted order",
			props: map[string]string{
				"spark.sql.x": "x",
				"owner":       "x",
			},
			wantErr: `table property "owner" is reserved`,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateProperties(tc.props)
			if tc.wantErr == "" {
				assert.NoError(t, err)
				return
			}
			assert.ErrorContains(t, err, tc.wantErr)
		})
	}
}

func TestFormatProperties(t *testing.T) {
	assert.Equal(t, "('a' = 'it\\'s', 'b' = '', 'z' = 'x\\ny')", formatProperties(map[string]string{
		"z": "x\ny",
		"a": "it's",
		"b": "",
	}))
}

// SET and UNSET TBLPROPERTIES change the properties of either view type in
// place, without touching the other properties or the definition.
func TestSetAndUnsetViewProperties(t *testing.T) {
	tests := []struct {
		name      string
		tableType string
		create    func(ctx context.Context, api dbsql.StatementExecutionInterface) error
	}{
		{
			name:      "view",
			tableType: TableTypeView,
			create: func(ctx context.Context, api dbsql.StatementExecutionInterface) error {
				return CreateRegularView(ctx, api, "wh", "main", "sales", "v", RegularViewSpec{
					Properties: map[string]string{
						"oob": "kept",
					},
					Query: "SELECT 1",
				})
			},
		},
		{
			name:      "metric view",
			tableType: TableTypeMetricView,
			create: func(ctx context.Context, api dbsql.StatementExecutionInterface) error {
				return CreateMetricView(ctx, api, "wh", "main", "sales", "v", MetricViewSpec{
					Properties: map[string]string{
						"oob": "kept",
					},
					Spec: "version: \"1.1\"\nsource: orders\n",
				})
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			api, _ := newTestAPI(t)
			require.NoError(t, tc.create(ctx, api))
			d, err := Read(ctx, api, "wh", "main", "sales", "v", tc.tableType)
			require.NoError(t, err)
			text := d.ViewText
			api.statements()

			require.NoError(t, SetViewProperties(ctx, api, "wh", "main", "sales", "v", map[string]string{
				"team": "it's sales",
				"flag": "",
			}))
			require.NoError(t, UnsetViewProperties(ctx, api, "wh", "main", "sales", "v", []string{"gone", "flag", "gone"}))
			assert.Equal(t, []string{
				"ALTER VIEW `main`.`sales`.`v` SET TBLPROPERTIES ('flag' = '', 'team' = 'it\\'s sales')",
				"ALTER VIEW `main`.`sales`.`v` UNSET TBLPROPERTIES IF EXISTS ('flag', 'gone')",
			}, api.statements())

			d, err = Read(ctx, api, "wh", "main", "sales", "v", tc.tableType)
			require.NoError(t, err)
			assert.Equal(t, text, d.ViewText)
			assert.Equal(t, "kept", d.TableProperties["oob"])
			assert.Equal(t, "it's sales", d.TableProperties["team"])
			assert.NotContains(t, d.TableProperties, "flag")
		})
	}
}

func TestSetAndUnsetViewPropertiesNoOp(t *testing.T) {
	ctx := t.Context()
	api, _ := newTestAPI(t)
	require.NoError(t, SetViewProperties(ctx, api, "wh", "main", "sales", "v", nil))
	require.NoError(t, SetViewProperties(ctx, api, "wh", "main", "sales", "v", map[string]string{}))
	require.NoError(t, UnsetViewProperties(ctx, api, "wh", "main", "sales", "v", nil))
	assert.Empty(t, api.requests)
}

func TestSetAndUnsetViewPropertiesRejectReservedKeys(t *testing.T) {
	ctx := t.Context()
	api, _ := newTestAPI(t)
	err := SetViewProperties(ctx, api, "wh", "main", "sales", "v", map[string]string{
		"metric_view.custom": "x",
	})
	assert.ErrorContains(t, err, `table property "metric_view.custom" is reserved`)
	err = UnsetViewProperties(ctx, api, "wh", "main", "sales", "v", []string{"team", "Comment"})
	assert.ErrorContains(t, err, `table property "Comment" is reserved`)
	err = UnsetViewProperties(ctx, api, "wh", "main", "sales", "v", []string{""})
	assert.EqualError(t, err, "table property key must not be empty")
	assert.Empty(t, api.requests)
}
