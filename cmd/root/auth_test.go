package root

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/databricks/cli/internal/testutil"
	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/databrickscfg/profile"
	"github.com/databricks/cli/libs/httptransport"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/config"
	"github.com/databricks/databricks-sdk-go/service/compute"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type roundTripperFunc func(*http.Request) (*http.Response, error)

func (f roundTripperFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

// noNetworkTransport prevents real HTTP calls in auth tests.
// Returns 404 for all requests so host metadata resolution falls back gracefully.
var noNetworkTransport = roundTripperFunc(func(r *http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: http.StatusNotFound, Body: http.NoBody}, nil
})

func TestEmptyHttpRequest(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	req := emptyHttpRequest(ctx)
	assert.Equal(t, req.Context(), ctx)
}

type promptFn func(ctx context.Context, cfg *config.Config, retry bool) (any, error)

var accountPromptFn = func(ctx context.Context, cfg *config.Config, retry bool) (any, error) {
	return accountClientOrPrompt(ctx, cfg, retry)
}

var workspacePromptFn = func(ctx context.Context, cfg *config.Config, retry bool) (any, error) {
	w, _, err := workspaceClientOrPrompt(ctx, cfg, retry)
	return w, err
}

func expectPrompts(t *testing.T, fn promptFn, cfg *config.Config) {
	// Prevent real HTTP calls during auth resolution.
	cfg.HTTPTransport = noNetworkTransport

	ctx, cancel := context.WithTimeout(t.Context(), 1*time.Second)
	defer cancel()

	// Channel to pass errors from the prompting function back to the test.
	errch := make(chan error, 1)

	ctx, io := cmdio.SetupTest(ctx, cmdio.TestOptions{PromptSupported: true})
	go func() {
		defer close(errch)
		defer cancel()
		_, err := fn(ctx, cfg, true)
		errch <- err
	}()

	// Expect a prompt
	line, _, err := io.Stderr.ReadLine()
	if assert.NoError(t, err, "Expected to read a line from stderr") {
		assert.Contains(t, string(line), "Search:")
	} else {
		// If there was an error reading from stderr, the prompting function must have terminated early.
		assert.NoError(t, <-errch)
	}
}

func expectReturns(t *testing.T, fn promptFn, cfg *config.Config) {
	// Prevent real HTTP calls during auth resolution.
	cfg.HTTPTransport = noNetworkTransport

	ctx, cancel := context.WithTimeout(t.Context(), 1*time.Second)
	defer cancel()

	ctx, _ = cmdio.SetupTest(ctx, cmdio.TestOptions{PromptSupported: true})
	client, err := fn(ctx, cfg, true)
	require.NoError(t, err)
	require.NotNil(t, client)
}

func TestAccountClientOrPrompt(t *testing.T) {
	testutil.CleanupEnvironment(t)

	dir := t.TempDir()
	configFile := filepath.Join(dir, ".databrickscfg")
	err := os.WriteFile(
		configFile,
		[]byte(`
			[account-1111]
			host = https://accounts.azuredatabricks.net/
			account_id = 1111
			token = foobar

			[account-1112]
			host = https://accounts.azuredatabricks.net/
			account_id = 1112
			token = foobar
			`),
		0o755)
	require.NoError(t, err)
	t.Setenv("DATABRICKS_CONFIG_FILE", configFile)
	// Clear PATH to prevent the SDK from invoking external tools (e.g. az) during auth resolution.
	t.Setenv("PATH", "")

	t.Run("Prompt if nothing is specified", func(t *testing.T) {
		expectPrompts(t, accountPromptFn, &config.Config{})
	})

	t.Run("Returns if a workspace host is specified with valid auth and account ID", func(t *testing.T) {
		// If auth succeeds and an account ID is present, trust the SDK's resolution.
		// This supports unified hosts where HostType() returns WorkspaceHost but
		// account APIs are available.
		expectReturns(t, accountPromptFn, &config.Config{
			Host:      "https://adb-1234567.89.azuredatabricks.net/",
			AccountID: "1234",
			Token:     "foobar",
		})
	})

	t.Run("Prompt if account ID is not specified", func(t *testing.T) {
		expectPrompts(t, accountPromptFn, &config.Config{
			Host:  "https://accounts.azuredatabricks.net/",
			Token: "foobar",
		})
	})

	t.Run("Prompt if no credential provider can be configured", func(t *testing.T) {
		// The SDK probes all auth types when not specified and this fails for the u2m probe on Windows.
		t.Skip("Skipping as of #2920")

		expectPrompts(t, accountPromptFn, &config.Config{
			Host:      "https://accounts.azuredatabricks.net/",
			AccountID: "1234",

			// Force SDK to not try and lookup the tenant ID from the host.
			// The host above is invalid and will not be reachable.
			AzureTenantID: "nonempty",
		})
	})

	t.Run("Returns if configuration is valid", func(t *testing.T) {
		expectReturns(t, accountPromptFn, &config.Config{
			Host:      "https://accounts.azuredatabricks.net/",
			AccountID: "1234",
			Token:     "foobar",
		})
	})

	t.Run("Returns if a valid profile is specified", func(t *testing.T) {
		expectReturns(t, accountPromptFn, &config.Config{
			Profile: "account-1111",
		})
	})
}

func TestWorkspaceClientOrPrompt(t *testing.T) {
	testutil.CleanupEnvironment(t)

	dir := t.TempDir()
	configFile := filepath.Join(dir, ".databrickscfg")
	err := os.WriteFile(
		configFile,
		[]byte(`
			[workspace-1111]
			host = https://adb-1111.11.azuredatabricks.net/
			token = foobar

			[workspace-1112]
			host = https://adb-1112.12.azuredatabricks.net/
			token = foobar
			`),
		0o755)
	require.NoError(t, err)
	t.Setenv("DATABRICKS_CONFIG_FILE", configFile)
	// Clear PATH to prevent the SDK from invoking external tools (e.g. az) during auth resolution.
	t.Setenv("PATH", "")

	t.Run("Prompt if nothing is specified", func(t *testing.T) {
		expectPrompts(t, workspacePromptFn, &config.Config{})
	})

	t.Run("Returns if an account host is specified with valid auth", func(t *testing.T) {
		// If auth succeeds, trust the SDK's resolution. This supports unified
		// hosts where HostType() returns AccountHost but workspace APIs are
		// available.
		expectReturns(t, workspacePromptFn, &config.Config{
			Host:      "https://accounts.azuredatabricks.net/",
			AccountID: "1234",
			Token:     "foobar",
		})
	})

	t.Run("Prompt if no credential provider can be configured", func(t *testing.T) {
		// The SDK probes all auth types when not specified and this fails for the u2m probe on Windows.
		t.Skip("Skipping as of #2920")

		expectPrompts(t, workspacePromptFn, &config.Config{
			Host: "https://adb-1111.11.azuredatabricks.net/",

			// Force SDK to not try and lookup the tenant ID from the host.
			// The host above is invalid and will not be reachable.
			AzureTenantID: "nonempty",
		})
	})

	t.Run("Returns if configuration is valid", func(t *testing.T) {
		expectReturns(t, workspacePromptFn, &config.Config{
			Host:  "https://adb-1111.11.azuredatabricks.net/",
			Token: "foobar",
		})
	})

	t.Run("Returns if a valid profile is specified", func(t *testing.T) {
		expectReturns(t, workspacePromptFn, &config.Config{
			Profile: "workspace-1111",
		})
	})
}

// TestMustWorkspaceClientRewritesInvalidRefreshTokenForPickedProfile drives the
// full picker path: with no profile specified, MustWorkspaceClient prompts,
// picks the only profile, and its cached token fails to refresh. The picked
// profile lives on a client the picker builds internally, not on the caller's
// config, so the actionable error must be rendered against the client's config.
// Before the fix the picker returned a nil client and the user saw the raw
// "token refresh: ... invalid_grant" error instead. A single-profile store lets
// AskForWorkspaceProfile resolve without interactive input.
func TestMustWorkspaceClientRewritesInvalidRefreshTokenForPickedProfile(t *testing.T) {
	// Fake OIDC endpoints: discovery succeeds, token refresh is rejected as if
	// the cached refresh token were invalid.
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/oidc/.well-known/oauth-authorization-server":
			fmt.Fprintf(w, `{"authorization_endpoint":"http://%[1]s/oidc/v1/authorize","token_endpoint":"http://%[1]s/oidc/v1/token"}`, r.Host)
		case "/oidc/v1/token":
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprint(w, `{"error":"invalid_grant","error_description":"Refresh token is invalid"}`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(server.Close)

	// Isolate the auth-relevant environment directly rather than via
	// CleanupEnvironment: that helper calls os.Clearenv, which makes the
	// httptest server above fail to bind on the Windows CI runner. The other
	// httptest-based tests avoid it for the same reason.
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("DATABRICKS_AUTH_STORAGE", "plaintext")
	t.Setenv("DATABRICKS_CACHE_DIR", t.TempDir())
	t.Setenv("DATABRICKS_HOST", "")
	t.Setenv("DATABRICKS_TOKEN", "")
	t.Setenv("DATABRICKS_CONFIG_PROFILE", "")

	configFile := filepath.Join(home, ".databrickscfg")
	require.NoError(t, os.WriteFile(configFile,
		[]byte("[only-workspace]\nhost = "+server.URL+"\nauth_type = databricks-cli\n"), 0o600))
	t.Setenv("DATABRICKS_CONFIG_FILE", configFile)

	// Expired cached token (keyed by profile name) so the command triggers a
	// refresh, which the server rejects.
	require.NoError(t, os.MkdirAll(filepath.Join(home, ".databricks"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(home, ".databricks", "token-cache.json"),
		[]byte(`{"version":1,"tokens":{"only-workspace":{"access_token":"x","token_type":"Bearer","refresh_token":"rt","expiry":"2020-01-01T00:00:00Z"}}}`), 0o600))

	ctx, tt := cmdio.SetupTest(t.Context(), cmdio.TestOptions{PromptSupported: true})
	t.Cleanup(tt.Done)
	cmd := newRootCommand(ctx)

	err := MustWorkspaceClient(cmd, []string{})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "A new access token could not be retrieved because the refresh token is invalid")
	assert.Contains(t, err.Error(), "databricks auth login --profile only-workspace")
}

// The picker builds the picked profile's config itself, so it must install the transport that
// turns a 404 on a retried DELETE into a success, like the caller's config gets.
func TestMustWorkspaceClientPickedProfileGetsRetriedDeleteTransport(t *testing.T) {
	testutil.CleanupEnvironment(t)
	server := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(server.Close)

	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	configFile := filepath.Join(home, ".databrickscfg")
	require.NoError(t, os.WriteFile(configFile,
		[]byte("[only-workspace]\nhost = "+server.URL+"\ntoken = x\n"), 0o600))
	t.Setenv("DATABRICKS_CONFIG_FILE", configFile)

	ctx, tt := cmdio.SetupTest(t.Context(), cmdio.TestOptions{PromptSupported: true})
	t.Cleanup(tt.Done)
	cmd := newRootCommand(ctx)

	require.NoError(t, MustWorkspaceClient(cmd, []string{}))
	w := cmdctx.WorkspaceClient(cmd.Context())
	assert.Equal(t, "only-workspace", w.Config.Profile)
	assert.Implements(t, (*interface{ Unwrap() http.RoundTripper })(nil), httptransport.ConfiguredTransport(w.Config.HTTPTransport))
}

func TestMustAccountClientWorksWithDatabricksCfg(t *testing.T) {
	testutil.CleanupEnvironment(t)

	dir := t.TempDir()
	configFile := filepath.Join(dir, ".databrickscfg")
	err := os.WriteFile(
		configFile,
		[]byte(`
			[account-1111]
			host = https://accounts.azuredatabricks.net/
			account_id = 1111
			token = foobar
			`),
		0o755)
	require.NoError(t, err)

	cmd := newRootCommand(t.Context())

	t.Setenv("DATABRICKS_CONFIG_FILE", configFile)
	err = MustAccountClient(cmd, []string{})
	require.NoError(t, err)
	a := cmdctx.AccountClient(cmd.Context())
	// The account client retries reads answered with 500, like the workspace client, on top of
	// the transport that rewrites retried DELETEs.
	assert.Implements(t, (*interface{ Unwrap() http.RoundTripper })(nil), httptransport.ConfiguredTransport(a.Config.HTTPTransport))
}

// The account picker builds the picked profile's config itself, so it must install the transport
// that turns a 404 on a retried DELETE into a success, like the caller's config gets.
func TestAccountClientPickedProfileGetsRetriedDeleteTransport(t *testing.T) {
	testutil.CleanupEnvironment(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	configFile := filepath.Join(home, ".databrickscfg")
	require.NoError(t, os.WriteFile(configFile,
		[]byte("[only-account]\nhost = https://accounts.cloud.databricks.test/\naccount_id = 1111\ntoken = x\n"), 0o600))
	t.Setenv("DATABRICKS_CONFIG_FILE", configFile)

	ctx, tt := cmdio.SetupTest(t.Context(), cmdio.TestOptions{PromptSupported: true})
	t.Cleanup(tt.Done)

	// A workspace host is the wrong type for an account client, so the picker runs.
	a, _ := accountClientOrPrompt(ctx, &config.Config{Host: "https://workspace.test", Token: "x"}, true)
	require.NotNil(t, a)
	assert.Equal(t, "only-account", a.Config.Profile)
	assert.Implements(t, (*interface{ Unwrap() http.RoundTripper })(nil), httptransport.ConfiguredTransport(a.Config.HTTPTransport))
}

func TestMustAccountClientWorksWithNoDatabricksCfgButEnvironmentVariables(t *testing.T) {
	testutil.CleanupEnvironment(t)

	ctx, tt := cmdio.SetupTest(t.Context(), cmdio.TestOptions{PromptSupported: true})
	t.Cleanup(tt.Done)
	cmd := newRootCommand(ctx)
	t.Setenv("DATABRICKS_HOST", "https://accounts.azuredatabricks.net/")
	t.Setenv("DATABRICKS_TOKEN", "foobar")
	t.Setenv("DATABRICKS_ACCOUNT_ID", "1111")

	err := MustAccountClient(cmd, []string{})
	require.NoError(t, err)
}

func TestMustAccountClientErrorsWithNoDatabricksCfg(t *testing.T) {
	testutil.CleanupEnvironment(t)

	ctx, tt := cmdio.SetupTest(t.Context(), cmdio.TestOptions{PromptSupported: true})
	t.Cleanup(tt.Done)
	cmd := newRootCommand(ctx)

	err := MustAccountClient(cmd, []string{})
	require.ErrorContains(t, err, "no configuration file found at")
}

func TestMustAnyClientCanCreateWorkspaceClient(t *testing.T) {
	testutil.CleanupEnvironment(t)
	// Clear PATH to prevent the SDK from invoking external tools (e.g. az) during auth resolution.
	t.Setenv("PATH", "")

	dir := t.TempDir()
	configFile := filepath.Join(dir, ".databrickscfg")
	err := os.WriteFile(
		configFile,
		[]byte(`
			[workspace-1111]
			host = https://adb-1111.11.azuredatabricks.net/
			token = foobar
			`),
		0o755)
	require.NoError(t, err)

	ctx, tt := cmdio.SetupTest(t.Context(), cmdio.TestOptions{PromptSupported: true})
	t.Cleanup(tt.Done)
	cmd := newRootCommand(ctx)

	t.Setenv("DATABRICKS_CONFIG_FILE", configFile)
	isAccount, err := MustAnyClient(cmd, []string{})
	require.False(t, isAccount)
	require.NoError(t, err)

	w := cmdctx.WorkspaceClient(cmd.Context())
	require.NotNil(t, w)
}

func TestMustAnyClientCanCreateAccountClient(t *testing.T) {
	testutil.CleanupEnvironment(t)
	// Clear PATH to prevent the SDK from invoking external tools (e.g. az) during auth resolution.
	t.Setenv("PATH", "")

	dir := t.TempDir()
	configFile := filepath.Join(dir, ".databrickscfg")
	err := os.WriteFile(
		configFile,
		[]byte(`
			[account-1111]
			host = https://accounts.azuredatabricks.net/
			account_id = 1111
			token = foobar
			`),
		0o755)
	require.NoError(t, err)

	ctx, tt := cmdio.SetupTest(t.Context(), cmdio.TestOptions{PromptSupported: true})
	t.Cleanup(tt.Done)
	cmd := newRootCommand(ctx)

	t.Setenv("DATABRICKS_CONFIG_FILE", configFile)
	isAccount, err := MustAnyClient(cmd, []string{})
	require.NoError(t, err)
	require.True(t, isAccount)

	a := cmdctx.AccountClient(cmd.Context())
	require.NotNil(t, a)
}

func TestMustAnyClientWithEmptyDatabricksCfg(t *testing.T) {
	testutil.CleanupEnvironment(t)
	// Clear PATH to prevent the SDK from invoking external tools (e.g. az) during auth resolution.
	t.Setenv("PATH", "")

	dir := t.TempDir()
	configFile := filepath.Join(dir, ".databrickscfg")
	err := os.WriteFile(
		configFile,
		[]byte(""), // empty file
		0o755)
	require.NoError(t, err)

	ctx, tt := cmdio.SetupTest(t.Context(), cmdio.TestOptions{PromptSupported: true})
	t.Cleanup(tt.Done)
	cmd := newRootCommand(ctx)

	t.Setenv("DATABRICKS_CONFIG_FILE", configFile)

	_, err = MustAnyClient(cmd, []string{})
	require.ErrorContains(t, err, "does not contain account profiles")
}

func TestMustWorkspaceClientDefaultProfilePrecedence(t *testing.T) {
	testutil.CleanupEnvironment(t)

	configFile := filepath.Join(t.TempDir(), ".databrickscfg")
	err := os.WriteFile(configFile, []byte(`
[__settings__]
default_profile = settings-profile

[DEFAULT]
host = https://default.cloud.databricks.com
token = default-token

[settings-profile]
host = https://settings.cloud.databricks.com
token = settings-token

[env-profile]
host = https://env.cloud.databricks.com
token = env-token

[flag-profile]
host = https://flag.cloud.databricks.com
token = flag-token
`), 0o600)
	require.NoError(t, err)

	testCases := []struct {
		name        string
		profileFlag string
		envProfile  string
		wantProfile string
		wantHost    string
	}{
		{
			name:        "settings default is used when flag and env are unset",
			wantProfile: "settings-profile",
			wantHost:    "https://settings.cloud.databricks.com",
		},
		{
			name:        "env var takes precedence over settings default",
			envProfile:  "env-profile",
			wantProfile: "env-profile",
			wantHost:    "https://env.cloud.databricks.com",
		},
		{
			name:        "profile flag takes precedence over env var",
			profileFlag: "flag-profile",
			envProfile:  "env-profile",
			wantProfile: "flag-profile",
			wantHost:    "https://flag.cloud.databricks.com",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			testutil.CleanupEnvironment(t)
			t.Setenv("DATABRICKS_CONFIG_FILE", configFile)
			if tc.envProfile != "" {
				t.Setenv("DATABRICKS_CONFIG_PROFILE", tc.envProfile)
			}

			ctx := cmdio.MockDiscard(t.Context())
			ctx = SkipLoadBundle(ctx)
			cmd := newRootCommand(ctx)

			if tc.profileFlag != "" {
				err := cmd.Flag("profile").Value.Set(tc.profileFlag)
				require.NoError(t, err)
			}

			err := MustWorkspaceClient(cmd, []string{})
			require.NoError(t, err)

			w := cmdctx.WorkspaceClient(cmd.Context())
			require.NotNil(t, w)
			assert.Equal(t, tc.wantProfile, w.Config.Profile)
			assert.Equal(t, tc.wantHost, w.Config.Host)
		})
	}
}

func TestMustWorkspaceClientProfileFlagOverridesAuthEnv(t *testing.T) {
	testutil.CleanupEnvironment(t)

	configFile := filepath.Join(t.TempDir(), ".databrickscfg")
	err := os.WriteFile(configFile, []byte(`
[tst-svc]
host = https://tst.cloud.databricks.test
token = tst-token
`), 0o600)
	require.NoError(t, err)

	t.Setenv("DATABRICKS_CONFIG_FILE", configFile)
	// Auth env vars for a different workspace; before #5096 these shadowed --profile.
	t.Setenv("DATABRICKS_HOST", "https://dev.cloud.databricks.test")
	t.Setenv("DATABRICKS_TOKEN", "dev-token")

	ctx := cmdio.MockDiscard(t.Context())
	ctx = SkipLoadBundle(ctx)
	cmd := newRootCommand(ctx)

	err = cmd.Flag("profile").Value.Set("tst-svc")
	require.NoError(t, err)

	err = MustWorkspaceClient(cmd, []string{})
	require.NoError(t, err)

	w := cmdctx.WorkspaceClient(cmd.Context())
	require.NotNil(t, w)
	// The selected profile must win over the auth env vars.
	assert.Equal(t, "tst-svc", w.Config.Profile)
	assert.Equal(t, "https://tst.cloud.databricks.test", w.Config.Host)
	assert.Equal(t, "tst-token", w.Config.Token)
}

func TestMustWorkspaceClientProfileFlagFillsAuthFromEnv(t *testing.T) {
	testutil.CleanupEnvironment(t)

	// Host-only profile + DATABRICKS_TOKEN from env, a common CI pattern: the
	// profile wins for the host, but env fills the token it omits (#5096).
	configFile := filepath.Join(t.TempDir(), ".databrickscfg")
	err := os.WriteFile(configFile, []byte(`
[host-only]
host = https://tst.cloud.databricks.test
`), 0o600)
	require.NoError(t, err)

	t.Setenv("DATABRICKS_CONFIG_FILE", configFile)
	t.Setenv("DATABRICKS_TOKEN", "env-token")

	ctx := cmdio.MockDiscard(t.Context())
	ctx = SkipLoadBundle(ctx)
	cmd := newRootCommand(ctx)

	err = cmd.Flag("profile").Value.Set("host-only")
	require.NoError(t, err)

	err = MustWorkspaceClient(cmd, []string{})
	require.NoError(t, err)

	w := cmdctx.WorkspaceClient(cmd.Context())
	require.NotNil(t, w)
	assert.Equal(t, "host-only", w.Config.Profile)
	assert.Equal(t, "https://tst.cloud.databricks.test", w.Config.Host)
	// The token is not in the profile, so it is filled from the environment.
	assert.Equal(t, "env-token", w.Config.Token)
}

func TestMustWorkspaceClientConfigProfileEnvKeepsAuthEnvPrecedence(t *testing.T) {
	testutil.CleanupEnvironment(t)

	configFile := filepath.Join(t.TempDir(), ".databrickscfg")
	err := os.WriteFile(configFile, []byte(`
[tst-svc]
host = https://tst.cloud.databricks.test
token = tst-token
`), 0o600)
	require.NoError(t, err)

	t.Setenv("DATABRICKS_CONFIG_FILE", configFile)
	// Selected via DATABRICKS_CONFIG_PROFILE, not --profile, so env-first
	// precedence is kept and the auth env vars below still win (#5096).
	t.Setenv("DATABRICKS_CONFIG_PROFILE", "tst-svc")
	t.Setenv("DATABRICKS_HOST", "https://dev.cloud.databricks.test")
	t.Setenv("DATABRICKS_TOKEN", "dev-token")

	ctx := cmdio.MockDiscard(t.Context())
	ctx = SkipLoadBundle(ctx)
	cmd := newRootCommand(ctx)

	err = MustWorkspaceClient(cmd, []string{})
	require.NoError(t, err)

	w := cmdctx.WorkspaceClient(cmd.Context())
	require.NotNil(t, w)
	// The profile name is resolved, but the auth env vars win over its host and
	// credentials.
	assert.Equal(t, "tst-svc", w.Config.Profile)
	assert.Equal(t, "https://dev.cloud.databricks.test", w.Config.Host)
	assert.Equal(t, "dev-token", w.Config.Token)
}

func TestMustAccountClientProfileFlagOverridesAuthEnv(t *testing.T) {
	testutil.CleanupEnvironment(t)

	configFile := filepath.Join(t.TempDir(), ".databrickscfg")
	err := os.WriteFile(configFile, []byte(`
[acc-tst]
host = https://accounts.cloud.databricks.test
account_id = 1111
token = tst-token
`), 0o600)
	require.NoError(t, err)

	t.Setenv("DATABRICKS_CONFIG_FILE", configFile)
	// Auth env vars for a different account host; the profile must win.
	t.Setenv("DATABRICKS_HOST", "https://accounts.dev.databricks.test")
	t.Setenv("DATABRICKS_TOKEN", "dev-token")

	cmd := newRootCommand(t.Context())
	err = cmd.Flag("profile").Value.Set("acc-tst")
	require.NoError(t, err)

	err = MustAccountClient(cmd, []string{})
	require.NoError(t, err)

	a := cmdctx.AccountClient(cmd.Context())
	require.NotNil(t, a)
	// The selected profile must win over the auth env vars.
	assert.Equal(t, "acc-tst", a.Config.Profile)
	assert.Equal(t, "https://accounts.cloud.databricks.test", a.Config.Host)
	assert.Equal(t, "tst-token", a.Config.Token)
}

func TestAccountClientOrPromptReturnsErrorForWrongHostType(t *testing.T) {
	testutil.CleanupEnvironment(t)
	t.Setenv("PATH", "")

	cfg := &config.Config{
		Host:          "https://adb-1234567.89.azuredatabricks.net/",
		Token:         "foobar",
		HTTPTransport: noNetworkTransport,
	}

	a, err := accountClientOrPrompt(t.Context(), cfg, false)
	assert.NotNil(t, a)
	assert.ErrorIs(t, err, databricks.ErrNotAccountClient)
}

func TestIsPATOnSPOGWithoutWorkspaceID(t *testing.T) {
	tests := []struct {
		name string
		cfg  *config.Config
		want bool
	}{
		{
			name: "pat on spog without workspace_id",
			cfg: &config.Config{
				AuthType:     "pat",
				DiscoveryURL: "https://spog.example.test/oidc/accounts/abc/.well-known/oauth-authorization-server",
			},
			want: true,
		},
		{
			name: "pat on spog with workspace_id is fine",
			cfg: &config.Config{
				AuthType:     "pat",
				WorkspaceID:  "12345",
				DiscoveryURL: "https://spog.example.test/oidc/accounts/abc/.well-known/oauth-authorization-server",
			},
			want: false,
		},
		{
			name: "pat on spog with legacy 'none' sentinel is treated as missing",
			cfg: &config.Config{
				AuthType:     "pat",
				WorkspaceID:  profile.WorkspaceIDNone,
				DiscoveryURL: "https://spog.example.test/oidc/accounts/abc/.well-known/oauth-authorization-server",
			},
			want: true,
		},
		{
			name: "pat on classic workspace host is fine",
			cfg: &config.Config{
				AuthType:     "pat",
				DiscoveryURL: "https://workspace.example.test/oidc/.well-known/oauth-authorization-server",
			},
			want: false,
		},
		{
			name: "u2m on spog is not affected (handled by other paths)",
			cfg: &config.Config{
				AuthType:     "databricks-cli",
				DiscoveryURL: "https://spog.example.test/oidc/accounts/abc/.well-known/oauth-authorization-server",
			},
			want: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, isPATOnSPOGWithoutWorkspaceID(tt.cfg))
		})
	}
}

func TestWorkspaceClientOrPromptRejectsAccountOnlyProfile(t *testing.T) {
	tests := []struct {
		name        string
		workspaceID string
	}{
		// New shape: --skip-workspace omits workspace_id entirely.
		{name: "empty workspace_id", workspaceID: ""},
		// Legacy shape: older CLIs persisted the "none" sentinel.
		{name: "legacy none sentinel", workspaceID: "none"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			testutil.CleanupEnvironment(t)
			t.Setenv("PATH", "")

			cfg := &config.Config{
				Host:          "https://example.test/",
				AccountID:     "abc-123",
				WorkspaceID:   tt.workspaceID,
				Token:         "foobar",
				Profile:       "bb",
				HTTPTransport: noNetworkTransport,
			}

			w, _, err := workspaceClientOrPrompt(t.Context(), cfg, false)
			assert.Nil(t, w)
			require.Error(t, err)
			var accountOnly ErrAccountOnlyProfile
			require.ErrorAs(t, err, &accountOnly)
			assert.Contains(t, err.Error(), `profile "bb"`)
			assert.Contains(t, err.Error(), "account-only")
			assert.Contains(t, err.Error(), "no workspace_id set")
		})
	}
}

func TestErrAccountOnlyProfileMessage(t *testing.T) {
	tests := []struct {
		name string
		err  ErrAccountOnlyProfile
		want string
	}{
		{
			name: "account console host",
			err:  ErrAccountOnlyProfile{profileName: "acc", host: "https://accounts.test"},
			want: "profile \"acc\" points to a Databricks account console host (https://accounts.test), which serves only account-level APIs; " +
				"this command requires a workspace. Run `databricks auth login --host https://<workspace-url>` to create a workspace profile, " +
				"or use `databricks account ...` commands with this profile",
		},
		{
			// On non-account-console hosts (SPOG/unified) workspace APIs are
			// served, so setting workspace_id is still the right fix.
			name: "other host keeps workspace_id advice",
			err:  ErrAccountOnlyProfile{profileName: "spog", host: "https://unified.test"},
			want: "profile \"spog\" has no workspace_id set (account-only); this command requires a workspace. " +
				"Edit the profile to set workspace_id to a real ID, or pass --profile with a workspace-scoped profile",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, tt.err.Error())
		})
	}
}

func TestWorkspaceClientOrPromptAccountOnlyProfileOnAccountConsoleHost(t *testing.T) {
	testutil.CleanupEnvironment(t)
	t.Setenv("PATH", "")

	cfg := &config.Config{
		Host:          "https://accounts.test/",
		AccountID:     "abc-123",
		Token:         "foobar",
		Profile:       "acc",
		HTTPTransport: noNetworkTransport,
	}

	w, _, err := workspaceClientOrPrompt(t.Context(), cfg, false)
	assert.Nil(t, w)
	require.Error(t, err)
	var accountOnly ErrAccountOnlyProfile
	require.ErrorAs(t, err, &accountOnly)
	assert.Contains(t, err.Error(), "account console host (https://accounts.test)")
	assert.Contains(t, err.Error(), "databricks auth login --host")
	assert.NotContains(t, err.Error(), "set workspace_id to a real ID")
}

func TestWorkspaceClientOrPromptRejectsPATOnSPOGWithoutWorkspaceID(t *testing.T) {
	testutil.CleanupEnvironment(t)
	t.Setenv("PATH", "")

	// No AccountID is set, so the account-only profile detector (which requires
	// AccountID) does not fire and the PAT-on-SPOG detector is exercised.
	cfg := &config.Config{
		Host:          "https://spog.example.test/",
		Token:         "dapi-fake",
		Profile:       "spog-pat",
		DiscoveryURL:  "https://spog.example.test/oidc/accounts/abc-123/.well-known/oauth-authorization-server",
		AuthType:      "pat",
		HTTPTransport: noNetworkTransport,
	}

	w, _, err := workspaceClientOrPrompt(t.Context(), cfg, false)
	assert.Nil(t, w)
	require.Error(t, err)
	assert.Contains(t, err.Error(), `profile "spog-pat"`)
	assert.Contains(t, err.Error(), "workspace_id")
	assert.Contains(t, err.Error(), "PAT")
}

// TestWorkspaceClientOrPromptRejectsPATOnSPOGFromConfigFile exercises the
// real .databrickscfg shape from the bug bash: `host` + `token` only, no
// `auth_type`, no `workspace_id`. The SDK populates AuthType during
// NewWorkspaceClient via its credential probe, so the PAT-on-SPOG detector
// must keep working after going through that path.
func TestWorkspaceClientOrPromptRejectsPATOnSPOGFromConfigFile(t *testing.T) {
	// testutil.CleanupEnvironment calls os.Clearenv(), which wipes Windows
	// essentials like SystemRoot and breaks Winsock initialization for
	// subsequent net.Listen calls. We only need a clean DATABRICKS_CONFIG_FILE
	// for this test; set it directly with t.Setenv so the rest of the
	// environment (notably the Windows networking stack) keeps working.
	t.Setenv("DATABRICKS_AUTH_TYPE", "")
	t.Setenv("DATABRICKS_HOST", "")
	t.Setenv("DATABRICKS_TOKEN", "")
	t.Setenv("DATABRICKS_CONFIG_PROFILE", "")
	t.Setenv("PATH", "")

	// Mock .well-known/databricks-config to return an account-scoped OIDC
	// endpoint so the SDK populates cfg.DiscoveryURL with the SPOG signal.
	// Omit account_id so AccountID stays unset; otherwise the account-only
	// profile detector would intercept this case before the PAT-on-SPOG check.
	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/databricks-config", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"oidc_endpoint":"https://spog.example.test/oidc/accounts/abc-123"}`))
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)

	configFile := filepath.Join(t.TempDir(), ".databrickscfg")
	require.NoError(t, os.WriteFile(configFile, fmt.Appendf(nil, `
[spog-pat]
host  = %s
token = dapi-fake
`, server.URL), 0o600))
	t.Setenv("DATABRICKS_CONFIG_FILE", configFile)

	cfg := &config.Config{Profile: "spog-pat"}
	w, _, err := workspaceClientOrPrompt(t.Context(), cfg, false)
	assert.Nil(t, w)
	require.Error(t, err)
	assert.Contains(t, err.Error(), `profile "spog-pat"`)
	assert.Contains(t, err.Error(), "workspace_id")
	assert.Contains(t, err.Error(), "PAT")
}

func TestMustAnyClientFallsThroughOnAccountOnlyProfile(t *testing.T) {
	testutil.CleanupEnvironment(t)
	t.Setenv("PATH", "")

	configFile := filepath.Join(t.TempDir(), ".databrickscfg")
	err := os.WriteFile(configFile, []byte(`
[skipws]
host         = https://accounts.azuredatabricks.net/
account_id   = abc-123
token        = foobar
workspace_id = none
`), 0o600)
	require.NoError(t, err)
	t.Setenv("DATABRICKS_CONFIG_FILE", configFile)

	ctx, tt := cmdio.SetupTest(t.Context(), cmdio.TestOptions{PromptSupported: true})
	t.Cleanup(tt.Done)
	cmd := newRootCommand(ctx)
	require.NoError(t, cmd.PersistentFlags().Set("profile", "skipws"))

	// Workspace path returns ErrAccountOnlyProfile. MustAnyClient must
	// recognize the type and fall through to the account client so
	// `auth describe` shows account info for account-only profiles.
	isAccount, err := MustAnyClient(cmd, []string{})
	require.NoError(t, err)
	require.True(t, isAccount, "expected fall-through to account client")
	require.NotNil(t, cmdctx.AccountClient(cmd.Context()))
}

func TestWorkspaceClientOrPromptReturnsSuccessWhenAuthSucceeds(t *testing.T) {
	testutil.CleanupEnvironment(t)
	t.Setenv("PATH", "")

	// If auth succeeds, trust the SDK's resolution regardless of HostType().
	// This supports unified hosts where HostType() returns AccountHost but
	// workspace APIs are available.
	cfg := &config.Config{
		Host:          "https://accounts.azuredatabricks.net/",
		AccountID:     "1234",
		Token:         "foobar",
		HTTPTransport: noNetworkTransport,
	}

	w, _, err := workspaceClientOrPrompt(t.Context(), cfg, false)
	assert.NotNil(t, w)
	assert.NoError(t, err)
}

func TestAccountClientOrPromptReturnsErrorForMissingAccountID(t *testing.T) {
	testutil.CleanupEnvironment(t)
	t.Setenv("PATH", "")

	cfg := &config.Config{
		Host:          "https://accounts.azuredatabricks.net/",
		Token:         "foobar",
		HTTPTransport: noNetworkTransport,
	}

	a, err := accountClientOrPrompt(t.Context(), cfg, false)
	assert.NotNil(t, a)
	assert.ErrorIs(t, err, databricks.ErrNotAccountClient)
}

func TestMustWorkspaceClientWithoutConfiguredDefaultFallsBackToDefaultSection(t *testing.T) {
	testutil.CleanupEnvironment(t)

	configFile := filepath.Join(t.TempDir(), ".databrickscfg")
	err := os.WriteFile(configFile, []byte(`
[DEFAULT]
host = https://default.cloud.databricks.com
token = default-token

[named-profile]
host = https://named.cloud.databricks.com
token = named-token
`), 0o600)
	require.NoError(t, err)

	t.Setenv("DATABRICKS_CONFIG_FILE", configFile)

	ctx := cmdio.MockDiscard(t.Context())
	ctx = SkipLoadBundle(ctx)
	cmd := newRootCommand(ctx)

	err = MustWorkspaceClient(cmd, []string{})
	require.NoError(t, err)

	w := cmdctx.WorkspaceClient(cmd.Context())
	require.NotNil(t, w)
	// Pinned so the OAuth cache key matches what `databricks auth login` writes.
	assert.Equal(t, "DEFAULT", w.Config.Profile)
	assert.Equal(t, "https://default.cloud.databricks.com", w.Config.Host)
}

func TestMustWorkspaceClientEnvHostSkipsDefaultProfile(t *testing.T) {
	testutil.CleanupEnvironment(t)

	configFile := filepath.Join(t.TempDir(), ".databrickscfg")
	// The default profile uses basic auth on the same host as the environment.
	// If it were pinned and merged with the PAT from the environment, the SDK
	// would fail validation with "more than one authorization method configured"
	// (matching hosts do not make the auth methods compatible).
	err := os.WriteFile(configFile, []byte(`
[__settings__]
default_profile = basic-profile

[basic-profile]
host = https://env.test
username = user
password = pass
`), 0o600)
	require.NoError(t, err)

	t.Setenv("DATABRICKS_CONFIG_FILE", configFile)
	t.Setenv("DATABRICKS_HOST", "https://env.test")
	t.Setenv("DATABRICKS_TOKEN", "env-token")

	ctx := cmdio.MockDiscard(t.Context())
	ctx = SkipLoadBundle(ctx)
	cmd := newRootCommand(ctx)

	err = MustWorkspaceClient(cmd, []string{})
	require.NoError(t, err)

	w := cmdctx.WorkspaceClient(cmd.Context())
	require.NotNil(t, w)
	// Host and token in the environment fully determine auth, so the default
	// profile must not be pinned (see ResolveDefaultProfile).
	assert.Empty(t, w.Config.Profile)
	assert.Equal(t, "https://env.test", w.Config.Host)
	assert.Equal(t, "env-token", w.Config.Token)
}

// hostMetadataResolution is what a host-metadata resolution saw on its context.
type hostMetadataResolution struct {
	logger *slog.Logger
	err    error
}

// recordHostMetadataResolutions replaces the host-metadata resolver factory
// with one that records the logger and the error on the context each
// resolution receives.
func recordHostMetadataResolutions(t *testing.T) *[]hostMetadataResolution {
	var seen []hostMetadataResolution
	orig := config.DefaultHostMetadataResolverFactory
	t.Cleanup(func() { config.DefaultHostMetadataResolverFactory = orig })
	config.DefaultHostMetadataResolverFactory = func(*config.Config) config.HostMetadataResolver {
		return func(ctx context.Context, host string) (*config.HostMetadata, error) {
			seen = append(seen, hostMetadataResolution{log.GetLogger(ctx), ctx.Err()})
			return nil, nil
		}
	}
	return &seen
}

// The resolution logs through the command's logger but otherwise keeps the
// SDK's context, so the request is not tied to the command's cancellation:
// the command's context is canceled up front and the resolver must not see it.
func TestMustClientResolvesHostMetadataWithCommandLogger(t *testing.T) {
	for _, tc := range []struct {
		name    string
		env     map[string]string
		mustAny func(cmd *cobra.Command, args []string) error
	}{
		{
			name:    "workspace",
			env:     map[string]string{"DATABRICKS_HOST": "https://ws.test", "DATABRICKS_TOKEN": "t"},
			mustAny: MustWorkspaceClient,
		},
		{
			name:    "account",
			env:     map[string]string{"DATABRICKS_HOST": "https://accounts.cloud.databricks.test", "DATABRICKS_TOKEN": "t", "DATABRICKS_ACCOUNT_ID": "1111"},
			mustAny: MustAccountClient,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testutil.CleanupEnvironment(t)
			for k, v := range tc.env {
				t.Setenv(k, v)
			}
			seen := recordHostMetadataResolutions(t)

			logger := slog.New(slog.DiscardHandler)
			ctx, cancel := context.WithCancel(log.NewContext(cmdio.MockDiscard(t.Context()), logger))
			cancel()
			cmd := newRootCommand(SkipLoadBundle(ctx))
			require.NoError(t, tc.mustAny(cmd, nil))
			require.NotEmpty(t, *seen)
			for _, r := range *seen {
				assert.Same(t, logger, r.logger)
				assert.NoError(t, r.err)
			}
		})
	}
}

// The SDK already skips the factory when there is no host; this guards the
// wrapper against calling it eagerly at bind time, which would create the
// host-metadata cache directories on every client attempt.
func TestBindHostMetadataLoggerDefersFactoryCall(t *testing.T) {
	testutil.CleanupEnvironment(t)
	t.Setenv("DATABRICKS_CONFIG_FILE", filepath.Join(t.TempDir(), "missing.databrickscfg"))
	factoryCalls := 0
	orig := config.DefaultHostMetadataResolverFactory
	t.Cleanup(func() { config.DefaultHostMetadataResolverFactory = orig })
	config.DefaultHostMetadataResolverFactory = func(*config.Config) config.HostMetadataResolver {
		factoryCalls++
		return nil
	}

	cmd := newRootCommand(SkipLoadBundle(cmdio.MockDiscard(t.Context())))
	require.Error(t, MustWorkspaceClient(cmd, nil))
	assert.Zero(t, factoryCalls)
}

// The SDK's factory contract lets a factory return nil to fall through to the
// SDK's own fetch; the wrapper must honor that rather than call a nil resolver.
func TestBindHostMetadataLoggerFallsBackToSDKFetch(t *testing.T) {
	fetches := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/.well-known/databricks-config" {
			fetches++
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte("{}"))
	}))
	t.Cleanup(server.Close)

	testutil.CleanupEnvironment(t)
	t.Setenv("DATABRICKS_HOST", server.URL)
	t.Setenv("DATABRICKS_TOKEN", "t")
	orig := config.DefaultHostMetadataResolverFactory
	t.Cleanup(func() { config.DefaultHostMetadataResolverFactory = orig })
	config.DefaultHostMetadataResolverFactory = func(*config.Config) config.HostMetadataResolver {
		return nil
	}

	cmd := newRootCommand(SkipLoadBundle(cmdio.MockDiscard(t.Context())))
	require.NoError(t, MustWorkspaceClient(cmd, nil))
	assert.Equal(t, 1, fetches)
}

func TestMustWorkspaceClientWithHTTPTransport(t *testing.T) {
	testutil.CleanupEnvironment(t)
	t.Setenv("DATABRICKS_HOST", "https://tst.cloud.databricks.test")
	t.Setenv("DATABRICKS_TOKEN", "tst-token")

	// A pointer, so the test can tell it is the transport the client got.
	transport := &http.Transport{}
	var gotConfig *config.Config
	ctx := cmdio.MockDiscard(t.Context())
	ctx = SkipLoadBundle(ctx)
	ctx = WithHTTPTransport(ctx, func(cfg *config.Config) http.RoundTripper {
		gotConfig = cfg
		cfg.HostMetadataResolver = func(context.Context, string) (*config.HostMetadata, error) {
			return nil, nil
		}
		return transport
	})
	cmd := newRootCommand(ctx)

	err := MustWorkspaceClient(cmd, []string{})
	require.NoError(t, err)

	w := cmdctx.WorkspaceClient(cmd.Context())
	require.NotNil(t, w)
	assert.Same(t, w.Config, gotConfig)
	// MustWorkspaceClient adds its DELETE rewrite and read retries on top of the transport.
	assert.Same(t, transport, httptransport.Unwrap(httptransport.ConfiguredTransport(w.Config.HTTPTransport)))
}

// TestWorkspaceClientOrPromptStripsWorkspaceIDNone checks that the CLI-only
// "none" sentinel still blocks host-metadata back-fill during resolution, is
// cleared on the returned client so classic SDK requests omit
// X-Databricks-Workspace-Id, and leaves the upfront account-only and
// PAT-on-SPOG checks intact.
func TestWorkspaceClientOrPromptStripsWorkspaceIDNone(t *testing.T) {
	tests := []struct {
		name                string
		envWorkspaceID      string
		profileContent      string
		profileName         string
		cfgWorkspaceID      string
		wantWorkspaceID     string
		wantWorkspaceIDNone bool
		wantHeader          []string
	}{
		{
			name:                "env sentinel stripped after host metadata",
			envWorkspaceID:      profile.WorkspaceIDNone,
			wantWorkspaceIDNone: true,
		},
		{
			name: "profile sentinel without account_id stripped",
			profileContent: `
[no-ws]
host = https://ws.example.test
token = foobar
workspace_id = none
`,
			profileName:         "no-ws",
			wantWorkspaceIDNone: true,
		},
		{
			name:            "real workspace_id preserved",
			cfgWorkspaceID:  "12345",
			wantWorkspaceID: "12345",
			wantHeader:      []string{"12345"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			testutil.CleanupEnvironment(t)
			t.Setenv("PATH", "")

			var captured []http.Header
			metadataFetched := false
			cfg := &config.Config{
				HTTPTransport: roundTripperFunc(func(r *http.Request) (*http.Response, error) {
					switch r.URL.Path {
					case "/.well-known/databricks-config":
						metadataFetched = true
						return &http.Response{
							StatusCode: http.StatusOK,
							Request:    r,
							Header:     http.Header{"Content-Type": {"application/json"}},
							Body:       io.NopCloser(strings.NewReader(`{"workspace_id":"99999"}`)),
						}, nil
					case "/api/2.0/policies/clusters/list":
						captured = append(captured, r.Header.Clone())
						return &http.Response{
							StatusCode: http.StatusOK,
							Request:    r,
							Header:     http.Header{"Content-Type": {"application/json"}},
							Body:       io.NopCloser(strings.NewReader(`{}`)),
						}, nil
					default:
						return &http.Response{StatusCode: http.StatusNotFound, Request: r, Body: http.NoBody}, nil
					}
				}),
			}
			if tt.profileName != "" {
				configFile := filepath.Join(t.TempDir(), ".databrickscfg")
				require.NoError(t, os.WriteFile(configFile, []byte(tt.profileContent), 0o600))
				t.Setenv("DATABRICKS_CONFIG_FILE", configFile)
				cfg.Profile = tt.profileName
			} else {
				cfg.Host = "https://ws.example.test"
				cfg.Token = "foobar"
				cfg.WorkspaceID = tt.cfgWorkspaceID
			}
			if tt.envWorkspaceID != "" {
				t.Setenv("DATABRICKS_WORKSPACE_ID", tt.envWorkspaceID)
			}

			w, workspaceIDNone, err := workspaceClientOrPrompt(t.Context(), cfg, false)
			require.NoError(t, err)
			require.NotNil(t, w)
			assert.True(t, metadataFetched)
			assert.Equal(t, tt.wantWorkspaceID, w.Config.WorkspaceID)
			if tt.wantWorkspaceIDNone {
				require.NotNil(t, workspaceIDNone)
				assert.Equal(t, profile.WorkspaceIDNone, workspaceIDNone.Value)
			} else {
				assert.Nil(t, workspaceIDNone)
			}

			_, err = w.ClusterPolicies.ListAll(t.Context(), compute.ListClusterPoliciesRequest{})
			require.NoError(t, err)
			require.Len(t, captured, 1)
			assert.Equal(t, tt.wantHeader, captured[0].Values("X-Databricks-Workspace-Id"))
		})
	}

	t.Run("picked profile strips sentinel", func(t *testing.T) {
		testutil.CleanupEnvironment(t)
		t.Setenv("PATH", "")
		home := t.TempDir()
		t.Setenv("HOME", home)
		t.Setenv("USERPROFILE", home)

		configFile := filepath.Join(home, ".databrickscfg")
		require.NoError(t, os.WriteFile(configFile,
			[]byte("[only-ws]\nhost = https://ws.example.test\ntoken = foobar\nworkspace_id = none\n"), 0o600))
		t.Setenv("DATABRICKS_CONFIG_FILE", configFile)

		ctx, tt := cmdio.SetupTest(t.Context(), cmdio.TestOptions{PromptSupported: true})
		t.Cleanup(tt.Done)

		// Empty config triggers the single-profile picker path.
		w, workspaceIDNone, err := workspaceClientOrPrompt(ctx, &config.Config{HTTPTransport: noNetworkTransport}, true)
		require.NoError(t, err)
		require.NotNil(t, w)
		assert.Equal(t, "only-ws", w.Config.Profile)
		assert.Empty(t, w.Config.WorkspaceID)
		require.NotNil(t, workspaceIDNone)
		assert.Equal(t, profile.WorkspaceIDNone, workspaceIDNone.Value)
	})

	t.Run("upfront account-only and PAT-on-SPOG checks still reject none sentinel", func(t *testing.T) {
		testutil.CleanupEnvironment(t)
		t.Setenv("PATH", "")

		accountOnlyCfg := &config.Config{
			Host:          "https://spog.example.test/",
			AccountID:     "abc-123",
			WorkspaceID:   profile.WorkspaceIDNone,
			Token:         "foobar",
			Profile:       "acct",
			HTTPTransport: noNetworkTransport,
		}
		w, _, err := workspaceClientOrPrompt(t.Context(), accountOnlyCfg, false)
		assert.Nil(t, w)
		var accountOnly ErrAccountOnlyProfile
		require.ErrorAs(t, err, &accountOnly)

		patSPOGCfg := &config.Config{
			Host:          "https://spog.example.test/",
			WorkspaceID:   profile.WorkspaceIDNone,
			Token:         "dapi-fake",
			Profile:       "spog-pat",
			DiscoveryURL:  "https://spog.example.test/oidc/accounts/abc-123/.well-known/oauth-authorization-server",
			AuthType:      "pat",
			HTTPTransport: noNetworkTransport,
		}
		w, _, err = workspaceClientOrPrompt(t.Context(), patSPOGCfg, false)
		assert.Nil(t, w)
		require.Error(t, err)
		assert.Contains(t, err.Error(), `profile "spog-pat"`)
		assert.Contains(t, err.Error(), "workspace_id")
		assert.Contains(t, err.Error(), "PAT")
	})
}
