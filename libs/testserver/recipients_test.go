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
	for _, tt := range []struct {
		name     string
		value    string
		rawQuery string
	}{
		{
			name:  "the token",
			value: "abc",
		},
		{
			name:  "the link with its token in the path",
			value: "http://host.test/delta_sharing/retrieve_config.html?abc",
		},
		{
			name:     "the link sent unescaped, with its token starting the query",
			value:    "http:/host.test/delta_sharing/retrieve_config.html",
			rawQuery: "abc?",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			request := Request{Vars: map[string]string{"activation_url": tt.value}, URL: &url.URL{RawQuery: tt.rawQuery}}
			assert.Equal(t, "abc", activationToken(request))
		})
	}
}
