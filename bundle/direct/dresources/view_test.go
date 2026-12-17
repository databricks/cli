package dresources

import (
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/databricks/cli/bundle/deployplan"
	bundlesql "github.com/databricks/cli/bundle/sql"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/cli/libs/testserver"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// recordStatements records the SQL statements that the test server receives
// once armed, apart from the lookups that read a view.
func recordStatements(server *testserver.Server) (arm func(), statements func() []string) {
	var mu sync.Mutex
	var armed bool
	var recorded []string
	server.RequestCallback = func(r *testserver.Request) {
		if !strings.HasPrefix(r.URL.Path, sqlStatementsPath) || r.Method != http.MethodPost {
			return
		}
		var payload struct {
			Statement string `json:"statement"`
		}
		if json.Unmarshal(r.Body, &payload) != nil {
			return
		}
		if strings.HasPrefix(payload.Statement, "SELECT ") || strings.HasPrefix(payload.Statement, "DESCRIBE ") {
			return
		}
		mu.Lock()
		defer mu.Unlock()
		if armed {
			recorded = append(recorded, payload.Statement)
		}
	}
	arm = func() {
		mu.Lock()
		defer mu.Unlock()
		armed = true
	}
	statements = func() []string {
		mu.Lock()
		defer mu.Unlock()
		return recorded
	}
	return arm, statements
}

func changes(paths ...string) deployplan.Changes {
	c := deployplan.Changes{}
	for _, p := range paths {
		c[p] = &deployplan.ChangeDesc{Action: deployplan.Update}
	}
	return c
}

func TestResourceViewUpdateStatements(t *testing.T) {
	base := ViewState{
		CatalogName: "main",
		SchemaName:  "default",
		Name:        "v",
		WarehouseId: testserver.TestDefaultWarehouseId,
		Comment:     "old",
		Query:       "SELECT 1",
	}
	tests := []struct {
		name       string
		update     func(s *ViewState)
		changes    deployplan.Changes
		remote     *ViewRemote
		statements []string
	}{
		{
			name:    "warehouse_id only emits no SQL",
			update:  func(s *ViewState) { s.WarehouseId = "other-warehouse" },
			changes: changes("warehouse_id"),
		},
		{
			name:    "comment only",
			update:  func(s *ViewState) { s.Comment = "new" },
			changes: changes("comment"),
			statements: []string{
				"COMMENT ON TABLE `main`.`default`.`v` IS 'new'",
			},
		},
		{
			name:    "query only",
			update:  func(s *ViewState) { s.Query = "SELECT 2" },
			changes: changes("query"),
			statements: []string{
				"ALTER VIEW `main`.`default`.`v` AS SELECT 2",
			},
		},
		{
			name: "query with a cleared comment",
			update: func(s *ViewState) {
				s.Query = "SELECT 2"
				s.Comment = ""
			},
			changes: changes("query", "comment"),
			statements: []string{
				"ALTER VIEW `main`.`default`.`v` AS SELECT 2",
				"COMMENT ON TABLE `main`.`default`.`v` IS NULL",
			},
		},
		{
			name: "query with a new comment",
			update: func(s *ViewState) {
				s.Query = "SELECT 2"
				s.Comment = "new"
			},
			changes: changes("query", "comment"),
			statements: []string{
				"ALTER VIEW `main`.`default`.`v` AS SELECT 2",
				"COMMENT ON TABLE `main`.`default`.`v` IS 'new'",
			},
		},
		{
			name:    "schema binding",
			update:  func(s *ViewState) { s.SchemaBinding = "binding" },
			changes: changes("schema_binding"),
			statements: []string{
				"CREATE OR REPLACE VIEW `main`.`default`.`v` COMMENT 'old' WITH SCHEMA BINDING AS SELECT 1",
			},
		},
		{
			name:    "query of a view with columns",
			update:  func(s *ViewState) { s.Columns = []bundlesql.Column{{Name: "x"}}; s.Query = "SELECT 2 AS x" },
			changes: changes("query"),
			statements: []string{
				"CREATE OR REPLACE VIEW `main`.`default`.`v` (`x`) COMMENT 'old' AS SELECT 2 AS x",
			},
		},
		{
			name: "query, comment, and properties are changed in place",
			update: func(s *ViewState) {
				s.Query = "SELECT 2"
				s.Comment = "new"
				s.Properties = map[string]string{
					"team": "sales",
				}
			},
			changes: deployplan.Changes{
				"query": {
					Action: deployplan.Update,
					Old:    "SELECT 1",
					New:    "SELECT 2",
					Remote: "SELECT 1",
				},
				"comment": {
					Action: deployplan.Update,
					Old:    "old",
					New:    "new",
					Remote: "old",
				},
				"properties['team']": {
					Action: deployplan.Update,
					New:    "sales",
				},
				"properties['gone']": {
					Action: deployplan.Update,
					Old:    "x",
					Remote: "x",
				},
			},
			remote: &ViewRemote{
				Comment: "old",
				Properties: map[string]string{
					"gone":     "x",
					"oob_prop": "must_survive",
				},
				Query: "SELECT 1",
			},
			statements: []string{
				"ALTER VIEW `main`.`default`.`v` AS SELECT 2",
				"COMMENT ON TABLE `main`.`default`.`v` IS 'new'",
				"ALTER VIEW `main`.`default`.`v` SET TBLPROPERTIES ('team' = 'sales')",
				"ALTER VIEW `main`.`default`.`v` UNSET TBLPROPERTIES IF EXISTS ('gone')",
			},
		},
		{
			name: "properties of a view with columns are changed in place",
			update: func(s *ViewState) {
				s.Columns = []bundlesql.Column{
					{
						Name: "x",
					},
				}
				s.Properties = map[string]string{
					"team": "sales",
				}
			},
			changes: deployplan.Changes{
				"properties['team']": {
					Action: deployplan.Update,
					New:    "sales",
				},
			},
			remote: &ViewRemote{
				Comment: "old",
				Columns: []bundlesql.Column{
					{
						Name: "x",
					},
				},
				Query: "SELECT 1",
			},
			statements: []string{
				"ALTER VIEW `main`.`default`.`v` SET TBLPROPERTIES ('team' = 'sales')",
			},
		},
		{
			name: "without the remote state, every declared property is set",
			update: func(s *ViewState) {
				s.Properties = map[string]string{
					"team": "sales",
					"flag": "",
				}
			},
			changes: changes("properties"),
			statements: []string{
				"ALTER VIEW `main`.`default`.`v` SET TBLPROPERTIES ('flag' = '', 'team' = 'sales')",
			},
		},
		{
			name:   "unmanaged properties survive a replace of a view that declares none",
			update: func(s *ViewState) { s.SchemaBinding = "TYPE EVOLUTION" },
			changes: deployplan.Changes{
				"schema_binding": {
					Action: deployplan.Update,
					New:    "TYPE EVOLUTION",
					Remote: "COMPENSATION",
				},
				"properties": {
					Action: deployplan.Skip,
					Reason: deployplan.ReasonUnmanaged,
					Remote: map[string]string{"oob_prop2": "survive_alt"},
				},
			},
			remote: &ViewRemote{
				Comment: "old",
				Properties: map[string]string{
					"oob_prop2":             "survive_alt",
					"transient_lastDdlTime": "1",
					"view.query.out.col.0":  "1",
					"spark.sql.ansi.mode":   "true",
				},
				Query: "SELECT 1",
			},
			statements: []string{
				"CREATE OR REPLACE VIEW `main`.`default`.`v` COMMENT 'old' WITH SCHEMA TYPE EVOLUTION TBLPROPERTIES ('oob_prop2' = 'survive_alt') AS SELECT 1",
			},
		},
		{
			name:   "unmanaged property survives a change of a declared one",
			update: func(s *ViewState) { s.Properties = map[string]string{"team": "sales"} },
			changes: deployplan.Changes{
				"properties['team']": {
					Action: deployplan.Update,
					Old:    "analytics",
					New:    "sales",
					Remote: "analytics",
				},
				"properties['oob_prop']": {
					Action: deployplan.Skip,
					Reason: deployplan.ReasonUnmanaged,
					Remote: "must_survive",
				},
			},
			remote: &ViewRemote{
				Comment: "old",
				Properties: map[string]string{
					"team":     "analytics",
					"oob_prop": "must_survive",
				},
				Query: "SELECT 1",
			},
			statements: []string{
				"ALTER VIEW `main`.`default`.`v` SET TBLPROPERTIES ('team' = 'sales')",
			},
		},
		{
			name:   "removed property goes and an unmanaged one survives",
			update: func(s *ViewState) {},
			changes: deployplan.Changes{
				"properties['team']": {
					Action: deployplan.Update,
					Old:    "analytics",
					Remote: "analytics",
				},
				"properties['oob_prop']": {
					Action: deployplan.Skip,
					Reason: deployplan.ReasonUnmanaged,
					Remote: "must_survive",
				},
			},
			remote: &ViewRemote{
				Comment: "old",
				Properties: map[string]string{
					"team":     "analytics",
					"oob_prop": "must_survive",
				},
				Query: "SELECT 1",
			},
			statements: []string{
				"ALTER VIEW `main`.`default`.`v` UNSET TBLPROPERTIES IF EXISTS ('team')",
			},
		},
		{
			name:   "removed properties block goes and an unmanaged property survives",
			update: func(s *ViewState) {},
			changes: deployplan.Changes{
				"properties": {
					Action: deployplan.Update,
					Old:    map[string]string{"team": "analytics"},
					Remote: map[string]string{
						"team":     "analytics",
						"oob_prop": "must_survive",
					},
				},
			},
			remote: &ViewRemote{
				Comment: "old",
				Properties: map[string]string{
					"team":     "analytics",
					"oob_prop": "must_survive",
				},
				Query: "SELECT 1",
			},
			statements: []string{
				"ALTER VIEW `main`.`default`.`v` UNSET TBLPROPERTIES IF EXISTS ('team')",
			},
		},
		{
			name:   "removed properties block from a saved plan",
			update: func(s *ViewState) {},
			changes: deployplan.Changes{
				"properties": {
					Action: deployplan.Update,
					Old:    map[string]any{"team": "analytics"},
				},
			},
			remote: &ViewRemote{
				Comment: "old",
				Properties: map[string]string{
					"team": "analytics",
				},
				Query: "SELECT 1",
			},
			statements: []string{
				"ALTER VIEW `main`.`default`.`v` UNSET TBLPROPERTIES IF EXISTS ('team')",
			},
		},
		{
			name: "removed property of a view whose columns change",
			update: func(s *ViewState) {
				s.Columns = []bundlesql.Column{
					{
						Name: "x",
					},
				}
				s.Query = "SELECT 1 AS x"
			},
			changes: deployplan.Changes{
				"columns": {
					Action: deployplan.Update,
					New: []bundlesql.Column{
						{
							Name: "x",
						},
					},
				},
				"properties['team']": {
					Action: deployplan.Update,
					Old:    "analytics",
					Remote: "analytics",
				},
			},
			remote: &ViewRemote{
				Comment: "old",
				Properties: map[string]string{
					"team":     "analytics",
					"oob_prop": "must_survive",
				},
				Query: "SELECT 1 AS x",
			},
			statements: []string{
				"CREATE OR REPLACE VIEW `main`.`default`.`v` (`x`) COMMENT 'old' TBLPROPERTIES ('oob_prop' = 'must_survive') AS SELECT 1 AS x",
			},
		},
		{
			name:    "unmanaged properties are kept by a query-only update",
			update:  func(s *ViewState) { s.Query = "SELECT 2" },
			changes: changes("query"),
			remote: &ViewRemote{
				Comment: "old",
				Properties: map[string]string{
					"oob_prop": "must_survive",
				},
				Query: "SELECT 1",
			},
			statements: []string{
				"ALTER VIEW `main`.`default`.`v` AS SELECT 2",
			},
		},
		{
			name: "removed column comment of a column that stays",
			update: func(s *ViewState) {
				s.Columns = []bundlesql.Column{
					{
						Name: "id",
					},
					{
						Name:    "name",
						Comment: "The name",
					},
				}
				s.Query = "SELECT 1 AS id, 'a' AS name"
			},
			changes: deployplan.Changes{
				"columns[0].comment": {
					Action: deployplan.Update,
					Old:    "The ID",
					Remote: "The ID",
				},
			},
			remote: &ViewRemote{
				Comment: "old",
				Columns: []bundlesql.Column{
					{
						Name:    "ID",
						Comment: "The ID",
					},
					{
						Name:    "name",
						Comment: "The name",
					},
				},
				Query: "SELECT 1 AS id, 'a' AS name",
			},
			statements: []string{
				"CREATE OR REPLACE VIEW `main`.`default`.`v` (`id`, `name` COMMENT 'The name') COMMENT 'old' AS SELECT 1 AS id, 'a' AS name",
				"COMMENT ON COLUMN `main`.`default`.`v`.`id` IS NULL",
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server, client := setupTestServerClient(t)
			arm, statements := recordStatements(server)
			ctx := t.Context()
			r := (*ResourceView)(nil).New(client)

			state := base
			id, _, err := r.DoCreate(ctx, &state)
			require.NoError(t, err)

			tc.update(&state)
			arm()
			_, err = r.DoUpdate(ctx, id, &state, &PlanEntry{Changes: tc.changes, RemoteState: tc.remote})
			require.NoError(t, err)
			assert.Equal(t, tc.statements, statements())
		})
	}
}

func TestResourceViewRename(t *testing.T) {
	server, client := setupTestServerClient(t)
	arm, statements := recordStatements(server)
	ctx := t.Context()
	r := (*ResourceView)(nil).New(client)

	state := ViewState{
		CatalogName: "main",
		SchemaName:  "default",
		Name:        "v",
		WarehouseId: testserver.TestDefaultWarehouseId,
		Query:       "SELECT 1",
	}
	id, _, err := r.DoCreate(ctx, &state)
	require.NoError(t, err)

	state.Name = "w"
	state.Query = "SELECT 2"
	arm()
	newID, _, err := r.DoUpdateWithID(ctx, id, &state, &PlanEntry{Changes: changes("name", "query")})
	require.NoError(t, err)
	assert.Equal(t, "main.default.w", newID)
	assert.Equal(t, []string{
		"ALTER VIEW `main`.`default`.`v` AS SELECT 2",
		"ALTER VIEW `main`.`default`.`v` RENAME TO `main`.`default`.`w`",
	}, statements())

	remote, err := r.DoReadWithState(ctx, newID, &state, nil)
	require.NoError(t, err)
	assert.Equal(t, "SELECT 2", remote.Query)
}

func TestResourceViewRenameNamespace(t *testing.T) {
	tests := []struct {
		name       string
		created    string
		id         string
		changes    deployplan.Changes
		newID      string
		statements []string
	}{
		{
			name:    "bound view in another schema than the config",
			created: "prod",
			id:      "main.prod.v",
			changes: changes("name"),
			newID:   "main.prod.w",
			statements: []string{
				"ALTER VIEW `main`.`prod`.`v` RENAME TO `main`.`prod`.`w`",
			},
		},
		{
			name:    "view that follows its renamed schema",
			created: "dev",
			id:      "main.prod.v",
			changes: deployplan.Changes{
				"name": {
					Action:    deployplan.Update,
					ChangesID: true,
				},
				"schema_name": {
					Action:    deployplan.Update,
					ChangesID: true,
					Reason:    deployplan.ReasonParentRenamed,
				},
			},
			newID: "main.dev.w",
			statements: []string{
				"ALTER VIEW `main`.`dev`.`v` RENAME TO `main`.`dev`.`w`",
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server, client := setupTestServerClient(t)
			arm, statements := recordStatements(server)
			ctx := t.Context()

			views := (*ResourceView)(nil).New(client)
			_, _, err := views.DoCreate(ctx, &ViewState{
				CatalogName: "main",
				SchemaName:  tc.created,
				Name:        "v",
				WarehouseId: testserver.TestDefaultWarehouseId,
				Query:       "SELECT 1",
			})
			require.NoError(t, err)
			metricViews := (*ResourceMetricView)(nil).New(client)
			_, _, err = metricViews.DoCreate(ctx, &MetricViewState{
				CatalogName: "main",
				SchemaName:  tc.created,
				Name:        "m",
				WarehouseId: testserver.TestDefaultWarehouseId,
				Spec:        "version: 1.1\nsource: main.default.orders\n",
			})
			require.NoError(t, err)

			arm()
			newID, _, err := views.DoUpdateWithID(ctx, tc.id, &ViewState{
				CatalogName: "main",
				SchemaName:  "dev",
				Name:        "w",
				WarehouseId: testserver.TestDefaultWarehouseId,
				Query:       "SELECT 1",
			}, &PlanEntry{Changes: tc.changes})
			require.NoError(t, err)
			assert.Equal(t, tc.newID, newID)
			assert.Equal(t, tc.statements, statements())

			metricID := strings.TrimSuffix(tc.id, ".v") + ".m"
			newMetricID, _, err := metricViews.DoUpdateWithID(ctx, metricID, &MetricViewState{
				CatalogName: "main",
				SchemaName:  "dev",
				Name:        "n",
				WarehouseId: testserver.TestDefaultWarehouseId,
				Spec:        "version: 1.1\nsource: main.default.orders\n",
			}, &PlanEntry{Changes: tc.changes})
			require.NoError(t, err)
			assert.Equal(t, strings.TrimSuffix(tc.newID, ".w")+".n", newMetricID)
		})
	}
}

func TestResourceMetricViewUpdateStatements(t *testing.T) {
	const spec = "version: 1.1\nsource: main.default.orders\nmeasures:\n  - name: total\n    expr: SUM(x)\n    comment: Total\n"
	oob := map[string]string{
		"oob_prop": "must_survive",
		"team":     "analytics",
	}
	tests := []struct {
		name       string
		comment    string
		properties map[string]string
		spec       string
		changes    deployplan.Changes
		statements []string
	}{
		{
			name:    "comment only",
			comment: "new",
			spec:    spec,
			changes: changes("comment"),
			statements: []string{
				"COMMENT ON TABLE `main`.`default`.`m` IS 'new'",
			},
		},
		{
			name:    "properties only",
			comment: "old",
			properties: map[string]string{
				"team": "sales",
				"new":  "",
			},
			spec: spec,
			changes: deployplan.Changes{
				"properties['team']": {
					Action: deployplan.Update,
					Old:    "analytics",
					New:    "sales",
					Remote: "analytics",
				},
				"properties['new']": {
					Action: deployplan.Update,
					New:    "",
				},
			},
			statements: []string{
				"ALTER VIEW `main`.`default`.`m` SET TBLPROPERTIES ('new' = '', 'team' = 'sales')",
			},
		},
		{
			name:    "comment and a removed property",
			comment: "new",
			spec:    spec,
			changes: deployplan.Changes{
				"comment": {
					Action: deployplan.Update,
					Old:    "old",
					New:    "new",
					Remote: "old",
				},
				"properties['team']": {
					Action: deployplan.Update,
					Old:    "analytics",
					Remote: "analytics",
				},
			},
			statements: []string{
				"COMMENT ON TABLE `main`.`default`.`m` IS 'new'",
				"ALTER VIEW `main`.`default`.`m` UNSET TBLPROPERTIES IF EXISTS ('team')",
			},
		},
		{
			name:    "removed properties block",
			comment: "old",
			spec:    spec,
			changes: deployplan.Changes{
				"properties": {
					Action: deployplan.Update,
					Old: map[string]any{
						"team": "analytics",
					},
					Remote: oob,
				},
			},
			statements: []string{
				"ALTER VIEW `main`.`default`.`m` UNSET TBLPROPERTIES IF EXISTS ('team')",
			},
		},
		{
			name:    "definition and properties",
			comment: "old",
			properties: map[string]string{
				"team": "sales",
			},
			spec:    "version: 1.1\nsource: main.default.orders\nmeasures:\n  - name: total\n    expr: SUM(y)\n    comment: Total\n",
			changes: changes("spec", "properties['team']"),
			statements: []string{
				"ALTER VIEW `main`.`default`.`m` AS $$\nversion: 1.1\nsource: main.default.orders\nmeasures:\n  - name: total\n    expr: SUM(y)\n    comment: Total\n$$",
				"ALTER VIEW `main`.`default`.`m` SET TBLPROPERTIES ('team' = 'sales')",
			},
		},
		{
			name:    "definition that drops a column comment",
			comment: "old",
			spec:    "version: 1.1\nsource: main.default.orders\nmeasures:\n  - name: total\n    expr: SUM(x)\n",
			changes: changes("spec"),
			statements: []string{
				"ALTER VIEW `main`.`default`.`m` AS $$\nversion: 1.1\nsource: main.default.orders\nmeasures:\n  - name: total\n    expr: SUM(x)\n    comment: \"\"\n$$",
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server, client := setupTestServerClient(t)
			arm, statements := recordStatements(server)
			ctx := t.Context()
			r := (*ResourceMetricView)(nil).New(client)

			state := MetricViewState{
				CatalogName: "main",
				SchemaName:  "default",
				Name:        "m",
				WarehouseId: testserver.TestDefaultWarehouseId,
				Comment:     "old",
				Properties:  oob,
				Spec:        spec,
			}
			id, _, err := r.DoCreate(ctx, &state)
			require.NoError(t, err)
			remote, err := r.DoReadWithState(ctx, id, &state, nil)
			require.NoError(t, err)
			// The backend's own properties are not part of the remote state.
			require.Equal(t, oob, remote.Properties)

			state.Comment = tc.comment
			state.Properties = tc.properties
			state.Spec = tc.spec
			arm()
			_, err = r.DoUpdate(ctx, id, &state, &PlanEntry{Changes: tc.changes, RemoteState: remote})
			require.NoError(t, err)
			assert.Equal(t, tc.statements, statements())
		})
	}
}

func TestResourceViewOverrideChangeDesc(t *testing.T) {
	tests := []struct {
		name   string
		path   string
		change ChangeDesc
		action deployplan.ActionType
		reason string
	}{
		{
			name: "name changes only in case",
			path: "name",
			change: ChangeDesc{
				Action:    deployplan.Update,
				ChangesID: true,
				Old:       "Orders",
				New:       "orders",
			},
			action: deployplan.Skip,
			reason: reasonViewNameCase,
		},
		{
			name: "query differs only around the query",
			path: "query",
			change: ChangeDesc{
				Action: deployplan.Update,
				Old:    "SELECT 1",
				New:    "-- recent\nSELECT 1;\n",
				Remote: "SELECT 1",
			},
			action: deployplan.Skip,
			reason: reasonViewNormalizedSQL,
		},
		{
			name: "query changes",
			path: "query",
			change: ChangeDesc{
				Action: deployplan.Update,
				Old:    "SELECT 1",
				New:    "SELECT 2",
				Remote: "SELECT 1",
			},
			action: deployplan.Update,
		},
		{
			name: "default schema binding",
			path: "schema_binding",
			change: ChangeDesc{
				Action: deployplan.Update,
				Remote: "COMPENSATION",
			},
			action: deployplan.Skip,
			reason: reasonViewDefaultBinding,
		},
		{
			name: "schema binding in another spelling",
			path: "schema_binding",
			change: ChangeDesc{
				Action: deployplan.Update,
				New:    "type_evolution",
				Remote: "TYPE EVOLUTION",
			},
			action: deployplan.Skip,
			reason: reasonViewNormalizedSQL,
		},
		{
			name: "removed schema binding",
			path: "schema_binding",
			change: ChangeDesc{
				Action: deployplan.Update,
				Old:    "BINDING",
				Remote: "BINDING",
			},
			action: deployplan.Update,
		},
		{
			name: "inferred columns",
			path: "columns",
			change: ChangeDesc{
				Action: deployplan.Update,
				Remote: []bundlesql.Column{{Name: "id"}},
			},
			action: deployplan.Skip,
			reason: deployplan.ReasonUnmanaged,
		},
		{
			name: "removed columns",
			path: "columns",
			change: ChangeDesc{
				Action: deployplan.Update,
				Old:    []bundlesql.Column{{Name: "id"}},
				Remote: []bundlesql.Column{{Name: "id"}},
			},
			action: deployplan.Update,
		},
		{
			name: "column name in another case",
			path: "columns[0].name",
			change: ChangeDesc{
				Action: deployplan.Update,
				Old:    "ID",
				New:    "ID",
				Remote: "id",
			},
			action: deployplan.Skip,
			reason: reasonViewNameCase,
		},
		{
			name: "column comment changes",
			path: "columns[0].comment",
			change: ChangeDesc{
				Action: deployplan.Update,
				Old:    "a",
				New:    "a",
				Remote: "b",
			},
			action: deployplan.Update,
		},
		{
			name: "remote comment of a declared column",
			path: "columns[0].comment",
			change: ChangeDesc{
				Action: deployplan.Update,
				Remote: "drift",
			},
			action: deployplan.Update,
		},
		{
			name: "declared property with an empty value",
			path: "properties['flag']",
			change: ChangeDesc{
				Action: deployplan.Update,
				Old:    "",
				New:    "",
				Remote: "on",
			},
			action: deployplan.Update,
		},
		{
			name: "properties that the config never declared",
			path: "properties",
			change: ChangeDesc{
				Action: deployplan.Update,
				Remote: map[string]string{"oob_prop": "x"},
			},
			action: deployplan.Skip,
			reason: deployplan.ReasonUnmanaged,
		},
		{
			name: "property added by the backend",
			path: "properties['transient_lastDdlTime']",
			change: ChangeDesc{
				Action: deployplan.Update,
				Remote: "1",
			},
			action: deployplan.Skip,
			reason: deployplan.ReasonUnmanaged,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			change := tc.change
			err := (&ResourceView{}).OverrideChangeDesc(t.Context(), structpath.MustParsePath(tc.path), &change, nil)
			require.NoError(t, err)
			assert.Equal(t, tc.action, change.Action)
			assert.Equal(t, tc.reason, change.Reason)
		})
	}
}

func TestResourceMetricViewOverrideChangeDesc(t *testing.T) {
	tests := []struct {
		name   string
		path   string
		change ChangeDesc
		action deployplan.ActionType
		reason string
	}{
		{
			name: "definition as the backend stores it",
			path: "spec",
			change: ChangeDesc{
				Action: deployplan.Update,
				New:    "version: 1.1\nsource: t\nfields:\n  - name: a\n    expr: a\n",
				Remote: "version: 1.1\ncomment: Header\nsource: t\ndimensions:\n  - name: a\n    expr: a\n",
			},
			action: deployplan.Skip,
			reason: reasonViewNormalizedYAML,
		},
		{
			name: "unknown field changes",
			path: "spec",
			change: ChangeDesc{
				Action: deployplan.Update,
				New:    "version: 1.1\nsource: t\nnew_field: 2\n",
				Remote: "version: 1.1\nsource: t\nnew_field: 1\n",
			},
			action: deployplan.Update,
		},
		{
			name: "declared property with an empty value",
			path: "properties['flag']",
			change: ChangeDesc{
				Action: deployplan.Update,
				Old:    "",
				New:    "",
				Remote: "on",
			},
			action: deployplan.Update,
		},
		{
			name: "removed property",
			path: "properties['team']",
			change: ChangeDesc{
				Action: deployplan.Update,
				Old:    "sales",
				Remote: "sales",
			},
			action: deployplan.Update,
		},
		{
			name: "properties that the config never declared",
			path: "properties",
			change: ChangeDesc{
				Action: deployplan.Update,
				Remote: map[string]string{
					"oob_prop": "x",
				},
			},
			action: deployplan.Skip,
			reason: deployplan.ReasonUnmanaged,
		},
		{
			name: "property set outside the bundle",
			path: "properties['oob_prop']",
			change: ChangeDesc{
				Action: deployplan.Update,
				Remote: "x",
			},
			action: deployplan.Skip,
			reason: deployplan.ReasonUnmanaged,
		},
		{
			name: "removed properties block",
			path: "properties",
			change: ChangeDesc{
				Action: deployplan.Update,
				Old: map[string]string{
					"team": "sales",
				},
				Remote: map[string]string{
					"team": "sales",
				},
			},
			action: deployplan.Update,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			change := tc.change
			err := (&ResourceMetricView{}).OverrideChangeDesc(t.Context(), structpath.MustParsePath(tc.path), &change, nil)
			require.NoError(t, err)
			assert.Equal(t, tc.action, change.Action)
			assert.Equal(t, tc.reason, change.Reason)
		})
	}
}

// TestViewEmptyPropertyChanges covers the changes of one table property
// between an absent key and an empty value. The generic plan skips them as
// empty, because all of their values are empty, but a key with an empty value
// is set, so OverrideChangeDesc plans an update when the key is absent on one
// side, and the update sets or unsets it.
func TestViewEmptyPropertyChanges(t *testing.T) {
	const metricViewSpec = "version: 1.1\nsource: main.default.orders\nmeasures:\n  - name: total\n    expr: SUM(x)\n"
	tests := []struct {
		name string
		key  string
		// remote holds the properties of the view before the update.
		remote map[string]string
		// declared holds the properties of the config.
		declared map[string]string
		change   ChangeDesc
		action   deployplan.ActionType
		reason   string
		// statements are the ALTER VIEW statements of the update, without
		// the ALTER VIEW prefix and name.
		statements []string
	}{
		{
			name: "removed property with an empty value",
			key:  "empty_val",
			remote: map[string]string{
				"empty_val": "",
			},
			declared: nil,
			change: ChangeDesc{
				Action: deployplan.Skip,
				Reason: deployplan.ReasonEmpty,
				Old:    "",
				New:    nil,
				Remote: "",
			},
			action: deployplan.Update,
			reason: "",
			statements: []string{
				"UNSET TBLPROPERTIES IF EXISTS ('empty_val')",
			},
		},
		{
			name:   "added property with an empty value",
			key:    "brand_new_empty",
			remote: nil,
			declared: map[string]string{
				"brand_new_empty": "",
			},
			change: ChangeDesc{
				Action: deployplan.Skip,
				Reason: deployplan.ReasonEmpty,
				Old:    nil,
				New:    "",
				Remote: nil,
			},
			action: deployplan.Update,
			reason: "",
			statements: []string{
				"SET TBLPROPERTIES ('brand_new_empty' = '')",
			},
		},
		{
			name:   "property with an empty value unset outside the bundle",
			key:    "flag",
			remote: nil,
			declared: map[string]string{
				"flag": "",
			},
			change: ChangeDesc{
				Action: deployplan.Skip,
				Reason: deployplan.ReasonEmpty,
				Old:    "",
				New:    "",
				Remote: nil,
			},
			action: deployplan.Update,
			reason: "",
			statements: []string{
				"SET TBLPROPERTIES ('flag' = '')",
			},
		},
		{
			name: "unchanged property with an empty value",
			key:  "flag",
			remote: map[string]string{
				"flag": "",
			},
			declared: map[string]string{
				"flag": "",
			},
			change: ChangeDesc{
				Action: deployplan.Skip,
				Reason: deployplan.ReasonEmpty,
				Old:    "",
				New:    "",
				Remote: "",
			},
			action:     deployplan.Skip,
			reason:     deployplan.ReasonEmpty,
			statements: nil,
		},
		{
			name: "property with an empty value set outside the bundle",
			key:  "oob",
			remote: map[string]string{
				"oob": "",
			},
			declared: nil,
			change: ChangeDesc{
				Action: deployplan.Skip,
				Reason: deployplan.ReasonEmpty,
				Old:    nil,
				New:    nil,
				Remote: "",
			},
			action:     deployplan.Skip,
			reason:     deployplan.ReasonUnmanaged,
			statements: nil,
		},
	}
	for _, tc := range tests {
		path := "properties['" + tc.key + "']"
		wantStatements := func(name string) []string {
			var out []string
			for _, stmt := range tc.statements {
				out = append(out, "ALTER VIEW `main`.`default`.`"+name+"` "+stmt)
			}
			return out
		}

		t.Run("view/"+tc.name, func(t *testing.T) {
			server, client := setupTestServerClient(t)
			arm, statements := recordStatements(server)
			ctx := t.Context()
			r := (*ResourceView)(nil).New(client)

			change := tc.change
			require.NoError(t, r.OverrideChangeDesc(ctx, structpath.MustParsePath(path), &change, nil))
			assert.Equal(t, tc.action, change.Action)
			assert.Equal(t, tc.reason, change.Reason)

			state := ViewState{
				CatalogName: "main",
				SchemaName:  "default",
				Name:        "v",
				WarehouseId: testserver.TestDefaultWarehouseId,
				Properties:  tc.remote,
				Query:       "SELECT 1",
			}
			id, _, err := r.DoCreate(ctx, &state)
			require.NoError(t, err)
			remote, err := r.DoReadWithState(ctx, id, &state, nil)
			require.NoError(t, err)
			require.Equal(t, tc.remote, remote.Properties)

			state.Properties = tc.declared
			arm()
			_, err = r.DoUpdate(ctx, id, &state, &PlanEntry{
				Changes: deployplan.Changes{
					path: &change,
				},
				RemoteState: remote,
			})
			require.NoError(t, err)
			assert.Equal(t, wantStatements("v"), statements())
		})

		t.Run("metric_view/"+tc.name, func(t *testing.T) {
			server, client := setupTestServerClient(t)
			arm, statements := recordStatements(server)
			ctx := t.Context()
			r := (*ResourceMetricView)(nil).New(client)

			change := tc.change
			require.NoError(t, r.OverrideChangeDesc(ctx, structpath.MustParsePath(path), &change, nil))
			assert.Equal(t, tc.action, change.Action)
			assert.Equal(t, tc.reason, change.Reason)

			state := MetricViewState{
				CatalogName: "main",
				SchemaName:  "default",
				Name:        "m",
				WarehouseId: testserver.TestDefaultWarehouseId,
				Properties:  tc.remote,
				Spec:        metricViewSpec,
			}
			id, _, err := r.DoCreate(ctx, &state)
			require.NoError(t, err)
			remote, err := r.DoReadWithState(ctx, id, &state, nil)
			require.NoError(t, err)
			require.Equal(t, tc.remote, remote.Properties)

			state.Properties = tc.declared
			arm()
			_, err = r.DoUpdate(ctx, id, &state, &PlanEntry{
				Changes: deployplan.Changes{
					path: &change,
				},
				RemoteState: remote,
			})
			require.NoError(t, err)
			assert.Equal(t, wantStatements("m"), statements())
		})
	}
}

func TestReadWarehouseID(t *testing.T) {
	id, err := readWarehouseID("wh-new", "wh-old")
	require.NoError(t, err)
	assert.Equal(t, "wh-new", id)

	id, err = readWarehouseID("${resources.sql_warehouses.wh.id}", "wh-old")
	require.NoError(t, err)
	assert.Equal(t, "wh-old", id)

	id, err = readWarehouseID("", "wh-old")
	require.NoError(t, err)
	assert.Equal(t, "wh-old", id)

	_, err = readWarehouseID("", "")
	assert.ErrorContains(t, err, "warehouse_id is required")
}
