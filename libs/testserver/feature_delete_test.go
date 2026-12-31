package testserver

import (
	"net/http"
	"net/url"
	"testing"

	"github.com/databricks/databricks-sdk-go/service/ml"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFeatureDeleteRefusedWhileMaterialized(t *testing.T) {
	w := NewFakeWorkspace("https://workspace.test", "dbapi123")
	w.Features["main.s.f"] = ml.Feature{FullName: "main.s.f"}
	w.MaterializationSets["set"] = ml.MaterializationSet{MaterializedFeatures: []ml.MaterializedFeature{{FeatureName: "main.s.f"}}}
	refused := w.FeaturesDelete("main.s.f")
	assert.Equal(t, http.StatusBadRequest, refused.StatusCode)
	assert.Equal(t, map[string]string{
		"error_code": "BAD_REQUEST",
		"message":    "Cannot delete feature 'main.s.f' because it has 1 materialized feature(s). Delete all materialized features first before deleting the feature.",
	}, refused.Body)
	delete(w.MaterializationSets, "set")
	require.Zero(t, w.FeaturesDelete("main.s.f").StatusCode)
	assert.NotContains(t, w.Features, "main.s.f")
}

func TestMaterializedFeaturesListMatchesTheFeatureNameAsTheDeleteDoes(t *testing.T) {
	w := NewFakeWorkspace("https://workspace.test", "dbapi123")
	w.Features["main.s.f"] = ml.Feature{FullName: "main.s.f"}
	w.MaterializationSets["set"] = ml.MaterializationSet{MaterializedFeatures: []ml.MaterializedFeature{{FeatureName: "main.S.F"}}}
	listed := w.MaterializedFeaturesList(Request{URL: &url.URL{RawQuery: "feature_name=main.s.f"}})
	require.Zero(t, listed.StatusCode)
	assert.Len(t, listed.Body.(ml.ListMaterializedFeaturesResponse).MaterializedFeatures, 1)
	assert.Equal(t, http.StatusBadRequest, w.FeaturesDelete("main.s.f").StatusCode)
}
