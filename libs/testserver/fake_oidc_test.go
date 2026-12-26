package testserver

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestOidcTokenExpiresInIsNumber(t *testing.T) {
	response := (&FakeOidc{}).OidcToken(Request{})
	body, err := json.Marshal(response.Body)
	require.NoError(t, err)
	assert.JSONEq(t, `{"access_token":"oauth-token","expires_in":3600,"scope":"all-apis","token_type":"Bearer"}`, string(body))
}
