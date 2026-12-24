package featureengineering

import (
	"errors"
	"fmt"
	"maps"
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
		if err := validateDuplicateDestinationIDs(member.Notifications); err != nil {
			return i, err
		}
	}

	var expected normalizedNotifications
	haveExpected := false
	for i, member := range members {
		actual := normalizeNotifications(member.Notifications)
		if member.StreamingMode != nil && reflect.DeepEqual(actual, normalizedNotifications{}) {
			continue
		}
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

func validateDuplicateDestinationIDs(value *ml.MaterializationNotifications) error {
	if value == nil {
		return nil
	}
	if trigger := value.OnSuccess; trigger != nil {
		if err := duplicateDestinationIDs("on_success", trigger.DestinationIds); err != nil {
			return err
		}
	}
	if trigger := value.OnFailure; trigger != nil {
		if err := duplicateDestinationIDs("on_failure", trigger.DestinationIds); err != nil {
			return err
		}
	}
	if trigger := value.OnDurationWarning; trigger != nil {
		return duplicateDestinationIDs("on_duration_warning", trigger.DestinationIds)
	}
	return nil
}

func duplicateDestinationIDs(trigger string, destinations []string) error {
	seen := map[string]bool{}
	duplicates := map[string]bool{}
	for _, destination := range destinations {
		if seen[destination] {
			duplicates[destination] = true
		}
		seen[destination] = true
	}
	if len(duplicates) == 0 {
		return nil
	}
	return fmt.Errorf("Duplicate entries in notifications.%s.destination_ids: %s.", trigger, strings.Join(slices.Sorted(maps.Keys(duplicates)), ", ")) //nolint:staticcheck // ST1005: match the service's error message
}

type notificationRecipients struct {
	emails       []string
	destinations []string
}

type normalizedNotifications struct {
	success, failure, durationWarning notificationRecipients
	threshold                         time.Duration
	thresholdSet                      bool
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
		// The SDK always sends a threshold for a duration warning.
		result.thresholdSet = true
	}
	return result
}
