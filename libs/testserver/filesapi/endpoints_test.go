package filesapi_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// POST /__testserver/files/endpoints sets, per workspace, the endpoints GET
// /api/2.0/fs/endpoints lists and their order.
func TestSetEndpoints(t *testing.T) {
	c := newMultipartClient(t)

	assert.Equal(t, []string{"IO_OFFLOAD", "FILES_API_2.0"}, listEndpoints(c, "dbapi-a"), "the default")

	status, out := setEndpoints(c, "dbapi-a", `{"endpoints": ["FILES_API_2.0", "IO_OFFLOAD"]}`)
	require.Equal(t, http.StatusOK, status, out)
	assert.Equal(t, []string{"FILES_API_2.0", "IO_OFFLOAD"}, listEndpoints(c, "dbapi-a"))
	assert.Equal(t, []string{"IO_OFFLOAD", "FILES_API_2.0"}, listEndpoints(c, "dbapi-b"), "another workspace keeps the default")

	status, out = setEndpoints(c, "dbapi-a", `{"endpoints": []}`)
	require.Equal(t, http.StatusOK, status, out)
	assert.Empty(t, listEndpoints(c, "dbapi-a"))

	for _, body := range []string{
		`{"endpoints": ["FILES_API_9"]}`,
		`{"endpoints": ["IO_OFFLOAD", "IO_OFFLOAD"]}`,
		`{}`,
	} {
		status, out = setEndpoints(c, "dbapi-a", body)
		assert.Equal(t, http.StatusBadRequest, status, body)
		assert.Equal(t, "INVALID_PARAMETER_VALUE", errorCode(t, []byte(out)), body)
	}
	assert.Empty(t, listEndpoints(c, "dbapi-a"), "a refused list changes nothing")

	status, _ = setEndpoints(c, "", `{"endpoints": []}`)
	assert.Equal(t, http.StatusUnauthorized, status, "no workspace")
}

// setEndpoints posts body to POST /__testserver/files/endpoints as token's
// workspace, or as none if token is empty.
func setEndpoints(c multipartClient, token, body string) (int, string) {
	header := http.Header{}
	if token != "" {
		header.Set("Authorization", "Bearer "+token)
	}
	status, _, out := c.send("POST", c.url+"/__testserver/files/endpoints", header, []byte(body))
	return status, string(out)
}

// listEndpoints returns the endpoints GET /api/2.0/fs/endpoints lists to
// token's workspace, by the names tests give them.
func listEndpoints(c multipartClient, token string) []string {
	status, _, out := c.send("GET", c.url+"/api/2.0/fs/endpoints", http.Header{"Authorization": {"Bearer " + token}}, nil)
	require.Equal(c.t, http.StatusOK, status, string(out))
	var body struct {
		Endpoints []struct {
			API        string `json:"api"`
			APIVersion string `json:"api_version"`
		} `json:"endpoints"`
	}
	require.NoError(c.t, json.Unmarshal(out, &body))
	var names []string
	for _, e := range body.Endpoints {
		names = append(names, strings.TrimSuffix(e.API+"_"+e.APIVersion, "_"))
	}
	return names
}
