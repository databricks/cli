package databrickscfg

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/databricks/databricks-sdk-go/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLoaderSkipsEmptyHost(t *testing.T) {
	cfg := config.Config{
		Loaders: []config.Loader{
			ResolveProfileFromHost,
		},
		Host: "",
	}

	err := cfg.EnsureResolved()
	assert.NoError(t, err)
}

func TestLoaderSkipsExistingAuth(t *testing.T) {
	cfg := config.Config{
		Loaders: []config.Loader{
			ResolveProfileFromHost,
		},
		Host:  "https://foo.test",
		Token: "nonempty means pat auth",
	}

	err := cfg.EnsureResolved()
	assert.NoError(t, err)
}

func TestResolveNonAuthFromEnvSkipsHostAndAuth(t *testing.T) {
	t.Setenv("DATABRICKS_HOST", "https://env.test")
	t.Setenv("DATABRICKS_TOKEN", "env-token")
	// auth_type, discovery_url, audience and cloud are tagged auth:"-", so
	// HasAuthAttribute misses them; they steer auth and must still be skipped.
	t.Setenv("DATABRICKS_AUTH_TYPE", "oauth-m2m")
	t.Setenv("DATABRICKS_DISCOVERY_URL", "https://discovery.env.test")
	t.Setenv("DATABRICKS_TOKEN_AUDIENCE", "env-audience")
	t.Setenv("DATABRICKS_CLOUD", "azure")
	// workspace_id and account_id are routing identifiers, also skipped.
	t.Setenv("DATABRICKS_WORKSPACE_ID", "env-workspace")
	t.Setenv("DATABRICKS_ACCOUNT_ID", "env-account")
	t.Setenv("DATABRICKS_CLUSTER_ID", "env-cluster")

	cfg := &config.Config{}
	err := ResolveNonAuthFromEnv.Configure(cfg)
	require.NoError(t, err)

	// Host, routing and auth settings are left for the profile (config file) to set.
	assert.Empty(t, cfg.Host)
	assert.Empty(t, cfg.Token)
	assert.Empty(t, cfg.AuthType)
	assert.Empty(t, cfg.DiscoveryURL)
	assert.Empty(t, cfg.TokenAudience)
	assert.Empty(t, cfg.Cloud)
	assert.Empty(t, cfg.WorkspaceID)
	assert.Empty(t, cfg.AccountID)
	// Non-auth attributes are still populated from the environment.
	assert.Equal(t, "env-cluster", cfg.ClusterID)
}

func TestProfileAuthLoadersProfileWinsOverSteeringEnv(t *testing.T) {
	// A PAT profile plus auth-steering/routing env vars. The profile owns
	// host/routing/auth-steering, so these env vars must not shadow it (#5096).
	// In particular DATABRICKS_AUTH_TYPE=basic must not force basic auth over the
	// profile's PAT.
	t.Setenv("DATABRICKS_AUTH_TYPE", "basic")
	t.Setenv("DATABRICKS_DISCOVERY_URL", "https://discovery.env.test")
	t.Setenv("DATABRICKS_CLOUD", "azure")
	t.Setenv("DATABRICKS_WORKSPACE_ID", "env-workspace")
	t.Setenv("DATABRICKS_ACCOUNT_ID", "env-account")

	cfg := config.Config{
		Loaders:    ProfileAuthLoaders,
		ConfigFile: "profile/testdata/databrickscfg",
		Profile:    "DEFAULT",
	}

	err := cfg.EnsureResolved()
	require.NoError(t, err)

	assert.Equal(t, "https://default.test", cfg.Host)
	assert.Equal(t, "default", cfg.Token)
	// Steering/routing env vars did not shadow the profile.
	assert.Empty(t, cfg.AuthType)
	assert.Empty(t, cfg.DiscoveryURL)
	assert.Empty(t, cfg.Cloud)
	assert.Empty(t, cfg.WorkspaceID)
	assert.Empty(t, cfg.AccountID)
}

func TestProfileAuthLoadersGapFillsHostFromEnv(t *testing.T) {
	// A selected profile that leaves the host empty falls back to the env host,
	// mirroring the token gap-fill (#5096). Auth-steering env vars stay ignored.
	dir := t.TempDir()
	cfgFile := filepath.Join(dir, ".databrickscfg")
	require.NoError(t, os.WriteFile(cfgFile, []byte("[hostless]\ncluster_id = env-cluster\n"), 0o600))

	t.Setenv("DATABRICKS_HOST", "https://env.test")
	t.Setenv("DATABRICKS_TOKEN", "env-token")
	t.Setenv("DATABRICKS_AUTH_TYPE", "basic")

	cfg := config.Config{
		Loaders:    ProfileAuthLoaders,
		ConfigFile: cfgFile,
		Profile:    "hostless",
	}

	err := cfg.EnsureResolved()
	require.NoError(t, err)

	assert.Equal(t, "https://env.test", cfg.Host)
	assert.Equal(t, "env-token", cfg.Token)
	// Auth-steering env var did not leak in via the gap-fill.
	assert.Empty(t, cfg.AuthType)
}

func TestProfileAuthLoadersConflictingEnvAuthMethodErrors(t *testing.T) {
	// Profile has a PAT; env gap-fills a different complete method (OAuth M2M).
	// The config then carries two auth methods, which the SDK rejects rather
	// than silently dropping the env one (#5096).
	t.Setenv("DATABRICKS_CLIENT_ID", "env-client-id")
	t.Setenv("DATABRICKS_CLIENT_SECRET", "env-client-secret")

	cfg := config.Config{
		Loaders:    ProfileAuthLoaders,
		ConfigFile: "profile/testdata/databrickscfg",
		Profile:    "DEFAULT",
	}

	err := cfg.EnsureResolved()
	require.ErrorContains(t, err, "more than one authorization method configured")
}

// TestEnvAlwaysSkipAttrsCoverSDKInternalEnvAttrs fails when an SDK bump adds an
// Internal (auth:"-") env-backed attribute that is neither skipped nor listed as
// a reviewed env-first attribute, forcing a human to classify it (#5096).
func TestEnvAlwaysSkipAttrsCoverSDKInternalEnvAttrs(t *testing.T) {
	knownEnvFirstInternal := map[string]bool{
		"oauth_callback_port":         true,
		"disable_oauth_refresh_token": true,
		"debug_truncate_bytes":        true,
		"debug_headers":               true,
		"rate_limit":                  true,
	}

	for _, attr := range config.ConfigAttributes {
		if !attr.Internal || len(attr.EnvVars) == 0 {
			continue
		}
		if envAlwaysSkipAttrs[attr.Name] || knownEnvFirstInternal[attr.Name] {
			continue
		}
		t.Errorf("SDK config attribute %q (env %v) is internal (auth:\"-\") but unclassified: "+
			"add it to envAlwaysSkipAttrs if it steers auth/routing, or to "+
			"knownEnvFirstInternal if env-first precedence is safe (#5096)",
			attr.Name, attr.EnvVars)
	}
}

func TestLoaderSkipsExplicitAuthType(t *testing.T) {
	cfg := config.Config{
		Loaders: []config.Loader{
			ResolveProfileFromHost,
		},
		ConfigFile: "testdata/databrickscfg",
		Host:       "https://default.test",
		AuthType:   "azure-cli",
	}

	err := cfg.EnsureResolved()
	assert.NoError(t, err)
	assert.Equal(t, "azure-cli", cfg.AuthType)
	assert.Empty(t, cfg.Profile)
	assert.Empty(t, cfg.Token)
}

func TestLoaderSkipsNonExistingConfigFile(t *testing.T) {
	cfg := config.Config{
		Loaders: []config.Loader{
			ResolveProfileFromHost,
		},
		ConfigFile: "idontexist",
		Host:       "https://default.test",
	}

	err := cfg.EnsureResolved()
	assert.NoError(t, err)
	assert.Empty(t, cfg.Token)
}

func TestLoaderErrorsOnInvalidFile(t *testing.T) {
	cfg := config.Config{
		Loaders: []config.Loader{
			ResolveProfileFromHost,
		},
		ConfigFile: "profile/testdata/badcfg",
		Host:       "https://default.test",
	}

	err := cfg.EnsureResolved()
	assert.ErrorContains(t, err, "unclosed section: ")
}

func TestLoaderSkipsNoMatchingHost(t *testing.T) {
	cfg := config.Config{
		Loaders: []config.Loader{
			ResolveProfileFromHost,
		},
		ConfigFile: "profile/testdata/databrickscfg",
		Host:       "https://noneofthehostsmatch.test",
	}

	err := cfg.EnsureResolved()
	assert.NoError(t, err)
	assert.Empty(t, cfg.Token)
}

func TestLoaderMatchingHost(t *testing.T) {
	cfg := config.Config{
		Loaders: []config.Loader{
			ResolveProfileFromHost,
		},
		ConfigFile: "profile/testdata/databrickscfg",
		Host:       "https://default.test",
	}

	err := cfg.EnsureResolved()
	assert.NoError(t, err)
	assert.Equal(t, "default", cfg.Token)
	assert.Equal(t, "DEFAULT", cfg.Profile)
}

func TestLoaderMatchingHostWithQuery(t *testing.T) {
	cfg := config.Config{
		Loaders: []config.Loader{
			ResolveProfileFromHost,
		},
		ConfigFile: "profile/testdata/databrickscfg",
		Host:       "https://query.test/?foo=bar",
	}

	err := cfg.EnsureResolved()
	assert.NoError(t, err)
	assert.Equal(t, "query", cfg.Token)
	assert.Equal(t, "query", cfg.Profile)
}

func TestLoaderErrorsOnMultipleMatches(t *testing.T) {
	cfg := config.Config{
		Loaders: []config.Loader{
			ResolveProfileFromHost,
		},
		ConfigFile: "profile/testdata/databrickscfg",
		Host:       "https://foo.test/bar",
	}

	err := cfg.EnsureResolved()
	assert.Error(t, err)
	assert.ErrorContains(t, err, "https://foo.test: multiple profiles matched: foo1, foo2")
}

func TestAsMultipleProfilesExtractsNames(t *testing.T) {
	cfg := config.Config{
		Loaders: []config.Loader{
			ResolveProfileFromHost,
		},
		ConfigFile: "profile/testdata/databrickscfg",
		Host:       "https://foo.test/bar",
	}

	err := cfg.EnsureResolved()
	require.Error(t, err)

	names, ok := AsMultipleProfiles(err)
	assert.True(t, ok)
	assert.Equal(t, []string{"foo1", "foo2"}, names)
}

func TestAsMultipleProfilesReturnsFalseForUnrelatedError(t *testing.T) {
	names, ok := AsMultipleProfiles(errors.New("some other error"))
	assert.False(t, ok)
	assert.Nil(t, names)
}

func TestAsMultipleProfilesReturnsFalseForNil(t *testing.T) {
	names, ok := AsMultipleProfiles(nil)
	assert.False(t, ok)
	assert.Nil(t, names)
}

func TestLoaderDisambiguatesByWorkspaceID(t *testing.T) {
	cfg := config.Config{
		Loaders: []config.Loader{
			ResolveProfileFromHost,
		},
		ConfigFile:  "profile/testdata/databrickscfg",
		Host:        "https://spog.databricks.com",
		WorkspaceID: "111",
	}

	err := cfg.EnsureResolved()
	require.NoError(t, err)
	assert.Equal(t, "spog-ws1", cfg.Profile)
	assert.Equal(t, "spog-ws1", cfg.Token)
}

func TestLoaderDisambiguatesByWorkspaceIDSecondProfile(t *testing.T) {
	cfg := config.Config{
		Loaders: []config.Loader{
			ResolveProfileFromHost,
		},
		ConfigFile:  "profile/testdata/databrickscfg",
		Host:        "https://spog.databricks.com",
		WorkspaceID: "222",
	}

	err := cfg.EnsureResolved()
	require.NoError(t, err)
	assert.Equal(t, "spog-ws2", cfg.Profile)
	assert.Equal(t, "spog-ws2", cfg.Token)
}

func TestLoaderErrorsOnMultipleMatchesWithSameWorkspaceID(t *testing.T) {
	cfg := config.Config{
		Loaders: []config.Loader{
			ResolveProfileFromHost,
		},
		ConfigFile:  "profile/testdata/databrickscfg",
		Host:        "https://spog-dup.databricks.com",
		WorkspaceID: "333",
	}

	err := cfg.EnsureResolved()
	require.Error(t, err)
	assert.ErrorContains(t, err, "multiple profiles matched: spog-dup1, spog-dup2")
}

func TestLoaderErrorsOnMultipleMatchesWithoutWorkspaceID(t *testing.T) {
	// Without workspace_id, multiple host matches still error as before.
	cfg := config.Config{
		Loaders: []config.Loader{
			ResolveProfileFromHost,
		},
		ConfigFile: "profile/testdata/databrickscfg",
		Host:       "https://spog.databricks.com",
	}

	err := cfg.EnsureResolved()
	require.Error(t, err)
	assert.ErrorContains(t, err, "multiple profiles matched: spog-ws1, spog-ws2")
}

func TestLoaderNoWorkspaceIDMatchFallsThrough(t *testing.T) {
	// workspace_id doesn't match any of the host-matching profiles.
	// Falls back to the original host ambiguity error.
	cfg := config.Config{
		Loaders: []config.Loader{
			ResolveProfileFromHost,
		},
		ConfigFile:  "profile/testdata/databrickscfg",
		Host:        "https://spog.databricks.com",
		WorkspaceID: "999",
	}

	err := cfg.EnsureResolved()
	require.Error(t, err)
	assert.ErrorContains(t, err, "multiple profiles matched: spog-ws1, spog-ws2")
}

// TestEnvFirstProfileLoaderSkipGateFix verifies that the loader bypasses the
// SDK's skip gate, allowing profile defaults to be loaded even when env auth
// is set. This is the core fix for finding #1 from the spec.
//
// Without the fix (using SDK default chain): FAIL — file is skipped, token is empty.
// With the fix (using EnvFirstWithProfileDefaults): PASS — file is loaded, token is filled.
func TestEnvFirstProfileLoaderSkipGateFix(t *testing.T) {
	// Scenario: env has DATABRICKS_HOST (which triggers SDK skip gate), but no token.
	// Profile DEFAULT has host and token. We want the token from the file despite
	// env host being set.
	t.Setenv("DATABRICKS_HOST", "https://env.test")
	// Do NOT set DATABRICKS_TOKEN

	// First, show the problem with SDK default chain (skip gate).
	cfgSDKDefault := config.Config{
		Loaders:    []config.Loader{config.ConfigAttributes, config.ConfigFile},
		ConfigFile: "profile/testdata/databrickscfg",
		Profile:    "", // No explicit profile; would need default_profile to work
	}
	errSDK := cfgSDKDefault.EnsureResolved()
	assert.NoError(t, errSDK)
	// SDK skips the file because Profile is empty and Host is set.
	assert.Empty(t, cfgSDKDefault.Token, "SDK default chain: token should be empty (skip gate triggered)")

	// Now verify the fix with our loader.
	cfgFixed := config.Config{
		Loaders:    EnvFirstWithProfileDefaults,
		ConfigFile: "profile/testdata/databrickscfg",
		Profile:    "", // No explicit profile; loader resolves DEFAULT or host match
	}
	err := cfgFixed.EnsureResolved()
	require.NoError(t, err)

	// Our loader should resolve DEFAULT profile and load its token.
	assert.Equal(t, "default", cfgFixed.Token, "our loader: token should be loaded from DEFAULT profile")
	assert.Equal(t, "DEFAULT", cfgFixed.Profile, "profile should be resolved to DEFAULT")
}

// TestEnvFirstProfileLoaderDefaultProfile verifies that default_profile from
// the config file is resolved and used even when env host is set.
func TestEnvFirstProfileLoaderDefaultProfile(t *testing.T) {
	dir := t.TempDir()
	cfgFile := filepath.Join(dir, ".databrickscfg")
	require.NoError(t, os.WriteFile(cfgFile, []byte(
		`[__settings__]
default_profile = myprofile

[myprofile]
host = https://myprofile.test
token = myprofile-token
`), 0o600))

	// Env has host and token-related env var is NOT set.
	t.Setenv("DATABRICKS_HOST", "https://env.test")

	cfg := config.Config{
		Loaders:    EnvFirstWithProfileDefaults,
		ConfigFile: cfgFile,
		Profile:    "",
	}

	err := cfg.EnsureResolved()
	require.NoError(t, err)

	// Env host wins, but profile token is loaded as default.
	assert.Equal(t, "https://env.test", cfg.Host, "env DATABRICKS_HOST should win")
	assert.Equal(t, "myprofile-token", cfg.Token, "profile default_profile token should be loaded")
	assert.Equal(t, "myprofile", cfg.Profile)
}

// TestEnvFirstProfileLoaderConflictingAuthFamilies documents current behavior
// when env auth and profile auth conflict (e.g., env PAT + profile OAuth).
// The SDK detects this and returns an error. Full vertical precedence would
// require env to override profile auth completely, not gap-fill it.
func TestEnvFirstProfileLoaderConflictingAuthFamilies(t *testing.T) {
	dir := t.TempDir()
	cfgFile := filepath.Join(dir, ".databrickscfg")
	// Profile has OAuth (client_id = profile-client-id)
	require.NoError(t, os.WriteFile(cfgFile, []byte(
		`[oauthprofile]
host = https://oauth.test
client_id = profile-client-id
client_secret = profile-secret
`), 0o600))

	// Env has PAT (token).
	t.Setenv("DATABRICKS_TOKEN", "env-pat-token")

	cfg := config.Config{
		Loaders:    EnvFirstWithProfileDefaults,
		ConfigFile: cfgFile,
		Profile:    "oauthprofile", // Explicitly set profile
	}

	err := cfg.EnsureResolved()
	// SDK detects conflicting auth families and returns an error.
	assert.ErrorContains(t, err, "more than one authorization method configured")
}

// TestEnvFirstProfileLoaderEnvTokenWithoutProfile verifies that env token
// is used even when default_profile is resolved and applied.
func TestEnvFirstProfileLoaderEnvTokenWithoutProfile(t *testing.T) {
	// Env has token but no host.
	t.Setenv("DATABRICKS_TOKEN", "env-token")

	cfg := config.Config{
		Loaders:    EnvFirstWithProfileDefaults,
		ConfigFile: "profile/testdata/databrickscfg",
		Profile:    "",
	}

	err := cfg.EnsureResolved()
	require.NoError(t, err)

	// Env token is used.
	assert.Equal(t, "env-token", cfg.Token)
	// DEFAULT profile is resolved and its host is loaded (since no env token for host).
	assert.Equal(t, "https://default.test", cfg.Host)
}

