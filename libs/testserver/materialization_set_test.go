package testserver

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/databricks/databricks-sdk-go/service/ml"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMaterializedFeaturesDeleteKeepsOtherSetMembers(t *testing.T) {
	w := NewFakeWorkspace("https://workspace.test", "test-token")
	w.MaterializationSets["set"] = ml.MaterializationSet{
		MaterializationSetId: "set",
		MaterializedFeatures: []ml.MaterializedFeature{
			{
				FeatureName:           "main.sales.amount",
				MaterializedFeatureId: "amount",
			},
			{
				FeatureName:           "main.sales.quantity",
				MaterializedFeatureId: "quantity",
			},
		},
	}

	require.Zero(t, w.MaterializedFeaturesDelete("quantity").StatusCode)
	missing := w.MaterializedFeaturesGet("quantity")
	assert.Equal(t, http.StatusNotFound, missing.StatusCode)
	assert.Equal(t, missing, w.MaterializedFeaturesDelete("quantity"))
	assert.Zero(t, w.MaterializedFeaturesGet("amount").StatusCode)
}

func TestMaterializedFeaturesDeletePreservesPairOnTeardownFailure(t *testing.T) {
	w := NewFakeWorkspace("https://workspace.test", "test-token")
	const name = "main.sales.teardown_fails"
	w.MaterializationSets["set"] = ml.MaterializationSet{
		MaterializationSetId: "set",
		MaterializedFeatures: []ml.MaterializedFeature{
			{
				FeatureName:           name,
				MaterializedFeatureId: "offline",
			},
			{
				FeatureName:           name,
				MaterializedFeatureId: "online",
				IsOnline:              true,
			},
		},
	}

	response := w.MaterializedFeaturesDelete("offline")
	assert.Equal(t, http.StatusInternalServerError, response.StatusCode)
	body, ok := response.Body.(map[string]string)
	require.True(t, ok)
	assert.Equal(t, "INTERNAL_ERROR", body["error_code"])
	assert.Contains(t, body["message"], "Failed to delete materialized feature 'offline'")
	assert.Zero(t, w.MaterializedFeaturesGet("offline").StatusCode)
	assert.Zero(t, w.MaterializedFeaturesGet("online").StatusCode)
}

func TestMaterializationSetRejectsExternalTriggerChangesBeforeRemovingMembers(t *testing.T) {
	for _, test := range []struct {
		name     string
		existing ml.MaterializedFeature
		updated  ml.MaterializedFeature
	}{
		{
			name:     "table to external",
			existing: ml.MaterializedFeature{TableTrigger: &ml.TableTrigger{}},
			updated:  ml.MaterializedFeature{ExternalTrigger: &ml.ExternalTrigger{}},
		},
		{
			name:     "external to table",
			existing: ml.MaterializedFeature{ExternalTrigger: &ml.ExternalTrigger{}},
			updated:  ml.MaterializedFeature{TableTrigger: &ml.TableTrigger{}},
		},
		{
			name:     "cron to external",
			existing: ml.MaterializedFeature{CronScheduleTrigger: &ml.CronSchedule{Mode: ml.CronScheduleModeDerived}},
			updated:  ml.MaterializedFeature{ExternalTrigger: &ml.ExternalTrigger{}},
		},
		{
			name:     "external to cron",
			existing: ml.MaterializedFeature{ExternalTrigger: &ml.ExternalTrigger{}},
			updated:  ml.MaterializedFeature{CronScheduleTrigger: &ml.CronSchedule{Mode: ml.CronScheduleModeDerived}},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			workspace := NewFakeWorkspace("http://workspace.test", "test-token")
			stored := test.existing
			stored.FeatureName = "main.ns.retained"
			stored.MaterializedFeatureId = "retained-id"
			omitted := stored
			omitted.FeatureName = "main.ns.removed"
			omitted.MaterializedFeatureId = "removed-id"
			existing := ml.MaterializationSet{
				MaterializationSetId: "set-id",
				MaterializedFeatures: []ml.MaterializedFeature{stored, omitted},
			}
			workspace.MaterializationSets[existing.MaterializationSetId] = existing
			updated := test.updated
			updated.FeatureName = stored.FeatureName
			body, err := json.Marshal(ml.MaterializationSet{MaterializedFeatures: []ml.MaterializedFeature{updated}})
			require.NoError(t, err)

			response := workspace.MaterializationSetsUpdate(Request{Body: body}, existing.MaterializationSetId)

			assert.Equal(t, http.StatusBadRequest, response.StatusCode)
			assert.Equal(t, existing, workspace.MaterializationSets[existing.MaterializationSetId])
		})
	}
}
