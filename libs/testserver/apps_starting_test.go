package testserver

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// status sends a request and returns its status code and body, whether or not it succeeded.
func (c *replayClient) status(method, path, body string) (int, string) {
	req, err := http.NewRequestWithContext(c.t.Context(), method, c.server.URL+path, strings.NewReader(body))
	require.NoError(c.t, err)
	req.Header = http.Header{"Authorization": {"Bearer " + replayToken}}
	resp, err := c.client.Do(req)
	require.NoError(c.t, err)
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	require.NoError(c.t, err)
	return resp.StatusCode, string(data)
}

// A compute that a create or start just brought up refuses an update, deployment, delete or
// another start until a read sees it ACTIVE.
func TestAppsRefuseWhileComputeStarting(t *testing.T) {
	for _, start := range []bool{false, true} {
		c := newReplayClient(t, newReplayServer(t))
		if start {
			c.call("POST", "/api/2.0/apps?no_compute=true", `{"name": "a"}`)
			c.call("POST", "/api/2.0/apps/a/start", "")
		} else {
			c.call("POST", "/api/2.0/apps", `{"name": "a"}`)
		}

		for _, req := range []struct {
			method  string
			path    string
			body    string
			message string
		}{
			{
				method:  "POST",
				path:    "/api/2.0/apps/a/update",
				body:    `{"app": {"description": "x"}, "update_mask": "description"}`,
				message: "Cannot update app a as its compute is in STARTING state.",
			},
			{
				method:  "PATCH",
				path:    "/api/2.0/apps/a",
				body:    `{"name": "a", "description": "x"}`,
				message: "Cannot update app a as its compute is in STARTING state.",
			},
			{
				method:  "POST",
				path:    "/api/2.0/apps/a/deployments",
				body:    `{}`,
				message: "Cannot deploy app a as it is not in RUNNING state: it is still starting.",
			},
			{
				method:  "DELETE",
				path:    "/api/2.0/apps/a",
				body:    "",
				message: "Cannot delete app a as it is not terminal with state STARTING,",
			},
			{
				method:  "POST",
				path:    "/api/2.0/apps/a/start",
				body:    "",
				message: "Cannot start app a as its compute is in STARTING state.",
			},
		} {
			code, body := c.status(req.method, req.path, req.body)
			assert.Equal(t, http.StatusBadRequest, code, req.path)
			assert.Contains(t, body, req.message)
		}

		assert.Equal(t, "STARTING", c.call("GET", "/api/2.0/apps/a", "")["compute_status"].(map[string]any)["state"])
		assert.Equal(t, "ACTIVE", c.call("GET", "/api/2.0/apps/a", "")["compute_status"].(map[string]any)["state"])
		c.call("POST", "/api/2.0/apps/a/deployments", `{}`)
		c.call("DELETE", "/api/2.0/apps/a", "")
	}
}

// An update keeps the compute running, so it does not refuse what follows.
func TestAppsUpdateKeepsComputeActive(t *testing.T) {
	c := newReplayClient(t, newReplayServer(t))
	c.call("POST", "/api/2.0/apps", `{"name": "a"}`)
	c.call("GET", "/api/2.0/apps/a", "")
	c.call("PATCH", "/api/2.0/apps/a", `{"name": "a", "description": "x"}`)
	assert.Equal(t, "ACTIVE", c.call("GET", "/api/2.0/apps/a", "")["compute_status"].(map[string]any)["state"])
	c.call("POST", "/api/2.0/apps/a/deployments", `{}`)
}
