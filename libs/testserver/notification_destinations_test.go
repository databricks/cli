package testserver

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/databricks/databricks-sdk-go/service/settings"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNotificationDestinations(t *testing.T) {
	e := newTestEmbedded(t)
	const path = embeddedTestHost + "/api/2.0/notification-destinations"

	var ids []string
	for _, body := range []string{
		`{"display_name": "mail", "config": {"email": {"addresses": ["a@example.com"]}}}`,
		`{"display_name": "hook", "config": {"generic_webhook": {"url": "https://example.com"}}}`,
		`{"display_name": "chat", "config": {"slack": {"url": "https://example.com"}}}`,
	} {
		status, resp := call(t, e, http.MethodPost, path, "", body)
		require.Equal(t, http.StatusOK, status, resp)
		var d settings.NotificationDestination
		require.NoError(t, json.Unmarshal([]byte(resp), &d))
		ids = append(ids, d.Id)
	}

	status, resp := call(t, e, http.MethodGet, path+"/"+ids[1], "", "")
	require.Equal(t, http.StatusOK, status, resp)
	var hook settings.NotificationDestination
	require.NoError(t, json.Unmarshal([]byte(resp), &hook))
	assert.Equal(t, settings.DestinationTypeWebhook, hook.DestinationType)
	assert.Equal(t, "hook", hook.DisplayName)

	// Two pages of two and one.
	status, resp = call(t, e, http.MethodGet, path+"?page_size=2", "", "")
	require.Equal(t, http.StatusOK, status, resp)
	var page settings.ListNotificationDestinationsResponse
	require.NoError(t, json.Unmarshal([]byte(resp), &page))
	assert.Len(t, page.Results, 2)
	require.NotEmpty(t, page.NextPageToken)
	status, resp = call(t, e, http.MethodGet, path+"?page_size=2&page_token="+page.NextPageToken, "", "")
	require.Equal(t, http.StatusOK, status, resp)
	page = settings.ListNotificationDestinationsResponse{}
	require.NoError(t, json.Unmarshal([]byte(resp), &page))
	assert.Len(t, page.Results, 1)
	assert.Empty(t, page.NextPageToken)

	status, _ = call(t, e, http.MethodDelete, path+"/"+ids[0], "", "")
	assert.Equal(t, http.StatusOK, status)
	status, _ = call(t, e, http.MethodGet, path+"/"+ids[0], "", "")
	assert.Equal(t, http.StatusNotFound, status)

	status, _ = call(t, e, http.MethodPost, path, "", `{"display_name": "none", "config": {}}`)
	assert.Equal(t, http.StatusBadRequest, status)
}
