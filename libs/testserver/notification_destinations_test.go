package testserver

import (
	"encoding/json"
	"testing"

	"github.com/databricks/databricks-sdk-go/service/settings"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMaskNotificationDestinationLeavesOutInputOnlyFields(t *testing.T) {
	serviceNow := &settings.ServiceNowConfig{
		OauthClientId:     "client",
		OauthClientSecret: "secret",
		Url:               "https://servicenow.example.test/api/now/table/incident",
		TableScope:        settings.ServiceNowTableScope("global"),
	}
	destination := settings.NotificationDestination{Config: &settings.Config{ServiceNow: serviceNow}}

	masked := maskNotificationDestination(destination)

	require.NotNil(t, masked.Config.ServiceNow)
	assert.Equal(t, settings.ServiceNowConfig{
		OauthClientIdSet:     true,
		OauthClientSecretSet: true,
		UrlSet:               true,
		TableScope:           settings.ServiceNowTableScope("global"),
	}, *masked.Config.ServiceNow)
	assert.Equal(t, "secret", serviceNow.OauthClientSecret, "the stored config keeps its secrets")
}

func TestNotificationDestinationUpdateOfOnlyTheIdFails(t *testing.T) {
	workspace := NewFakeWorkspace("http://test", "dbapi123")
	created := workspace.NotificationDestinationCreate(Request{
		Body: []byte(`{"display_name": "On-call", "config": {"email": {"addresses": ["oncall@example.test"]}}}`),
	})
	require.Equal(t, 0, created.StatusCode)
	id := created.Body.(settings.NotificationDestination).Id

	response := workspace.NotificationDestinationUpdate(Request{
		Body: []byte(`{"id": "` + id + `"}`),
		Vars: map[string]string{"id": id},
	})

	require.Equal(t, 400, response.StatusCode)
	assert.Equal(t, "An update must set display_name or config.", response.Body.(map[string]string)["message"])
}

func TestMaskNotificationDestinationOfDecodedRequest(t *testing.T) {
	var config settings.Config
	require.NoError(t, json.Unmarshal([]byte(`{"slack": {"url": "https://hooks.slack.test/x", "channel_id_set": true}}`), &config))

	masked := maskNotificationDestination(settings.NotificationDestination{Config: withoutOutputOnlyFields(&config)})

	raw, err := json.Marshal(masked.Config)
	require.NoError(t, err)
	assert.JSONEq(t, `{"slack": {"url_set": true}}`, string(raw))
}
