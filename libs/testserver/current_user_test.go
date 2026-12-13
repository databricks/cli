package testserver

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/service/iam"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A request without a bearer token reaches the handlers with no workspace.
func TestMeWithoutToken(t *testing.T) {
	server := New(t)
	AddDefaultHandlers(server)

	t.Run("basic auth", func(t *testing.T) {
		w, err := databricks.NewWorkspaceClient(&databricks.Config{
			Host:     server.URL,
			Username: "someone",
			Password: "not-a-secret",
		})
		require.NoError(t, err)
		me, err := w.CurrentUser.Me(t.Context(), iam.MeRequest{})
		require.NoError(t, err)
		assert.Equal(t, TestUser.UserName, me.UserName)
	})

	t.Run("no credential", func(t *testing.T) {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, server.URL+"/api/2.0/preview/scim/v2/Me", nil)
		require.NoError(t, err)
		resp, err := http.DefaultClient.Do(req)
		require.NoError(t, err)
		defer resp.Body.Close()
		require.Equal(t, http.StatusOK, resp.StatusCode)
		var me iam.User
		require.NoError(t, json.NewDecoder(resp.Body).Decode(&me))
		assert.Equal(t, TestUser.UserName, me.UserName)
	})

	var nilWorkspace *FakeWorkspace
	assert.Equal(t, TestUser, nilWorkspace.CurrentUser())
	_, ok := nilWorkspace.Seeded("dev")
	assert.False(t, ok)
}

func TestSetCurrentUser(t *testing.T) {
	w := NewFakeWorkspace("http://example.test", "token")
	user := iam.User{Id: UserID, UserName: "someone@example.test"}
	w.SetCurrentUser(user)

	assert.Equal(t, user, w.CurrentUser())
	assert.Equal(t, user, w.MeUser("token"))
	assert.Contains(t, w.directories, "/Workspace/Users/someone@example.test")
}

func TestSeedStateIsSaved(t *testing.T) {
	dir := t.TempDir()
	w := NewFakeWorkspace("http://example.test", "token")
	w.SetCurrentUser(iam.User{Id: UserID, UserName: "someone@example.test"})
	record := SeedRecord{Lineage: "lineage", Serial: 3, Seeded: []string{"jobs.foo"}, NotSeeded: []string{"apps.bar"}}
	w.SetSeeded("dev", record)
	require.NoError(t, SaveWorld(w, dir))

	loaded := NewFakeWorkspace("http://example.test", "token")
	ok, err := LoadWorld(loaded, dir)
	require.NoError(t, err)
	require.True(t, ok)

	assert.Equal(t, "someone@example.test", loaded.CurrentUser().UserName)
	got, ok := loaded.Seeded("dev")
	require.True(t, ok)
	assert.Equal(t, record, got)
	_, ok = loaded.Seeded("prod")
	assert.False(t, ok)
}
