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
