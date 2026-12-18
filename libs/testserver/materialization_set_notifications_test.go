package testserver

import (
	"net/http"
	"testing"

	"github.com/databricks/databricks-sdk-go/service/ml"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMaterializationSetDuplicateDestinationError(t *testing.T) {
	const destination = "7bf8787c-c06e-4817-9023-30561c01a158"
	response := validateMemberNotifications([]ml.MaterializedFeature{{
		FeatureName: "main.ns.feature",
		Notifications: &ml.MaterializationNotifications{
			OnFailure: &ml.MaterializationFailureNotification{DestinationIds: []string{destination, destination}},
		},
	}})
	require.NotNil(t, response)
	assert.Equal(t, http.StatusBadRequest, response.StatusCode)
	assert.Equal(t, map[string]string{
		"error_code": "INVALID_PARAMETER_VALUE",
		"message":    "Duplicate entries in notifications.on_failure.destination_ids: " + destination + ".",
	}, response.Body)
}
