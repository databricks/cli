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

func TestMaterializationSetPauseMaskPreservesOmittedMembersAndTriggerSettings(t *testing.T) {
	set := ml.MaterializationSet{
		MaterializationSetId: "set-1",
		MaterializedFeatures: []ml.MaterializedFeature{
			{
				FeatureName:           "main.schema.cron",
				MaterializedFeatureId: "cron-offline",
				CronScheduleTrigger: &ml.CronSchedule{
					Mode:           ml.CronScheduleModeManual,
					CronExpression: "0 0 * * * ?",
					Paused:         false,
				},
			},
			{
				FeatureName:           "main.schema.table",
				MaterializedFeatureId: "table-online",
				OnlineStoreConfig:     &ml.OnlineStoreConfig{OnlineStoreName: "store"},
				TableTrigger: &ml.TableTrigger{
					Condition: ml.TableTriggerTableTriggerConditionTableTriggerConditionAnyUpdated,
					Paused:    false,
				},
			},
			{
				FeatureName:           "main.schema.already-paused",
				MaterializedFeatureId: "omitted",
				CronScheduleTrigger: &ml.CronSchedule{
					CronExpression: "0 15 * * * ?",
					Paused:         true,
				},
			},
		},
	}
	workspace := materializationSetWorkspace(set)
	requested := ml.MaterializationSet{MaterializedFeatures: []ml.MaterializedFeature{
		{
			FeatureName: "main.schema.cron",
			CronScheduleTrigger: &ml.CronSchedule{
				CronExpression: "ignored",
				Paused:         true,
			},
		},
		{
			FeatureName:       "main.schema.table",
			OnlineStoreConfig: &ml.OnlineStoreConfig{OnlineStoreName: "store"},
			TableTrigger: &ml.TableTrigger{
				Condition: ml.TableTriggerTableTriggerConditionTableTriggerConditionAllUpdated,
				Paused:    true,
			},
		},
	}}

	response := workspace.MaterializationSetsUpdate(materializationSetUpdateRequest(
		t,
		requested,
		materializationSetCronPausedMask+","+materializationSetTablePausedMask,
	), "set-1")

	assert.Zero(t, response.StatusCode)
	updated := workspace.MaterializationSets["set-1"]
	require.Len(t, updated.MaterializedFeatures, 3)
	assert.True(t, updated.MaterializedFeatures[0].CronScheduleTrigger.Paused)
	assert.Equal(t, "0 0 * * * ?", updated.MaterializedFeatures[0].CronScheduleTrigger.CronExpression)
	assert.True(t, updated.MaterializedFeatures[1].TableTrigger.Paused)
	assert.Equal(t,
		ml.TableTriggerTableTriggerConditionTableTriggerConditionAnyUpdated,
		updated.MaterializedFeatures[1].TableTrigger.Condition)
	assert.Equal(t, set.MaterializedFeatures[2], updated.MaterializedFeatures[2])
}

func TestMaterializationSetPauseMaskResumesWithOmittedPausedValue(t *testing.T) {
	set := ml.MaterializationSet{
		MaterializationSetId: "set-1",
		MaterializedFeatures: []ml.MaterializedFeature{
			{
				FeatureName:           "main.schema.cron",
				MaterializedFeatureId: "cron",
				CronScheduleTrigger:   &ml.CronSchedule{Paused: true},
			},
			{
				FeatureName:           "main.schema.table",
				MaterializedFeatureId: "table",
				TableTrigger:          &ml.TableTrigger{Paused: true},
			},
		},
	}
	workspace := materializationSetWorkspace(set)
	requested := ml.MaterializationSet{MaterializedFeatures: []ml.MaterializedFeature{
		{FeatureName: "main.schema.cron", CronScheduleTrigger: &ml.CronSchedule{}},
		{FeatureName: "main.schema.table", TableTrigger: &ml.TableTrigger{}},
	}}

	response := workspace.MaterializationSetsUpdate(materializationSetUpdateRequest(
		t,
		requested,
		materializationSetCronPausedMask+","+materializationSetTablePausedMask,
	), "set-1")

	assert.Zero(t, response.StatusCode)
	updated := workspace.MaterializationSets["set-1"]
	assert.False(t, updated.MaterializedFeatures[0].CronScheduleTrigger.Paused)
	assert.False(t, updated.MaterializedFeatures[1].TableTrigger.Paused)
}

func TestMaterializationSetPauseMaskRejectsNonUniformResultWithoutWriting(t *testing.T) {
	set := ml.MaterializationSet{
		MaterializationSetId: "set-1",
		MaterializedFeatures: []ml.MaterializedFeature{
			{
				FeatureName:           "main.schema.first",
				MaterializedFeatureId: "first",
				CronScheduleTrigger:   &ml.CronSchedule{},
			},
			{
				FeatureName:           "main.schema.second",
				MaterializedFeatureId: "second",
				CronScheduleTrigger:   &ml.CronSchedule{},
			},
		},
	}
	workspace := materializationSetWorkspace(set)
	requested := ml.MaterializationSet{MaterializedFeatures: []ml.MaterializedFeature{
		{
			FeatureName:         "main.schema.first",
			CronScheduleTrigger: &ml.CronSchedule{Paused: true},
		},
	}}

	response := workspace.MaterializationSetsUpdate(materializationSetUpdateRequest(
		t, requested, materializationSetCronPausedMask), "set-1")

	assert.Equal(t, 400, response.StatusCode)
	assert.Equal(t, set, workspace.MaterializationSets["set-1"])
}

func TestMaterializationSetPauseMaskRejectsTriggerMismatchAndAddition(t *testing.T) {
	set := ml.MaterializationSet{
		MaterializationSetId: "set-1",
		MaterializedFeatures: []ml.MaterializedFeature{
			{
				FeatureName:           "main.schema.cron",
				MaterializedFeatureId: "cron",
				CronScheduleTrigger:   &ml.CronSchedule{},
			},
		},
	}

	for _, test := range []struct {
		name      string
		requested ml.MaterializedFeature
		mask      string
	}{
		{
			name: "trigger mismatch",
			requested: ml.MaterializedFeature{
				FeatureName:  "main.schema.cron",
				TableTrigger: &ml.TableTrigger{Paused: true},
			},
			mask: materializationSetTablePausedMask,
		},
		{
			name: "member addition",
			requested: ml.MaterializedFeature{
				FeatureName:         "main.schema.new",
				CronScheduleTrigger: &ml.CronSchedule{Paused: true},
			},
			mask: materializationSetCronPausedMask,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			workspace := materializationSetWorkspace(set)
			response := workspace.MaterializationSetsUpdate(materializationSetUpdateRequest(
				t,
				ml.MaterializationSet{MaterializedFeatures: []ml.MaterializedFeature{test.requested}},
				test.mask,
			), "set-1")

			assert.Equal(t, 400, response.StatusCode)
			assert.Equal(t, set, workspace.MaterializationSets["set-1"])
		})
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
