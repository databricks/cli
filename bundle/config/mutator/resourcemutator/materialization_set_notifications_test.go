package resourcemutator_test

import (
	"testing"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/mutator/resourcemutator"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/databricks-sdk-go/service/ml"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMaterializationSetNotificationsResolveFeatureNames(t *testing.T) {
	const featureName = "main.ns.feature"
	const reference = "${resources.features.feat.full_name}"
	notifications := &ml.MaterializationNotifications{
		OnFailure: &ml.MaterializationFailureNotification{EmailAddresses: []string{"oncall@example.com"}},
	}
	b := &bundle.Bundle{Config: config.Root{Resources: config.Resources{
		Features: map[string]*resources.Feature{
			"feat": {Feature: ml.Feature{FullName: featureName}},
		},
		MaterializationSets: map[string]*resources.MaterializationSet{
			"set1": {MaterializedFeatures: []ml.MaterializedFeature{
				{FeatureName: featureName, Notifications: notifications},
				{FeatureName: reference, StreamingMode: &ml.StreamingMode{}, Notifications: notifications},
			}},
		},
	}}}
	diags := bundle.Apply(t.Context(), b, resourcemutator.ValidateMaterializationSetNotifications())
	require.NoError(t, diags.Error())
	assert.Equal(t, reference, b.Config.Resources.MaterializationSets["set1"].MaterializedFeatures[1].FeatureName)
}

func TestMaterializationSetMemberNotifications(t *testing.T) {
	const featureName = "main.ns.feature"
	const email = "oncall@example.com"
	notifications := &ml.MaterializationNotifications{
		OnFailure: &ml.MaterializationFailureNotification{EmailAddresses: []string{email}},
	}
	batch := ml.MaterializedFeature{FeatureName: featureName, Notifications: notifications}
	streaming := batch
	streaming.StreamingMode = &ml.StreamingMode{}
	mismatched := streaming
	mismatched.Notifications = &ml.MaterializationNotifications{
		OnFailure: &ml.MaterializationFailureNotification{EmailAddresses: []string{"other@example.com"}},
	}
	withoutNotifications := streaming
	withoutNotifications.Notifications = nil
	withoutBatchNotifications := batch
	withoutBatchNotifications.Notifications = nil
	offlineStreaming := streaming
	offlineStreaming.OfflineStoreConfig = &ml.OfflineStoreConfig{}
	otherFeature := batch
	otherFeature.FeatureName = "main.ns.other"

	for _, test := range []struct {
		name    string
		members []ml.MaterializedFeature
		wantErr string
	}{
		{
			name:    "matching batch and streaming settings",
			members: []ml.MaterializedFeature{batch, streaming},
		},
		{
			name:    "streaming notifications may be absent",
			members: []ml.MaterializedFeature{batch, withoutNotifications},
		},
		{
			name:    "streaming-only feature without notifications",
			members: []ml.MaterializedFeature{withoutNotifications},
		},
		{
			name:    "offline streaming derives a batch materialization",
			members: []ml.MaterializedFeature{offlineStreaming},
		},
		{
			name:    "streaming-only notifications",
			members: []ml.MaterializedFeature{streaming},
			wantErr: "Notifications are not supported for streaming materialization of feature '" + featureName + "'.",
		},
		{
			name:    "another feature's batch member does not count",
			members: []ml.MaterializedFeature{otherFeature, streaming},
			wantErr: "Notifications are not supported for streaming materialization of feature '" + featureName + "'.",
		},
		{
			name:    "streaming recipients differ",
			members: []ml.MaterializedFeature{batch, mismatched},
			wantErr: "All batch materialized features in one request must specify the same notifications.",
		},
		{
			name:    "batch notifications absent",
			members: []ml.MaterializedFeature{withoutBatchNotifications, streaming},
			wantErr: "All batch materialized features in one request must specify the same notifications.",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			b := &bundle.Bundle{Config: config.Root{Resources: config.Resources{
				MaterializationSets: map[string]*resources.MaterializationSet{
					"set1": {MaterializedFeatures: test.members},
				},
			}}}
			diags := bundle.Apply(t.Context(), b, resourcemutator.ValidateMaterializationSetNotifications())
			if test.wantErr == "" {
				assert.NoError(t, diags.Error())
				return
			}
			require.Len(t, diags, 1)
			assert.Equal(t, diag.Error, diags[0].Severity)
			assert.Equal(t, "Invalid notifications for feature '"+featureName+"': "+test.wantErr, diags[0].Summary)
			require.Len(t, diags[0].Paths, 1)
			assert.Equal(t, "notifications", diags[0].Paths[0].SkipPrefix(5).String())
		})
	}
}
