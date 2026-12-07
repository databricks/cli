package auth

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestProfileMetadataIsEmpty(t *testing.T) {
	cases := []struct {
		name  string
		meta  profileMetadata
		empty bool
	}{
		{
			name:  "no host or account",
			meta:  profileMetadata{Name: "p"},
			empty: true,
		},
		{
			name: "host set",
			meta: profileMetadata{Name: "p", Host: "https://x.cloud.databricks.test"},
		},
		{
			name: "account set",
			meta: profileMetadata{Name: "p", AccountID: "acct"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.empty, tc.meta.IsEmpty())
		})
	}
}

func TestAuthTypeFromKeys(t *testing.T) {
	const host = "https://abc.cloud.databricks.test"
	cases := []struct {
		name     string
		keys     map[string]string
		authType string
	}{
		{
			name:     "explicit auth_type wins over inference",
			keys:     map[string]string{"host": host, "token": "dapi", "auth_type": "databricks-cli"},
			authType: "databricks-cli",
		},
		{
			name:     "explicit pat",
			keys:     map[string]string{"host": host, "token": "dapi", "auth_type": "pat"},
			authType: "pat",
		},
		{
			name:     "token implies pat",
			keys:     map[string]string{"host": host, "token": "dapi"},
			authType: "pat",
		},
		{
			name:     "username and password imply basic",
			keys:     map[string]string{"host": host, "username": "u", "password": "p"},
			authType: "basic",
		},
		{
			name:     "pat takes precedence over basic",
			keys:     map[string]string{"host": host, "token": "dapi", "username": "u", "password": "p"},
			authType: "pat",
		},
		{
			name: "token without host",
			keys: map[string]string{"token": "dapi"},
		},
		{
			name: "password without username",
			keys: map[string]string{"host": host, "password": "p"},
		},
		{
			name: "username without password",
			keys: map[string]string{"host": host, "username": "u"},
		},
		{
			name: "basic without host",
			keys: map[string]string{"username": "u", "password": "p"},
		},
		{
			name:     "client credentials imply oauth m2m",
			keys:     map[string]string{"host": host, "client_id": "c", "client_secret": "s"},
			authType: "oauth-m2m",
		},
		{
			name:     "explicit auth_type wins over client credentials",
			keys:     map[string]string{"host": host, "client_id": "c", "client_secret": "s", "auth_type": "azure-cli"},
			authType: "azure-cli",
		},
		{
			name:     "pat takes precedence over client credentials",
			keys:     map[string]string{"host": host, "token": "dapi", "client_id": "c", "client_secret": "s"},
			authType: "pat",
		},
		{
			name:     "basic takes precedence over client credentials",
			keys:     map[string]string{"host": host, "username": "u", "password": "p", "client_id": "c", "client_secret": "s"},
			authType: "basic",
		},
		{
			name: "client id without secret",
			keys: map[string]string{"host": host, "client_id": "c"},
		},
		{
			name: "client secret without id",
			keys: map[string]string{"host": host, "client_secret": "s"},
		},
		{
			name: "client credentials without host",
			keys: map[string]string{"client_id": "c", "client_secret": "s"},
		},
		{
			name: "host only",
			keys: map[string]string{"host": host},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.authType, authTypeFromKeys(tc.keys))
		})
	}
}

func TestProfilesSkipValidateFlagIsAcceptedAndHidden(t *testing.T) {
	cmd := newProfilesCommand()
	flag := cmd.Flags().Lookup("skip-validate")
	require.NotNil(t, flag, "--skip-validate must still be accepted")
	assert.True(t, flag.Hidden, "--skip-validate should be hidden")
	require.NoError(t, cmd.Flags().Parse([]string{"--skip-validate"}))
}
