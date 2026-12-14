package testserver

import (
	"net/http"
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
	request := Request{Vars: map[string]string{"activation_url": token}}
	assert.Equal(t, 0, server.RecipientActivationUrlInfo(request).StatusCode)
	retrieved := server.RecipientRetrieveToken(request)
	assert.Equal(t, 0, retrieved.StatusCode)
	assert.True(t, provider.Recipients["shared"].Activated)
	assert.Equal(t, http.StatusNotFound, server.RecipientRetrieveToken(request).StatusCode)
}
