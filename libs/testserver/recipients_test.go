package testserver

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/databricks/databricks-sdk-go/service/sharing"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRecipientRetrieveTokenWithoutCredentials(t *testing.T) {
	server := New(t)
	provider := server.getWorkspaceForToken(UserNameTokenPrefix + "provider")
	created := provider.RecipientCreate(Request{Body: []byte(`{"name": "shared", "authentication_type": "TOKEN"}`)})
	recipient, ok := created.Body.(sharing.RecipientInfo)
	require.True(t, ok)
	_, token, _ := strings.Cut(recipient.Tokens[0].ActivationUrl, "?")

	// A request without credentials has no workspace of its own.
	request := Request{Vars: map[string]string{"activation_url": token}, URL: &url.URL{}}
	assert.Equal(t, 0, server.RecipientActivationUrlInfo(request).StatusCode)
	retrieved := server.RecipientRetrieveToken(request)
	assert.Equal(t, 0, retrieved.StatusCode)
	assert.True(t, provider.Recipients["shared"].Activated)
	assert.Equal(t, http.StatusNotFound, server.RecipientRetrieveToken(request).StatusCode)
}

func TestActivationToken(t *testing.T) {
	request := Request{Vars: map[string]string{"activation_url": "abc"}, URL: &url.URL{}}

	token, errResponse := activationToken(request)

	assert.Nil(t, errResponse)
	assert.Equal(t, "abc", token)
}

func TestActivationTokenOfWholeLink(t *testing.T) {
	const prefix = "/api/2.1/unity-catalog/public/data_sharing_activation"
	for _, tt := range []struct {
		name  string
		value string
	}{
		{
			name:  "the link as the classic SDK sends it, its token starting the query",
			value: "http:/host.test/delta_sharing/retrieve_config.html",
		},
		{
			name:  "the link as sdk-go sends it, with its token in the path",
			value: "http:/host.test/delta_sharing/retrieve_config.html?abc",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			request := Request{
				Method: "GET",
				Vars:   map[string]string{"activation_url": tt.value},
				URL:    &url.URL{Path: prefix + "/" + tt.value},
			}

			_, errResponse := activationToken(request)

			require.NotNil(t, errResponse)
			assert.Equal(t, http.StatusNotFound, errResponse.StatusCode)
			assert.Equal(t, map[string]string{
				"error_code": "ENDPOINT_NOT_FOUND",
				"message":    "No API found for 'GET /unity-catalog/public/data_sharing_activation/" + tt.value + "'",
			}, errResponse.Body)
		})
	}
}
