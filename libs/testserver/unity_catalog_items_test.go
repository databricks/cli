package testserver_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/service/catalog"
	"github.com/databricks/databricks-sdk-go/service/files"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestUnityCatalogItemsMissing calls each get, update and delete route on a name that
// nothing created.
func TestUnityCatalogItemsMissing(t *testing.T) {
	tests := []struct {
		name        string
		call        func(ctx context.Context, w *databricks.WorkspaceClient) error
		wantCode    string
		wantMessage string
	}{
		{
			name: "connections get",
			call: func(ctx context.Context, w *databricks.WorkspaceClient) error {
				_, err := w.Connections.Get(ctx, catalog.GetConnectionRequest{Name: "missing"})
				return err
			},
			wantCode:    "RESOURCE_DOES_NOT_EXIST",
			wantMessage: "Connection 'missing' does not exist.",
		},
		{
			name: "connections update",
			call: func(ctx context.Context, w *databricks.WorkspaceClient) error {
				_, err := w.Connections.Update(ctx, catalog.UpdateConnection{Name: "missing", Owner: "someone"})
				return err
			},
			wantCode:    "RESOURCE_DOES_NOT_EXIST",
			wantMessage: "Connection 'missing' does not exist.",
		},
		{
			name: "connections delete",
			call: func(ctx context.Context, w *databricks.WorkspaceClient) error {
				return w.Connections.Delete(ctx, catalog.DeleteConnectionRequest{Name: "missing"})
			},
			wantCode:    "RESOURCE_DOES_NOT_EXIST",
			wantMessage: "Connection 'missing' does not exist.",
		},
		{
			name: "functions get",
			call: func(ctx context.Context, w *databricks.WorkspaceClient) error {
				_, err := w.Functions.Get(ctx, catalog.GetFunctionRequest{Name: "main.default.missing"})
				return err
			},
			wantCode:    "RESOURCE_DOES_NOT_EXIST",
			wantMessage: "Routine or Model 'main.default.missing' does not exist.",
		},
		{
			name: "functions update",
			call: func(ctx context.Context, w *databricks.WorkspaceClient) error {
				_, err := w.Functions.Update(ctx, catalog.UpdateFunction{Name: "main.default.missing", Owner: "someone"})
				return err
			},
			wantCode:    "RESOURCE_DOES_NOT_EXIST",
			wantMessage: "Routine or Model 'main.default.missing' does not exist.",
		},
		{
			name: "functions delete",
			call: func(ctx context.Context, w *databricks.WorkspaceClient) error {
				return w.Functions.Delete(ctx, catalog.DeleteFunctionRequest{Name: "main.default.missing"})
			},
			wantCode:    "RESOURCE_DOES_NOT_EXIST",
			wantMessage: "Routine or Model 'main.default.missing' does not exist.",
		},
		{
			name: "metastores get",
			call: func(ctx context.Context, w *databricks.WorkspaceClient) error {
				_, err := w.Metastores.Get(ctx, catalog.GetMetastoreRequest{Id: "missing"})
				return err
			},
			wantCode:    "METASTORE_DOES_NOT_EXIST",
			wantMessage: "Metastore 'missing' does not exist.",
		},
		{
			name: "metastores update",
			call: func(ctx context.Context, w *databricks.WorkspaceClient) error {
				_, err := w.Metastores.Update(ctx, catalog.UpdateMetastore{Id: "missing", Owner: "someone"})
				return err
			},
			wantCode:    "METASTORE_DOES_NOT_EXIST",
			wantMessage: "Metastore 'missing' does not exist.",
		},
		{
			name: "metastores delete",
			call: func(ctx context.Context, w *databricks.WorkspaceClient) error {
				return w.Metastores.Delete(ctx, catalog.DeleteMetastoreRequest{Id: "missing"})
			},
			wantCode:    "METASTORE_DOES_NOT_EXIST",
			wantMessage: "Metastore 'missing' does not exist.",
		},
		{
			name: "tables update",
			call: func(ctx context.Context, w *databricks.WorkspaceClient) error {
				return w.Tables.Update(ctx, catalog.UpdateTableRequest{FullName: "main.default.missing", Owner: "someone"})
			},
			wantCode:    "TABLE_DOES_NOT_EXIST",
			wantMessage: "Table 'main.default.missing' does not exist.",
		},
		{
			name: "tables delete",
			call: func(ctx context.Context, w *databricks.WorkspaceClient) error {
				return w.Tables.Delete(ctx, catalog.DeleteTableRequest{FullName: "main.default.missing"})
			},
			wantCode:    "TABLE_DOES_NOT_EXIST",
			wantMessage: "Table 'main.default.missing' does not exist.",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.call(t.Context(), newUCWorkspace(t))
			require.ErrorIs(t, err, apierr.ErrNotFound)
			apiErr, ok := errors.AsType[*apierr.APIError](err)
			require.True(t, ok)
			assert.Equal(t, tt.wantCode, apiErr.ErrorCode)
			assert.Equal(t, tt.wantMessage, apiErr.Message)
		})
	}
}

// TestVolumesRejectMalformedNames calls each volume route that takes a full name on a name of
// fewer than three parts or with an empty part, which UC rejects before it looks the volume up,
// creates a volume without a name, and creates and renames one to a name that would leave such a
// full name.
func TestVolumesRejectMalformedNames(t *testing.T) {
	const invalid = " is not a valid name. Valid names cannot contain spaces, periods, forward slashes, or control characters."
	tests := []struct {
		name        string
		call        func(ctx context.Context, w *databricks.WorkspaceClient) error
		wantMessage string
	}{
		{
			name: "read with one part",
			call: func(ctx context.Context, w *databricks.WorkspaceClient) error {
				_, err := w.Volumes.Read(ctx, catalog.ReadVolumeRequest{Name: "invalid"})
				return err
			},
			wantMessage: "Invalid input: RPC GetVolume Field managedcatalog.volume.GetVolume.full_name_arg: name" + invalid,
		},
		{
			name: "read with two parts",
			call: func(ctx context.Context, w *databricks.WorkspaceClient) error {
				_, err := w.Volumes.Read(ctx, catalog.ReadVolumeRequest{Name: "main.default"})
				return err
			},
			wantMessage: `Invalid input: RPC GetVolume Field managedcatalog.volume.GetVolume.full_name_arg: name "main.default"` + invalid,
		},
		{
			name: "update with one part",
			call: func(ctx context.Context, w *databricks.WorkspaceClient) error {
				_, err := w.Volumes.Update(ctx, catalog.UpdateVolumeRequestContent{Name: "invalid", Comment: "c"})
				return err
			},
			wantMessage: "Invalid input: RPC UpdateVolume Field managedcatalog.volume.UpdateVolume.full_name_arg: name" + invalid,
		},
		{
			name: "delete with two parts",
			call: func(ctx context.Context, w *databricks.WorkspaceClient) error {
				return w.Volumes.Delete(ctx, catalog.DeleteVolumeRequest{Name: "main.default"})
			},
			wantMessage: `Invalid input: RPC DeleteVolume Field managedcatalog.volume.DeleteVolume.full_name_arg: name "main.default"` + invalid,
		},
		{
			name: "delete with an empty part",
			call: func(ctx context.Context, w *databricks.WorkspaceClient) error {
				return w.Volumes.Delete(ctx, catalog.DeleteVolumeRequest{Name: "main..files"})
			},
			wantMessage: `Invalid input: RPC DeleteVolume Field managedcatalog.volume.DeleteVolume.full_name_arg: name "main..files"` + invalid,
		},
		{
			name: "create without a name",
			call: func(ctx context.Context, w *databricks.WorkspaceClient) error {
				_, err := w.Volumes.Create(ctx, catalog.CreateVolumeRequestContent{CatalogName: "main", SchemaName: "default", VolumeType: catalog.VolumeTypeManaged})
				return err
			},
			wantMessage: `Invalid input: RPC CreateVolume Field managedcatalog.volume.VolumeInfo.name: name ""` + invalid,
		},
		{
			name: "create with a name that starts with a dot",
			call: func(ctx context.Context, w *databricks.WorkspaceClient) error {
				_, err := w.Volumes.Create(ctx, catalog.CreateVolumeRequestContent{Name: ".files", CatalogName: "main", SchemaName: "default", VolumeType: catalog.VolumeTypeManaged})
				return err
			},
			wantMessage: `Invalid input: RPC CreateVolume Field managedcatalog.volume.VolumeInfo.name: name ".files"` + invalid,
		},
		{
			name: "rename to a name that starts with a dot",
			call: func(ctx context.Context, w *databricks.WorkspaceClient) error {
				if _, err := w.Schemas.Create(ctx, catalog.CreateSchema{Name: "default", CatalogName: "main"}); err != nil {
					return err
				}
				if _, err := w.Volumes.Create(ctx, catalog.CreateVolumeRequestContent{Name: "files", CatalogName: "main", SchemaName: "default", VolumeType: catalog.VolumeTypeManaged}); err != nil {
					return err
				}
				_, err := w.Volumes.Update(ctx, catalog.UpdateVolumeRequestContent{Name: "main.default.files", NewName: ".files"})
				return err
			},
			wantMessage: `Invalid input: RPC UpdateVolume Field managedcatalog.volume.UpdateVolume.new_name: name ".files"` + invalid,
		},
		{
			// UC validates the request before it looks the volume up.
			name: "rename a missing volume to a name that starts with a dot",
			call: func(ctx context.Context, w *databricks.WorkspaceClient) error {
				_, err := w.Volumes.Update(ctx, catalog.UpdateVolumeRequestContent{Name: "main.default.missing", NewName: ".files"})
				return err
			},
			wantMessage: `Invalid input: RPC UpdateVolume Field managedcatalog.volume.UpdateVolume.new_name: name ".files"` + invalid,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.call(t.Context(), newUCWorkspace(t))
			apiErr, ok := errors.AsType[*apierr.APIError](err)
			require.True(t, ok, err)
			assert.Equal(t, 400, apiErr.StatusCode)
			assert.Equal(t, "INVALID_PARAMETER_VALUE", apiErr.ErrorCode)
			assert.Equal(t, tt.wantMessage, apiErr.Message)
		})
	}
}

// TestVolumesNeedTheirSchema checks that a create, list, read, update or delete in a schema that
// doesn't exist is UC's 404, and that the failed create stores neither the volume nor its path.
func TestVolumesNeedTheirSchema(t *testing.T) {
	w := newUCWorkspace(t)
	ctx := t.Context()
	create := catalog.CreateVolumeRequestContent{Name: "v", CatalogName: "main", SchemaName: "default", VolumeType: catalog.VolumeTypeManaged}
	list := catalog.ListVolumesRequest{CatalogName: "main", SchemaName: "default"}

	_, err := w.Volumes.Create(ctx, create)
	assertSchemaDoesNotExist(t, err, "main.default")
	_, err = w.Volumes.ListAll(ctx, list)
	assertSchemaDoesNotExist(t, err, "main.default")
	// UC looks the schema up before the volume.
	_, err = w.Volumes.Read(ctx, catalog.ReadVolumeRequest{Name: "main.default.v"})
	assertSchemaDoesNotExist(t, err, "main.default")
	_, err = w.Volumes.Update(ctx, catalog.UpdateVolumeRequestContent{Name: "main.default.v", Comment: "c"})
	assertSchemaDoesNotExist(t, err, "main.default")
	err = w.Volumes.Delete(ctx, catalog.DeleteVolumeRequest{Name: "main.default.v"})
	assertSchemaDoesNotExist(t, err, "main.default")

	_, err = w.Schemas.Create(ctx, catalog.CreateSchema{Name: "default", CatalogName: "main"})
	require.NoError(t, err)
	volumes, err := w.Volumes.ListAll(ctx, list)
	require.NoError(t, err)
	assert.Empty(t, volumes)
	err = w.Files.GetDirectoryMetadata(ctx, files.GetDirectoryMetadataRequest{DirectoryPath: "/Volumes/main/default/v"})
	assert.ErrorIs(t, err, apierr.ErrNotFound)

	// UC finds the schema case-insensitively.
	create.CatalogName, create.SchemaName = "MAIN", "Default"
	_, err = w.Volumes.Create(ctx, create)
	require.NoError(t, err)
}

func assertSchemaDoesNotExist(t *testing.T, err error, fullName string) {
	t.Helper()
	require.ErrorIs(t, err, apierr.ErrNotFound)
	apiErr, ok := errors.AsType[*apierr.APIError](err)
	require.True(t, ok)
	assert.Equal(t, "SCHEMA_DOES_NOT_EXIST", apiErr.ErrorCode)
	assert.Equal(t, "Schema '"+fullName+"' does not exist.", apiErr.Message)
}

func TestConnectionsGetUpdateDelete(t *testing.T) {
	w := newUCWorkspace(t)
	ctx := t.Context()
	_, err := w.Connections.Create(ctx, catalog.CreateConnection{
		Name:           "conn",
		ConnectionType: catalog.ConnectionTypePostgresql,
		Options:        map[string]string{"host": "db.example.test"},
	})
	require.NoError(t, err)

	got, err := w.Connections.Get(ctx, catalog.GetConnectionRequest{Name: "CONN"})
	require.NoError(t, err)
	assert.Equal(t, "conn", got.Name)

	// An update without options keeps the connection's options.
	updated, err := w.Connections.Update(ctx, catalog.UpdateConnection{Name: "conn", Owner: "someone"})
	require.NoError(t, err)
	assert.Equal(t, "someone", updated.Owner)
	assert.Equal(t, map[string]string{"host": "db.example.test"}, updated.Options)

	// New options replace the old ones, without the credentials among them.
	updated, err = w.Connections.Update(ctx, catalog.UpdateConnection{
		Name:    "conn",
		Options: map[string]string{"port": "5432", "password": "secret"},
	})
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"port": "5432"}, updated.Options)
	assert.Equal(t, "someone", updated.Owner)

	_, err = w.Connections.Update(ctx, catalog.UpdateConnection{Name: "conn", NewName: "renamed"})
	require.NoError(t, err)
	_, err = w.Connections.Get(ctx, catalog.GetConnectionRequest{Name: "conn"})
	assert.ErrorIs(t, err, apierr.ErrResourceDoesNotExist)
	listed, err := w.Connections.ListAll(ctx, catalog.ListConnectionsRequest{})
	require.NoError(t, err)
	require.Len(t, listed, 1)
	assert.Equal(t, "renamed", listed[0].FullName)
	assert.Equal(t, "someone", listed[0].Owner)

	require.NoError(t, w.Connections.Delete(ctx, catalog.DeleteConnectionRequest{Name: "Renamed"}))
	listed, err = w.Connections.ListAll(ctx, catalog.ListConnectionsRequest{})
	require.NoError(t, err)
	assert.Empty(t, listed)
}

func TestConnectionsRenameStaysInItsSchema(t *testing.T) {
	w := newUCWorkspace(t)
	ctx := t.Context()
	for _, name := range []string{"conn", "taken"} {
		_, err := w.Connections.Create(ctx, catalog.CreateConnection{Name: name, ConnectionType: catalog.ConnectionTypePostgresql, Parent: "schemas/main.default"})
		require.NoError(t, err)
	}

	_, err := w.Connections.Update(ctx, catalog.UpdateConnection{Name: "main.default.conn", NewName: "taken"})
	assert.ErrorIs(t, err, apierr.ErrResourceAlreadyExists)

	renamed, err := w.Connections.Update(ctx, catalog.UpdateConnection{Name: "main.default.conn", NewName: "renamed"})
	require.NoError(t, err)
	assert.Equal(t, "renamed", renamed.Name)
	assert.Equal(t, "main.default.renamed", renamed.FullName)
	got, err := w.Connections.Get(ctx, catalog.GetConnectionRequest{Name: "main.default.renamed"})
	require.NoError(t, err)
	assert.Equal(t, renamed.ConnectionId, got.ConnectionId)
}

func TestFunctionsGetUpdateDelete(t *testing.T) {
	w := newUCWorkspace(t)
	ctx := t.Context()
	_, err := w.Functions.Create(ctx, catalog.CreateFunctionRequest{FunctionInfo: catalog.CreateFunction{Name: "add_one", CatalogName: "main", SchemaName: "default", RoutineDefinition: "x + 1"}})
	require.NoError(t, err)

	got, err := w.Functions.Get(ctx, catalog.GetFunctionRequest{Name: "MAIN.default.add_one"})
	require.NoError(t, err)
	assert.Equal(t, "x + 1", got.RoutineDefinition)

	updated, err := w.Functions.Update(ctx, catalog.UpdateFunction{Name: "main.default.add_one", Owner: "someone"})
	require.NoError(t, err)
	assert.Equal(t, "someone", updated.Owner)
	assert.Equal(t, "x + 1", updated.RoutineDefinition)
	got, err = w.Functions.Get(ctx, catalog.GetFunctionRequest{Name: "main.default.add_one"})
	require.NoError(t, err)
	assert.Equal(t, "someone", got.Owner)

	require.NoError(t, w.Functions.Delete(ctx, catalog.DeleteFunctionRequest{Name: "main.default.ADD_ONE", Force: true}))
	listed, err := w.Functions.ListAll(ctx, catalog.ListFunctionsRequest{CatalogName: "main", SchemaName: "default"})
	require.NoError(t, err)
	assert.Empty(t, listed)
}

func TestMetastoresGetUpdateDelete(t *testing.T) {
	w := newUCWorkspace(t)
	ctx := t.Context()
	created, err := w.Metastores.Create(ctx, catalog.CreateMetastore{Name: "mymetastore", Region: "us-west-2", ExternalAccessEnabled: true})
	require.NoError(t, err)

	got, err := w.Metastores.Get(ctx, catalog.GetMetastoreRequest{Id: created.MetastoreId})
	require.NoError(t, err)
	assert.Equal(t, "mymetastore", got.Name)

	updated, err := w.Metastores.Update(ctx, catalog.UpdateMetastore{
		Id:                    created.MetastoreId,
		NewName:               "renamed",
		ExternalAccessEnabled: false,
		ForceSendFields:       []string{"ExternalAccessEnabled"},
	})
	require.NoError(t, err)
	assert.Equal(t, "renamed", updated.Name)
	assert.False(t, updated.ExternalAccessEnabled)
	assert.Equal(t, "us-west-2", updated.Region)

	tagSecurable(t, w, "metastores", created.MetastoreId)
	grantSelect(t, w, "metastore", created.MetastoreId)
	require.Len(t, securableGrants(t, w, "metastore", created.MetastoreId), 1)
	require.NoError(t, w.Metastores.Delete(ctx, catalog.DeleteMetastoreRequest{Id: created.MetastoreId, Force: true}))
	listed, err := w.Metastores.ListAll(ctx, catalog.ListMetastoresRequest{})
	require.NoError(t, err)
	// Only the workspace's own metastore is left.
	require.Len(t, listed, 1)
	assert.NotEqual(t, created.MetastoreId, listed[0].MetastoreId)
	assert.Empty(t, securableGrants(t, w, "metastore", created.MetastoreId))
	assert.Empty(t, securableTags(t, w, "metastores", created.MetastoreId))
}

func TestMetastoresDeleteOfTheWorkspaceMetastore(t *testing.T) {
	w := newUCWorkspace(t)
	ctx := t.Context()
	current, err := w.Metastores.Current(ctx)
	require.NoError(t, err)

	err = w.Metastores.Delete(ctx, catalog.DeleteMetastoreRequest{Id: current.MetastoreId, Force: true})
	assert.ErrorIs(t, err, apierr.ErrNotImplemented)
	_, err = w.Metastores.Get(ctx, catalog.GetMetastoreRequest{Id: current.MetastoreId})
	assert.NoError(t, err)
}

// TestUnityCatalogDeletesDropGrants deletes and recreates each securable that a grant names.
func TestUnityCatalogDeletesDropGrants(t *testing.T) {
	tests := []struct {
		name          string
		securableType string
		entityType    string
		fullName      string
		create        func(ctx context.Context, w *databricks.WorkspaceClient) error
		remove        func(ctx context.Context, w *databricks.WorkspaceClient) error
	}{
		{
			name:          "connection",
			securableType: "connection",
			entityType:    "connections",
			fullName:      "conn",
			create: func(ctx context.Context, w *databricks.WorkspaceClient) error {
				_, err := w.Connections.Create(ctx, catalog.CreateConnection{Name: "conn", ConnectionType: catalog.ConnectionTypePostgresql})
				return err
			},
			remove: func(ctx context.Context, w *databricks.WorkspaceClient) error {
				return w.Connections.Delete(ctx, catalog.DeleteConnectionRequest{Name: "conn"})
			},
		},
		{
			name:          "function",
			securableType: "function",
			entityType:    "functions",
			fullName:      "main.default.f",
			create: func(ctx context.Context, w *databricks.WorkspaceClient) error {
				_, err := w.Functions.Create(ctx, catalog.CreateFunctionRequest{FunctionInfo: catalog.CreateFunction{Name: "f", CatalogName: "main", SchemaName: "default"}})
				return err
			},
			remove: func(ctx context.Context, w *databricks.WorkspaceClient) error {
				return w.Functions.Delete(ctx, catalog.DeleteFunctionRequest{Name: "main.default.f"})
			},
		},
		{
			name:          "table",
			securableType: "table",
			entityType:    "tables",
			fullName:      "main.default.t",
			create: func(ctx context.Context, w *databricks.WorkspaceClient) error {
				_, err := w.Tables.Create(ctx, catalog.CreateTableRequest{Name: "t", CatalogName: "main", SchemaName: "default", TableType: catalog.TableTypeExternal})
				return err
			},
			remove: func(ctx context.Context, w *databricks.WorkspaceClient) error {
				return w.Tables.Delete(ctx, catalog.DeleteTableRequest{FullName: "main.default.t"})
			},
		},
		{
			name:          "volume",
			securableType: "volume",
			entityType:    "volumes",
			fullName:      "main.default.v",
			create: func(ctx context.Context, w *databricks.WorkspaceClient) error {
				_, err := w.Volumes.Create(ctx, catalog.CreateVolumeRequestContent{Name: "v", CatalogName: "main", SchemaName: "default", VolumeType: catalog.VolumeTypeManaged})
				return err
			},
			remove: func(ctx context.Context, w *databricks.WorkspaceClient) error {
				return w.Volumes.Delete(ctx, catalog.DeleteVolumeRequest{Name: "main.default.v"})
			},
		},
		{
			// The grants API names a registered model as a function.
			name:          "registered model",
			securableType: "function",
			entityType:    "models",
			fullName:      "main.default.m",
			create: func(ctx context.Context, w *databricks.WorkspaceClient) error {
				_, err := w.RegisteredModels.Create(ctx, catalog.CreateRegisteredModelRequest{Name: "m", CatalogName: "main", SchemaName: "default"})
				return err
			},
			remove: func(ctx context.Context, w *databricks.WorkspaceClient) error {
				return w.RegisteredModels.Delete(ctx, catalog.DeleteRegisteredModelRequest{FullName: "main.default.m"})
			},
		},
		{
			name:          "external location",
			securableType: "external_location",
			entityType:    "external-locations",
			fullName:      "MyLoc",
			create: func(ctx context.Context, w *databricks.WorkspaceClient) error {
				_, err := w.ExternalLocations.Create(ctx, catalog.CreateExternalLocation{
					Name:           "MyLoc",
					Url:            "s3://bucket/loc",
					CredentialName: "cred",
				})
				return err
			},
			remove: func(ctx context.Context, w *databricks.WorkspaceClient) error {
				req := catalog.DeleteExternalLocationRequest{Name: "MyLoc"}
				return w.ExternalLocations.Delete(ctx, req)
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := newUCWorkspace(t)
			ctx := t.Context()
			// The securables in a schema sit in main.default.
			_, err := w.Schemas.Create(ctx, catalog.CreateSchema{Name: "default", CatalogName: "main"})
			require.NoError(t, err)
			require.NoError(t, tt.create(ctx, w))
			tagSecurable(t, w, tt.entityType, strings.ToUpper(tt.fullName))
			require.Len(t, securableTags(t, w, tt.entityType, tt.fullName), 1)

			// The grant names the securable in another case, which UC accepts.
			_, err = w.Grants.Update(ctx, catalog.UpdatePermissions{SecurableType: tt.securableType, FullName: strings.ToUpper(tt.fullName), Changes: []catalog.PermissionsChange{
				{Principal: "a", Add: []catalog.Privilege{catalog.PrivilegeAllPrivileges}},
			}})
			require.NoError(t, err)
			grants, err := w.Grants.ListAll(ctx, catalog.ListPrivilegeAssignmentsRequest{SecurableType: tt.securableType, FullName: tt.fullName})
			require.NoError(t, err)
			require.Len(t, grants, 1)

			require.NoError(t, tt.remove(ctx, w))
			require.NoError(t, tt.create(ctx, w))
			grants, err = w.Grants.ListAll(ctx, catalog.ListPrivilegeAssignmentsRequest{SecurableType: tt.securableType, FullName: tt.fullName})
			require.NoError(t, err)
			assert.Empty(t, grants)
			assert.Empty(t, securableTags(t, w, tt.entityType, tt.fullName))
		})
	}
}

// securableGrants lists the grants on a securable.
func securableGrants(t *testing.T, w *databricks.WorkspaceClient, securableType, fullName string) []catalog.PrivilegeAssignment {
	grants, err := w.Grants.ListAll(t.Context(), catalog.ListPrivilegeAssignmentsRequest{SecurableType: securableType, FullName: fullName})
	require.NoError(t, err)
	return grants
}

// grantSelect grants a principal SELECT on a securable.
func grantSelect(t *testing.T, w *databricks.WorkspaceClient, securableType, fullName string) {
	_, err := w.Grants.Update(t.Context(), catalog.UpdatePermissions{SecurableType: securableType, FullName: fullName, Changes: []catalog.PermissionsChange{
		{Principal: "a", Add: []catalog.Privilege{catalog.PrivilegeSelect}},
	}})
	require.NoError(t, err)
}

func TestGrantsFollowTheirSchema(t *testing.T) {
	w := newUCWorkspace(t)
	ctx := t.Context()
	_, err := w.Schemas.Create(ctx, catalog.CreateSchema{Name: "default", CatalogName: "main"})
	require.NoError(t, err)
	_, err = w.Tables.Create(ctx, catalog.CreateTableRequest{Name: "t", CatalogName: "main", SchemaName: "default", TableType: catalog.TableTypeExternal})
	require.NoError(t, err)
	grantSelect(t, w, "schema", "main.default")
	grantSelect(t, w, "table", "main.default.t")

	// The schema's grants and its table's move with the renamed schema.
	_, err = w.Schemas.Update(ctx, catalog.UpdateSchema{FullName: "main.default", NewName: "other"})
	require.NoError(t, err)
	assert.Len(t, securableGrants(t, w, "schema", "main.other"), 1)
	assert.Len(t, securableGrants(t, w, "table", "main.other.t"), 1)
	assert.Empty(t, securableGrants(t, w, "schema", "main.default"))
	assert.Empty(t, securableGrants(t, w, "table", "main.default.t"))

	// A forced delete of the schema drops them, so a recreated schema and table start
	// with none.
	require.NoError(t, w.Schemas.Delete(ctx, catalog.DeleteSchemaRequest{FullName: "main.other", Force: true}))
	_, err = w.Schemas.Create(ctx, catalog.CreateSchema{Name: "other", CatalogName: "main"})
	require.NoError(t, err)
	_, err = w.Tables.Create(ctx, catalog.CreateTableRequest{Name: "t", CatalogName: "main", SchemaName: "other", TableType: catalog.TableTypeExternal})
	require.NoError(t, err)
	assert.Empty(t, securableGrants(t, w, "schema", "main.other"))
	assert.Empty(t, securableGrants(t, w, "table", "main.other.t"))
}

func TestGrantsFollowTheirCatalog(t *testing.T) {
	w := newUCWorkspace(t)
	ctx := t.Context()
	_, err := w.Catalogs.Create(ctx, catalog.CreateCatalog{Name: "mycatalog"})
	require.NoError(t, err)
	_, err = w.Schemas.Create(ctx, catalog.CreateSchema{Name: "s", CatalogName: "mycatalog"})
	require.NoError(t, err)
	grantSelect(t, w, "catalog", "mycatalog")
	grantSelect(t, w, "schema", "mycatalog.s")
	// An external location has no parent, even when its name starts with the catalog's.
	grantSelect(t, w, "external_location", "mycatalog.loc")
	grantSelect(t, w, "external_location", "renamed.loc")

	_, err = w.Catalogs.Update(ctx, catalog.UpdateCatalog{Name: "mycatalog", NewName: "renamed"})
	require.NoError(t, err)
	assert.Len(t, securableGrants(t, w, "catalog", "renamed"), 1)
	assert.Len(t, securableGrants(t, w, "schema", "renamed.s"), 1)
	assert.Empty(t, securableGrants(t, w, "catalog", "mycatalog"))
	assert.Len(t, securableGrants(t, w, "external_location", "mycatalog.loc"), 1)

	require.NoError(t, w.Catalogs.Delete(ctx, catalog.DeleteCatalogRequest{Name: "renamed", Force: true}))
	_, err = w.Catalogs.Create(ctx, catalog.CreateCatalog{Name: "renamed"})
	require.NoError(t, err)
	assert.Empty(t, securableGrants(t, w, "catalog", "renamed"))
	assert.Empty(t, securableGrants(t, w, "schema", "renamed.s"))
	assert.Len(t, securableGrants(t, w, "external_location", "renamed.loc"), 1)
}

// TestUnityCatalogRenamesMoveGrants renames each securable that a grant names.
func TestUnityCatalogRenamesMoveGrants(t *testing.T) {
	tests := []struct {
		name          string
		securableType string
		entityType    string
		oldName       string
		newName       string
		create        func(ctx context.Context, w *databricks.WorkspaceClient) error
		rename        func(ctx context.Context, w *databricks.WorkspaceClient) error
	}{
		{
			name:          "connection",
			securableType: "connection",
			entityType:    "connections",
			oldName:       "conn",
			newName:       "renamed",
			create: func(ctx context.Context, w *databricks.WorkspaceClient) error {
				_, err := w.Connections.Create(ctx, catalog.CreateConnection{Name: "conn", ConnectionType: catalog.ConnectionTypePostgresql})
				return err
			},
			rename: func(ctx context.Context, w *databricks.WorkspaceClient) error {
				_, err := w.Connections.Update(ctx, catalog.UpdateConnection{Name: "conn", NewName: "renamed"})
				return err
			},
		},
		{
			name:          "volume",
			securableType: "volume",
			entityType:    "volumes",
			oldName:       "main.default.v",
			newName:       "main.default.w",
			create: func(ctx context.Context, w *databricks.WorkspaceClient) error {
				_, err := w.Volumes.Create(ctx, catalog.CreateVolumeRequestContent{Name: "v", CatalogName: "main", SchemaName: "default", VolumeType: catalog.VolumeTypeManaged})
				return err
			},
			rename: func(ctx context.Context, w *databricks.WorkspaceClient) error {
				_, err := w.Volumes.Update(ctx, catalog.UpdateVolumeRequestContent{Name: "main.default.v", NewName: "w"})
				return err
			},
		},
		{
			// The grants API names a registered model as a function.
			name:          "registered model",
			securableType: "function",
			entityType:    "models",
			oldName:       "main.default.m",
			newName:       "main.default.n",
			create: func(ctx context.Context, w *databricks.WorkspaceClient) error {
				_, err := w.RegisteredModels.Create(ctx, catalog.CreateRegisteredModelRequest{Name: "m", CatalogName: "main", SchemaName: "default"})
				return err
			},
			rename: func(ctx context.Context, w *databricks.WorkspaceClient) error {
				_, err := w.RegisteredModels.Update(ctx, catalog.UpdateRegisteredModelRequest{FullName: "main.default.m", NewName: "n"})
				return err
			},
		},
		{
			name:          "registered model through name",
			securableType: "function",
			entityType:    "registered-models",
			oldName:       "main.default.m",
			newName:       "main.default.n",
			create: func(ctx context.Context, w *databricks.WorkspaceClient) error {
				_, err := w.RegisteredModels.Create(ctx, catalog.CreateRegisteredModelRequest{Name: "m", CatalogName: "main", SchemaName: "default"})
				return err
			},
			rename: func(ctx context.Context, w *databricks.WorkspaceClient) error {
				_, err := w.RegisteredModels.Update(ctx, catalog.UpdateRegisteredModelRequest{FullName: "main.default.m", Name: "n"})
				return err
			},
		},
		{
			name:          "external location",
			securableType: "external_location",
			entityType:    "external-locations",
			oldName:       "loc",
			newName:       "renamed",
			create: func(ctx context.Context, w *databricks.WorkspaceClient) error {
				_, err := w.ExternalLocations.Create(ctx, catalog.CreateExternalLocation{Name: "loc", Url: "s3://bucket/loc", CredentialName: "cred"})
				return err
			},
			rename: func(ctx context.Context, w *databricks.WorkspaceClient) error {
				_, err := w.ExternalLocations.Update(ctx, catalog.UpdateExternalLocation{Name: "loc", NewName: "renamed"})
				return err
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := newUCWorkspace(t)
			// The securables in a schema sit in main.default.
			_, err := w.Schemas.Create(t.Context(), catalog.CreateSchema{Name: "default", CatalogName: "main"})
			require.NoError(t, err)
			require.NoError(t, tt.create(t.Context(), w))
			tagSecurable(t, w, tt.entityType, tt.oldName)
			// ALL_PRIVILEGES applies to every securable type, unlike SELECT.
			_, err = w.Grants.Update(t.Context(), catalog.UpdatePermissions{SecurableType: tt.securableType, FullName: tt.oldName, Changes: []catalog.PermissionsChange{
				{Principal: "a", Add: []catalog.Privilege{catalog.PrivilegeAllPrivileges}},
			}})
			require.NoError(t, err)

			require.NoError(t, tt.rename(t.Context(), w))
			assert.Empty(t, securableTags(t, w, tt.entityType, tt.oldName))
			tags := securableTags(t, w, tt.entityType, tt.newName)
			require.Len(t, tags, 1)
			assert.Equal(t, tt.newName, tags[0].EntityName)

			grants := securableGrants(t, w, tt.securableType, tt.newName)
			require.Len(t, grants, 1)
			assert.Equal(t, "a", grants[0].Principal)
			assert.Empty(t, securableGrants(t, w, tt.securableType, tt.oldName))
		})
	}
}

func TestTablesExistsUpdateDelete(t *testing.T) {
	w := newUCWorkspace(t)
	ctx := t.Context()
	_, err := w.Tables.Create(ctx, catalog.CreateTableRequest{Name: "trips", CatalogName: "main", SchemaName: "default", TableType: catalog.TableTypeExternal, StorageLocation: "s3://bucket/trips"})
	require.NoError(t, err)

	exists, err := w.Tables.Exists(ctx, catalog.ExistsRequest{FullName: "MAIN.default.trips"})
	require.NoError(t, err)
	assert.True(t, exists.TableExists)
	exists, err = w.Tables.Exists(ctx, catalog.ExistsRequest{FullName: "main.default.other"})
	require.NoError(t, err)
	assert.False(t, exists.TableExists)

	require.NoError(t, w.Tables.Update(ctx, catalog.UpdateTableRequest{FullName: "main.default.TRIPS", Owner: "someone"}))
	table, err := w.Tables.Get(ctx, catalog.GetTableRequest{FullName: "main.default.trips"})
	require.NoError(t, err)
	assert.Equal(t, "someone", table.Owner)
	assert.Equal(t, "s3://bucket/trips", table.StorageLocation)

	require.NoError(t, w.Tables.Delete(ctx, catalog.DeleteTableRequest{FullName: "main.default.trips"}))
	exists, err = w.Tables.Exists(ctx, catalog.ExistsRequest{FullName: "main.default.trips"})
	require.NoError(t, err)
	assert.False(t, exists.TableExists)
	// Get makes up a table only for a name that no table ever had.
	_, err = w.Tables.Get(ctx, catalog.GetTableRequest{FullName: "main.default.TRIPS"})
	assert.ErrorIs(t, err, apierr.ErrNotFound)
	listed, err := w.Tables.ListAll(ctx, catalog.ListTablesRequest{CatalogName: "main", SchemaName: "default"})
	require.NoError(t, err)
	assert.Empty(t, listed)
}

func TestTablesGetAfterSchemaRenameAndForcedDelete(t *testing.T) {
	w := newUCWorkspace(t)
	ctx := t.Context()
	_, err := w.Schemas.Create(ctx, catalog.CreateSchema{Name: "default", CatalogName: "main"})
	require.NoError(t, err)
	created, err := w.Tables.Create(ctx, catalog.CreateTableRequest{Name: "t", CatalogName: "main", SchemaName: "default", TableType: catalog.TableTypeExternal})
	require.NoError(t, err)

	_, err = w.Schemas.Update(ctx, catalog.UpdateSchema{FullName: "main.default", NewName: "other"})
	require.NoError(t, err)
	table, err := w.Tables.Get(ctx, catalog.GetTableRequest{FullName: "main.other.t"})
	require.NoError(t, err)
	assert.Equal(t, created.TableId, table.TableId)
	// Get makes up no table for the name the rename moved the table away from.
	_, err = w.Tables.Get(ctx, catalog.GetTableRequest{FullName: "main.default.t"})
	assert.ErrorIs(t, err, apierr.ErrNotFound)

	require.NoError(t, w.Schemas.Delete(ctx, catalog.DeleteSchemaRequest{FullName: "main.other", Force: true}))
	_, err = w.Tables.Get(ctx, catalog.GetTableRequest{FullName: "main.other.t"})
	assert.ErrorIs(t, err, apierr.ErrNotFound)
}
