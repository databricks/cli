package featureengineering

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/databricks/cli/libs/dyn/dynvar"
	"github.com/databricks/databricks-sdk-go/service/ml"
)

// ValidateMaterializationSetNotifications returns the first invalid member's index and error.
// Streaming members may carry notifications only for their feature's batch jobs.
func ValidateMaterializationSetNotifications(members []ml.MaterializedFeature) (int, error) {
	batchFeatures := map[string]bool{}
	for _, member := range members {
		if member.StreamingMode == nil || member.OfflineStoreConfig != nil {
			batchFeatures[notificationFeatureName(member.FeatureName)] = true
		}
	}
	for i, member := range members {
		if member.StreamingMode != nil && member.Notifications != nil &&
			!batchFeatures[notificationFeatureName(member.FeatureName)] {
			return i, fmt.Errorf("Notifications are not supported for streaming materialization of feature '%s'.", member.FeatureName) //nolint:staticcheck // ST1005: match the service's error message
		}
	}

	var expected normalizedNotifications
	haveExpected := false
	for i, member := range members {
		if member.StreamingMode != nil && member.Notifications == nil {
			continue
		}
		actual := normalizeNotifications(member.Notifications)
		if haveExpected && !reflect.DeepEqual(expected, actual) {
			return i, errors.New("All batch materialized features in one request must specify the same notifications.") //nolint:staticcheck // ST1005: match the service's error message
		}
		expected = actual
		haveExpected = true
	}
	return 0, nil
}

func notificationFeatureName(name string) string {
	if dynvar.ContainsVariableReference(name) {
		return name
	}
	return strings.ToLower(name)
}

type notificationRecipients struct {
	emails       []string
	destinations []string
}

type normalizedNotifications struct {
	success, failure, durationWarning notificationRecipients
	threshold                         time.Duration
}

func normalizeRecipients(emails, destinations []string) notificationRecipients {
	return notificationRecipients{
		emails:       slices.Compact(slices.Sorted(slices.Values(emails))),
		destinations: slices.Sorted(slices.Values(destinations)),
	}
}

// Compare job settings, not recipient order or empty notification blocks.
func normalizeNotifications(value *ml.MaterializationNotifications) normalizedNotifications {
	var result normalizedNotifications
	if value == nil {
		return result
	}
	if trigger := value.OnSuccess; trigger != nil {
		result.success = normalizeRecipients(trigger.EmailAddresses, trigger.DestinationIds)
	}
	if trigger := value.OnFailure; trigger != nil {
		result.failure = normalizeRecipients(trigger.EmailAddresses, trigger.DestinationIds)
	}
	if trigger := value.OnDurationWarning; trigger != nil {
		result.durationWarning = normalizeRecipients(trigger.EmailAddresses, trigger.DestinationIds)
		result.threshold = trigger.Threshold.AsDuration()
	}
	return result
}
