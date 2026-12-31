package testserver

import (
	"net/http"
	"testing"

	"github.com/databricks/databricks-sdk-go/service/ml"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFeatureDeleteRefusedWhileMaterialized(t *testing.T) {
	w := NewFakeWorkspace("https://workspace.test", "dbapi123")
	w.Features["main.s.f"] = ml.Feature{FullName: "main.s.f"}
	w.MaterializationSets["set"] = ml.MaterializationSet{MaterializedFeatures: []ml.MaterializedFeature{{FeatureName: "main.s.f"}}}
	assert.Equal(t, http.StatusBadRequest, w.FeaturesDelete("main.s.f").StatusCode)
	delete(w.MaterializationSets, "set")
	require.Zero(t, w.FeaturesDelete("main.s.f").StatusCode)
	assert.NotContains(t, w.Features, "main.s.f")
}
