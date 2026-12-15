package testserver

import (
	"testing"

	"github.com/databricks/databricks-sdk-go/service/catalog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSchemasCreateInheritsPredictiveOptimization(t *testing.T) {
	workspace := NewFakeWorkspace("http://test", "dbapi123")
	require.Equal(t, 0, workspace.CatalogsCreate(Request{Body: []byte(`{"name": "plain"}`)}).StatusCode)
	require.Equal(t, 0, workspace.CatalogsCreate(Request{Body: []byte(`{"name": "optimized"}`)}).StatusCode)
	update := workspace.CatalogsUpdate(Request{Body: []byte(`{"enable_predictive_optimization": "DISABLE"}`)}, "optimized")
	require.Equal(t, 0, update.StatusCode)

	tests := []struct {
		name        string
		catalogName string
		want        catalog.EffectivePredictiveOptimizationFlag
	}{
		{
			name:        "from the metastore when the catalog inherits it",
			catalogName: "plain",
			want: catalog.EffectivePredictiveOptimizationFlag{
				InheritedFromName: testMetastoreName,
				InheritedFromType: "METASTORE",
				Value:             catalog.EnablePredictiveOptimizationEnable,
			},
		},
		{
			name:        "from the catalog when the catalog sets it",
			catalogName: "optimized",
			want: catalog.EffectivePredictiveOptimizationFlag{
				InheritedFromName: "optimized",
				InheritedFromType: catalog.EffectivePredictiveOptimizationFlagInheritedFromTypeCatalog,
				Value:             catalog.EnablePredictiveOptimizationDisable,
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			response := workspace.SchemasCreate(Request{Body: []byte(`{"name": "s", "catalog_name": "` + tc.catalogName + `"}`)})
			require.Equal(t, 0, response.StatusCode)
			schema, ok := response.Body.(catalog.SchemaInfo)
			require.True(t, ok)
			require.NotNil(t, schema.EffectivePredictiveOptimizationFlag)
			assert.Equal(t, tc.want, *schema.EffectivePredictiveOptimizationFlag)
		})
	}
}

func TestCatalogsUpdateRefreshesInheritedPredictiveOptimization(t *testing.T) {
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
