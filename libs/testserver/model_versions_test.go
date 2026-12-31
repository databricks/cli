package testserver_test

import (
	"net/http"
	"testing"

	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/client"
	"github.com/databricks/databricks-sdk-go/service/catalog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// newModelWithVersions creates main.default.model with the given comment and registers one version per source.
func newModelWithVersions(t *testing.T, comment string, sources ...string) *databricks.WorkspaceClient {
	t.Helper()
	w := newUCWorkspace(t)
	_, err := w.RegisteredModels.Create(t.Context(), catalog.CreateRegisteredModelRequest{Name: "model", CatalogName: "main", SchemaName: "default", Comment: comment})
	require.NoError(t, err)
	for _, source := range sources {
		createModelVersion(t, w, "main.default.model", source)
	}
	return w
}

// createModelVersion registers a version the way the MLflow client does.
func createModelVersion(t *testing.T, w *databricks.WorkspaceClient, fullName, source string) {
	t.Helper()
	c, err := client.New(w.Config)
	require.NoError(t, err)
	err = c.Do(t.Context(), http.MethodPost, "/api/2.0/mlflow/unity-catalog/model-versions/create", nil, nil, map[string]string{"name": fullName, "source": source}, nil)
	require.NoError(t, err)
}

func TestModelVersionsKeepWhatCreateRegistered(t *testing.T) {
	w := newModelWithVersions(t, "", "dbfs:/a", "dbfs:/b")

	versions, err := w.ModelVersions.ListAll(t.Context(), catalog.ListModelVersionsRequest{FullName: "main.default.model"})
	require.NoError(t, err)
	require.Len(t, versions, 2)
	for i, source := range []string{"dbfs:/a", "dbfs:/b"} {
		v := versions[i]
		assert.Equal(t, i+1, v.Version)
		assert.Equal(t, source, v.Source)
		assert.Equal(t, "model", v.ModelName)
		assert.Equal(t, catalog.ModelVersionInfoStatusPendingRegistration, v.Status)
		assert.NotEmpty(t, v.Id)
		assert.NotEmpty(t, v.CreatedBy)
		assert.NotZero(t, v.CreatedAt)
		assert.Contains(t, v.StorageLocation, "/versions/"+v.Id)
	}
	assert.NotEqual(t, versions[0].Id, versions[1].Id)

	got, err := w.ModelVersions.Get(t.Context(), catalog.GetModelVersionRequest{FullName: "main.default.model", Version: 2})
	require.NoError(t, err)
	assert.Equal(t, versions[1], *got)

	_, err = w.ModelVersions.Get(t.Context(), catalog.GetModelVersionRequest{FullName: "main.default.model", Version: 9})
	assert.ErrorContains(t, err, "Model version '9' does not exist.")
	_, err = w.ModelVersions.Get(t.Context(), catalog.GetModelVersionRequest{FullName: "main.default.other", Version: 1})
	assert.ErrorContains(t, err, "Routine or Model 'main.default.other' does not exist.")
}

func TestModelVersionsListAliasesOnlyWhenAsked(t *testing.T) {
	w := newModelWithVersions(t, "", "dbfs:/a", "dbfs:/b")
	alias, err := w.RegisteredModels.SetAlias(t.Context(), catalog.SetRegisteredModelAliasRequest{FullName: "main.default.model", Alias: "champion", VersionNum: 1})
	require.NoError(t, err)

	plain, err := w.ModelVersions.Get(t.Context(), catalog.GetModelVersionRequest{FullName: "main.default.model", Version: 1})
	require.NoError(t, err)
	assert.Empty(t, plain.Aliases)

	withAliases, err := w.ModelVersions.Get(t.Context(), catalog.GetModelVersionRequest{FullName: "main.default.model", Version: 1, IncludeAliases: true})
	require.NoError(t, err)
	assertVersionAlias(t, withAliases.Aliases, alias.Id)

	byAlias, err := w.ModelVersions.GetByAlias(t.Context(), catalog.GetByAliasRequest{FullName: "main.default.model", Alias: "champion", IncludeAliases: true})
	require.NoError(t, err)
	assert.Equal(t, 1, byAlias.Version)
	assertVersionAlias(t, byAlias.Aliases, alias.Id)

	other, err := w.ModelVersions.Get(t.Context(), catalog.GetModelVersionRequest{FullName: "main.default.model", Version: 2, IncludeAliases: true})
	require.NoError(t, err)
	assert.Empty(t, other.Aliases)

	_, err = w.ModelVersions.GetByAlias(t.Context(), catalog.GetByAliasRequest{FullName: "main.default.model", Alias: "missing"})
	assert.ErrorContains(t, err, "Registered Model Alias 'missing' does not exist.")
}

// assertVersionAlias checks that aliases is the champion alias of version 1, with only the fields UC gives the alias
// of a version: its name, version and ID.
func assertVersionAlias(t *testing.T, aliases []catalog.RegisteredModelAlias, id string) {
	t.Helper()
	require.Len(t, aliases, 1)
	assert.Equal(t, "champion", aliases[0].AliasName)
	assert.Equal(t, 1, aliases[0].VersionNum)
	assert.Equal(t, id, aliases[0].Id)
	assert.Empty(t, aliases[0].ModelName)
	assert.Empty(t, aliases[0].CatalogName)
	assert.Empty(t, aliases[0].SchemaName)
}

func TestModelVersionsUpdateOnlyTheComment(t *testing.T) {
	w := newModelWithVersions(t, "model comment", "dbfs:/a")

	updated, err := w.ModelVersions.Update(t.Context(), catalog.UpdateModelVersionRequest{FullName: "main.default.model", Version: 1, Comment: "first"})
	require.NoError(t, err)
	assert.Equal(t, "first", updated.Comment)
	assert.Equal(t, "dbfs:/a", updated.Source)
	assert.Greater(t, updated.UpdatedAt, updated.CreatedAt)

	got, err := w.ModelVersions.Get(t.Context(), catalog.GetModelVersionRequest{FullName: "main.default.model", Version: 1})
	require.NoError(t, err)
	assert.Equal(t, *updated, *got)

	// A payload without a comment gives the version the model's comment and changes nothing else.
	c, err := client.New(w.Config)
	require.NoError(t, err)
	var fromModel catalog.ModelVersionInfo
	err = c.Do(t.Context(), http.MethodPatch, "/api/2.1/unity-catalog/models/main.default.model/versions/1", nil, nil, map[string]string{"source": "dbfs:/b"}, &fromModel)
	require.NoError(t, err)
	assert.Equal(t, "model comment", fromModel.Comment)
	assert.Equal(t, "dbfs:/a", fromModel.Source)

	// An update that changes nothing keeps the version's last update time.
	unchanged, err := w.ModelVersions.Update(t.Context(), catalog.UpdateModelVersionRequest{FullName: "main.default.model", Version: 1, Comment: "model comment"})
	require.NoError(t, err)
	assert.Equal(t, fromModel.UpdatedAt, unchanged.UpdatedAt)

	err = c.Do(t.Context(), http.MethodPatch, "/api/2.1/unity-catalog/models/main.default.model/versions/1", nil, nil, map[string]any{}, nil)
	assert.ErrorContains(t, err, "UpdateModelVersion Nothing to update.")
}

func TestModelVersionsDeleteTakesTheirAliases(t *testing.T) {
	w := newModelWithVersions(t, "", "dbfs:/a", "dbfs:/b")
	_, err := w.RegisteredModels.SetAlias(t.Context(), catalog.SetRegisteredModelAliasRequest{FullName: "main.default.model", Alias: "champion", VersionNum: 2})
	require.NoError(t, err)

	require.NoError(t, w.ModelVersions.Delete(t.Context(), catalog.DeleteModelVersionRequest{FullName: "main.default.model", Version: 2}))

	versions, err := w.ModelVersions.ListAll(t.Context(), catalog.ListModelVersionsRequest{FullName: "main.default.model"})
	require.NoError(t, err)
	require.Len(t, versions, 1)
	assert.Equal(t, 1, versions[0].Version)
	model, err := w.RegisteredModels.Get(t.Context(), catalog.GetRegisteredModelRequest{FullName: "main.default.model", IncludeAliases: true})
	require.NoError(t, err)
	assert.Empty(t, model.Aliases)

	err = w.ModelVersions.Delete(t.Context(), catalog.DeleteModelVersionRequest{FullName: "main.default.model", Version: 2})
	assert.ErrorContains(t, err, "Model version '2' does not exist.")
	_, err = w.RegisteredModels.SetAlias(t.Context(), catalog.SetRegisteredModelAliasRequest{FullName: "main.default.model", Alias: "champion", VersionNum: 2})
	assert.ErrorContains(t, err, "Model version 2 of registered model main.default.model does not exist.")

	// UC doesn't give a deleted version's number out again.
	createModelVersion(t, w, "main.default.model", "dbfs:/c")
	versions, err = w.ModelVersions.ListAll(t.Context(), catalog.ListModelVersionsRequest{FullName: "main.default.model"})
	require.NoError(t, err)
	require.Len(t, versions, 2)
	assert.Equal(t, 3, versions[1].Version)
}

func TestModelVersionsFollowTheirModel(t *testing.T) {
	w := newUCWorkspace(t)
	_, err := w.Schemas.Create(t.Context(), catalog.CreateSchema{Name: "default", CatalogName: "main"})
	require.NoError(t, err)
	_, err = w.RegisteredModels.Create(t.Context(), catalog.CreateRegisteredModelRequest{Name: "model", CatalogName: "main", SchemaName: "default"})
	require.NoError(t, err)
	createModelVersion(t, w, "main.default.model", "dbfs:/a")
	before, err := w.ModelVersions.Get(t.Context(), catalog.GetModelVersionRequest{FullName: "main.default.model", Version: 1})
	require.NoError(t, err)

	_, err = w.RegisteredModels.Update(t.Context(), catalog.UpdateRegisteredModelRequest{FullName: "main.default.model", NewName: "renamed"})
	require.NoError(t, err)

	// A model created later under the old name starts without versions.
	_, err = w.RegisteredModels.Create(t.Context(), catalog.CreateRegisteredModelRequest{Name: "model", CatalogName: "main", SchemaName: "default"})
	require.NoError(t, err)
	versions, err := w.ModelVersions.ListAll(t.Context(), catalog.ListModelVersionsRequest{FullName: "main.default.model"})
	require.NoError(t, err)
	assert.Empty(t, versions)

	_, err = w.Schemas.Update(t.Context(), catalog.UpdateSchema{FullName: "main.default", NewName: "moved"})
	require.NoError(t, err)

	after, err := w.ModelVersions.Get(t.Context(), catalog.GetModelVersionRequest{FullName: "main.moved.renamed", Version: 1})
	require.NoError(t, err)
	assert.Equal(t, "renamed", after.ModelName)
	assert.Equal(t, "moved", after.SchemaName)
	assert.Equal(t, before.Id, after.Id)
	assert.Equal(t, before.StorageLocation, after.StorageLocation)
}
