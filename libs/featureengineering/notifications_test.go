package featureengineering

import (
	"slices"
	"testing"
	"time"

	"github.com/databricks/databricks-sdk-go/common/types/duration"
	"github.com/databricks/databricks-sdk-go/service/ml"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNotificationRecipientNormalization(t *testing.T) {
	emails := []string{"second@example.com", "first@example.com", "first@example.com"}
	destinations := []string{"second-destination", "first-destination"}
	wantEmails := slices.Clone(emails)
	wantDestinations := slices.Clone(destinations)
	threshold := time.Hour
	original := &ml.MaterializationNotifications{
		OnSuccess: &ml.MaterializationSuccessNotification{EmailAddresses: emails, DestinationIds: destinations},
		OnFailure: &ml.MaterializationFailureNotification{EmailAddresses: emails, DestinationIds: destinations},
		OnDurationWarning: &ml.MaterializationDurationWarningNotification{
			EmailAddresses: emails,
			DestinationIds: destinations,
			Threshold:      *duration.New(threshold),
		},
	}
	sortedEmails := slices.Compact(slices.Sorted(slices.Values(emails)))
	sortedDestinations := slices.Sorted(slices.Values(destinations))
	reordered := &ml.MaterializationNotifications{
		OnSuccess: &ml.MaterializationSuccessNotification{EmailAddresses: sortedEmails, DestinationIds: sortedDestinations},
		OnFailure: &ml.MaterializationFailureNotification{EmailAddresses: sortedEmails, DestinationIds: sortedDestinations},
		OnDurationWarning: &ml.MaterializationDurationWarningNotification{
			EmailAddresses: sortedEmails,
			DestinationIds: sortedDestinations,
			Threshold:      *duration.New(threshold),
		},
	}

	_, err := ValidateMaterializationSetNotifications([]ml.MaterializedFeature{
		{FeatureName: "main.ns.feature", Notifications: original},
		{FeatureName: "main.NS.Feature", StreamingMode: &ml.StreamingMode{}, Notifications: reordered},
	})
	require.NoError(t, err)
	assert.Equal(t, wantEmails, emails)
	assert.Equal(t, wantDestinations, destinations)
}

func TestEmptyNotificationsMatchAbsentNotifications(t *testing.T) {
	_, err := ValidateMaterializationSetNotifications([]ml.MaterializedFeature{
		{FeatureName: "main.ns.first"},
		{
			FeatureName: "main.ns.second",
			Notifications: &ml.MaterializationNotifications{
				OnSuccess: &ml.MaterializationSuccessNotification{},
				OnFailure: &ml.MaterializationFailureNotification{},
			},
		},
	})
	require.NoError(t, err)
}

func TestNotificationSettingsMustAgree(t *testing.T) {
	const featureName = "main.ns.feature"
	const email = "oncall@example.com"
	const destination = "destination"
	base := &ml.MaterializationNotifications{
		OnFailure: &ml.MaterializationFailureNotification{EmailAddresses: []string{email}},
		OnDurationWarning: &ml.MaterializationDurationWarningNotification{
			DestinationIds: []string{destination},
			Threshold:      *duration.New(time.Hour),
		},
	}
	for _, test := range []struct {
		name    string
		changed ml.MaterializationNotifications
	}{
		{
			name: "different event",
			changed: ml.MaterializationNotifications{
				OnSuccess:         &ml.MaterializationSuccessNotification{EmailAddresses: []string{email}},
				OnDurationWarning: base.OnDurationWarning,
			},
		},
		{
			name: "different destination",
			changed: ml.MaterializationNotifications{
				OnFailure: base.OnFailure,
				OnDurationWarning: &ml.MaterializationDurationWarningNotification{
					DestinationIds: []string{"other-destination"},
					Threshold:      base.OnDurationWarning.Threshold,
				},
			},
		},
		{
			name: "different threshold",
			changed: ml.MaterializationNotifications{
				OnFailure: base.OnFailure,
				OnDurationWarning: &ml.MaterializationDurationWarningNotification{
					DestinationIds: []string{destination},
					Threshold:      *duration.New(2 * time.Hour),
				},
			},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			i, err := ValidateMaterializationSetNotifications([]ml.MaterializedFeature{
				{FeatureName: featureName, Notifications: base},
				{FeatureName: featureName, StreamingMode: &ml.StreamingMode{}, Notifications: &test.changed},
			})
			assert.Equal(t, 1, i)
			assert.EqualError(t, err, "All batch materialized features in one request must specify the same notifications.")
		})
	}
}
