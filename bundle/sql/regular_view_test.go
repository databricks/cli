package sql

import (
	"testing"

	"github.com/databricks/cli/libs/sqlexec/sqltext"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRegularViewStatement(t *testing.T) {
	tests := []struct {
		name    string
		spec    RegularViewSpec
		want    string
		wantErr string
	}{
		{
			name: "query only",
			spec: RegularViewSpec{
				Query: "  SELECT * FROM orders\n",
			},
			want: "CREATE VIEW `main`.`sales`.`v` AS SELECT * FROM orders",
		},
		{
			name: "full header",
			spec: RegularViewSpec{
				Comment: "It's orders",
				Columns: []Column{
					{
						Name:    "id",
						Comment: "Order ID",
					},
					{
						Name: "amount",
					},
				},
				SchemaBinding: "type_evolution",
				Properties: map[string]string{
					"z": "last",
					"a": "it's first",
				},
				Query: "SELECT id, amount FROM orders",
			},
			want: "CREATE VIEW `main`.`sales`.`v` (`id` COMMENT 'Order ID', `amount`) COMMENT 'It\\'s orders'" +
				" WITH SCHEMA TYPE EVOLUTION TBLPROPERTIES ('a' = 'it\\'s first', 'z' = 'last') AS SELECT id, amount FROM orders",
		},
		{
			name: "binding",
			spec: RegularViewSpec{
				SchemaBinding: "binding",
				Query:         "SELECT 1",
			},
			want: "CREATE VIEW `main`.`sales`.`v` WITH SCHEMA BINDING AS SELECT 1",
		},
		{
			name: "unknown schema binding",
			spec: RegularViewSpec{
				SchemaBinding: "loose",
				Query:         "SELECT 1",
			},
			wantErr: `unknown schema binding "loose", expected one of BINDING, COMPENSATION, EVOLUTION, TYPE EVOLUTION`,
		},
		{
			name: "surrounding comments and semicolon",
			spec: RegularViewSpec{
				Query: "/* lead */ SELECT 'a;b' AS x; -- trail\n",
			},
			want: "CREATE VIEW `main`.`sales`.`v` AS SELECT 'a;b' AS x",
		},
		{
			name: "empty query",
			spec: RegularViewSpec{
				Query: " \n",
			},
			wantErr: "view query must not be empty",
		},
		{
			name: "only a semicolon",
			spec: RegularViewSpec{
				Query: ";",
			},
			wantErr: "view query must not be empty",
		},
		{
			name: "only a comment",
			spec: RegularViewSpec{
				Query: "-- comment only",
			},
			wantErr: "view query must not be empty",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := regularViewStatement("CREATE VIEW ", "main", "sales", "v", tc.spec)
			if tc.wantErr != "" {
				assert.EqualError(t, err, tc.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestNormalizeSchemaBinding(t *testing.T) {
	tests := []struct {
		in   string
		want string
	}{
		{
			in:   "",
			want: "",
		},
		{
			in:   "binding",
			want: "BINDING",
		},
		{
			in:   "Compensation",
			want: "COMPENSATION",
		},
		{
			in:   "evolution",
			want: "EVOLUTION",
		},
		{
			in:   "TYPE_EVOLUTION",
			want: "TYPE EVOLUTION",
		},
		{
			in:   " type   evolution ",
			want: "TYPE EVOLUTION",
		},
	}
	for _, tc := range tests {
		t.Run(tc.in, func(t *testing.T) {
			assert.Equal(t, tc.want, NormalizeSchemaBinding(tc.in))
		})
	}
}

func TestRegularViewLifecycle(t *testing.T) {
	ctx := t.Context()
	api, _ := newTestAPI(t)
	spec := RegularViewSpec{
		Comment: "Orders",
		Columns: []Column{
			{
				Name:    "id",
				Comment: "Order ID",
			},
		},
		SchemaBinding: "EVOLUTION",
		Properties: map[string]string{
			"team": "analytics",
		},
		Query: "SELECT id FROM orders; -- all orders\n",
	}
	require.NoError(t, CreateRegularView(ctx, api, "wh", "main", "sales", "v", spec))
	require.Len(t, api.requests, 1)
	// The query resolves unqualified names next to the view.
	assert.Equal(t, "main", api.requests[0].Catalog)
	assert.Equal(t, "sales", api.requests[0].Schema)
	api.statements()

	d, err := Read(ctx, api, "wh", "main", "sales", "v", TableTypeView)
	require.NoError(t, err)
	assert.Equal(t, TableTypeView, d.Type)
	assert.Equal(t, "SELECT id FROM orders", d.ViewText)
	assert.Equal(t, sqltext.TrimQuery(spec.Query), sqltext.TrimQuery(d.ViewText))
	assert.Equal(t, "Orders", d.Comment)
	assert.Equal(t, spec.Columns, d.Columns)
	assert.Equal(t, "EVOLUTION", d.SchemaMode)
	assert.Equal(t, spec.Properties, d.TableProperties)

	// CREATE VIEW never replaces an existing view.
	err = CreateRegularView(ctx, api, "wh", "main", "sales", "v", spec)
	assert.ErrorContains(t, err, "TABLE_OR_VIEW_ALREADY_EXISTS")
	api.statements()

	// CREATE OR REPLACE VIEW keeps a comment that it omits, so it is
	// cleared explicitly.
	updated := RegularViewSpec{
		Query: "SELECT id, amount FROM orders",
	}
	require.NoError(t, UpdateRegularView(ctx, api, "wh", "main", "sales", "v", updated, UpdateRegularViewOptions{
		ClearComment: true,
	}))
	assert.Equal(t, []string{
		"CREATE OR REPLACE VIEW `main`.`sales`.`v` AS SELECT id, amount FROM orders",
		"COMMENT ON TABLE `main`.`sales`.`v` IS NULL",
	}, api.statements())

	d, err = Read(ctx, api, "wh", "main", "sales", "v", TableTypeView)
	require.NoError(t, err)
	assert.Equal(t, "SELECT id, amount FROM orders", d.ViewText)
	assert.Empty(t, d.Comment)
	assert.Empty(t, d.Columns)
	assert.Equal(t, "COMPENSATION", d.SchemaMode)
	assert.Empty(t, d.TableProperties)
	api.statements()

	// Without ClearComment, or with a comment, no separate COMMENT ON runs.
	require.NoError(t, UpdateRegularView(ctx, api, "wh", "main", "sales", "v", updated, UpdateRegularViewOptions{}))
	updated.Comment = "New"
	require.NoError(t, UpdateRegularView(ctx, api, "wh", "main", "sales", "v", updated, UpdateRegularViewOptions{
		ClearComment: true,
	}))
	assert.Equal(t, []string{
		"CREATE OR REPLACE VIEW `main`.`sales`.`v` AS SELECT id, amount FROM orders",
		"CREATE OR REPLACE VIEW `main`.`sales`.`v` COMMENT 'New' AS SELECT id, amount FROM orders",
	}, api.statements())
}

// A query-only update replaces the query with ALTER VIEW ... AS, which keeps
// the view's comment, schema binding, and properties.
func TestUpdateRegularViewQueryOnly(t *testing.T) {
	ctx := t.Context()
	api, _ := newTestAPI(t)
	spec := RegularViewSpec{
		Comment:       "Orders",
		SchemaBinding: "BINDING",
		Properties: map[string]string{
			"team": "analytics",
		},
		Query: "SELECT 1",
	}
	require.NoError(t, CreateRegularView(ctx, api, "wh", "main", "sales", "v", spec))
	api.statements()

	require.NoError(t, UpdateRegularView(ctx, api, "wh", "main", "sales", "v", RegularViewSpec{Query: "SELECT 2; -- new"}, UpdateRegularViewOptions{
		QueryOnly: true,
	}))
	assert.Equal(t, []string{"ALTER VIEW `main`.`sales`.`v` AS SELECT 2"}, api.statements())

	d, err := Read(ctx, api, "wh", "main", "sales", "v", TableTypeView)
	require.NoError(t, err)
	assert.Equal(t, "SELECT 2", d.ViewText)
	assert.Equal(t, "Orders", d.Comment)
	assert.Equal(t, "BINDING", d.SchemaMode)
	assert.Equal(t, spec.Properties, d.TableProperties)
	api.statements()

	// ALTER VIEW keeps the comment, so a removed comment is cleared.
	require.NoError(t, UpdateRegularView(ctx, api, "wh", "main", "sales", "v", RegularViewSpec{Query: "SELECT 3"}, UpdateRegularViewOptions{
		QueryOnly:    true,
		ClearComment: true,
	}))
	assert.Equal(t, []string{
		"ALTER VIEW `main`.`sales`.`v` AS SELECT 3",
		"COMMENT ON TABLE `main`.`sales`.`v` IS NULL",
	}, api.statements())
	d, err = Read(ctx, api, "wh", "main", "sales", "v", TableTypeView)
	require.NoError(t, err)
	assert.Empty(t, d.Comment)
	assert.Equal(t, "BINDING", d.SchemaMode)
}

func TestUpdateRegularViewRejectsInvalidSpec(t *testing.T) {
	tests := []struct {
		name    string
		spec    RegularViewSpec
		opts    UpdateRegularViewOptions
		wantErr string
	}{
		{
			name:    "empty query",
			wantErr: "view query must not be empty",
		},
		{
			name: "query-only empty query",
			spec: RegularViewSpec{
				Query: "-- nothing",
			},
			opts: UpdateRegularViewOptions{
				QueryOnly: true,
			},
			wantErr: "view query must not be empty",
		},
		{
			name: "query-only comment",
			spec: RegularViewSpec{
				Comment: "New",
				Query:   "SELECT 1",
			},
			opts: UpdateRegularViewOptions{
				QueryOnly: true,
			},
			wantErr: "a query-only view update cannot set a comment; use SetViewComment",
		},
		{
			name: "query-only schema binding",
			spec: RegularViewSpec{
				SchemaBinding: "BINDING",
				Query:         "SELECT 1",
			},
			opts: UpdateRegularViewOptions{
				QueryOnly: true,
			},
			wantErr: "a query-only view update cannot set schema_binding",
		},
		{
			name: "query-only properties",
			spec: RegularViewSpec{
				Properties: map[string]string{"team": "sales"},
				Query:      "SELECT 1",
			},
			opts: UpdateRegularViewOptions{
				QueryOnly: true,
			},
			wantErr: "a query-only view update cannot set table properties; use SetViewProperties and UnsetViewProperties",
		},
		{
			name: "query-only columns",
			spec: RegularViewSpec{
				Columns: []Column{
					{
						Name: "id",
					},
				},
				Query: "SELECT 1 AS id",
			},
			opts: UpdateRegularViewOptions{
				QueryOnly: true,
			},
			wantErr: "a query-only view update cannot declare columns",
		},
		{
			name: "reserved property",
			spec: RegularViewSpec{
				Properties: map[string]string{
					"view.foo": "x",
				},
				Query: "SELECT 1",
			},
			wantErr: `table property "view.foo" is reserved: the keys comment, owner, and transient_lastDdlTime, and keys starting with metric_view., view., spark.sql., or spark.internal., are managed by Databricks`,
		},
		{
			name: "empty property key",
			spec: RegularViewSpec{
				Properties: map[string]string{
					"": "x",
				},
				Query: "SELECT 1",
			},
			wantErr: "table property key must not be empty",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			api, _ := newTestAPI(t)
			err := UpdateRegularView(ctx, api, "wh", "main", "sales", "v", tc.spec, tc.opts)
			assert.EqualError(t, err, tc.wantErr)
			assert.Empty(t, api.requests)
		})
	}
}

func TestCreateRegularViewRejectsReservedProperties(t *testing.T) {
	ctx := t.Context()
	api, _ := newTestAPI(t)
	err := CreateRegularView(ctx, api, "wh", "main", "sales", "v", RegularViewSpec{
		Properties: map[string]string{
			"transient_lastDdlTime": "1",
		},
		Query: "SELECT 1",
	})
	assert.ErrorContains(t, err, `table property "transient_lastDdlTime" is reserved`)
	assert.Empty(t, api.requests)
}

// ALTER VIEW ... AS and RENAME TO keep the properties of a view.
func TestRegularViewKeepsPropertiesOnAlterAndRename(t *testing.T) {
	ctx := t.Context()
	api, _ := newTestAPI(t)
	props := map[string]string{
		"team": "sales",
	}
	require.NoError(t, CreateRegularView(ctx, api, "wh", "main", "sales", "v", RegularViewSpec{
		Properties: props,
		Query:      "SELECT 1",
	}))
	require.NoError(t, UpdateRegularView(ctx, api, "wh", "main", "sales", "v", RegularViewSpec{
		Query: "SELECT 2",
	}, UpdateRegularViewOptions{
		QueryOnly: true,
	}))
	require.NoError(t, Rename(ctx, api, "wh", "main", "sales", "v", "renamed"))

	d, err := Read(ctx, api, "wh", "main", "sales", "renamed", TableTypeView)
	require.NoError(t, err)
	assert.Equal(t, "SELECT 2", d.ViewText)
	assert.Equal(t, props, d.TableProperties)
}
