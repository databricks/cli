package auth

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"github.com/databricks/cli/libs/databrickscfg"
	"github.com/databricks/cli/libs/iamutil/iamutiltest"
	"github.com/databricks/cli/libs/testserver"
	"github.com/databricks/databricks-sdk-go/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestProfiles(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	configFile := filepath.Join(dir, ".databrickscfg")

	// Create a config file with a profile
	err := databrickscfg.SaveToProfile(ctx, &config.Config{
		ConfigFile: configFile,
		Profile:    "profile1",
		Host:       "abc.cloud.databricks.com",
		Token:      "token1",
		AuthType:   "pat",
	})
	require.NoError(t, err)

	// Let the environment think we're using another profile
	t.Setenv("DATABRICKS_HOST", "https://def.cloud.databricks.com")
	t.Setenv("HOME", dir)
	if runtime.GOOS == "windows" {
		t.Setenv("USERPROFILE", dir)
	}

	// Load the profile
	profile := &profileMetadata{Name: "profile1"}
	profile.Load(ctx, configFile, true, profileValidationTimeout)

	// Check the profile
	assert.Equal(t, "profile1", profile.Name)
	assert.Equal(t, "https://abc.cloud.databricks.com", profile.Host)
	assert.Equal(t, "aws", profile.Cloud)
	assert.Equal(t, "pat", profile.AuthType)
}

// TestProfileLoadSkipValidateMakesNoRequests guards the --skip-validate
// contract: EnsureResolved would otherwise fetch /.well-known/databricks-config
// for every profile, so the handler counts every request it receives.
func TestProfileLoadSkipValidateMakesNoRequests(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.WriteHeader(http.StatusNotFound)
	}))
	t.Cleanup(server.Close)

	dir := t.TempDir()
	configFile := filepath.Join(dir, ".databrickscfg")
	t.Setenv("HOME", dir)
	if runtime.GOOS == "windows" {
		t.Setenv("USERPROFILE", dir)
	}

	content := "[offline-profile]\nhost = " + server.URL + "\ntoken = test-token\n"
	require.NoError(t, os.WriteFile(configFile, []byte(content), 0o600))

	p := &profileMetadata{Name: "offline-profile", Host: server.URL}
	p.Load(t.Context(), configFile, true, profileValidationTimeout)

	assert.Zero(t, requests.Load(), "expected no network calls with skipValidate")
	assert.Equal(t, server.URL, p.Host)
	assert.False(t, p.Valid)
}

func TestProfilesDefaultMarker(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	configFile := filepath.Join(dir, ".databrickscfg")

	// Create two profiles.
	for _, name := range []string{"profile-a", "profile-b"} {
		err := databrickscfg.SaveToProfile(ctx, &config.Config{
			ConfigFile: configFile,
			Profile:    name,
			Host:       "https://" + name + ".cloud.databricks.com",
			Token:      "token",
		})
		require.NoError(t, err)
	}

	// Set profile-a as the default.
	err := databrickscfg.SetDefaultProfile(ctx, "profile-a", configFile)
	require.NoError(t, err)

	t.Setenv("HOME", dir)
	if runtime.GOOS == "windows" {
		t.Setenv("USERPROFILE", dir)
	}

	// Read back the default profile and verify.
	defaultProfile, err := databrickscfg.GetDefaultProfile(ctx, configFile)
	require.NoError(t, err)
	assert.Equal(t, "profile-a", defaultProfile)
}

// newSPOGServer creates a mock SPOG server that returns account-scoped OIDC.
// It serves both validation endpoints since SPOG workspace profiles (with a
// real workspace_id) need identity/me, while account profiles need
// Workspaces.List. The workspace-only newWorkspaceServer omits the account
// endpoint to prove routing correctness for non-SPOG hosts.
func newSPOGServer(t *testing.T, accountID string) *httptest.Server {
	t.Helper()
	iamutiltest.IsolateSCIMFallbackMemo(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/.well-known/databricks-config":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"account_id":    accountID,
				"oidc_endpoint": r.Host + "/oidc/accounts/" + accountID,
			})
		case "/api/2.0/accounts/" + accountID + "/workspaces":
			_ = json.NewEncoder(w).Encode([]map[string]any{})
		case "/api/2.0/identity/me":
			// SPOG workspace profiles also need the current user to resolve.
			_ = json.NewEncoder(w).Encode(map[string]any{"user": map[string]any{"user_id": "1", "username": "test-user"}})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(server.Close)
	return server
}

// newWorkspaceServer creates a mock workspace server that returns workspace-scoped
// OIDC and only serves the workspace validation endpoint. The account validation
// endpoint returns 404 to prove the workspace path was taken.
func newWorkspaceServer(t *testing.T, accountID string) *httptest.Server {
	t.Helper()
	iamutiltest.IsolateSCIMFallbackMemo(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/.well-known/databricks-config":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"account_id":    accountID,
				"oidc_endpoint": r.Host + "/oidc",
			})
		case "/api/2.0/identity/me":
			_ = json.NewEncoder(w).Encode(map[string]any{"user": map[string]any{"user_id": "1", "username": "test-user"}})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(server.Close)
	return server
}

func TestProfileLoadSPOGConfigType(t *testing.T) {
	spogServer := newSPOGServer(t, "spog-acct")
	wsServer := newWorkspaceServer(t, "ws-acct")

	cases := []struct {
		name        string
		host        string
		accountID   string
		workspaceID string
		wantValid   bool
	}{
		{
			name:      "SPOG account profile validated as account",
			host:      spogServer.URL,
			accountID: "spog-acct",
			wantValid: true,
		},
		{
			name:        "SPOG workspace profile validated as workspace",
			host:        spogServer.URL,
			accountID:   "spog-acct",
			workspaceID: "ws-123",
			wantValid:   true,
		},
		{
			name:        "SPOG profile with workspace_id=none validated as account",
			host:        spogServer.URL,
			accountID:   "spog-acct",
			workspaceID: "none",
			wantValid:   true,
		},
		{
			name:      "classic workspace with account_id from discovery stays workspace",
			host:      wsServer.URL,
			accountID: "ws-acct",
			wantValid: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			iamutiltest.IsolateSCIMFallbackMemo(t)
			dir := t.TempDir()
			configFile := filepath.Join(dir, ".databrickscfg")
			t.Setenv("HOME", dir)
			if runtime.GOOS == "windows" {
				t.Setenv("USERPROFILE", dir)
			}

			content := "[test-profile]\nhost = " + tc.host + "\ntoken = test-token\n"
			if tc.accountID != "" {
				content += "account_id = " + tc.accountID + "\n"
			}
			if tc.workspaceID != "" {
				content += "workspace_id = " + tc.workspaceID + "\n"
			}
			require.NoError(t, os.WriteFile(configFile, []byte(content), 0o600))

			p := &profileMetadata{
				Name:      "test-profile",
				Host:      tc.host,
				AccountID: tc.accountID,
			}
			p.Load(t.Context(), configFile, false, profileValidationTimeout)

			assert.Equal(t, tc.wantValid, p.Valid, "Valid mismatch")
			assert.NotEmpty(t, p.Host, "Host should be set")
			assert.NotEmpty(t, p.AuthType, "AuthType should be set")
		})
	}
}

func TestClassicAccountsHostConfigType(t *testing.T) {
	// Classic accounts.* hosts can't be tested through Load() because httptest
	// generates 127.0.0.1 URLs. Verify directly that ConfigType() classifies
	// them as AccountConfig, so the SPOG override is never needed.
	cfg := &config.Config{
		Host:      "https://accounts.cloud.databricks.com",
		AccountID: "acct-123",
	}
	assert.Equal(t, config.AccountConfig, cfg.ConfigType())

	// Even with SPOG-like discovery data, accounts.* stays AccountConfig.
	cfg.DiscoveryURL = "https://accounts.cloud.databricks.com/oidc/accounts/acct-123/.well-known/oauth-authorization-server"
	assert.Equal(t, config.AccountConfig, cfg.ConfigType())
}

func TestProfileLoadNoDiscoveryStaysWorkspace(t *testing.T) {
	iamutiltest.IsolateSCIMFallbackMemo(t)
	// When .well-known returns 404 and the unified-host fallback is false,
	// the SPOG override should NOT trigger even if account_id is set. The
	// profile should stay WorkspaceConfig and validate via identity/me.
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/.well-known/databricks-config":
			w.WriteHeader(http.StatusNotFound)
		case "/api/2.0/identity/me":
			_ = json.NewEncoder(w).Encode(map[string]any{"user": map[string]any{"user_id": "1", "username": "test-user"}})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(server.Close)

	dir := t.TempDir()
	configFile := filepath.Join(dir, ".databrickscfg")
	t.Setenv("HOME", dir)
	if runtime.GOOS == "windows" {
		t.Setenv("USERPROFILE", dir)
	}

	content := "[ws-profile]\nhost = " + server.URL + "\ntoken = test-token\naccount_id = some-acct\n"
	require.NoError(t, os.WriteFile(configFile, []byte(content), 0o600))

	p := &profileMetadata{
		Name:      "ws-profile",
		Host:      server.URL,
		AccountID: "some-acct",
	}
	p.Load(t.Context(), configFile, false, profileValidationTimeout)

	assert.True(t, p.Valid, "should validate as workspace when discovery is unavailable")
	assert.NotEmpty(t, p.Host)
	assert.Equal(t, "pat", p.AuthType)
}

// TestProfileLoadTimesOutOnUnresponsiveHost is a regression test for a hang:
// the SDK retries transient network failures for ~5 minutes by default, so a
// host that accepts the connection but never responds would stall the whole
// `auth profiles` listing. The timeout passed to Load must bound the wait
// (including the EnsureResolved metadata fetch, which runs on context.Background
// and so is only reachable via HTTPTimeoutSeconds/RetryTimeoutSeconds).
//
// A 2s timeout is passed here — kept >=1s because Load derives the SDK's
// integer-second budgets from it, and a sub-second value would floor to 0
// (which the SDK reads as "use the default", defeating the test).
func TestProfileLoadTimesOutOnUnresponsiveHost(t *testing.T) {
	iamutiltest.IsolateSCIMFallbackMemo(t)
	// A server that hangs every request until the client gives up. Waiting on
	// the request context (rather than a private channel) means the handler
	// returns as soon as our timeout cancels the call, so server.Close doesn't
	// block on a leaked connection during cleanup.
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	}))
	t.Cleanup(server.Close)

	dir := t.TempDir()
	configFile := filepath.Join(dir, ".databrickscfg")
	t.Setenv("HOME", dir)
	if runtime.GOOS == "windows" {
		t.Setenv("USERPROFILE", dir)
	}
	content := "[hung]\nhost = " + server.URL + "\ntoken = test-token\n"
	require.NoError(t, os.WriteFile(configFile, []byte(content), 0o600))

	p := &profileMetadata{Name: "hung", Host: server.URL}
	start := time.Now()
	p.Load(t.Context(), configFile, false, 2*time.Second)
	elapsed := time.Since(start)

	assert.False(t, p.Valid, "an unresponsive host must not validate")
	// Generously above the 2s bound (metadata fetch + validation call, each
	// bounded) but far below the SDK's ~5m default that this timeout prevents.
	// A regression that drops the bound would blow past this and the whole
	// package would then hit the go test -timeout instead.
	assert.Less(t, elapsed, 60*time.Second, "Load must be bounded by profileValidationTimeout, not the SDK default")
}

// A profile whose workspace fails identity/me persistently still validates through the
// SCIM fallback within the probe's deadline, instead of the deadline being spent on
// identity/me retries and the profile reported as invalid.
func TestProfileLoadValidatesThroughSCIMWhenIdentityMeFails(t *testing.T) {
	iamutiltest.IsolateSCIMFallbackMemo(t)
	server := testserver.New(t)
	t.Cleanup(server.Close)
	// The handlers registered first win, so the overrides go in before the defaults.
	notAvailable := func(testserver.Request) any {
		return testserver.Response{StatusCode: http.StatusServiceUnavailable, Body: map[string]any{"error_code": "TEMPORARILY_UNAVAILABLE", "message": "down"}}
	}
	server.Handle("GET", "/api/2.0/identity/me", notAvailable)
	server.Handle("GET", "/api/2.0/identity/me/transitive-parent-groups", notAvailable)
	server.Handle("GET", "/api/2.0/preview/scim/v2/Me", func(testserver.Request) any {
		return map[string]any{"id": "77", "userName": "tester@databricks.com"}
	})
	testserver.AddDefaultHandlers(server)

	dir := t.TempDir()
	t.Setenv("HOME", dir)
	if runtime.GOOS == "windows" {
		t.Setenv("USERPROFILE", dir)
	}
	configFile := filepath.Join(dir, ".databrickscfg")
	require.NoError(t, os.WriteFile(configFile, []byte("[scim]\nhost = "+server.URL+"\ntoken = test-token\n"), 0o600))

	p := &profileMetadata{Name: "scim"}
	p.Load(t.Context(), configFile, false, profileValidationTimeout)
	assert.True(t, p.Valid)
}

func TestProfileLoadAssumedGroupFallback(t *testing.T) {
	iamutiltest.IsolateSCIMFallbackMemo(t)
	server := testserver.New(t)
	t.Cleanup(server.Close)
	testserver.AddDefaultHandlers(server)
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	if runtime.GOOS == "windows" {
		t.Setenv("USERPROFILE", dir)
	}
	configFile := filepath.Join(dir, ".databrickscfg")
	require.NoError(t, os.WriteFile(configFile, []byte("[group]\nhost = "+server.URL+"\ntoken = "+testserver.AssumedGroupIdentityMeNotEnabledTokenPrefix+"-test\n"), 0o600))
	p := &profileMetadata{Name: "group"}
	p.Load(t.Context(), configFile, false, profileValidationTimeout)
	assert.True(t, p.Valid)
}

func TestAuthTypeFromConfig(t *testing.T) {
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
			name: "conflicting pat and basic",
			keys: map[string]string{"host": host, "token": "dapi", "username": "u", "password": "p"},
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
			name:     "oauth m2m supports group role assumption",
			keys:     map[string]string{"host": host, "client_id": "c", "client_secret": "s", "group_id": "group-id"},
			authType: "oauth-m2m",
		},
		{
			name:     "explicit auth type is retained with group role assumption",
			keys:     map[string]string{"host": host, "token": "dapi", "group_id": "group-id", "auth_type": "pat"},
			authType: "pat",
		},
		{
			name:     "explicit auth_type wins over client credentials",
			keys:     map[string]string{"host": host, "client_id": "c", "client_secret": "s", "auth_type": "azure-cli"},
			authType: "azure-cli",
		},
		{
			name: "conflicting pat and client credentials",
			keys: map[string]string{"host": host, "token": "dapi", "client_id": "c", "client_secret": "s"},
		},
		{
			name: "conflicting basic and client credentials",
			keys: map[string]string{"host": host, "username": "u", "password": "p", "client_id": "c", "client_secret": "s"},
		},
		{
			name:     "explicit auth type selects conflicting credentials",
			keys:     map[string]string{"host": host, "token": "dapi", "username": "u", "password": "p", "auth_type": "basic"},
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
		{
			name:     "azure client secret",
			keys:     map[string]string{"host": host, "cloud": "Azure", "azure_client_id": "c", "azure_client_secret": "s", "azure_tenant_id": "t"},
			authType: "azure-client-secret",
		},
		{
			name: "azure client secret without tenant",
			keys: map[string]string{"host": host, "cloud": "Azure", "azure_client_id": "c", "azure_client_secret": "s"},
		},
		{
			name: "azure client secret without secret",
			keys: map[string]string{"host": host, "cloud": "Azure", "azure_client_id": "c", "azure_tenant_id": "t"},
		},
		{
			name: "azure client secret on another cloud",
			keys: map[string]string{"host": host, "cloud": "GCP", "azure_client_id": "c", "azure_client_secret": "s", "azure_tenant_id": "t"},
		},
		{
			name:     "azure msi before client secret",
			keys:     map[string]string{"host": host, "cloud": "Azure", "azure_use_msi": "true", "azure_client_id": "c", "azure_client_secret": "s", "azure_tenant_id": "t"},
			authType: "azure-msi",
		},
		{
			name:     "azure msi resource id on account-only profile",
			keys:     map[string]string{"account_id": "account-id", "azure_workspace_resource_id": "/subscriptions/test/resourceGroups/test/providers/Microsoft.Databricks/workspaces/test", "azure_use_msi": "true"},
			authType: "azure-msi",
		},
		{
			name: "azure msi without host or resource id",
			keys: map[string]string{"cloud": "Azure", "azure_use_msi": "true"},
		},
		{
			name: "azure cli needs runtime credentials",
			keys: map[string]string{"host": host, "cloud": "Azure", "azure_tenant_id": "t"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := &config.Config{}
			require.NoError(t, config.ConfigAttributes.ResolveFromStringMap(cfg, tc.keys))
			assert.Equal(t, tc.authType, authTypeFromConfig(cfg))
		})
	}
}

func TestAuthTypeFromConfigGroupRoleAssumption(t *testing.T) {
	const host = "https://workspace.example.test"
	cases := []struct {
		strategy config.CredentialsStrategy
		keys     map[string]string
	}{
		{
			strategy: config.PatCredentials{},
			keys:     map[string]string{"host": host, "token": "dapi"},
		},
		{
			strategy: config.BasicCredentials{},
			keys:     map[string]string{"host": host, "username": "u", "password": "p"},
		},
		{
			strategy: config.AzureMsiCredentials{},
			keys:     map[string]string{"host": host, "cloud": "Azure", "azure_use_msi": "true"},
		},
		{
			strategy: config.AzureClientSecretCredentials{},
			keys:     map[string]string{"host": host, "cloud": "Azure", "azure_client_id": "c", "azure_client_secret": "s", "azure_tenant_id": "t"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.strategy.Name(), func(t *testing.T) {
			cfg := &config.Config{}
			require.NoError(t, config.ConfigAttributes.ResolveFromStringMap(cfg, tc.keys))
			assert.Equal(t, tc.strategy.Name(), authTypeFromConfig(cfg))
			cfg.GroupID = "group-id"
			// These SDK strategies reject the group before authentication.
			_, err := tc.strategy.Configure(t.Context(), cfg)
			require.ErrorContains(t, err, "does not support group role assumption")
			assert.Empty(t, authTypeFromConfig(cfg))
		})
	}
}

// TestProfileLoadSkipValidateIgnoresEnvForInference checks that an auth
// variable in the environment does not change the inferred auth type, because
// --skip-validate reads only the config file.
func TestProfileLoadSkipValidateIgnoresEnvForInference(t *testing.T) {
	t.Setenv("DATABRICKS_CLIENT_SECRET", "s")
	configFile := writeTempConfig(t, "[p]\nhost = https://abc.cloud.databricks.test\nclient_id = c\n")

	p := &profileMetadata{Name: "p"}
	p.Load(t.Context(), configFile, true, profileValidationTimeout)

	assert.Empty(t, p.AuthType)
}

// TestProfileLoadSkipValidateMalformedValueKeepsAuthTypeEmpty checks that a
// profile whose config fails to resolve gets no inferred auth type.
func TestProfileLoadSkipValidateMalformedValueKeepsAuthTypeEmpty(t *testing.T) {
	configFile := writeTempConfig(t, "[p]\nhost = https://abc.cloud.databricks.test\ntoken = t\nrate_limit = not-a-number\n")

	p := &profileMetadata{Name: "p"}
	p.Load(t.Context(), configFile, true, profileValidationTimeout)

	assert.Empty(t, p.AuthType)
}
