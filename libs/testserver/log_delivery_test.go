package testserver_test

import (
	"testing"

	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/service/billing"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func logDeliveryRequest(credentialsID, storageConfigurationID string, status billing.LogDeliveryConfigStatus) billing.WrappedCreateLogDeliveryConfiguration {
	return billing.WrappedCreateLogDeliveryConfiguration{
		LogDeliveryConfiguration: billing.CreateLogDeliveryConfigurationParams{
			CredentialsId:          credentialsID,
			StorageConfigurationId: storageConfigurationID,
			LogType:                billing.LogTypeAuditLogs,
			OutputFormat:           billing.OutputFormatJson,
			Status:                 status,
		},
	}
}

func TestLogDeliveryCreateAndList(t *testing.T) {
	a := newAccountClient(t)
	ctx := t.Context()
	var configIDs []string
	for range 3 {
		created, err := a.LogDelivery.Create(ctx, logDeliveryRequest("creds-1", "storage-1", ""))
		require.NoError(t, err)
		config := created.LogDeliveryConfiguration
		require.NotNil(t, config)
		assert.NotEmpty(t, config.ConfigId)
		assert.Equal(t, "abc-123", config.AccountId)
		assert.Equal(t, "creds-1", config.CredentialsId)
		assert.Equal(t, billing.LogDeliveryConfigStatusEnabled, config.Status)
		assert.Positive(t, config.CreationTime)
		assert.Equal(t, config.CreationTime, config.UpdateTime)
		configIDs = append(configIDs, config.ConfigId)
	}
	disabled, err := a.LogDelivery.Create(ctx, logDeliveryRequest("creds-1", "storage-1", billing.LogDeliveryConfigStatusDisabled))
	require.NoError(t, err)
	assert.Equal(t, billing.LogDeliveryConfigStatusDisabled, disabled.LogDeliveryConfiguration.Status)
	_, err = a.LogDelivery.Create(ctx, logDeliveryRequest("creds-2", "storage-1", ""))
	require.NoError(t, err)
	_, err = a.LogDelivery.Create(ctx, logDeliveryRequest("creds-1", "storage-2", ""))
	require.NoError(t, err)

	// The server pages at two configurations, so listing three makes the iterator follow
	// next_page_token.
	all, err := a.LogDelivery.ListAll(ctx, billing.ListLogDeliveryRequest{
		CredentialsId:          "creds-1",
		StorageConfigurationId: "storage-1",
		Status:                 billing.LogDeliveryConfigStatusEnabled,
	})
	require.NoError(t, err)
	var listed []string
	for _, config := range all {
		listed = append(listed, config.ConfigId)
	}
	assert.Equal(t, configIDs, listed)

	all, err = a.LogDelivery.ListAll(ctx, billing.ListLogDeliveryRequest{})
	require.NoError(t, err)
	assert.Len(t, all, 6)

	_, err = a.LogDelivery.ListAll(ctx, billing.ListLogDeliveryRequest{PageToken: "x"})
	assert.ErrorIs(t, err, apierr.ErrBadRequest)
}
