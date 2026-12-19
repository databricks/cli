package testserver

import (
	"encoding/json"
	"net/url"
	"testing"

	"github.com/databricks/databricks-sdk-go/service/ml"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func materializationSetUpdateRequest(
	t *testing.T,
	set ml.MaterializationSet,
	mask string,
) Request {
	t.Helper()
	body, err := json.Marshal(set)
	require.NoError(t, err)
	return Request{
		URL:  &url.URL{RawQuery: url.Values{"update_mask": {mask}}.Encode()},
		Body: body,
	}
}

func materializationSetWorkspace(set ml.MaterializationSet) *FakeWorkspace {
	return &FakeWorkspace{
		Features:            map[string]ml.Feature{},
		MaterializationSets: map[string]ml.MaterializationSet{set.MaterializationSetId: set},
		Operations:          map[string]ml.Operation{},
	}
}

func TestMaterializationSetBroadMaskCombinesPauseAndMemberRemoval(t *testing.T) {
	set := ml.MaterializationSet{
		MaterializationSetId: "set-1",
		MaterializedFeatures: []ml.MaterializedFeature{
			{
				FeatureName:           "main.schema.keep",
				MaterializedFeatureId: "keep",
				CronScheduleTrigger:   &ml.CronSchedule{Paused: true},
			},
			{
				FeatureName:           "main.schema.remove",
				MaterializedFeatureId: "remove",
				CronScheduleTrigger:   &ml.CronSchedule{Paused: true},
			},
		},
	}
	workspace := materializationSetWorkspace(set)
	requested := ml.MaterializationSet{MaterializedFeatures: []ml.MaterializedFeature{
		{
			FeatureName:         "main.schema.keep",
			CronScheduleTrigger: &ml.CronSchedule{Paused: false},
		},
	}}

	response := workspace.MaterializationSetsUpdate(
		materializationSetUpdateRequest(t, requested, "*"), "set-1")

	assert.Zero(t, response.StatusCode)
	updated := workspace.MaterializationSets["set-1"]
	require.Len(t, updated.MaterializedFeatures, 1)
	assert.Equal(t, "keep", updated.MaterializedFeatures[0].MaterializedFeatureId)
	assert.False(t, updated.MaterializedFeatures[0].CronScheduleTrigger.Paused)
}

func TestMaterializationSetBroadMaskLeavesSawtoothPauseUnchanged(t *testing.T) {
	const featureName = "main.schema.sawtooth"
	set := ml.MaterializationSet{
		MaterializationSetId: "set-1",
		MaterializedFeatures: []ml.MaterializedFeature{{
			FeatureName:           featureName,
			MaterializedFeatureId: "sawtooth",
			CronScheduleTrigger:   &ml.CronSchedule{Paused: true},
		}},
	}
	workspace := materializationSetWorkspace(set)
	workspace.Features[featureName] = ml.Feature{
		Function: ml.Function{
			AggregationFunction: &ml.AggregationFunction{
				TimeWindow: &ml.TimeWindow{
					Sawtooth: &ml.SawtoothWindow{},
				},
			},
		},
	}
	requested := ml.MaterializationSet{MaterializedFeatures: []ml.MaterializedFeature{{
		FeatureName:         featureName,
		CronScheduleTrigger: &ml.CronSchedule{Paused: false},
	}}}

	response := workspace.MaterializationSetsUpdate(
		materializationSetUpdateRequest(t, requested, "*"), "set-1")

	assert.Zero(t, response.StatusCode)
	assert.True(t, workspace.MaterializationSets["set-1"].MaterializedFeatures[0].CronScheduleTrigger.Paused)
}
