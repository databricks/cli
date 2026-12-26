package storage

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/oauth2"
)

func setup(t *testing.T) string {
	tempHomeDir := t.TempDir()
	return filepath.Join(tempHomeDir, "token-cache.json")
}

func TestStoreAndLookup(t *testing.T) {
	c, err := NewFileStore(t.Context(), WithFileLocation(setup(t)))
	require.NoError(t, err)
	err = c.Put("x", Entry{Token: &oauth2.Token{
		AccessToken: "abc",
	}})
	require.NoError(t, err)

	err = c.Put("y", Entry{Token: &oauth2.Token{
		AccessToken: "bcd",
	}})
	require.NoError(t, err)

	got, err := c.Lookup("x")
	require.NoError(t, err)
	assert.Equal(t, "abc", got.Token.AccessToken)

	_, err = c.Lookup("z")
	assert.Equal(t, ErrNotFound, err)
}

func TestStoreAndLookupPendingLogin(t *testing.T) {
	f := setup(t)
	c, err := NewFileStore(t.Context(), WithFileLocation(f))
	require.NoError(t, err)
	pending := &PendingLogin{
		DeviceCode: "device-code",
		UserCode:   "WDJBMJHT",
		Host:       "https://workspace.test",
		Scopes:     []string{"sql"},
	}
	require.NoError(t, c.Put("x#device-code", Entry{PendingLogin: pending}))

	got, err := c.Lookup("x#device-code")
	require.NoError(t, err)
	assert.Nil(t, got.Token)
	assert.Equal(t, pending, got.PendingLogin)

	raw, err := os.ReadFile(f)
	require.NoError(t, err)
	assert.JSONEq(t, `{
		"version": 1,
		"tokens": {
			"x#device-code": {"pending_login": {"device_code": "device-code", "user_code": "WDJBMJHT", "host": "https://workspace.test", "scopes": ["sql"]}}
		}
	}`, string(raw))
}

func TestDeleteMissingKeyDoesNotRewriteFile(t *testing.T) {
	f := setup(t)
	c, err := NewFileStore(t.Context(), WithFileLocation(f))
	require.NoError(t, err)
	// The store writes indented JSON, so a rewrite would change the file.
	raw := `{"version":1,"tokens":{"x":{"access_token":"abc"}}}`
	require.NoError(t, os.WriteFile(f, []byte(raw), ownerReadWrite))

	require.NoError(t, c.Delete("y"))
	got, err := os.ReadFile(f)
	require.NoError(t, err)
	assert.Equal(t, raw, string(got))

	require.NoError(t, c.Delete("x"))
	_, err = c.Lookup("x")
	assert.ErrorIs(t, err, ErrNotFound)
}

func TestNoStoreFileReturnsErrNotConfigured(t *testing.T) {
	l, err := NewFileStore(t.Context(), WithFileLocation(setup(t)))
	require.NoError(t, err)
	_, err = l.Lookup("x")
	assert.Equal(t, ErrNotFound, err)
}

func TestLoadCorruptFile(t *testing.T) {
	f := setup(t)
	err := os.MkdirAll(filepath.Dir(f), ownerExecReadWrite)
	require.NoError(t, err)
	err = os.WriteFile(f, []byte("abc"), ownerExecReadWrite)
	require.NoError(t, err)

	_, err = NewFileStore(t.Context(), WithFileLocation(f))
	assert.EqualError(t, err, "load: parse: invalid character 'a' looking for beginning of value")
}

func TestLoadWrongVersion(t *testing.T) {
	f := setup(t)
	err := os.MkdirAll(filepath.Dir(f), ownerExecReadWrite)
	require.NoError(t, err)
	err = os.WriteFile(f, []byte(`{"version": 823, "things": []}`), ownerExecReadWrite)
	require.NoError(t, err)

	_, err = NewFileStore(t.Context(), WithFileLocation(f))
	assert.EqualError(t, err, "load: needs version 1, got version 823")
}

func TestPutRotated(t *testing.T) {
	path := setup(t)
	c, err := NewFileStore(t.Context(), WithFileLocation(path))
	require.NoError(t, err)
	login := &oauth2.Token{AccessToken: "a1", RefreshToken: "r1"}
	other := &oauth2.Token{AccessToken: "b1", RefreshToken: "other"}
	pending := &PendingLogin{DeviceCode: "dc", UserCode: "uc", Host: "https://host"}
	require.NoError(t, c.Put("profile", Entry{Token: login}))
	require.NoError(t, c.Put("https://host", Entry{Token: login}))
	require.NoError(t, c.Put("other-profile", Entry{Token: other}))
	require.NoError(t, c.Put("profile#device-code", Entry{PendingLogin: pending}))
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Contains(t, string(raw), `"tokens": {`)
	raw = []byte(strings.Replace(string(raw), `"tokens": {`, `"tokens": {"null-entry": null,`, 1))
	require.NoError(t, os.WriteFile(path, raw, 0o600))

	rotated := &oauth2.Token{AccessToken: "a2", RefreshToken: "r2"}
	require.NoError(t, PutRotated(OAuthTokenStore(t.Context(), c, StorageModePlaintext), "profile", Entry{Token: rotated}, "r1"))

	want := map[string]Entry{
		"profile":             {Token: rotated},
		"https://host":        {Token: rotated},
		"other-profile":       {Token: other},
		"profile#device-code": {PendingLogin: pending},
	}
	for key, e := range want {
		got, err := c.Lookup(key)
		require.NoError(t, err)
		assert.Equal(t, e, got, key)
	}
}

func TestPutRotatedEmptyOldTokenOnlyWritesKey(t *testing.T) {
	c, err := NewFileStore(t.Context(), WithFileLocation(setup(t)))
	require.NoError(t, err)
	noRefresh := &oauth2.Token{AccessToken: "b1"}
	require.NoError(t, c.Put("other-profile", Entry{Token: noRefresh}))

	rotated := &oauth2.Token{AccessToken: "a2", RefreshToken: "r2"}
	require.NoError(t, PutRotated(c, "profile", Entry{Token: rotated}, ""))

	got, err := c.Lookup("profile")
	require.NoError(t, err)
	assert.Equal(t, rotated, got.Token)
	got, err = c.Lookup("other-profile")
	require.NoError(t, err)
	assert.Equal(t, noRefresh, got.Token)
}

// Two profiles on the same host are separate logins. A refresh of one must not
// touch the other, even though both logins wrote the shared host entry.
func TestPutRotatedLeavesOtherLoginsOnTheSameHost(t *testing.T) {
	const host = "https://workspace.cloud.databricks.test"
	c, err := NewFileStore(t.Context(), WithFileLocation(setup(t)))
	require.NoError(t, err)
	// Logins write through the dual-writing store, as `auth login` does.
	require.NoError(t, NewDualWritingStore(c, hostArg{key: "alice", hostKey: host}).Put("alice", Entry{Token: &oauth2.Token{RefreshToken: "a1"}}))
	require.NoError(t, NewDualWritingStore(c, hostArg{key: "bob", hostKey: host}).Put("bob", Entry{Token: &oauth2.Token{RefreshToken: "b1"}}))
	refresh := OAuthTokenStore(t.Context(), c, StorageModePlaintext)

	require.NoError(t, PutRotated(refresh, "bob", Entry{Token: &oauth2.Token{RefreshToken: "b2"}}, "b1"))
	require.NoError(t, PutRotated(refresh, "alice", Entry{Token: &oauth2.Token{RefreshToken: "a2"}}, "a1"))

	want := map[string]string{"alice": "a2", "bob": "b2", host: "b2"}
	for key, rt := range want {
		got, err := c.Lookup(key)
		require.NoError(t, err)
		assert.Equal(t, rt, got.Token.RefreshToken, key)
	}
}
