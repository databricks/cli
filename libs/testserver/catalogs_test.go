package testserver

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/databricks/databricks-sdk-go/service/catalog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCatalogsCreate_RejectsEmptyName(t *testing.T) {
	workspace := NewFakeWorkspace("http://test", "dbapi123")

	response := workspace.CatalogsCreate(Request{Body: []byte(`{"name": ""}`)})
	assert.Equal(t, 400, response.StatusCode)

	// A stored-but-unreadable catalog under the empty key is the original bug. Asserted
	// before the require below so it is still reported when the rejection is missing.
	assert.Empty(t, workspace.Catalogs)

	body, ok := response.Body.(map[string]string)
	require.True(t, ok)
	assert.Equal(t, "INVALID_PARAMETER_VALUE", body["error_code"])
	assert.Contains(t, body["message"], "is not a valid name")
}

func TestCatalogsCreate_AllowsNonEmptyName(t *testing.T) {
	workspace := NewFakeWorkspace("http://test", "dbapi123")

	response := workspace.CatalogsCreate(Request{Body: []byte(`{"name": "my_catalog"}`)})
	// StatusCode 0 gets converted to 200 by normalizeResponse in the server
	require.Equal(t, 0, response.StatusCode)

	// Read back through the same helper the GET route uses: a mis-keyed store must fail here.
	getResponse := MapGet(workspace, workspace.Catalogs, "my_catalog")
	require.Equal(t, 0, getResponse.StatusCode)

	body, ok := getResponse.Body.(catalog.CatalogInfo)
	require.True(t, ok)
	assert.Equal(t, "my_catalog", body.Name)
	assert.Equal(t, "my_catalog", body.FullName)
}

func TestValidateCustomMaxRetentionHours(t *testing.T) {
	tests := []struct {
		hours    int64
		rejected bool
	}{
		{hours: 0},
		{
			hours:    1,
			rejected: true,
		},
		{
			hours:    7*24 - 1,
			rejected: true,
		},
		{hours: 7 * 24},
		{hours: 30 * 24},
		{
			hours:    30*24 + 1,
			rejected: true,
		},
	}
	for _, tc := range tests {
		response := validateCustomMaxRetentionHours(tc.hours)
		if !tc.rejected {
			assert.Nil(t, response, "hours=%d", tc.hours)
			continue
		}
		require.NotNil(t, response, "hours=%d", tc.hours)
		assert.Equal(t, 400, response.StatusCode, "hours=%d", tc.hours)
	}
}

// UC validates the retention before storing anything, so a rejected update leaves the catalog as it was.
func TestCatalogsUpdate_RejectsRetentionOutOfRange(t *testing.T) {
	workspace := NewFakeWorkspace("http://test", "dbapi123")
	require.Equal(t, 0, workspace.CatalogsCreate(Request{Body: []byte(`{"name": "my_catalog", "comment": "c"}`)}).StatusCode)

	response := workspace.CatalogsUpdate(Request{Body: []byte(`{"comment": "updated", "custom_max_retention_hours": 48}`)}, "my_catalog")
	assert.Equal(t, 400, response.StatusCode)
	assert.Equal(t, "c", workspace.Catalogs["my_catalog"].Comment)
}

// createCatalogRequest sets every field CreateCatalog accepts. Tests below assert
// the fake echoes all of them back and that the request stays exhaustive.
const createCatalogRequest = `{
	"name": "my_catalog",
	"comment": "c",
	"connection_name": "my_connection",
	"custom_max_retention_hours": 240,
	"managed_encryption_settings": {"customer_managed_key_id": "key-1"},
	"options": {"opt": "1"},
	"properties": {"prop": "2"},
	"provider_name": "my_provider",
	"share_name": "my_share",
	"storage_root": "s3://bucket/root"
}`

// jsonFieldNames returns the wire names of the fields typ serializes.
func jsonFieldNames(typ reflect.Type) []string {
	var names []string
	for field := range typ.Fields() {
		name, _, _ := strings.Cut(field.Tag.Get("json"), ",")
		if name == "" || name == "-" {
			continue
		}
		names = append(names, name)
	}
	return names
}

func TestCatalogsCreate_EchoesEveryAcceptedField(t *testing.T) {
	workspace := NewFakeWorkspace("http://test", "dbapi123")

	response := workspace.CatalogsCreate(Request{Body: []byte(createCatalogRequest)})
	assert.Equal(t, 0, response.StatusCode)

	info, ok := response.Body.(catalog.CatalogInfo)
	require.True(t, ok)

	assert.Equal(t, "my_catalog", info.Name)
	assert.Equal(t, "c", info.Comment)
	assert.Equal(t, "my_connection", info.ConnectionName)
	assert.Equal(t, int64(240), info.CustomMaxRetentionHours)
	require.NotNil(t, info.ManagedEncryptionSettings)
	assert.Equal(t, "key-1", info.ManagedEncryptionSettings.CustomerManagedKeyId)
	assert.Equal(t, map[string]string{"opt": "1"}, info.Options)
	assert.Equal(t, map[string]string{"prop": "2"}, info.Properties)
	assert.Equal(t, "my_provider", info.ProviderName)
	assert.Equal(t, "my_share", info.ShareName)
	assert.Equal(t, "s3://bucket/root", info.StorageRoot)
}

// CatalogsCreate builds its response field by field, so a field the SDK adds to
// CreateCatalog is silently dropped until someone extends the literal. Fail here
// instead, where the message points at the field, rather than in a bundle test
// that reports drift on a catalog it just created.
func TestCatalogsCreate_RequestCoversEveryAcceptedField(t *testing.T) {
	var sent map[string]any
	require.NoError(t, json.Unmarshal([]byte(createCatalogRequest), &sent))

	for _, name := range jsonFieldNames(reflect.TypeFor[catalog.CreateCatalog]()) {
		assert.Contains(t, sent, name)
	}
}

// UC reports OPEN for a new catalog; isolation_mode is only settable on update.
func TestCatalogsCreate_DefaultsIsolationModeToOpen(t *testing.T) {
	workspace := NewFakeWorkspace("http://test", "dbapi123")

	response := workspace.CatalogsCreate(Request{Body: []byte(createCatalogRequest)})
	require.Equal(t, 0, response.StatusCode)

	info, ok := response.Body.(catalog.CatalogInfo)
	require.True(t, ok)
	assert.Equal(t, catalog.CatalogIsolationModeOpen, info.IsolationMode)
}

// Every securable in a metastore carries that metastore's ID, so a catalog and the
// schemas and volumes in it must agree.
func TestCatalogsCreate_SharesMetastoreIdWithItsSchemasAndVolumes(t *testing.T) {
	workspace := NewFakeWorkspace("http://test", "dbapi123")
	require.Equal(t, 0, workspace.CatalogsCreate(Request{Body: []byte(`{"name": "my_catalog"}`)}).StatusCode)
	require.Equal(t, 0, workspace.SchemasCreate(Request{Body: []byte(`{"catalog_name": "my_catalog", "name": "my_schema"}`)}).StatusCode)
	require.Equal(t, 0, workspace.VolumesCreate(Request{Body: []byte(`{"catalog_name": "my_catalog", "schema_name": "my_schema", "name": "my_volume", "volume_type": "MANAGED"}`)}).StatusCode)

	catalogInfo, ok := MapGet(workspace, workspace.Catalogs, "my_catalog").Body.(catalog.CatalogInfo)
	require.True(t, ok)
	schemaInfo, ok := MapGet(workspace, workspace.Schemas, "my_catalog.my_schema").Body.(catalog.SchemaInfo)
	require.True(t, ok)
	volumeInfo, ok := MapGet(workspace, workspace.Volumes, volumeKey("my_catalog.my_schema.my_volume")).Body.(catalog.VolumeInfo)
	require.True(t, ok)

	assert.Equal(t, TestMetastore.MetastoreId, catalogInfo.MetastoreId)
	assert.Equal(t, catalogInfo.MetastoreId, schemaInfo.MetastoreId)
	assert.Equal(t, catalogInfo.MetastoreId, volumeInfo.MetastoreId)
}

func TestCatalogsUpdate_AppliesUpdatableFields(t *testing.T) {
	workspace := NewFakeWorkspace("http://test", "dbapi123")
	require.Equal(t, 0, workspace.CatalogsCreate(Request{Body: []byte(createCatalogRequest)}).StatusCode)

	// This test sends only the fields DABs sets (see dresources.ResourceCatalog.DoUpdate);
	// TestCatalogsUpdate_SetsEffectivePredictiveOptimization covers
	// enable_predictive_optimization.
	response := workspace.CatalogsUpdate(Request{Body: []byte(`{
		"comment": "updated",
		"custom_max_retention_hours": 336,
		"isolation_mode": "ISOLATED",
		"managed_encryption_settings": {"customer_managed_key_id": "key-2"},
		"options": {"opt": "3"},
		"properties": {"prop": "4"}
	}`)}, "my_catalog")
	assert.Equal(t, 0, response.StatusCode)

	info, ok := response.Body.(catalog.CatalogInfo)
	require.True(t, ok)

	assert.Equal(t, "updated", info.Comment)
	assert.Equal(t, int64(336), info.CustomMaxRetentionHours)
	assert.Equal(t, catalog.CatalogIsolationModeIsolated, info.IsolationMode)
	require.NotNil(t, info.ManagedEncryptionSettings)
	assert.Equal(t, "key-2", info.ManagedEncryptionSettings.CustomerManagedKeyId)
	assert.Equal(t, map[string]string{"opt": "3"}, info.Options)
	assert.Equal(t, map[string]string{"prop": "4"}, info.Properties)
}

func TestCatalogsUpdate_SetsEffectivePredictiveOptimization(t *testing.T) {
	workspace := NewFakeWorkspace("http://test", "dbapi123")
	created := workspace.CatalogsCreate(Request{Body: []byte(`{"name": "c"}`)})
	require.Equal(t, 0, created.StatusCode)
	info, ok := created.Body.(catalog.CatalogInfo)
	require.True(t, ok)
	assert.Equal(t, metastorePredictiveOptimization(), info.EffectivePredictiveOptimizationFlag)

	steps := []struct {
		setting catalog.EnablePredictiveOptimization
		want    *catalog.EffectivePredictiveOptimizationFlag
	}{
		{
			setting: catalog.EnablePredictiveOptimizationDisable,
			want:    &catalog.EffectivePredictiveOptimizationFlag{Value: catalog.EnablePredictiveOptimizationDisable},
		},
		{
			setting: catalog.EnablePredictiveOptimizationInherit,
			want:    metastorePredictiveOptimization(),
		},
	}
	for _, step := range steps {
		response := workspace.CatalogsUpdate(Request{Body: []byte(`{"enable_predictive_optimization": "` + string(step.setting) + `"}`)}, "c")
		require.Equal(t, 0, response.StatusCode, step.setting)
		info, ok := response.Body.(catalog.CatalogInfo)
		require.True(t, ok)
		assert.Equal(t, step.want, info.EffectivePredictiveOptimizationFlag, step.setting)
		assert.Equal(t, step.want, workspace.Catalogs["c"].EffectivePredictiveOptimizationFlag, step.setting)
	}
}

func TestCatalogsUpdate_RefreshesInheritedPredictiveOptimization(t *testing.T) {
	workspace := NewFakeWorkspace("http://test", "dbapi123")
	require.Equal(t, 0, workspace.CatalogsCreate(Request{Body: []byte(`{"name": "c"}`)}).StatusCode)
	require.Equal(t, 0, workspace.SchemasCreate(Request{Body: []byte(`{"name": "inherits", "catalog_name": "c"}`)}).StatusCode)
	require.Equal(t, 0, workspace.SchemasCreate(Request{Body: []byte(`{"name": "own", "catalog_name": "c"}`)}).StatusCode)
	own := workspace.SchemasUpdate(Request{Body: []byte(`{"enable_predictive_optimization": "DISABLE"}`)}, "c.own")
	require.Equal(t, 0, own.StatusCode)
	ownFlag := catalog.EffectivePredictiveOptimizationFlag{Value: catalog.EnablePredictiveOptimizationDisable}
	assert.Equal(t, ownFlag, *own.Body.(catalog.SchemaInfo).EffectivePredictiveOptimizationFlag)

	metastore := catalog.EffectivePredictiveOptimizationFlag{
		InheritedFromName: testMetastoreName,
		InheritedFromType: "METASTORE",
		Value:             catalog.EnablePredictiveOptimizationEnable,
	}
	steps := []struct {
		name string
		body string
		// schema is the full name of the inheriting schema after the update.
		schema string
		want   catalog.EffectivePredictiveOptimizationFlag
	}{
		{
			name:   "the catalog sets ENABLE",
			body:   `{"enable_predictive_optimization": "ENABLE"}`,
			schema: "c.inherits",
			want: catalog.EffectivePredictiveOptimizationFlag{
				InheritedFromName: "c",
				InheritedFromType: catalog.EffectivePredictiveOptimizationFlagInheritedFromTypeCatalog,
				Value:             catalog.EnablePredictiveOptimizationEnable,
			},
		},
		{
			name:   "the catalog is renamed",
			body:   `{"new_name": "renamed"}`,
			schema: "renamed.inherits",
			want: catalog.EffectivePredictiveOptimizationFlag{
				InheritedFromName: "renamed",
				InheritedFromType: catalog.EffectivePredictiveOptimizationFlagInheritedFromTypeCatalog,
				Value:             catalog.EnablePredictiveOptimizationEnable,
			},
		},
		{
			name:   "the catalog inherits again",
			body:   `{"enable_predictive_optimization": "INHERIT"}`,
			schema: "renamed.inherits",
			want:   metastore,
		},
	}
	catalogName := "c"
	for _, step := range steps {
		response := workspace.CatalogsUpdate(Request{Body: []byte(step.body)}, catalogName)
		require.Equal(t, 0, response.StatusCode, step.name)
		catalogName = response.Body.(catalog.CatalogInfo).Name

		schema, ok := workspace.Schemas[step.schema]
		require.True(t, ok, step.name)
		assert.Equal(t, step.want, *schema.EffectivePredictiveOptimizationFlag, step.name)
	}

	// A schema that sets predictive optimization itself doesn't follow its catalog, until
	// it inherits again.
	assert.Equal(t, ownFlag, *workspace.Schemas["renamed.own"].EffectivePredictiveOptimizationFlag)
	require.Equal(t, 0, workspace.CatalogsUpdate(Request{Body: []byte(`{"enable_predictive_optimization": "ENABLE"}`)}, "renamed").StatusCode)
	assert.Equal(t, ownFlag, *workspace.Schemas["renamed.own"].EffectivePredictiveOptimizationFlag)
	inherit := workspace.SchemasUpdate(Request{Body: []byte(`{"enable_predictive_optimization": "INHERIT"}`)}, "renamed.own")
	require.Equal(t, 0, inherit.StatusCode)
	assert.Equal(t, catalog.EffectivePredictiveOptimizationFlag{
		InheritedFromName: "renamed",
		InheritedFromType: catalog.EffectivePredictiveOptimizationFlagInheritedFromTypeCatalog,
		Value:             catalog.EnablePredictiveOptimizationEnable,
	}, *inherit.Body.(catalog.SchemaInfo).EffectivePredictiveOptimizationFlag)
}
