package testserver_test

import (
	"context"
	"net/http"
	"strconv"
	"sync"
	"testing"

	"github.com/databricks/cli/libs/testserver"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/client"
	"github.com/databricks/databricks-sdk-go/config"
	"github.com/databricks/databricks-sdk-go/service/catalog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// namesOf maps the items a ListAll call returned to their names.
func namesOf[T any](items []T, err error, name func(T) string) ([]string, error) {
	names := make([]string, 0, len(items))
	for _, item := range items {
		names = append(names, name(item))
	}
	return names, err
}

// TestUnityCatalogListsPage lists each API's items one per page through the classic SDK's
// iterator.
func TestUnityCatalogListsPage(t *testing.T) {
	tests := []struct {
		name string
		// create makes an item named name; nil for a list of built-in items.
		create func(ctx context.Context, w *databricks.WorkspaceClient, name string) error
		// createOutside makes an item outside the listed parent, which the list leaves out.
		createOutside func(ctx context.Context, w *databricks.WorkspaceClient) error
		list          func(ctx context.Context, w *databricks.WorkspaceClient) ([]string, error)
		want          []string
	}{
		{
			name: "catalogs",
			create: func(ctx context.Context, w *databricks.WorkspaceClient, name string) error {
				_, err := w.Catalogs.Create(ctx, catalog.CreateCatalog{Name: name})
				return err
			},
			list: func(ctx context.Context, w *databricks.WorkspaceClient) ([]string, error) {
				items, err := w.Catalogs.ListAll(ctx, catalog.ListCatalogsRequest{MaxResults: 1})
				return namesOf(items, err, func(c catalog.CatalogInfo) string { return c.Name })
			},
			want: []string{"a", "b", "c"},
		},
		{
			name: "connections",
			create: func(ctx context.Context, w *databricks.WorkspaceClient, name string) error {
				_, err := w.Connections.Create(ctx, catalog.CreateConnection{Name: name, ConnectionType: catalog.ConnectionTypePostgresql})
				return err
			},
			list: func(ctx context.Context, w *databricks.WorkspaceClient) ([]string, error) {
				items, err := w.Connections.ListAll(ctx, catalog.ListConnectionsRequest{MaxResults: 1})
				return namesOf(items, err, func(c catalog.ConnectionInfo) string { return c.Name })
			},
			want: []string{"a", "b", "c"},
		},
		{
			name: "external locations",
			create: func(ctx context.Context, w *databricks.WorkspaceClient, name string) error {
				_, err := w.ExternalLocations.Create(ctx, catalog.CreateExternalLocation{Name: name, Url: "s3://bucket/" + name, CredentialName: "cred"})
				return err
			},
			list: func(ctx context.Context, w *databricks.WorkspaceClient) ([]string, error) {
				items, err := w.ExternalLocations.ListAll(ctx, catalog.ListExternalLocationsRequest{MaxResults: 1})
				return namesOf(items, err, func(l catalog.ExternalLocationInfo) string { return l.Name })
			},
			want: []string{"a", "b", "c"},
		},
		{
			name: "functions",
			create: func(ctx context.Context, w *databricks.WorkspaceClient, name string) error {
				_, err := w.Functions.Create(ctx, catalog.CreateFunctionRequest{FunctionInfo: catalog.CreateFunction{Name: name, CatalogName: "main", SchemaName: "default"}})
				return err
			},
			createOutside: func(ctx context.Context, w *databricks.WorkspaceClient) error {
				_, err := w.Functions.Create(ctx, catalog.CreateFunctionRequest{FunctionInfo: catalog.CreateFunction{Name: "x", CatalogName: "main", SchemaName: "other"}})
				return err
			},
			list: func(ctx context.Context, w *databricks.WorkspaceClient) ([]string, error) {
				items, err := w.Functions.ListAll(ctx, catalog.ListFunctionsRequest{CatalogName: "main", SchemaName: "default", MaxResults: 1})
				return namesOf(items, err, func(f catalog.FunctionInfo) string { return f.FullName })
			},
			want: []string{"main.default.a", "main.default.b", "main.default.c"},
		},
		{
			name: "schemas",
			create: func(ctx context.Context, w *databricks.WorkspaceClient, name string) error {
				_, err := w.Schemas.Create(ctx, catalog.CreateSchema{Name: name, CatalogName: "main"})
				return err
			},
			createOutside: func(ctx context.Context, w *databricks.WorkspaceClient) error {
				_, err := w.Schemas.Create(ctx, catalog.CreateSchema{Name: "x", CatalogName: "other"})
				return err
			},
			list: func(ctx context.Context, w *databricks.WorkspaceClient) ([]string, error) {
				items, err := w.Schemas.ListAll(ctx, catalog.ListSchemasRequest{CatalogName: "main", MaxResults: 1})
				return namesOf(items, err, func(s catalog.SchemaInfo) string { return s.FullName })
			},
			want: []string{"main.a", "main.b", "main.c"},
		},
		{
			name: "tables",
			create: func(ctx context.Context, w *databricks.WorkspaceClient, name string) error {
				_, err := w.Tables.Create(ctx, catalog.CreateTableRequest{Name: name, CatalogName: "main", SchemaName: "default", TableType: catalog.TableTypeExternal})
				return err
			},
			createOutside: func(ctx context.Context, w *databricks.WorkspaceClient) error {
				_, err := w.Tables.Create(ctx, catalog.CreateTableRequest{Name: "x", CatalogName: "main", SchemaName: "other", TableType: catalog.TableTypeExternal})
				return err
			},
			list: func(ctx context.Context, w *databricks.WorkspaceClient) ([]string, error) {
				items, err := w.Tables.ListAll(ctx, catalog.ListTablesRequest{CatalogName: "main", SchemaName: "default", MaxResults: 1})
				return namesOf(items, err, func(t catalog.TableInfo) string { return t.FullName })
			},
			want: []string{"main.default.a", "main.default.b", "main.default.c"},
		},
		{
			name: "table summaries",
			create: func(ctx context.Context, w *databricks.WorkspaceClient, name string) error {
				_, err := w.Tables.Create(ctx, catalog.CreateTableRequest{Name: "t_" + name, CatalogName: "main", SchemaName: "default", TableType: catalog.TableTypeExternal})
				return err
			},
			// One table misses the schema pattern and the other the table pattern.
			createOutside: func(ctx context.Context, w *databricks.WorkspaceClient) error {
				_, err := w.Tables.Create(ctx, catalog.CreateTableRequest{Name: "t_x", CatalogName: "main", SchemaName: "other", TableType: catalog.TableTypeExternal})
				if err != nil {
					return err
				}
				_, err = w.Tables.Create(ctx, catalog.CreateTableRequest{Name: "tx_y", CatalogName: "main", SchemaName: "default", TableType: catalog.TableTypeExternal})
				return err
			},
			list: func(ctx context.Context, w *databricks.WorkspaceClient) ([]string, error) {
				// The backslash makes the underscore after it literal, which tx_y misses.
				items, err := w.Tables.ListSummariesAll(ctx, catalog.ListSummariesRequest{CatalogName: "main", SchemaNamePattern: "DEF%", TableNamePattern: `t\_%`, MaxResults: 1})
				return namesOf(items, err, func(t catalog.TableSummary) string { return t.FullName })
			},
			want: []string{"main.default.t_a", "main.default.t_b", "main.default.t_c"},
		},
		{
			name: "volumes",
			create: func(ctx context.Context, w *databricks.WorkspaceClient, name string) error {
				if name == "c" {
					if _, err := w.Schemas.Create(ctx, catalog.CreateSchema{Name: "default", CatalogName: "main"}); err != nil {
						return err
					}
				}
				_, err := w.Volumes.Create(ctx, catalog.CreateVolumeRequestContent{Name: name, CatalogName: "main", SchemaName: "default", VolumeType: catalog.VolumeTypeManaged})
				return err
			},
			createOutside: func(ctx context.Context, w *databricks.WorkspaceClient) error {
				if _, err := w.Schemas.Create(ctx, catalog.CreateSchema{Name: "other", CatalogName: "main"}); err != nil {
					return err
				}
				_, err := w.Volumes.Create(ctx, catalog.CreateVolumeRequestContent{Name: "x", CatalogName: "main", SchemaName: "other", VolumeType: catalog.VolumeTypeManaged})
				return err
			},
			list: func(ctx context.Context, w *databricks.WorkspaceClient) ([]string, error) {
				items, err := w.Volumes.ListAll(ctx, catalog.ListVolumesRequest{CatalogName: "main", SchemaName: "default", MaxResults: 1})
				return namesOf(items, err, func(v catalog.VolumeInfo) string { return v.FullName })
			},
			want: []string{"main.default.a", "main.default.b", "main.default.c"},
		},
		{
			name: "grants",
			create: func(ctx context.Context, w *databricks.WorkspaceClient, name string) error {
				_, err := w.Grants.Update(ctx, catalog.UpdatePermissions{SecurableType: "schema", FullName: "main.default", Changes: []catalog.PermissionsChange{{Principal: name, Add: []catalog.Privilege{catalog.PrivilegeUseSchema}}}})
				return err
			},
			createOutside: func(ctx context.Context, w *databricks.WorkspaceClient) error {
				_, err := w.Grants.Update(ctx, catalog.UpdatePermissions{SecurableType: "schema", FullName: "main.other", Changes: []catalog.PermissionsChange{{Principal: "x", Add: []catalog.Privilege{catalog.PrivilegeUseSchema}}}})
				return err
			},
			list: func(ctx context.Context, w *databricks.WorkspaceClient) ([]string, error) {
				// The fake's server-configured page length of one assignment caps the pages.
				items, err := w.Grants.ListAll(ctx, catalog.ListPrivilegeAssignmentsRequest{SecurableType: "schema", FullName: "main.default", PageSize: 150})
				return namesOf(items, err, func(a catalog.PrivilegeAssignment) string { return a.Principal })
			},
			want: []string{"a", "b", "c"},
		},
		{
			name: "metastores",
			create: func(ctx context.Context, w *databricks.WorkspaceClient, name string) error {
				_, err := w.Metastores.Create(ctx, catalog.CreateMetastore{Name: name})
				return err
			},
			list: func(ctx context.Context, w *databricks.WorkspaceClient) ([]string, error) {
				items, err := w.Metastores.ListAll(ctx, catalog.ListMetastoresRequest{MaxResults: 1})
				return namesOf(items, err, func(m catalog.MetastoreInfo) string { return m.Name })
			},
			// Metastores list in the order of their IDs: the workspace's own metastore, then
			// the others in creation order.
			want: []string{"deco-uc-prod-isolated-aws-us-east-1", "c", "a", "b"},
		},
		{
			name: "model versions",
			create: func(ctx context.Context, w *databricks.WorkspaceClient, name string) error {
				if name == "c" {
					if _, err := w.RegisteredModels.Create(ctx, catalog.CreateRegisteredModelRequest{Name: "model", CatalogName: "main", SchemaName: "default"}); err != nil {
						return err
					}
				}
				c, err := client.New(w.Config)
				if err != nil {
					return err
				}
				return c.Do(ctx, http.MethodPost, "/api/2.0/mlflow/unity-catalog/model-versions/create", nil, nil, map[string]string{"name": "main.default.model"}, nil)
			},
			list: func(ctx context.Context, w *databricks.WorkspaceClient) ([]string, error) {
				items, err := w.ModelVersions.ListAll(ctx, catalog.ListModelVersionsRequest{FullName: "main.default.model", MaxResults: 1})
				return namesOf(items, err, func(v catalog.ModelVersionInfo) string { return strconv.Itoa(v.Version) })
			},
			want: []string{"1", "2", "3"},
		},
		{
			name: "system schemas",
			list: func(ctx context.Context, w *databricks.WorkspaceClient) ([]string, error) {
				items, err := w.SystemSchemas.ListAll(ctx, catalog.ListSystemSchemasRequest{MetastoreId: "metastore", MaxResults: 1})
				return namesOf(items, err, func(s catalog.SystemSchemaInfo) string { return s.Schema })
			},
			want: []string{"access", "billing", "compute"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := testserver.New(t)
			testserver.AddDefaultHandlers(server)
			var mu sync.Mutex
			var pageTokens []string
			server.RequestCallback = func(request *testserver.Request) {
				if token := request.URL.Query().Get("page_token"); request.Method == http.MethodGet && token != "" {
					mu.Lock()
					defer mu.Unlock()
					pageTokens = append(pageTokens, token)
				}
			}
			w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "testtoken"})
			require.NoError(t, err)

			if tt.create != nil {
				for _, name := range []string{"c", "a", "b"} {
					require.NoError(t, tt.create(t.Context(), w, name))
				}
			}
			if tt.createOutside != nil {
				require.NoError(t, tt.createOutside(t.Context(), w))
			}

			names, err := tt.list(t.Context(), w)
			require.NoError(t, err)
			assert.Equal(t, tt.want, names)

			// With one item per page, the iterator asks for each page after the first with
			// the token of the page before it.
			var wantTokens []string
			for offset := 1; offset < len(tt.want); offset++ {
				wantTokens = append(wantTokens, strconv.Itoa(offset))
			}
			mu.Lock()
			defer mu.Unlock()
			assert.Equal(t, wantTokens, pageTokens)
		})
	}
}

func TestUnityCatalogListsRejectInvalidPaging(t *testing.T) {
	tests := []struct {
		name  string
		path  string
		query map[string]any
		want  string
	}{
		{
			name:  "a page token that names no page",
			path:  "/api/2.1/unity-catalog/catalogs",
			query: map[string]any{"page_token": "x"},
			want:  "Invalid page_token",
		},
		{
			name:  "a negative max_results",
			path:  "/api/2.1/unity-catalog/catalogs",
			query: map[string]any{"max_results": "-1"},
			want:  "max_results must not be negative",
		},
		{
			name:  "a grants page size below 150",
			path:  "/api/2.1/unity-catalog/privilege-assignments/schema/main.default",
			query: map[string]any{"page_size": "10"},
			want:  "page_size must be 0 or at least 150",
		},
		{
			name:  "a negative grants page size",
			path:  "/api/2.1/unity-catalog/privilege-assignments/schema/main.default",
			query: map[string]any{"page_size": "-1"},
			want:  "page_size must be 0 or at least 150",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := testserver.New(t)
			testserver.AddDefaultHandlers(server)
			c, err := client.New(&config.Config{Host: server.URL, Token: "testtoken"})
			require.NoError(t, err)

			err = c.Do(t.Context(), http.MethodGet, tt.path, nil, tt.query, nil, nil)
			assert.ErrorIs(t, err, apierr.ErrInvalidParameterValue)
			assert.ErrorContains(t, err, tt.want)
		})
	}
}

// newUCWorkspace returns a classic SDK client of a fresh test server.
func newUCWorkspace(t *testing.T) *databricks.WorkspaceClient {
	t.Helper()
	server := testserver.New(t)
	testserver.AddDefaultHandlers(server)
	w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "testtoken"})
	require.NoError(t, err)
	return w
}

func TestUnityCatalogCreatesRejectATakenName(t *testing.T) {
	w := newUCWorkspace(t)
	ctx := t.Context()
	_, err := w.Tables.Create(ctx, catalog.CreateTableRequest{Name: "t", CatalogName: "main", SchemaName: "default", TableType: catalog.TableTypeExternal})
	require.NoError(t, err)
	_, err = w.Tables.Create(ctx, catalog.CreateTableRequest{Name: "T", CatalogName: "MAIN", SchemaName: "default", TableType: catalog.TableTypeExternal})
	assert.ErrorContains(t, err, "Table 'MAIN.default.T' already exists")

	_, err = w.Functions.Create(ctx, catalog.CreateFunctionRequest{FunctionInfo: catalog.CreateFunction{Name: "f", CatalogName: "main", SchemaName: "default"}})
	require.NoError(t, err)
	_, err = w.Functions.Create(ctx, catalog.CreateFunctionRequest{FunctionInfo: catalog.CreateFunction{Name: "F", CatalogName: "main", SchemaName: "default"}})
	assert.ErrorIs(t, err, apierr.ErrResourceAlreadyExists)

	_, err = w.Connections.Create(ctx, catalog.CreateConnection{Name: "c", ConnectionType: catalog.ConnectionTypePostgresql})
	require.NoError(t, err)
	_, err = w.Connections.Create(ctx, catalog.CreateConnection{Name: "C", ConnectionType: catalog.ConnectionTypePostgresql})
	assert.ErrorIs(t, err, apierr.ErrResourceAlreadyExists)
}

func TestFunctionsAndModelsShareTheirNames(t *testing.T) {
	w := newUCWorkspace(t)
	ctx := t.Context()
	_, err := w.RegisteredModels.Create(ctx, catalog.CreateRegisteredModelRequest{Name: "m", CatalogName: "main", SchemaName: "default"})
	require.NoError(t, err)
	_, err = w.Functions.Create(ctx, catalog.CreateFunctionRequest{FunctionInfo: catalog.CreateFunction{Name: "M", CatalogName: "main", SchemaName: "default"}})
	assert.ErrorContains(t, err, "Routine or Model 'M' already exists")

	_, err = w.Functions.Create(ctx, catalog.CreateFunctionRequest{FunctionInfo: catalog.CreateFunction{Name: "f", CatalogName: "main", SchemaName: "default"}})
	require.NoError(t, err)
	_, err = w.RegisteredModels.Create(ctx, catalog.CreateRegisteredModelRequest{Name: "f", CatalogName: "main", SchemaName: "default"})
	assert.ErrorContains(t, err, "Routine or Model 'f' already exists")

	// A model renamed onto the function's name fails too, while a rename onto its own name
	// still succeeds.
	_, err = w.RegisteredModels.Update(ctx, catalog.UpdateRegisteredModelRequest{FullName: "main.default.m", NewName: "f"})
	assert.ErrorContains(t, err, "Routine or Model 'f' already exists")
	_, err = w.RegisteredModels.Update(ctx, catalog.UpdateRegisteredModelRequest{FullName: "main.default.m", NewName: "M"})
	assert.NoError(t, err)
}

func TestTablesGetReadsWhatCreateStored(t *testing.T) {
	w := newUCWorkspace(t)
	_, err := w.Tables.Create(t.Context(), catalog.CreateTableRequest{Name: "trips", CatalogName: "main", SchemaName: "default", TableType: catalog.TableTypeExternal, StorageLocation: "s3://bucket/trips"})
	require.NoError(t, err)

	table, err := w.Tables.Get(t.Context(), catalog.GetTableRequest{FullName: "MAIN.default.trips"})
	require.NoError(t, err)
	assert.Equal(t, "s3://bucket/trips", table.StorageLocation)

	// A table that was never created still gets its names, for the tests that rely on it.
	made, err := w.Tables.Get(t.Context(), catalog.GetTableRequest{FullName: "main.default.other"})
	require.NoError(t, err)
	assert.Equal(t, "other", made.Name)
	assert.Empty(t, made.StorageLocation)
}

func TestTablesListOmitsWhatTheRequestAsks(t *testing.T) {
	w := newUCWorkspace(t)
	_, err := w.Tables.Create(t.Context(), catalog.CreateTableRequest{
		Name:        "trips",
		CatalogName: "main",
		SchemaName:  "default",
		TableType:   catalog.TableTypeExternal,
		Columns:     []catalog.ColumnInfo{{Name: "id"}},
		Properties:  map[string]string{"k": "v"},
	})
	require.NoError(t, err)

	full, err := w.Tables.ListAll(t.Context(), catalog.ListTablesRequest{CatalogName: "main", SchemaName: "default"})
	require.NoError(t, err)
	require.Len(t, full, 1)
	assert.Len(t, full[0].Columns, 1)
	assert.Equal(t, map[string]string{"k": "v"}, full[0].Properties)
	assert.NotEmpty(t, full[0].Owner)

	omitted, err := w.Tables.ListAll(t.Context(), catalog.ListTablesRequest{CatalogName: "main", SchemaName: "default", OmitColumns: true, OmitProperties: true, OmitUsername: true})
	require.NoError(t, err)
	require.Len(t, omitted, 1)
	assert.Empty(t, omitted[0].Columns)
	assert.Empty(t, omitted[0].Properties)
	assert.Empty(t, omitted[0].Owner)
	assert.Empty(t, omitted[0].CreatedBy)
	assert.Empty(t, omitted[0].UpdatedBy)
}

func TestConnectionsOfOneNameInTwoSchemas(t *testing.T) {
	w := newUCWorkspace(t)
	for _, parent := range []string{"", "schemas/main.a", "schemas/main.b"} {
		_, err := w.Connections.Create(t.Context(), catalog.CreateConnection{Name: "conn", ConnectionType: catalog.ConnectionTypePostgresql, Parent: parent})
		require.NoError(t, err)
	}

	all, err := w.Connections.ListAll(t.Context(), catalog.ListConnectionsRequest{})
	require.NoError(t, err)
	assert.Len(t, all, 3)

	inA, err := w.Connections.ListAll(t.Context(), catalog.ListConnectionsRequest{Parent: "schemas/MAIN.A"})
	require.NoError(t, err)
	require.Len(t, inA, 1)
	assert.Equal(t, "main.a.conn", inA[0].FullName)
}

func TestUnityCatalogListsMatchParentsCaseInsensitively(t *testing.T) {
	w := newUCWorkspace(t)
	_, err := w.Schemas.Create(t.Context(), catalog.CreateSchema{Name: "default", CatalogName: "main"})
	require.NoError(t, err)
	_, err = w.Volumes.Create(t.Context(), catalog.CreateVolumeRequestContent{Name: "v", CatalogName: "main", SchemaName: "default", VolumeType: catalog.VolumeTypeManaged})
	require.NoError(t, err)

	volumes, err := w.Volumes.ListAll(t.Context(), catalog.ListVolumesRequest{CatalogName: "MAIN", SchemaName: "Default"})
	require.NoError(t, err)
	assert.Len(t, volumes, 1)
}

// A catalog rename and a schema's force delete find their children by the same
// case-insensitive names as the lists do.
func TestUnityCatalogCascadesMatchParentsCaseInsensitively(t *testing.T) {
	w := newUCWorkspace(t)
	ctx := t.Context()
	_, err := w.Catalogs.Create(ctx, catalog.CreateCatalog{Name: "main"})
	require.NoError(t, err)
	_, err = w.Schemas.Create(ctx, catalog.CreateSchema{Name: "default", CatalogName: "main"})
	require.NoError(t, err)
	_, err = w.Volumes.Create(ctx, catalog.CreateVolumeRequestContent{Name: "v", CatalogName: "MAIN", SchemaName: "default", VolumeType: catalog.VolumeTypeManaged})
	require.NoError(t, err)

	_, err = w.Catalogs.Update(ctx, catalog.UpdateCatalog{Name: "main", NewName: "renamed"})
	require.NoError(t, err)
	volumes, err := w.Volumes.ListAll(ctx, catalog.ListVolumesRequest{CatalogName: "renamed", SchemaName: "default"})
	require.NoError(t, err)
	require.Len(t, volumes, 1)
	assert.Equal(t, "renamed.default.v", volumes[0].FullName)

	require.NoError(t, w.Schemas.Delete(ctx, catalog.DeleteSchemaRequest{FullName: "renamed.default", Force: true}))
	_, err = w.Volumes.Read(ctx, catalog.ReadVolumeRequest{Name: "renamed.default.v"})
	assert.ErrorIs(t, err, apierr.ErrNotFound)
}

func TestSchemaChildrenAndTheirParentsUseWorkspaceMetastore(t *testing.T) {
	w := newUCWorkspace(t)
	ctx := t.Context()
	assignment, err := w.Metastores.Current(ctx)
	require.NoError(t, err)
	require.NotEmpty(t, assignment.MetastoreId)

	cat, err := w.Catalogs.Create(ctx, catalog.CreateCatalog{Name: "main"})
	require.NoError(t, err)
	assert.Equal(t, assignment.MetastoreId, cat.MetastoreId)

	schema, err := w.Schemas.Create(ctx, catalog.CreateSchema{
		CatalogName: cat.Name,
		Name:        "default",
	})
	require.NoError(t, err)
	assert.Equal(t, assignment.MetastoreId, schema.MetastoreId)

	secret, err := w.SecretsUc.CreateSecret(ctx, catalog.CreateSecretRequest{
		Secret: catalog.Secret{
			CatalogName: cat.Name,
			SchemaName:  schema.Name,
			Name:        "key",
			Value:       "value",
		},
	})
	require.NoError(t, err)
	assert.Equal(t, assignment.MetastoreId, secret.MetastoreId)

	volume, err := w.Volumes.Create(ctx, catalog.CreateVolumeRequestContent{
		CatalogName: cat.Name,
		SchemaName:  schema.Name,
		Name:        "files",
		VolumeType:  catalog.VolumeTypeManaged,
	})
	require.NoError(t, err)
	assert.Equal(t, assignment.MetastoreId, volume.MetastoreId)
}

func TestSchemaChildrenFollowTheirParents(t *testing.T) {
	w := newUCWorkspace(t)
	ctx := t.Context()
	_, err := w.Catalogs.Create(ctx, catalog.CreateCatalog{Name: "main"})
	require.NoError(t, err)
	_, err = w.Schemas.Create(ctx, catalog.CreateSchema{Name: "default", CatalogName: "main"})
	require.NoError(t, err)
	// UC matches the table's parent names whatever their case.
	_, err = w.Tables.Create(ctx, catalog.CreateTableRequest{Name: "t", CatalogName: "MAIN", SchemaName: "Default", TableType: catalog.TableTypeExternal})
	require.NoError(t, err)
	_, err = w.Functions.Create(ctx, catalog.CreateFunctionRequest{FunctionInfo: catalog.CreateFunction{Name: "f", CatalogName: "main", SchemaName: "default"}})
	require.NoError(t, err)
	_, err = w.Connections.Create(ctx, catalog.CreateConnection{Name: "c", ConnectionType: catalog.ConnectionTypePostgresql, Parent: "schemas/main.default"})
	require.NoError(t, err)

	// Renaming the catalog, then the schema, moves the table, the function and the
	// connection with them.
	_, err = w.Catalogs.Update(ctx, catalog.UpdateCatalog{Name: "main", NewName: "renamed"})
	require.NoError(t, err)
	_, err = w.Schemas.Update(ctx, catalog.UpdateSchema{FullName: "renamed.default", NewName: "moved"})
	require.NoError(t, err)
	tables, err := w.Tables.ListAll(ctx, catalog.ListTablesRequest{CatalogName: "renamed", SchemaName: "moved"})
	require.NoError(t, err)
	require.Len(t, tables, 1)
	assert.Equal(t, "renamed.moved.t", tables[0].FullName)
	functions, err := w.Functions.ListAll(ctx, catalog.ListFunctionsRequest{CatalogName: "renamed", SchemaName: "moved"})
	require.NoError(t, err)
	require.Len(t, functions, 1)
	assert.Equal(t, "renamed.moved.f", functions[0].FullName)
	connections, err := w.Connections.ListAll(ctx, catalog.ListConnectionsRequest{Parent: "schemas/renamed.moved"})
	require.NoError(t, err)
	require.Len(t, connections, 1)
	assert.Equal(t, "renamed.moved.c", connections[0].FullName)

	// Deleting the schema with force deletes them, so a schema made again under its name is empty.
	require.NoError(t, w.Schemas.Delete(ctx, catalog.DeleteSchemaRequest{FullName: "renamed.moved", Force: true}))
	tables, err = w.Tables.ListAll(ctx, catalog.ListTablesRequest{CatalogName: "renamed", SchemaName: "moved"})
	require.NoError(t, err)
	assert.Empty(t, tables)
	functions, err = w.Functions.ListAll(ctx, catalog.ListFunctionsRequest{CatalogName: "renamed", SchemaName: "moved"})
	require.NoError(t, err)
	assert.Empty(t, functions)
	connections, err = w.Connections.ListAll(ctx, catalog.ListConnectionsRequest{})
	require.NoError(t, err)
	assert.Empty(t, connections)

	// Deleting the catalog with force reaches the children of its schemas too.
	_, err = w.Schemas.Create(ctx, catalog.CreateSchema{Name: "moved", CatalogName: "renamed"})
	require.NoError(t, err)
	_, err = w.Tables.Create(ctx, catalog.CreateTableRequest{Name: "t", CatalogName: "renamed", SchemaName: "moved", TableType: catalog.TableTypeExternal})
	require.NoError(t, err)
	_, err = w.Functions.Create(ctx, catalog.CreateFunctionRequest{FunctionInfo: catalog.CreateFunction{Name: "f", CatalogName: "renamed", SchemaName: "moved"}})
	require.NoError(t, err)
	_, err = w.Connections.Create(ctx, catalog.CreateConnection{Name: "c", ConnectionType: catalog.ConnectionTypePostgresql, Parent: "schemas/renamed.moved"})
	require.NoError(t, err)
	require.NoError(t, w.Catalogs.Delete(ctx, catalog.DeleteCatalogRequest{Name: "renamed", Force: true}))
	tables, err = w.Tables.ListAll(ctx, catalog.ListTablesRequest{CatalogName: "renamed", SchemaName: "moved"})
	require.NoError(t, err)
	assert.Empty(t, tables)
	functions, err = w.Functions.ListAll(ctx, catalog.ListFunctionsRequest{CatalogName: "renamed", SchemaName: "moved"})
	require.NoError(t, err)
	assert.Empty(t, functions)
	connections, err = w.Connections.ListAll(ctx, catalog.ListConnectionsRequest{Parent: "schemas/renamed.moved"})
	require.NoError(t, err)
	assert.Empty(t, connections)
}

func TestGrantsListFiltersByPrincipal(t *testing.T) {
	w := newUCWorkspace(t)
	_, err := w.Grants.Update(t.Context(), catalog.UpdatePermissions{SecurableType: "schema", FullName: "main.default", Changes: []catalog.PermissionsChange{
		{Principal: "a", Add: []catalog.Privilege{catalog.PrivilegeUseSchema}},
		{Principal: "b", Add: []catalog.Privilege{catalog.PrivilegeSelect}},
	}})
	require.NoError(t, err)

	items, err := w.Grants.ListAll(t.Context(), catalog.ListPrivilegeAssignmentsRequest{SecurableType: "schema", FullName: "main.default", Principal: "b"})
	require.NoError(t, err)
	require.Len(t, items, 1)
	assert.Equal(t, "b", items[0].Principal)
	assert.Equal(t, []catalog.Privilege{catalog.PrivilegeSelect}, items[0].Privileges)
}

func TestConnectionsCreateLeavesOutCredentials(t *testing.T) {
	w := newUCWorkspace(t)
	created, err := w.Connections.Create(t.Context(), catalog.CreateConnection{
		Name:           "conn",
		ConnectionType: catalog.ConnectionTypePostgresql,
		Options:        map[string]string{"host": "db.example.test", "user": "admin", "password": "secret", "bearer_token": "token"},
	})
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"host": "db.example.test"}, created.Options)
	// UC makes every connection read-only, whatever the request asks.
	assert.True(t, created.ReadOnly)

	listed, err := w.Connections.ListAll(t.Context(), catalog.ListConnectionsRequest{})
	require.NoError(t, err)
	require.Len(t, listed, 1)
	assert.Equal(t, map[string]string{"host": "db.example.test"}, listed[0].Options)
}
