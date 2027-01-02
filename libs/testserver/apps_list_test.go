package testserver

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// A list that pages while a deleted app tears down must still return every live app.
func TestAppsListPagesWhileAnAppTearsDown(t *testing.T) {
	c := newReplayClient(t, newReplayServer(t))
	c.call("POST", "/api/2.0/apps?no_compute=true", `{"name": "a"}`)
	c.call("DELETE", "/api/2.0/apps/a", "")
	c.call("POST", "/api/2.0/apps", `{"name": "b"}`)
	c.call("POST", "/api/2.0/apps", `{"name": "c"}`)

	listAll := func() []string {
		var names []string
		token := ""
		for {
			path := "/api/2.0/apps?page_size=1"
			if token != "" {
				path += "&page_token=" + token
			}
			page := c.call("GET", path, "")
			for _, app := range page["apps"].([]any) {
				names = append(names, app.(map[string]any)["name"].(string))
			}
			token, _ = page["next_page_token"].(string)
			if token == "" {
				return names
			}
		}
	}
	// The first list finds a DELETING, the second finds it gone.
	assert.Equal(t, []string{"a", "b", "c"}, listAll())
	assert.Equal(t, []string{"b", "c"}, listAll())
}
