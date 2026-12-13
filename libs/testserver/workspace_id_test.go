package testserver

import (
	"io"
	"net/http"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A request without a bearer token has no workspace. The handlers that report the
// workspace ID still answer, with the test value.
func TestWorkspaceIDWithoutWorkspace(t *testing.T) {
	assert.Equal(t, int64(TestWorkspaceID), (*FakeWorkspace)(nil).WorkspaceID())

	s := New(t)
	AddDefaultHandlers(s)

	for _, auth := range []func(*http.Request){
		func(r *http.Request) { r.SetBasicAuth("user", "password") },
		func(*http.Request) {},
	} {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, s.URL+"/api/2.0/preview/scim/v2/Me", nil)
		require.NoError(t, err)
		auth(req)
		resp, err := http.DefaultClient.Do(req)
		require.NoError(t, err)
		resp.Body.Close()
		assert.Equal(t, http.StatusOK, resp.StatusCode)
		assert.Equal(t, strconv.Itoa(TestWorkspaceID), resp.Header.Get("X-Databricks-Org-Id"))

		req, err = http.NewRequestWithContext(t.Context(), http.MethodGet, s.URL+"/api/2.1/unity-catalog/current-metastore-assignment", nil)
		require.NoError(t, err)
		auth(req)
		resp, err = http.DefaultClient.Do(req)
		require.NoError(t, err)
		body, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		require.NoError(t, err)
		assert.Equal(t, http.StatusOK, resp.StatusCode)
		assert.Contains(t, string(body), `"workspace_id": `+strconv.Itoa(TestWorkspaceID))
	}
}
