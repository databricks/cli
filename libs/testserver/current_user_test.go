package testserver

import (
	"testing"

	"github.com/databricks/databricks-sdk-go/service/iam"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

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
