package auth

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/databricks/cli/libs/auth"
	"github.com/databricks/cli/libs/auth/storage"
	"github.com/databricks/cli/libs/auth/u2m"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/cmdio/cmdiotest"
	"github.com/databricks/cli/libs/databrickscfg/profile"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/termemu"
	"github.com/databricks/databricks-sdk-go/config"
	"github.com/databricks/databricks-sdk-go/httpclient"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/oauth2"
)

// newTestStore returns an in-memory token cache for tests so that
// discoveryLogin and other login helpers don't touch ~/.databricks/token-cache.json.
func newTestStore() storage.Store {
	return &inMemoryStore{Tokens: map[string]*oauth2.Token{}}
}

type putErrorStore struct {
	storage.Store
	err error
}

func (s *putErrorStore) Put(string, storage.Entry) error {
	return s.err
}

type countingStore struct {
	storage.Store
	putCalls int
}

func (s *countingStore) Put(key string, entry storage.Entry) error {
	s.putCalls++
	return s.Store.Put(key, entry)
}

func TestStoreLoginTokenDeletesStaleTokenOnFailure(t *testing.T) {
	const profileName = "TEST"
	inner := storage.NewMemoryStore()
	require.NoError(t, inner.Put(profileName, storage.Entry{
		Token: &oauth2.Token{AccessToken: "old-token"},
	}))
	storeErr := errors.New("put failed")
	store := &putErrorStore{Store: inner, err: storeErr}
	arg, err := u2m.NewProfileWorkspaceOAuthArgument("https://workspace.example.test", profileName)
	require.NoError(t, err)

	err = storeLoginToken(t.Context(), store, storage.StorageModeSecure, arg, &oauth2.Token{AccessToken: "new-token"})

	assert.ErrorIs(t, err, storeErr)
	_, err = inner.Lookup(profileName)
	assert.ErrorIs(t, err, storage.ErrNotFound)
}

// logBuffer is a thread-safe bytes.Buffer for capturing log output in tests.
type logBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (lb *logBuffer) Write(p []byte) (int, error) {
	lb.mu.Lock()
	defer lb.mu.Unlock()
	return lb.buf.Write(p)
}

func (lb *logBuffer) String() string {
	lb.mu.Lock()
	defer lb.mu.Unlock()
	return lb.buf.String()
}

func loadTestProfile(t *testing.T, ctx context.Context, profileName string) *profile.Profile {
	profile, err := loadProfileByName(ctx, profileName, profile.DefaultProfiler)
	require.NoError(t, err)
	require.NotNil(t, profile)
	return profile
}

type fakeDiscoveryPersistentAuth struct {
	token        *oauth2.Token
	challengeErr error
}

func (f *fakeDiscoveryPersistentAuth) Challenge() (*oauth2.Token, error) {
	return f.token, f.challengeErr
}

func (f *fakeDiscoveryPersistentAuth) Close() error {
	return nil
}

type fakeDiscoveryClient struct {
	oauthArg          *u2m.BasicDiscoveryOAuthArgument
	oauthArgErr       error
	persistentAuth    discoveryPersistentAuth
	persistentAuthErr error
	introspection     *auth.IntrospectionResult
	introspectionErr  error
	hostMetadata      map[string]fakeHostMetadata
	// For assertions
	introspectHost   string
	introspectToken  string
	hostAccountIDCtx context.Context
}

func (f *fakeDiscoveryClient) NewOAuthArgument(profileName string) (*u2m.BasicDiscoveryOAuthArgument, error) {
	if f.oauthArgErr != nil {
		return nil, f.oauthArgErr
	}
	return f.oauthArg, nil
}

func (f *fakeDiscoveryClient) NewPersistentAuth(ctx context.Context, opts ...u2m.PersistentAuthOption) (discoveryPersistentAuth, error) {
	if f.persistentAuthErr != nil {
		return nil, f.persistentAuthErr
	}
	return f.persistentAuth, nil
}

// fakeHostMetadata is what HostAccountID reads from a host's metadata.
type fakeHostMetadata struct {
	accountID    string
	discoveryURL string
	err          error
}

func (f *fakeDiscoveryClient) HostAccountID(ctx context.Context, host string) (string, string, error) {
	f.hostAccountIDCtx = ctx
	m := f.hostMetadata[host]
	return m.accountID, m.discoveryURL, m.err
}

// setHostMetadataResolver makes resolve the registered host metadata resolver
// for the rest of the test, as main.go registers the CLI's caching resolver.
func setHostMetadataResolver(t *testing.T, resolve config.HostMetadataResolver) {
	t.Helper()
	original := config.DefaultHostMetadataResolverFactory
	config.DefaultHostMetadataResolverFactory = func(*config.Config) config.HostMetadataResolver { return resolve }
	t.Cleanup(func() { config.DefaultHostMetadataResolverFactory = original })
}

func (f *fakeDiscoveryClient) IntrospectToken(ctx context.Context, host, accessToken string) (*auth.IntrospectionResult, error) {
	f.introspectHost = host
	f.introspectToken = accessToken
	if f.introspectionErr != nil {
		return nil, f.introspectionErr
	}
	return f.introspection, nil
}

func TestSetHostDoesNotFailWithNoDatabrickscfg(t *testing.T) {
	ctx := t.Context()
	ctx = env.Set(ctx, "DATABRICKS_CONFIG_FILE", "./imaginary-file/databrickscfg")

	existingProfile, err := loadProfileByName(ctx, "foo", profile.DefaultProfiler)
	assert.NoError(t, err)

	err = setHostAndAccountId(ctx, existingProfile, &auth.AuthArguments{Host: "test"}, []string{})
	assert.NoError(t, err)
}

func TestSetHost(t *testing.T) {
	var authArguments auth.AuthArguments
	t.Setenv("DATABRICKS_CONFIG_FILE", "./testdata/.databrickscfg")
	ctx, _ := cmdio.SetupTest(t.Context(), cmdio.TestOptions{})

	profile1 := loadTestProfile(t, ctx, "profile-1")
	profile2 := loadTestProfile(t, ctx, "profile-2")

	// Test error when both flag and argument are provided
	authArguments.Host = "https://www.host-from-flag.test"
	err := setHostAndAccountId(ctx, profile1, &authArguments, []string{"https://www.host-from-arg.test"})
	assert.EqualError(t, err, "please only provide a host as an argument or a flag, not both")

	// Test setting host from flag
	authArguments.Host = "https://www.host-from-flag.test"
	err = setHostAndAccountId(ctx, profile1, &authArguments, []string{})
	assert.NoError(t, err)
	assert.Equal(t, "https://www.host-from-flag.test", authArguments.Host)

	// Test setting host from flag with trailing slash is stripped
	authArguments.Host = "https://www.host1.test/"
	err = setHostAndAccountId(ctx, profile1, &authArguments, []string{})
	assert.NoError(t, err)
	assert.Equal(t, "https://www.host1.test", authArguments.Host)

	// Test setting host from argument
	authArguments.Host = ""
	err = setHostAndAccountId(ctx, profile1, &authArguments, []string{"https://www.host-from-arg.test"})
	assert.NoError(t, err)
	assert.Equal(t, "https://www.host-from-arg.test", authArguments.Host)

	// Test setting host from argument with trailing slash is stripped
	authArguments.Host = ""
	err = setHostAndAccountId(ctx, profile1, &authArguments, []string{"https://www.host1.test/"})
	assert.NoError(t, err)
	assert.Equal(t, "https://www.host1.test", authArguments.Host)

	// Test setting host from profile
	authArguments.Host = ""
	err = setHostAndAccountId(ctx, profile1, &authArguments, []string{})
	assert.NoError(t, err)
	assert.Equal(t, "https://www.host1.test", authArguments.Host)

	// Test setting host from profile
	authArguments.Host = ""
	err = setHostAndAccountId(ctx, profile2, &authArguments, []string{})
	assert.NoError(t, err)
	assert.Equal(t, "https://www.host2.test", authArguments.Host)

	// Test host that is empty after normalization from flag
	authArguments.Host = "?o=123"
	err = setHostAndAccountId(ctx, profile1, &authArguments, []string{})
	assert.ErrorIs(t, err, errInvalidHost)

	// Test host that is empty after normalization from argument
	authArguments.Host = ""
	err = setHostAndAccountId(ctx, profile1, &authArguments, []string{"/"})
	assert.ErrorIs(t, err, errInvalidHost)

	// Test host that is empty after normalization from profile
	authArguments.Host = ""
	err = setHostAndAccountId(ctx, &profile.Profile{Host: "/"}, &authArguments, []string{})
	assert.ErrorIs(t, err, errInvalidHost)

	// Test host of only spaces from flag
	authArguments.Host = "  "
	err = setHostAndAccountId(ctx, profile1, &authArguments, []string{})
	assert.EqualError(t, err, `invalid host "  ". Expected a URL like https://<databricks-instance>.cloud.databricks.com`)

	// Test host with a scheme but no hostname from flag
	authArguments.Host = "https://"
	err = setHostAndAccountId(ctx, profile1, &authArguments, []string{})
	assert.EqualError(t, err, `invalid host "https://". Expected a URL like https://<databricks-instance>.cloud.databricks.com`)

	// Test host with a scheme and query params but no hostname from flag
	authArguments.Host = "https://?o=123"
	err = setHostAndAccountId(ctx, profile1, &authArguments, []string{})
	assert.EqualError(t, err, `invalid host "https://?o=123". Expected a URL like https://<databricks-instance>.cloud.databricks.com`)

	// Test host that is not a URL from flag
	authArguments.Host = "my workspace.test"
	err = setHostAndAccountId(ctx, profile1, &authArguments, []string{})
	assert.EqualError(t, err, `invalid host "my workspace.test". Expected a URL like https://<databricks-instance>.cloud.databricks.com`)

	// Test host with a scheme that is not a URL from flag
	authArguments.Host = "https://my workspace.test"
	err = setHostAndAccountId(ctx, profile1, &authArguments, []string{})
	assert.EqualError(t, err, `invalid host "https://my workspace.test". Expected a URL like https://<databricks-instance>.cloud.databricks.com`)

	// Test hosts with a malformed or unsupported scheme from flag
	for _, host := range []string{"https//www.host1.test", "https:www.host1.test", "//www.host1.test", "ftp://www.host1.test"} {
		authArguments.Host = host
		err = setHostAndAccountId(ctx, profile1, &authArguments, []string{})
		assert.ErrorIs(t, err, errInvalidHost, host)
	}

	// Test host with an uppercase scheme from flag
	authArguments = auth.AuthArguments{Host: "HTTPS://WWW.HOST1.TEST"}
	err = setHostAndAccountId(ctx, profile1, &authArguments, []string{})
	assert.NoError(t, err)
	assert.Equal(t, "HTTPS://WWW.HOST1.TEST", authArguments.Host)

	// Test host:port without a scheme from flag
	authArguments = auth.AuthArguments{Host: "www.host1.test:8080"}
	err = setHostAndAccountId(ctx, profile1, &authArguments, []string{})
	assert.NoError(t, err)
	assert.Equal(t, "www.host1.test:8080", authArguments.Host)

	// Test spaces around the host are trimmed before the query params are extracted
	authArguments = auth.AuthArguments{Host: " https://www.host1.test/?o=123 "}
	err = setHostAndAccountId(ctx, profile1, &authArguments, []string{})
	assert.NoError(t, err)
	assert.Equal(t, "https://www.host1.test", authArguments.Host)
	assert.Equal(t, "123", authArguments.WorkspaceID)

	// Test host is not set. Should prompt.
	authArguments.Host = ""
	err = setHostAndAccountId(ctx, nil, &authArguments, []string{})
	assert.EqualError(t, err, "the command is being run in a non-interactive environment, please specify a host using --host")
}

func TestSetAccountId(t *testing.T) {
	var authArguments auth.AuthArguments
	t.Setenv("DATABRICKS_CONFIG_FILE", "./testdata/.databrickscfg")
	ctx, _ := cmdio.SetupTest(t.Context(), cmdio.TestOptions{})

	accountProfile := loadTestProfile(t, ctx, "account-profile")

	// Test setting account-id from flag
	authArguments.AccountID = "val from --account-id"
	err := setHostAndAccountId(ctx, accountProfile, &authArguments, []string{})
	assert.NoError(t, err)
	assert.Equal(t, "https://accounts.cloud.databricks.com", authArguments.Host)
	assert.Equal(t, "val from --account-id", authArguments.AccountID)

	// Test setting account_id from profile
	authArguments.AccountID = ""
	err = setHostAndAccountId(ctx, accountProfile, &authArguments, []string{})
	require.NoError(t, err)
	assert.Equal(t, "https://accounts.cloud.databricks.com", authArguments.Host)
	assert.Equal(t, "id-from-profile", authArguments.AccountID)

	// Neither flag nor profile account-id is set, should prompt
	authArguments.AccountID = ""
	authArguments.Host = "https://accounts.cloud.databricks.com"
	err = setHostAndAccountId(ctx, nil, &authArguments, []string{})
	assert.EqualError(t, err, "the command is being run in a non-interactive environment, please specify an account ID using --account-id")
}

func TestSetWorkspaceIDForUnifiedHost(t *testing.T) {
	var authArguments auth.AuthArguments
	t.Setenv("DATABRICKS_CONFIG_FILE", "./testdata/.databrickscfg")
	ctx, _ := cmdio.SetupTest(t.Context(), cmdio.TestOptions{})

	unifiedWorkspaceProfile := loadTestProfile(t, ctx, "unified-workspace")
	unifiedAccountProfile := loadTestProfile(t, ctx, "unified-account")

	// Test setting workspace-id from flag for unified host
	authArguments = auth.AuthArguments{
		Host:        "https://unified.databricks.com",
		AccountID:   "test-unified-account",
		WorkspaceID: "val from --workspace-id",
	}
	err := setHostAndAccountId(ctx, unifiedWorkspaceProfile, &authArguments, []string{})
	assert.NoError(t, err)
	assert.Equal(t, "https://unified.databricks.com", authArguments.Host)
	assert.Equal(t, "test-unified-account", authArguments.AccountID)
	assert.Equal(t, "val from --workspace-id", authArguments.WorkspaceID)

	// Test setting workspace_id from profile for unified host
	authArguments = auth.AuthArguments{
		Host:      "https://unified.databricks.com",
		AccountID: "test-unified-account",
	}
	err = setHostAndAccountId(ctx, unifiedWorkspaceProfile, &authArguments, []string{})
	assert.NoError(t, err)
	assert.Equal(t, "https://unified.databricks.com", authArguments.Host)
	assert.Equal(t, "test-unified-account", authArguments.AccountID)
	assert.Equal(t, "123456789", authArguments.WorkspaceID)

	// Test workspace_id is optional - should default to empty in non-interactive mode
	authArguments = auth.AuthArguments{
		Host:      "https://unified.databricks.com",
		AccountID: "test-unified-account",
	}
	err = setHostAndAccountId(ctx, unifiedAccountProfile, &authArguments, []string{})
	assert.NoError(t, err)
	assert.Equal(t, "https://unified.databricks.com", authArguments.Host)
	assert.Equal(t, "test-unified-account", authArguments.AccountID)
	assert.Empty(t, authArguments.WorkspaceID) // Empty is valid for account-level access

	// Test workspace_id is optional - should default to empty when no profile exists
	authArguments = auth.AuthArguments{
		Host:      "https://unified.databricks.com",
		AccountID: "test-unified-account",
	}
	err = setHostAndAccountId(ctx, nil, &authArguments, []string{})
	assert.NoError(t, err)
	assert.Equal(t, "https://unified.databricks.com", authArguments.Host)
	assert.Equal(t, "test-unified-account", authArguments.AccountID)
	assert.Empty(t, authArguments.WorkspaceID) // Empty is valid for account-level access
}

func TestLoadProfileByNameAndClusterID(t *testing.T) {
	testCases := []struct {
		name              string
		profile           string
		configFileEnv     string
		homeDirOverride   string
		expectedHost      string
		expectedClusterID string
	}{
		{
			name:              "cluster profile",
			profile:           "cluster-profile",
			configFileEnv:     "./testdata/.databrickscfg",
			expectedHost:      "https://www.host2.test",
			expectedClusterID: "cluster-from-config",
		},
		{
			name:              "profile from home directory (existing)",
			profile:           "cluster-profile",
			homeDirOverride:   "testdata",
			expectedHost:      "https://www.host2.test",
			expectedClusterID: "cluster-from-config",
		},
		{
			name:              "profile does not exist",
			profile:           "no-profile",
			configFileEnv:     "./testdata/.databrickscfg",
			expectedHost:      "",
			expectedClusterID: "",
		},
		{
			name:              "account profile",
			profile:           "account-profile",
			configFileEnv:     "./testdata/.databrickscfg",
			expectedHost:      "https://accounts.cloud.databricks.com",
			expectedClusterID: "",
		},
		{
			name:              "config doesn't exist",
			profile:           "any-profile",
			configFileEnv:     "./nonexistent/.databrickscfg",
			expectedHost:      "",
			expectedClusterID: "",
		},
		{
			name:              "profile from home directory (non-existent)",
			profile:           "any-profile",
			homeDirOverride:   "nonexistent",
			expectedHost:      "",
			expectedClusterID: "",
		},
		{
			name:              "invalid profile (missing host)",
			profile:           "invalid-profile",
			configFileEnv:     "./testdata/.databrickscfg",
			expectedHost:      "",
			expectedClusterID: "",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()

			if tc.configFileEnv != "" {
				t.Setenv("DATABRICKS_CONFIG_FILE", tc.configFileEnv)
			} else if tc.homeDirOverride != "" {
				// Use default ~/.databrickscfg
				ctx = env.WithUserHomeDir(ctx, tc.homeDirOverride)
			}

			profile, err := loadProfileByName(ctx, tc.profile, profile.DefaultProfiler)
			require.NoError(t, err)

			if tc.expectedHost == "" {
				assert.Nil(t, profile, "Test case '%s' failed: expected nil profile but got non-nil profile", tc.name)
			} else {
				assert.NotNil(t, profile, "Test case '%s' failed: expected profile but got nil", tc.name)
				assert.Equal(t, tc.expectedHost, profile.Host,
					"Test case '%s' failed: expected host '%s', but got '%s'", tc.name, tc.expectedHost, profile.Host)
				assert.Equal(t, tc.expectedClusterID, profile.ClusterID,
					"Test case '%s' failed: expected cluster ID '%s', but got '%s'", tc.name, tc.expectedClusterID, profile.ClusterID)
			}
		})
	}
}

func TestShouldUseDiscovery(t *testing.T) {
	tests := []struct {
		name            string
		hostFlag        string
		args            []string
		existingProfile *profile.Profile
		want            bool
	}{
		{
			name: "no host from any source",
			want: true,
		},
		{
			name:     "host from flag",
			hostFlag: "https://example.com",
			want:     false,
		},
		{
			name: "host from positional arg",
			args: []string{"https://example.com"},
			want: false,
		},
		{
			name:            "host from existing profile",
			existingProfile: &profile.Profile{Host: "https://example.com"},
			want:            false,
		},
		{
			name:            "existing profile without host",
			existingProfile: &profile.Profile{Name: "test"},
			want:            true,
		},
		{
			name:            "nil profile",
			existingProfile: nil,
			want:            true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := shouldUseDiscovery(tt.hostFlag, tt.args, tt.existingProfile)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestNeedsAccountIDPrompt(t *testing.T) {
	cases := []struct {
		name         string
		host         string
		discoveryURL string
		want         bool
	}{
		{name: "classic accounts host", host: "https://accounts.cloud.databricks.com", want: true},
		{name: "accounts-dod host", host: "https://accounts-dod.databricks.com", want: true},
		{name: "accounts host with path", host: "https://accounts.cloud.databricks.com/some/path", want: true},
		{name: "plain workspace host", host: "https://workspace.cloud.databricks.com"},
		{name: "account-scoped DiscoveryURL", host: "https://spog.cloud.databricks.com", discoveryURL: "https://spog.cloud.databricks.com/oidc/accounts/acct-123/.well-known/oauth-authorization-server", want: true},
		{name: "workspace-scoped DiscoveryURL", host: "https://workspace.cloud.databricks.com", discoveryURL: "https://workspace.cloud.databricks.com/oidc/.well-known/oauth-authorization-server"},
		{name: "workspace host no signals", host: "https://workspace.cloud.databricks.com"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := needsAccountIDPrompt(tc.host, tc.discoveryURL)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestSplitScopes(t *testing.T) {
	tests := []struct {
		name   string
		input  string
		output []string
	}{
		{
			name:   "empty input",
			input:  "",
			output: nil,
		},
		{
			name:   "single scope",
			input:  "all-apis",
			output: []string{"all-apis"},
		},
		{
			name:   "trims whitespace",
			input:  " all-apis , sql ",
			output: []string{"all-apis", "sql"},
		},
		{
			name:   "drops empty entries",
			input:  "all-apis, ,sql,,",
			output: []string{"all-apis", "sql"},
		},
		{
			name:   "only empty entries",
			input:  " , , ",
			output: nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.output, splitScopes(tt.input))
		})
	}
}

func TestU2MClientIDFromProfile(t *testing.T) {
	tests := []struct {
		name    string
		profile *profile.Profile
		want    string
	}{
		{name: "no profile"},
		{
			name:    "implicit auth type",
			profile: &profile.Profile{ClientID: "custom-client-id"},
		},
		{
			name:    "M2M auth type",
			profile: &profile.Profile{AuthType: "oauth-m2m", ClientID: "custom-client-id"},
		},
		{
			name:    "U2M auth type",
			profile: &profile.Profile{AuthType: authTypeDatabricksCLI, ClientID: "custom-client-id"},
			want:    "custom-client-id",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, u2mClientIDFromProfile(tt.profile))
		})
	}
}

func TestU2MResourcesFromProfile(t *testing.T) {
	tests := []struct {
		name    string
		profile *profile.Profile
		want    []string
	}{
		{name: "no profile"},
		{
			name:    "implicit auth type",
			profile: &profile.Profile{Resources: "https://workspace.test/ai-gateway/mcp/system.ai.github"},
		},
		{
			name:    "M2M auth type",
			profile: &profile.Profile{AuthType: "oauth-m2m", Resources: "https://workspace.test/ai-gateway/mcp/system.ai.github"},
		},
		{
			name:    "U2M auth type single resource",
			profile: &profile.Profile{AuthType: authTypeDatabricksCLI, Resources: "https://workspace.test/ai-gateway/mcp/system.ai.github"},
			want:    []string{"https://workspace.test/ai-gateway/mcp/system.ai.github"},
		},
		{
			name:    "U2M auth type multiple resources",
			profile: &profile.Profile{AuthType: authTypeDatabricksCLI, Resources: "https://workspace.test/ai-gateway/mcp/system.ai.github, https://workspace.test/ai-gateway/mcp/system.ai.slack"},
			want:    []string{"https://workspace.test/ai-gateway/mcp/system.ai.github", "https://workspace.test/ai-gateway/mcp/system.ai.slack"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, u2mResourcesFromProfile(tt.profile))
		})
	}
}

func TestRunHostDiscovery_NoHost(t *testing.T) {
	ctx := t.Context()
	args := &auth.AuthArguments{}
	runHostDiscovery(ctx, args)
	assert.Empty(t, args.AccountID)
	assert.Empty(t, args.WorkspaceID)
}

func TestRunHostDiscovery_ExplicitFieldsNotOverridden(t *testing.T) {
	ctx := t.Context()
	args := &auth.AuthArguments{
		Host:        "https://nonexistent.example.com",
		AccountID:   "explicit-account",
		WorkspaceID: "explicit-ws",
	}
	runHostDiscovery(ctx, args)
	// Explicit fields should not be overridden even if discovery would return values
	assert.Equal(t, "explicit-account", args.AccountID)
	assert.Equal(t, "explicit-ws", args.WorkspaceID)
}

// newDiscoveryServer creates a test HTTP server that responds to
// .well-known/databricks-config with the given metadata.
func newDiscoveryServer(t *testing.T, metadata map[string]any) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/.well-known/databricks-config" {
			w.Header().Set("Content-Type", "application/json")
			if err := json.NewEncoder(w).Encode(metadata); err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	t.Cleanup(server.Close)
	return server
}

func TestRunHostDiscovery_SPOGHost(t *testing.T) {
	server := newDiscoveryServer(t, map[string]any{
		"account_id":    "discovered-account",
		"workspace_id":  "discovered-ws",
		"oidc_endpoint": "https://spog.example.com/oidc/accounts/discovered-account",
	})

	ctx := t.Context()
	args := &auth.AuthArguments{Host: server.URL}
	runHostDiscovery(ctx, args)

	assert.Equal(t, "discovered-account", args.AccountID)
	assert.Equal(t, "discovered-ws", args.WorkspaceID)
}

func TestRunHostDiscovery_ClassicWorkspaceDoesNotSetAccountID(t *testing.T) {
	// Classic workspace discovery returns workspace-scoped OIDC (no account in path).
	server := newDiscoveryServer(t, map[string]any{
		"workspace_id":  "12345",
		"oidc_endpoint": "https://ws.example.com/oidc",
	})

	ctx := t.Context()
	args := &auth.AuthArguments{Host: server.URL}
	runHostDiscovery(ctx, args)

	// Only workspace_id is set; account_id stays empty since discovery didn't return it.
	assert.Empty(t, args.AccountID)
	assert.Equal(t, "12345", args.WorkspaceID)
}

func TestSetHostAndAccountId_WorkspaceIDNoneSentinelInherited(t *testing.T) {
	t.Setenv("DATABRICKS_CONFIG_FILE", "./testdata/.databrickscfg")
	ctx, _ := cmdio.SetupTest(t.Context(), cmdio.TestOptions{})

	skipProfile := loadTestProfile(t, ctx, "spog-skip-workspace")

	// When loading from a profile with workspace_id=none, the sentinel should
	// be inherited and the workspace prompt should not fire.
	args := auth.AuthArguments{
		Host:      "https://spog.example.com",
		AccountID: "spog-account",
	}
	err := setHostAndAccountId(ctx, skipProfile, &args, []string{})
	assert.NoError(t, err)
	assert.Equal(t, profile.WorkspaceIDNone, args.WorkspaceID)
}

func TestShouldPromptWorkspace(t *testing.T) {
	t.Setenv("DATABRICKS_CONFIG_FILE", "./testdata/.databrickscfg")
	ctx, _ := cmdio.SetupTest(t.Context(), cmdio.TestOptions{})

	legacyAccountProfile := loadTestProfile(t, ctx, "spog-skip-workspace")
	newAccountProfile := loadTestProfile(t, ctx, "spog-skip-workspace-new")
	workspaceProfile := loadTestProfile(t, ctx, "unified-workspace")

	tests := []struct {
		name            string
		authArguments   auth.AuthArguments
		existingProfile *profile.Profile
		skipWorkspace   bool
		want            bool
	}{
		{
			name:          "no profile, account_id set, no workspace_id",
			authArguments: auth.AuthArguments{AccountID: "acc"},
			want:          true,
		},
		{
			name:          "classic account console host never prompts",
			authArguments: auth.AuthArguments{Host: "https://accounts.test", AccountID: "acc"},
			want:          false,
		},
		{
			name:          "classic account console host without scheme never prompts",
			authArguments: auth.AuthArguments{Host: "accounts.test", AccountID: "acc"},
			want:          false,
		},
		{
			name:          "accounts-dod host never prompts",
			authArguments: auth.AuthArguments{Host: "https://accounts-dod.test", AccountID: "acc"},
			want:          false,
		},
		{
			name:          "workspace host with account_id prompts",
			authArguments: auth.AuthArguments{Host: "https://myworkspace.test", AccountID: "acc"},
			want:          true,
		},
		{
			name:          "classic account console host with workspace_id set never prompts",
			authArguments: auth.AuthArguments{Host: "https://accounts.test", AccountID: "acc", WorkspaceID: "12345"},
			want:          false,
		},
		{
			name:            "re-login into legacy account-only profile (workspace_id = none)",
			authArguments:   auth.AuthArguments{AccountID: "spog-account"},
			existingProfile: legacyAccountProfile,
			want:            false,
		},
		{
			name:            "re-login into new account-only profile (no workspace_id key)",
			authArguments:   auth.AuthArguments{AccountID: "spog-account"},
			existingProfile: newAccountProfile,
			want:            false,
		},
		{
			name:            "re-login into workspace profile prompts when workspace_id missing from args",
			authArguments:   auth.AuthArguments{AccountID: "test-unified-account"},
			existingProfile: workspaceProfile,
			want:            true,
		},
		{
			name:            "account-only profile for a different account still prompts",
			authArguments:   auth.AuthArguments{AccountID: "different-account"},
			existingProfile: legacyAccountProfile,
			want:            true,
		},
		{
			name:          "skipWorkspace suppresses the prompt",
			authArguments: auth.AuthArguments{AccountID: "acc"},
			skipWorkspace: true,
			want:          false,
		},
		{
			name:          "no account_id means no prompt",
			authArguments: auth.AuthArguments{},
			want:          false,
		},
		{
			name:          "workspace_id already known means no prompt",
			authArguments: auth.AuthArguments{AccountID: "acc", WorkspaceID: "12345"},
			want:          false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := shouldPromptWorkspace(&tt.authArguments, tt.existingProfile, tt.skipWorkspace)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestSetHostAndAccountId_URLParamsOverrideProfile(t *testing.T) {
	t.Setenv("DATABRICKS_CONFIG_FILE", "./testdata/.databrickscfg")
	ctx, _ := cmdio.SetupTest(t.Context(), cmdio.TestOptions{})

	unifiedWorkspaceProfile := loadTestProfile(t, ctx, "unified-workspace")

	// The profile has workspace_id=123456789, but the URL has ?o=99999.
	// URL params should win over profile values.
	args := auth.AuthArguments{
		Host:      "https://unified.databricks.com?o=99999",
		AccountID: "test-unified-account",
	}
	err := setHostAndAccountId(ctx, unifiedWorkspaceProfile, &args, []string{})
	assert.NoError(t, err)
	assert.Equal(t, "https://unified.databricks.com", args.Host)
	assert.Equal(t, "99999", args.WorkspaceID)
}

func TestGetProfileName(t *testing.T) {
	tests := []struct {
		name string
		args *auth.AuthArguments
		want string
	}{
		{
			name: "account id set",
			args: &auth.AuthArguments{Host: "https://db-deco-test.databricks.com", AccountID: "abc-123"},
			want: "ACCOUNT-abc-123",
		},
		{
			name: "no account id falls back to host",
			args: &auth.AuthArguments{Host: "https://db-deco-test.databricks.com"},
			want: "db-deco-test",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, getProfileName(tt.args))
		})
	}
}

func TestNormalizeLoginHostKeepsArgumentsOnError(t *testing.T) {
	args := &auth.AuthArguments{Host: "https://?o=123", WorkspaceID: "456"}
	err := normalizeLoginHost(args)
	assert.ErrorIs(t, err, errInvalidHost)
	assert.Equal(t, &auth.AuthArguments{Host: "https://?o=123", WorkspaceID: "456"}, args)
}

// TestSkipWorkspaceProfileNameUsesDiscoveredAccountID verifies that the
// pre-naming discovery block populates AccountID from .well-known so the
// profile-name prompt suggests ACCOUNT-<account-id> instead of the host-based
// default.
func TestSkipWorkspaceProfileNameUsesDiscoveredAccountID(t *testing.T) {
	server := newDiscoveryServer(t, map[string]any{
		"account_id":    "abc-123",
		"oidc_endpoint": "https://spog.example.com/oidc/accounts/abc-123",
	})

	ctx := t.Context()
	args := &auth.AuthArguments{Host: server.URL}

	// Mirrors the pre-naming block in newLoginCommand's RunE for --skip-workspace.
	require.NoError(t, normalizeLoginHost(args))
	runHostDiscovery(ctx, args)

	assert.Equal(t, "abc-123", args.AccountID)
	assert.Equal(t, "ACCOUNT-abc-123", getProfileName(args))
}

func TestValidateDiscoveryFlagCompatibility(t *testing.T) {
	tests := []struct {
		name    string
		setFlag string
		flagVal string
		wantErr string
	}{
		{
			name:    "account-id is incompatible",
			setFlag: "account-id",
			flagVal: "abc123",
			wantErr: "--account-id requires --host to be specified",
		},
		{
			name:    "workspace-id is incompatible",
			setFlag: "workspace-id",
			flagVal: "12345",
			wantErr: "--workspace-id requires --host to be specified",
		},
		{
			name:    "configure-cluster is incompatible",
			setFlag: "configure-cluster",
			flagVal: "true",
			wantErr: "--configure-cluster requires --host to be specified",
		},
		{
			name:    "configure-serverless is incompatible",
			setFlag: "configure-serverless",
			flagVal: "true",
			wantErr: "--configure-serverless requires --host to be specified",
		},
		{
			name:    "resource is incompatible",
			setFlag: "resource",
			flagVal: "https://workspace.test/ai-gateway/mcp-services/system.ai.github",
			wantErr: "--resource requires --host to be specified",
		},
		{
			name: "no flags set is ok",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cmd := &cobra.Command{}
			cmd.Flags().String("account-id", "", "")
			cmd.Flags().String("workspace-id", "", "")
			cmd.Flags().Bool("configure-cluster", false, "")
			cmd.Flags().Bool("configure-serverless", false, "")
			cmd.Flags().StringArray("resource", nil, "")

			if tt.setFlag != "" {
				require.NoError(t, cmd.Flags().Set(tt.setFlag, tt.flagVal))
			}

			err := validateDiscoveryFlagCompatibility(cmd)
			if tt.wantErr != "" {
				assert.EqualError(t, err, tt.wantErr)
			} else {
				assert.NoError(t, err)
			}
		})
	}
}

func TestDiscoveryLogin_IntrospectionFailureStillSavesProfile(t *testing.T) {
	tmpDir := t.TempDir()
	configPath := filepath.Join(tmpDir, ".databrickscfg")
	err := os.WriteFile(configPath, []byte(""), 0o600)
	require.NoError(t, err)
	t.Setenv("DATABRICKS_CONFIG_FILE", configPath)

	oauthArg, err := u2m.NewBasicDiscoveryOAuthArgument("DISCOVERY")
	require.NoError(t, err)
	oauthArg.SetDiscoveredHost("https://workspace.example.com")

	dc := &fakeDiscoveryClient{
		oauthArg: oauthArg,
		persistentAuth: &fakeDiscoveryPersistentAuth{
			token: &oauth2.Token{AccessToken: "test-token"},
		},
		introspectionErr: errors.New("introspection failed"),
	}

	ctx, _ := cmdio.NewTestContextWithStdout(t.Context())
	err = discoveryLogin(ctx, discoveryLoginInputs{
		dc:          dc,
		profileName: "DISCOVERY",
		timeout:     time.Second,
		scopes:      "all-apis, ,sql,",
		browserFunc: func(string) error { return nil },
		tokenStore:  newTestStore(),
	})
	require.NoError(t, err)

	assert.Equal(t, "https://workspace.example.com", dc.introspectHost)
	assert.Equal(t, "test-token", dc.introspectToken)

	savedProfile, err := loadProfileByName(ctx, "DISCOVERY", profile.DefaultProfiler)
	require.NoError(t, err)
	require.NotNil(t, savedProfile)
	assert.Equal(t, "https://workspace.example.com", savedProfile.Host)
	assert.Equal(t, "all-apis,sql", savedProfile.Scopes)
	assert.Empty(t, savedProfile.AccountID)
	assert.Empty(t, savedProfile.WorkspaceID)
}

func TestDiscoveryLogin_ProfileSaveFailureDoesNotStoreToken(t *testing.T) {
	tmpDir := t.TempDir()
	parentFile := filepath.Join(tmpDir, "not-a-directory")
	require.NoError(t, os.WriteFile(parentFile, nil, 0o600))
	t.Setenv("DATABRICKS_CONFIG_FILE", filepath.Join(parentFile, ".databrickscfg"))

	oauthArg, err := u2m.NewBasicDiscoveryOAuthArgument("DISCOVERY")
	require.NoError(t, err)
	oauthArg.SetDiscoveredHost("https://workspace.example.test")

	dc := &fakeDiscoveryClient{
		oauthArg: oauthArg,
		persistentAuth: &fakeDiscoveryPersistentAuth{
			token: &oauth2.Token{AccessToken: "test-token"},
		},
		introspectionErr: errors.New("introspection failed"),
	}
	store := &countingStore{Store: storage.NewMemoryStore()}

	ctx, _ := cmdio.NewTestContextWithStdout(t.Context())
	err = discoveryLogin(ctx, discoveryLoginInputs{
		dc:          dc,
		profileName: "DISCOVERY",
		timeout:     time.Second,
		browserFunc: func(string) error { return nil },
		tokenStore:  store,
	})

	require.ErrorContains(t, err, "saving profile")
	assert.Zero(t, store.putCalls)
}

func TestDiscoveryLogin_AccountIDMismatchWarning(t *testing.T) {
	tmpDir := t.TempDir()
	configPath := filepath.Join(tmpDir, ".databrickscfg")
	err := os.WriteFile(configPath, []byte(""), 0o600)
	require.NoError(t, err)
	t.Setenv("DATABRICKS_CONFIG_FILE", configPath)

	oauthArg, err := u2m.NewBasicDiscoveryOAuthArgument("DISCOVERY")
	require.NoError(t, err)
	oauthArg.SetDiscoveredHost("https://workspace.example.com")

	dc := &fakeDiscoveryClient{
		oauthArg: oauthArg,
		persistentAuth: &fakeDiscoveryPersistentAuth{
			token: &oauth2.Token{AccessToken: "test-token"},
		},
		introspection: &auth.IntrospectionResult{
			AccountID:   "new-account-id",
			WorkspaceID: "12345",
		},
	}

	// Set up a logger that captures log records to verify the warning.
	var logBuf logBuffer
	logger := slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelWarn}))
	ctx, _ := cmdio.NewTestContextWithStdout(t.Context())
	ctx = log.NewContext(ctx, logger)

	existingProfile := &profile.Profile{
		Name:      "DISCOVERY",
		AccountID: "old-account-id",
	}

	err = discoveryLogin(ctx, discoveryLoginInputs{
		dc:              dc,
		profileName:     "DISCOVERY",
		timeout:         time.Second,
		existingProfile: existingProfile,
		browserFunc:     func(string) error { return nil },
		tokenStore:      newTestStore(),
	})
	require.NoError(t, err)

	// Verify warning about mismatched account IDs was logged.
	assert.Contains(t, logBuf.String(), "new-account-id")
	assert.Contains(t, logBuf.String(), "old-account-id")

	// Account ID from introspection is now saved to the profile.
	savedProfile, err := loadProfileByName(ctx, "DISCOVERY", profile.DefaultProfiler)
	require.NoError(t, err)
	require.NotNil(t, savedProfile)
	assert.Equal(t, "https://workspace.example.com", savedProfile.Host)
	assert.Equal(t, "new-account-id", savedProfile.AccountID)
	assert.Equal(t, "12345", savedProfile.WorkspaceID)
}

func TestDiscoveryLogin_NoWarningWhenAccountIDsMatch(t *testing.T) {
	tmpDir := t.TempDir()
	configPath := filepath.Join(tmpDir, ".databrickscfg")
	err := os.WriteFile(configPath, []byte(""), 0o600)
	require.NoError(t, err)
	t.Setenv("DATABRICKS_CONFIG_FILE", configPath)

	oauthArg, err := u2m.NewBasicDiscoveryOAuthArgument("DISCOVERY")
	require.NoError(t, err)
	oauthArg.SetDiscoveredHost("https://workspace.example.com")

	dc := &fakeDiscoveryClient{
		oauthArg: oauthArg,
		persistentAuth: &fakeDiscoveryPersistentAuth{
			token: &oauth2.Token{AccessToken: "test-token"},
		},
		introspection: &auth.IntrospectionResult{
			AccountID:   "same-account-id",
			WorkspaceID: "12345",
		},
	}

	var logBuf logBuffer
	logger := slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelWarn}))
	ctx, _ := cmdio.NewTestContextWithStdout(t.Context())
	ctx = log.NewContext(ctx, logger)

	existingProfile := &profile.Profile{
		Name:      "DISCOVERY",
		AccountID: "same-account-id",
	}

	err = discoveryLogin(ctx, discoveryLoginInputs{
		dc:              dc,
		profileName:     "DISCOVERY",
		timeout:         time.Second,
		existingProfile: existingProfile,
		browserFunc:     func(string) error { return nil },
		tokenStore:      newTestStore(),
	})
	require.NoError(t, err)

	// No warning should be logged when account IDs match.
	assert.Empty(t, logBuf.String())
}

func TestDiscoveryLogin_EmptyDiscoveredHostReturnsError(t *testing.T) {
	// Return arg without calling SetDiscoveredHost, so GetDiscoveredHost returns "".
	oauthArg, err := u2m.NewBasicDiscoveryOAuthArgument("DISCOVERY")
	require.NoError(t, err)

	dc := &fakeDiscoveryClient{
		oauthArg: oauthArg,
		persistentAuth: &fakeDiscoveryPersistentAuth{
			token: &oauth2.Token{AccessToken: "test-token"},
		},
	}

	ctx, _ := cmdio.NewTestContextWithStdout(t.Context())
	err = discoveryLogin(ctx, discoveryLoginInputs{
		dc:          dc,
		profileName: "DISCOVERY",
		timeout:     time.Second,
		browserFunc: func(string) error { return nil },
		tokenStore:  newTestStore(),
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "no workspace host was discovered")
}

func TestDiscoveryLogin_ReloginPreservesExistingProfileScopes(t *testing.T) {
	tmpDir := t.TempDir()
	configPath := filepath.Join(tmpDir, ".databrickscfg")
	err := os.WriteFile(configPath, []byte(""), 0o600)
	require.NoError(t, err)
	t.Setenv("DATABRICKS_CONFIG_FILE", configPath)

	oauthArg, err := u2m.NewBasicDiscoveryOAuthArgument("DISCOVERY")
	require.NoError(t, err)
	oauthArg.SetDiscoveredHost("https://workspace.example.com")

	dc := &fakeDiscoveryClient{
		oauthArg: oauthArg,
		persistentAuth: &fakeDiscoveryPersistentAuth{
			token: &oauth2.Token{AccessToken: "test-token"},
		},
		introspectionErr: errors.New("introspection failed"),
	}

	existingProfile := &profile.Profile{
		Name:     "DISCOVERY",
		Host:     "https://old-workspace.example.com",
		Scopes:   "sql,clusters",
		AuthType: authTypeDatabricksCLI,
		ClientID: "custom-client-id",
	}

	// No --scopes flag (empty string), should fall back to existing profile scopes.
	ctx, _ := cmdio.NewTestContextWithStdout(t.Context())
	err = discoveryLogin(ctx, discoveryLoginInputs{
		dc:              dc,
		profileName:     "DISCOVERY",
		timeout:         time.Second,
		clientID:        existingProfile.ClientID,
		existingProfile: existingProfile,
		browserFunc:     func(string) error { return nil },
		tokenStore:      newTestStore(),
	})
	require.NoError(t, err)

	savedProfile, err := loadProfileByName(ctx, "DISCOVERY", profile.DefaultProfiler)
	require.NoError(t, err)
	require.NotNil(t, savedProfile)
	assert.Equal(t, "https://workspace.example.com", savedProfile.Host)
	assert.Equal(t, "sql,clusters", savedProfile.Scopes)
	assert.Equal(t, "custom-client-id", savedProfile.ClientID)
}

func TestDiscoveryLogin_ExplicitClientIDOverridesExistingProfile(t *testing.T) {
	tmpDir := t.TempDir()
	configPath := filepath.Join(tmpDir, ".databrickscfg")
	err := os.WriteFile(configPath, []byte(""), 0o600)
	require.NoError(t, err)
	t.Setenv("DATABRICKS_CONFIG_FILE", configPath)

	oauthArg, err := u2m.NewBasicDiscoveryOAuthArgument("DISCOVERY")
	require.NoError(t, err)
	oauthArg.SetDiscoveredHost("https://workspace.example.com")

	dc := &fakeDiscoveryClient{
		oauthArg: oauthArg,
		persistentAuth: &fakeDiscoveryPersistentAuth{
			token: &oauth2.Token{AccessToken: "test-token"},
		},
		introspectionErr: errors.New("introspection failed"),
	}

	existingProfile := &profile.Profile{
		Name:     "DISCOVERY",
		Host:     "https://old-workspace.example.com",
		AuthType: authTypeDatabricksCLI,
		ClientID: "profile-client-id",
	}

	ctx, _ := cmdio.NewTestContextWithStdout(t.Context())
	err = discoveryLogin(ctx, discoveryLoginInputs{
		dc:              dc,
		profileName:     "DISCOVERY",
		timeout:         time.Second,
		clientID:        "flag-client-id",
		existingProfile: existingProfile,
		browserFunc:     func(string) error { return nil },
		tokenStore:      newTestStore(),
	})
	require.NoError(t, err)

	savedProfile, err := loadProfileByName(ctx, "DISCOVERY", profile.DefaultProfiler)
	require.NoError(t, err)
	require.NotNil(t, savedProfile)
	assert.Equal(t, "flag-client-id", savedProfile.ClientID)
}

func TestDiscoveryLogin_ExplicitScopesOverrideExistingProfile(t *testing.T) {
	tmpDir := t.TempDir()
	configPath := filepath.Join(tmpDir, ".databrickscfg")
	err := os.WriteFile(configPath, []byte(""), 0o600)
	require.NoError(t, err)
	t.Setenv("DATABRICKS_CONFIG_FILE", configPath)

	oauthArg, err := u2m.NewBasicDiscoveryOAuthArgument("DISCOVERY")
	require.NoError(t, err)
	oauthArg.SetDiscoveredHost("https://workspace.example.com")

	dc := &fakeDiscoveryClient{
		oauthArg: oauthArg,
		persistentAuth: &fakeDiscoveryPersistentAuth{
			token: &oauth2.Token{AccessToken: "test-token"},
		},
		introspectionErr: errors.New("introspection failed"),
	}

	existingProfile := &profile.Profile{
		Name:   "DISCOVERY",
		Host:   "https://old-workspace.example.com",
		Scopes: "sql,clusters",
	}

	// Explicit --scopes flag should override existing profile scopes.
	ctx, _ := cmdio.NewTestContextWithStdout(t.Context())
	err = discoveryLogin(ctx, discoveryLoginInputs{
		dc:              dc,
		profileName:     "DISCOVERY",
		timeout:         time.Second,
		scopes:          "all-apis",
		existingProfile: existingProfile,
		browserFunc:     func(string) error { return nil },
		tokenStore:      newTestStore(),
	})
	require.NoError(t, err)

	savedProfile, err := loadProfileByName(ctx, "DISCOVERY", profile.DefaultProfiler)
	require.NoError(t, err)
	require.NotNil(t, savedProfile)
	assert.Equal(t, "all-apis", savedProfile.Scopes)
}

func TestDiscoveryLogin_SPOGHostPopulatesAccountIDFromDiscovery(t *testing.T) {
	// Start a mock server that returns SPOG discovery metadata.
	server := newDiscoveryServer(t, map[string]any{
		"account_id":    "discovered-account",
		"workspace_id":  "discovered-ws",
		"oidc_endpoint": "https://spog.example.com/oidc/accounts/discovered-account",
	})

	tmpDir := t.TempDir()
	configPath := filepath.Join(tmpDir, ".databrickscfg")
	err := os.WriteFile(configPath, []byte(""), 0o600)
	require.NoError(t, err)
	t.Setenv("DATABRICKS_CONFIG_FILE", configPath)

	oauthArg, err := u2m.NewBasicDiscoveryOAuthArgument("DISCOVERY")
	require.NoError(t, err)
	oauthArg.SetDiscoveredHost(server.URL)

	dc := &fakeDiscoveryClient{
		oauthArg: oauthArg,
		persistentAuth: &fakeDiscoveryPersistentAuth{
			token: &oauth2.Token{AccessToken: "test-token"},
		},
		// Introspection returns different values to verify discovery takes precedence.
		introspection: &auth.IntrospectionResult{
			AccountID:   "introspection-account",
			WorkspaceID: "introspection-ws",
		},
	}

	ctx, _ := cmdio.NewTestContextWithStdout(t.Context())
	err = discoveryLogin(ctx, discoveryLoginInputs{
		dc:          dc,
		profileName: "DISCOVERY",
		timeout:     time.Second,
		browserFunc: func(string) error { return nil },
		tokenStore:  newTestStore(),
	})
	require.NoError(t, err)

	savedProfile, err := loadProfileByName(ctx, "DISCOVERY", profile.DefaultProfiler)
	require.NoError(t, err)
	require.NotNil(t, savedProfile)
	assert.Equal(t, server.URL, savedProfile.Host)
	assert.Equal(t, "discovered-account", savedProfile.AccountID, "account_id should come from host discovery")
	assert.Equal(t, "discovered-ws", savedProfile.WorkspaceID, "workspace_id should come from host discovery")
}

// existingDiscoveryProfile is the config a failed login must leave untouched.
const existingDiscoveryProfile = "[DISCOVERY]\nhost = https://old.example.test\nauth_type = databricks-cli\n"

// startAccountTokenDiscoveryLogin runs a discovery login whose callback carried
// target_workspace_id=123 and perAccountURL, against a config holding
// existingDiscoveryProfile. It returns the config path and the login error.
func startAccountTokenDiscoveryLogin(t *testing.T, dc *fakeDiscoveryClient, perAccountURL string, tokenStore *inMemoryStore) (string, error) {
	t.Helper()
	configPath := filepath.Join(t.TempDir(), ".databrickscfg")
	require.NoError(t, os.WriteFile(configPath, []byte(existingDiscoveryProfile), 0o600))
	t.Setenv("DATABRICKS_CONFIG_FILE", configPath)

	oauthArg, err := u2m.NewBasicDiscoveryOAuthArgument("DISCOVERY")
	require.NoError(t, err)
	oauthArg.SetDiscoveredHost("https://accounts.example.test")
	oauthArg.SetTargetWorkspace("123", perAccountURL)
	dc.oauthArg = oauthArg
	if dc.persistentAuth == nil {
		dc.persistentAuth = &fakeDiscoveryPersistentAuth{
			token: &oauth2.Token{AccessToken: "account-token"},
		}
	}
	if dc.introspection == nil && dc.introspectionErr == nil {
		dc.introspectionErr = errors.New("introspection unavailable")
	}

	ctx, _ := cmdio.NewTestContextWithStdout(t.Context())
	return configPath, discoveryLogin(ctx, discoveryLoginInputs{
		dc:          dc,
		profileName: "DISCOVERY",
		timeout:     time.Second,
		browserFunc: func(string) error { return nil },
		tokenStore:  tokenStore,
		mode:        storage.StorageModePlaintext,
	})
}

func runAccountTokenDiscoveryLogin(t *testing.T, dc *fakeDiscoveryClient, perAccountURL string) (*profile.Profile, *inMemoryStore) {
	t.Helper()
	tokenStore := &inMemoryStore{Tokens: map[string]*oauth2.Token{}}
	_, err := startAccountTokenDiscoveryLogin(t, dc, perAccountURL, tokenStore)
	require.NoError(t, err)

	ctx, _ := cmdio.NewTestContextWithStdout(t.Context())
	savedProfile, err := loadProfileByName(ctx, "DISCOVERY", profile.DefaultProfiler)
	require.NoError(t, err)
	require.NotNil(t, savedProfile)
	return savedProfile, tokenStore
}

// requireAccountTokenLoginFails checks that a login with an account-level token
// but no usable SPOG host fails with wantErr and the --host tip, and leaves the
// existing profile and the token store untouched.
func requireAccountTokenLoginFails(t *testing.T, dc *fakeDiscoveryClient, perAccountURL, wantErr string) {
	t.Helper()
	tokenStore := &inMemoryStore{Tokens: map[string]*oauth2.Token{}}
	configPath, err := startAccountTokenDiscoveryLogin(t, dc, perAccountURL, tokenStore)
	require.ErrorContains(t, err, "could not save a profile for the workspace picked in the browser")
	assert.ErrorContains(t, err, wantErr)
	assert.ErrorContains(t, err, "databricks auth login --host")

	config, readErr := os.ReadFile(configPath)
	require.NoError(t, readErr)
	assert.Equal(t, existingDiscoveryProfile, string(config))
	assert.Empty(t, tokenStore.Tokens)
}

// spogHostClient returns a fake whose https://spog.example.test metadata names
// account acc-1 as a SPOG host.
func spogHostClient() *fakeDiscoveryClient {
	return &fakeDiscoveryClient{hostMetadata: map[string]fakeHostMetadata{
		"https://spog.example.test": {
			accountID:    "acc-1",
			discoveryURL: "https://spog.example.test/oidc/accounts/acc-1",
		},
	}}
}

func TestDiscoveryLogin_AccountTokenSavesSPOGProfileFromPerAccountURL(t *testing.T) {
	savedProfile, tokenStore := runAccountTokenDiscoveryLogin(t, spogHostClient(), "https://SPOG.example.test:443/")

	assert.Equal(t, "https://spog.example.test", savedProfile.Host)
	assert.Equal(t, "acc-1", savedProfile.AccountID, "account_id should come from the SPOG host's metadata")
	assert.Equal(t, "123", savedProfile.WorkspaceID)
	assert.Contains(t, tokenStore.Tokens, "DISCOVERY")
	assert.Contains(t, tokenStore.Tokens, "https://spog.example.test/oidc/accounts/acc-1",
		"the token should also be stored under the account-style host key a --host login uses")
	assert.NotContains(t, tokenStore.Tokens, "https://accounts.example.test")
}

func TestDiscoveryLogin_StepsAfterChallengeDontUseTheLoginTimeout(t *testing.T) {
	dc := spogHostClient()
	runAccountTokenDiscoveryLogin(t, dc, "https://spog.example.test")

	require.NotNil(t, dc.hostAccountIDCtx)
	_, hasDeadline := dc.hostAccountIDCtx.Deadline()
	assert.False(t, hasDeadline, "--timeout is for the browser step only")
}

// TestDiscoveryLogin_AccountTokenSPOGProfileRefreshes saves a SPOG profile
// through a discovery login and then gets a token for it the way later
// commands do (`databricks auth token`), with the saved access token expired.
// The refresh must reach the SPOG host's account OIDC endpoints with the
// refresh token from the login.
func TestDiscoveryLogin_AccountTokenSPOGProfileRefreshes(t *testing.T) {
	var refreshes atomic.Int32
	mux := http.NewServeMux()
	server := httptest.NewTLSServer(mux)
	t.Cleanup(server.Close)
	accountIssuer := server.URL + "/oidc/accounts/acc-1"
	mux.HandleFunc("GET /oidc/accounts/acc-1/.well-known/oauth-authorization-server", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{
			"authorization_endpoint": accountIssuer + "/v1/authorize",
			"token_endpoint":         accountIssuer + "/v1/token",
		})
	})
	mux.HandleFunc("POST /oidc/accounts/acc-1/v1/token", func(w http.ResponseWriter, r *http.Request) {
		refreshes.Add(1)
		assert.NoError(t, r.ParseForm())
		assert.Equal(t, "refresh_token", r.PostForm.Get("grant_type"))
		assert.Equal(t, "login-refresh-token", r.PostForm.Get("refresh_token"))
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token":  "refreshed-access-token",
			"refresh_token": "refreshed-refresh-token",
			"token_type":    "Bearer",
			"expires_in":    3600,
		})
	})

	dc := &fakeDiscoveryClient{hostMetadata: map[string]fakeHostMetadata{
		server.URL: {
			accountID:    "acc-1",
			discoveryURL: accountIssuer + "/.well-known/oauth-authorization-server",
		},
	}}
	dc.persistentAuth = &fakeDiscoveryPersistentAuth{token: &oauth2.Token{
		AccessToken:  "account-token",
		RefreshToken: "login-refresh-token",
		Expiry:       time.Now().Add(-time.Hour),
	}}
	tokenStore := &inMemoryStore{Tokens: map[string]*oauth2.Token{}}
	_, err := startAccountTokenDiscoveryLogin(t, dc, server.URL, tokenStore)
	require.NoError(t, err)

	// Later commands read the saved host's metadata through the registered
	// resolver (the SDK's own fetch can't be pointed at the test server's
	// certificate). It serves what a SPOG host does: its account and an
	// account OIDC endpoint. That metadata, not the profile's account_id, is
	// what makes `auth token` treat the profile as SPOG, as for any SPOG host.
	setHostMetadataResolver(t, func(_ context.Context, host string) (*config.HostMetadata, error) {
		assert.Equal(t, server.URL, host)
		return &config.HostMetadata{AccountID: "acc-1", OIDCEndpoint: accountIssuer}, nil
	})

	ctx, _ := cmdio.NewTestContextWithStdout(t.Context())
	tok, err := loadToken(ctx, loadTokenArgs{
		authArguments: &auth.AuthArguments{},
		profileName:   "DISCOVERY",
		tokenTimeout:  time.Minute,
		profiler:      profile.DefaultProfiler,
		tokenStore:    tokenStore,
		mode:          storage.StorageModePlaintext,
		// Both the token refresh and the OIDC endpoint lookup must trust the
		// test server's certificate, and u2m uses a separate client for each.
		persistentAuthOpts: []u2m.PersistentAuthOption{
			u2m.WithHttpClient(server.Client()),
			u2m.WithOAuthEndpointSupplier(&u2m.BasicOAuthEndpointSupplier{
				Client: httpclient.NewApiClient(httpclient.ClientConfig{Transport: server.Client().Transport}),
			}),
		},
	})

	require.NoError(t, err)
	assert.Equal(t, "refreshed-access-token", tok.AccessToken)
	assert.Equal(t, int32(1), refreshes.Load())
	require.Contains(t, tokenStore.Tokens, "DISCOVERY")
	assert.Equal(t, "refreshed-refresh-token", tokenStore.Tokens["DISCOVERY"].RefreshToken)
}

func TestDiscoveryLogin_AccountTokenSPOGProfileDoesNotDependOnIntrospection(t *testing.T) {
	dc := spogHostClient()
	dc.introspection = &auth.IntrospectionResult{AccountID: "acc-2"}
	savedProfile, _ := runAccountTokenDiscoveryLogin(t, dc, "https://spog.example.test")

	assert.Equal(t, "https://spog.example.test", savedProfile.Host)
	assert.Equal(t, "acc-1", savedProfile.AccountID, "the account should come from the SPOG host's metadata")
	assert.Equal(t, "123", savedProfile.WorkspaceID)
	assert.Empty(t, dc.introspectHost, "the token isn't sent anywhere before the profile is saved")
}

func TestDiscoveryLogin_AccountTokenFailsWhenPerAccountURLIsNotSPOG(t *testing.T) {
	requireAccountTokenLoginFails(t, &fakeDiscoveryClient{hostMetadata: map[string]fakeHostMetadata{
		"https://spog.example.test": {
			accountID:    "acc-1",
			discoveryURL: "https://spog.example.test/oidc",
		},
	}}, "https://spog.example.test", "https://spog.example.test is not a SPOG host")
}

func TestDiscoveryLogin_AccountTokenFailsWhenPerAccountURLHostHasNoSPOGMetadata(t *testing.T) {
	requireAccountTokenLoginFails(t, spogHostClient(), "https://spog.attacker.test", "is not a SPOG host")
}

func TestDiscoveryLogin_AccountTokenFailsWhenMetadataLookupFails(t *testing.T) {
	dc := &fakeDiscoveryClient{hostMetadata: map[string]fakeHostMetadata{
		"https://spog.example.test": {err: errors.New("HTTP 503")},
	}}
	requireAccountTokenLoginFails(t, dc, "https://spog.example.test", "reading the metadata of https://spog.example.test: HTTP 503")
}

func TestDiscoveryLogin_AccountTokenFailsWithoutPerAccountURL(t *testing.T) {
	dc := &fakeDiscoveryClient{introspection: &auth.IntrospectionResult{AccountID: "acc-1"}}
	requireAccountTokenLoginFails(t, dc, "", "per_account_url is missing")
	assert.Empty(t, dc.introspectHost, "a failed login doesn't introspect")
}

func TestDiscoveryLogin_AccountsHostWithoutWorkspaceFails(t *testing.T) {
	configPath := filepath.Join(t.TempDir(), ".databrickscfg")
	require.NoError(t, os.WriteFile(configPath, []byte(existingDiscoveryProfile), 0o600))
	t.Setenv("DATABRICKS_CONFIG_FILE", configPath)

	oauthArg, err := u2m.NewBasicDiscoveryOAuthArgument("DISCOVERY")
	require.NoError(t, err)
	oauthArg.SetDiscoveredHost("https://ACCOUNTS.example.test")
	dc := &fakeDiscoveryClient{
		oauthArg:       oauthArg,
		persistentAuth: &fakeDiscoveryPersistentAuth{token: &oauth2.Token{AccessToken: "account-token"}},
	}
	tokenStore := &inMemoryStore{Tokens: map[string]*oauth2.Token{}}

	ctx, _ := cmdio.NewTestContextWithStdout(t.Context())
	err = discoveryLogin(ctx, discoveryLoginInputs{
		dc:          dc,
		profileName: "DISCOVERY",
		timeout:     time.Second,
		browserFunc: func(string) error { return nil },
		tokenStore:  tokenStore,
		mode:        storage.StorageModePlaintext,
	})
	require.ErrorContains(t, err, "login returned the accounts host https://ACCOUNTS.example.test without a workspace")

	config, readErr := os.ReadFile(configPath)
	require.NoError(t, readErr)
	assert.Equal(t, existingDiscoveryProfile, string(config))
	assert.Empty(t, tokenStore.Tokens)
	assert.Empty(t, dc.introspectHost)
}

func TestDiscoveryLogin_WorkspaceLoginIgnoresRoutingEnv(t *testing.T) {
	server := newDiscoveryServer(t, map[string]any{
		"account_id":    "metadata-account",
		"workspace_id":  "789",
		"oidc_endpoint": "https://spog.example.test/oidc/accounts/metadata-account",
	})
	t.Setenv("DATABRICKS_ACCOUNT_ID", "env-account")
	t.Setenv("DATABRICKS_WORKSPACE_ID", "456")

	configPath := filepath.Join(t.TempDir(), ".databrickscfg")
	require.NoError(t, os.WriteFile(configPath, []byte(""), 0o600))
	t.Setenv("DATABRICKS_CONFIG_FILE", configPath)

	oauthArg, err := u2m.NewBasicDiscoveryOAuthArgument("DISCOVERY")
	require.NoError(t, err)
	oauthArg.SetDiscoveredHost(server.URL)
	dc := &fakeDiscoveryClient{
		oauthArg:         oauthArg,
		persistentAuth:   &fakeDiscoveryPersistentAuth{token: &oauth2.Token{AccessToken: "test-token"}},
		introspectionErr: errors.New("introspection unavailable"),
	}

	ctx, _ := cmdio.NewTestContextWithStdout(t.Context())
	err = discoveryLogin(ctx, discoveryLoginInputs{
		dc:          dc,
		profileName: "DISCOVERY",
		timeout:     time.Second,
		browserFunc: func(string) error { return nil },
		tokenStore:  newTestStore(),
	})
	require.NoError(t, err)

	savedProfile, err := loadProfileByName(ctx, "DISCOVERY", profile.DefaultProfiler)
	require.NoError(t, err)
	require.NotNil(t, savedProfile)
	assert.Equal(t, "metadata-account", savedProfile.AccountID)
	assert.Equal(t, "789", savedProfile.WorkspaceID)
}

// newTargetWorkspaceArg returns a discovery argument whose callback carried
// workspaceID and the https://spog.example.test per-account URL.
func newTargetWorkspaceArg(t *testing.T, workspaceID string) u2m.DiscoveryOAuthArgument {
	t.Helper()
	arg, err := u2m.NewBasicDiscoveryOAuthArgument("DISCOVERY")
	require.NoError(t, err)
	arg.SetTargetWorkspace(workspaceID, "https://spog.example.test")
	return arg
}

func TestResolveSpogProfileWorkspaceID(t *testing.T) {
	got, err := resolveSpogProfile(t.Context(), spogHostClient(), newTargetWorkspaceArg(t, "000123"))
	require.NoError(t, err)
	assert.Equal(t, "123", got.WorkspaceID)

	invalid := []struct {
		name        string
		workspaceID string
	}{
		{
			name:        "not a number",
			workspaceID: "abc",
		},
		{
			name:        "zero",
			workspaceID: "0",
		},
		{
			name:        "negative",
			workspaceID: "-1",
		},
	}
	for _, tc := range invalid {
		t.Run(tc.name, func(t *testing.T) {
			_, err := resolveSpogProfile(t.Context(), spogHostClient(), newTargetWorkspaceArg(t, tc.workspaceID))
			assert.EqualError(t, err, fmt.Sprintf("target_workspace_id %q is not a workspace ID", tc.workspaceID))
		})
	}
}

func TestDiscoveryLogin_IntrospectionFallsBackWhenDiscoveryFails(t *testing.T) {
	tmpDir := t.TempDir()
	configPath := filepath.Join(tmpDir, ".databrickscfg")
	err := os.WriteFile(configPath, []byte(""), 0o600)
	require.NoError(t, err)
	t.Setenv("DATABRICKS_CONFIG_FILE", configPath)

	// Use a host that won't respond to .well-known/databricks-config.
	oauthArg, err := u2m.NewBasicDiscoveryOAuthArgument("DISCOVERY")
	require.NoError(t, err)
	oauthArg.SetDiscoveredHost("https://workspace.example.com")

	dc := &fakeDiscoveryClient{
		oauthArg: oauthArg,
		persistentAuth: &fakeDiscoveryPersistentAuth{
			token: &oauth2.Token{AccessToken: "test-token"},
		},
		introspection: &auth.IntrospectionResult{
			AccountID:   "introspection-account",
			WorkspaceID: "introspection-ws",
		},
	}

	ctx, _ := cmdio.NewTestContextWithStdout(t.Context())
	err = discoveryLogin(ctx, discoveryLoginInputs{
		dc:          dc,
		profileName: "DISCOVERY",
		timeout:     time.Second,
		browserFunc: func(string) error { return nil },
		tokenStore:  newTestStore(),
	})
	require.NoError(t, err)

	savedProfile, err := loadProfileByName(ctx, "DISCOVERY", profile.DefaultProfiler)
	require.NoError(t, err)
	require.NotNil(t, savedProfile)
	assert.Equal(t, "https://workspace.example.com", savedProfile.Host)
	assert.Equal(t, "introspection-account", savedProfile.AccountID, "account_id should fall back to introspection")
	assert.Equal(t, "introspection-ws", savedProfile.WorkspaceID, "workspace_id should fall back to introspection")
}

func TestDiscoveryLogin_ClearsStaleRoutingFieldsFromUnifiedProfile(t *testing.T) {
	tmpDir := t.TempDir()
	configPath := filepath.Join(tmpDir, ".databrickscfg")

	// Pre-populate a profile that looks like an older hostless/unified login.
	initialConfig := `[DISCOVERY]
host = https://old-unified.databricks.com
account_id = old-account
workspace_id = 999999
experimental_is_unified_host = true
auth_type = databricks-cli
`
	err := os.WriteFile(configPath, []byte(initialConfig), 0o600)
	require.NoError(t, err)
	t.Setenv("DATABRICKS_CONFIG_FILE", configPath)

	oauthArg, err := u2m.NewBasicDiscoveryOAuthArgument("DISCOVERY")
	require.NoError(t, err)
	oauthArg.SetDiscoveredHost("https://new-workspace.example.com")

	// Introspection fails, so workspace_id should be cleared (not left stale).
	dc := &fakeDiscoveryClient{
		oauthArg: oauthArg,
		persistentAuth: &fakeDiscoveryPersistentAuth{
			token: &oauth2.Token{AccessToken: "test-token"},
		},
		introspectionErr: errors.New("introspection unavailable"),
	}

	existingProfile := &profile.Profile{
		Name:        "DISCOVERY",
		Host:        "https://old-unified.databricks.com",
		AccountID:   "old-account",
		WorkspaceID: "999999",
	}

	ctx, _ := cmdio.NewTestContextWithStdout(t.Context())
	err = discoveryLogin(ctx, discoveryLoginInputs{
		dc:              dc,
		profileName:     "DISCOVERY",
		timeout:         time.Second,
		existingProfile: existingProfile,
		browserFunc:     func(string) error { return nil },
		tokenStore:      newTestStore(),
	})
	require.NoError(t, err)

	savedProfile, err := loadProfileByName(ctx, "DISCOVERY", profile.DefaultProfiler)
	require.NoError(t, err)
	require.NotNil(t, savedProfile)
	assert.Equal(t, "https://new-workspace.example.com", savedProfile.Host)
	// Stale routing fields must be cleared.
	assert.Empty(t, savedProfile.AccountID, "stale account_id should be cleared")
	assert.Empty(t, savedProfile.WorkspaceID, "stale workspace_id should be cleared on introspection failure")

	// Verify the experimental_is_unified_host INI key was also cleared from disk.
	raw, err := os.ReadFile(configPath)
	require.NoError(t, err)
	assert.NotContains(t, string(raw), "experimental_is_unified_host")
}

func TestDiscoveryLogin_IntrospectionWritesFreshWorkspaceID(t *testing.T) {
	tmpDir := t.TempDir()
	configPath := filepath.Join(tmpDir, ".databrickscfg")

	// Pre-populate with stale workspace_id.
	initialConfig := `[DISCOVERY]
host = https://old.example.com
workspace_id = 111111
auth_type = databricks-cli
`
	err := os.WriteFile(configPath, []byte(initialConfig), 0o600)
	require.NoError(t, err)
	t.Setenv("DATABRICKS_CONFIG_FILE", configPath)

	oauthArg, err := u2m.NewBasicDiscoveryOAuthArgument("DISCOVERY")
	require.NoError(t, err)
	oauthArg.SetDiscoveredHost("https://new-workspace.example.com")

	// Introspection succeeds with a fresh workspace_id.
	dc := &fakeDiscoveryClient{
		oauthArg: oauthArg,
		persistentAuth: &fakeDiscoveryPersistentAuth{
			token: &oauth2.Token{AccessToken: "test-token"},
		},
		introspection: &auth.IntrospectionResult{
			AccountID:   "fresh-account",
			WorkspaceID: "222222",
		},
	}

	existingProfile := &profile.Profile{
		Name:        "DISCOVERY",
		Host:        "https://old.example.com",
		WorkspaceID: "111111",
	}

	ctx, _ := cmdio.NewTestContextWithStdout(t.Context())
	err = discoveryLogin(ctx, discoveryLoginInputs{
		dc:              dc,
		profileName:     "DISCOVERY",
		timeout:         time.Second,
		existingProfile: existingProfile,
		browserFunc:     func(string) error { return nil },
		tokenStore:      newTestStore(),
	})
	require.NoError(t, err)

	savedProfile, err := loadProfileByName(ctx, "DISCOVERY", profile.DefaultProfiler)
	require.NoError(t, err)
	require.NotNil(t, savedProfile)
	assert.Equal(t, "https://new-workspace.example.com", savedProfile.Host)
	assert.Equal(t, "fresh-account", savedProfile.AccountID, "account_id should be saved from introspection")
	assert.Equal(t, "222222", savedProfile.WorkspaceID, "workspace_id should be updated to fresh introspection value")
}

func TestDiscoveryLogin_OverridesHostFromEnv(t *testing.T) {
	tmpDir := t.TempDir()
	configPath := filepath.Join(tmpDir, ".databrickscfg")
	err := os.WriteFile(configPath, []byte(""), 0o600)
	require.NoError(t, err)
	t.Setenv("DATABRICKS_CONFIG_FILE", configPath)

	oauthArg, err := u2m.NewBasicDiscoveryOAuthArgument("DISCOVERY")
	require.NoError(t, err)
	oauthArg.SetDiscoveredHost("https://workspace.example.com")

	dc := &fakeDiscoveryClient{
		oauthArg: oauthArg,
		persistentAuth: &fakeDiscoveryPersistentAuth{
			token: &oauth2.Token{AccessToken: "test-token"},
		},
		introspectionErr: errors.New("introspection failed"),
	}

	ctx, stderr := cmdio.NewTestContextWithStderr(t.Context())
	ctx = env.Set(ctx, "DATABRICKS_DISCOVERY_HOST", "https://login.staging.test")
	err = discoveryLogin(ctx, discoveryLoginInputs{
		dc:          dc,
		profileName: "DISCOVERY",
		timeout:     time.Second,
		browserFunc: func(string) error { return nil },
		tokenStore:  newTestStore(),
	})
	require.NoError(t, err)

	assert.Contains(t, stderr.String(), "Opening https://login.staging.test in your browser...")
	assert.NotContains(t, stderr.String(), "Opening login.databricks.com in your browser...")
}

func TestLoginRejectsPositionalArgWithHostFlag(t *testing.T) {
	ctx := cmdio.MockDiscard(t.Context())
	authArgs := &auth.AuthArguments{Host: "https://example.com"}
	cmd := newLoginCommand(authArgs)
	cmd.Flags().String("profile", "", "")
	cmd.SetContext(ctx)
	cmd.SetArgs([]string{"myprofile"})
	err := cmd.Execute()
	assert.ErrorContains(t, err, `argument "myprofile" cannot be combined with --host or --profile`)
}

func TestLoginRejectsPositionalArgWithProfileFlag(t *testing.T) {
	ctx := cmdio.MockDiscard(t.Context())
	authArgs := &auth.AuthArguments{}
	cmd := newLoginCommand(authArgs)
	cmd.Flags().String("profile", "", "")
	cmd.SetContext(ctx)
	cmd.SetArgs([]string{"--profile", "myprofile", "https://example.com"})
	err := cmd.Execute()
	assert.ErrorContains(t, err, `argument "https://example.com" cannot be combined with --host or --profile`)
}

func TestLoginSkipWorkspaceRejectsInvalidHost(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("DATABRICKS_CONFIG_FILE", writeTempConfig(t, ""))
	t.Setenv("DATABRICKS_AUTH_STORAGE", "plaintext")

	ctx := cmdio.MockDiscard(t.Context())
	authArgs := &auth.AuthArguments{Host: "?a=123"}
	cmd := newLoginCommand(authArgs)
	cmd.Flags().String("profile", "", "")
	cmd.SetContext(ctx)
	cmd.SetArgs([]string{"--skip-workspace"})
	err := cmd.Execute()
	assert.EqualError(t, err, `invalid host "?a=123". Expected a URL like https://<databricks-instance>.cloud.databricks.com`)
}

func TestLoginRejectsInvalidHostBeforeProfileNamePrompt(t *testing.T) {
	tests := []struct {
		name string
		args []string
	}{
		{name: "slash", args: []string{"--host", "/"}},
		{name: "no hostname", args: []string{"--host", "https://"}},
		{name: "positional arg without hostname", args: []string{"https://?o=123"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Without --profile, login would otherwise wait at the profile name prompt.
			tm := startLogin(t, "", tt.args...)
			_, err := tm.Result()
			assert.ErrorIs(t, err, errInvalidHost)
		})
	}
}

func TestLoginProfileNamePromptSuggestsNameFromHost(t *testing.T) {
	tests := []struct {
		name string
		host string
		want string
	}{
		{name: "spaces", host: " https://myworkspace.test ", want: "[myworkspace]"},
		// Without --skip-workspace this is a workspace login, so the account
		// ID must not turn the suggestion into ACCOUNT-<id>.
		{name: "workspace and account ID", host: "https://myworkspace.test/?w=456&account_id=123", want: "[myworkspace]"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tm := startLogin(t, "", "--host", tt.host)
			tm.WaitForScreen("Databricks profile name " + tt.want)
			tm.Type(termemu.KeyCtrlC)
			_, err := tm.Result()
			assert.EqualError(t, err, "^C")
		})
	}
}

func TestPromptForProfileRejectsTakenName(t *testing.T) {
	tm := cmdiotest.StartOnPipeterm(t, func(ctx context.Context) (string, error) {
		return promptForProfile(ctx, "DEFAULT", []string{"DEFAULT", "taken"})
	})
	screen := tm.WaitForRaw("Databricks profile name")
	assert.NotContains(t, screen, "[DEFAULT]")
	tm.Type(termemu.KeyEnter)
	tm.WaitForScreen(">> profile name is required")
	tm.Type("taken" + termemu.KeyEnter)
	tm.WaitForScreen(">> profile taken already exists. Choose a different name, or rerun with --profile taken to use it")
	tm.Type(strings.Repeat(termemu.KeyBackspace, len("taken")) + "__settings__" + termemu.KeyEnter)
	tm.WaitForScreen(`>> profile name "__settings__" is reserved for internal use`)
	tm.Type(strings.Repeat(termemu.KeyBackspace, len("__settings__")) + "take#device-code" + termemu.KeyEnter)
	tm.WaitForScreen(`>> profile name "take#device-code" must not end with #device-code, which marks pending device code logins`)
	tm.Type(strings.Repeat(termemu.KeyBackspace, len("#device-code")) + "#access-token-0" + termemu.KeyEnter)
	tm.WaitForScreen(`>> profile name "take#access-token-0" must not contain #access-token-, which marks the parts of large access tokens`)
	tm.Type(strings.Repeat(termemu.KeyBackspace, len("#access-token-0")) + termemu.KeyEnter)
	name, err := tm.Result()
	require.NoError(t, err)
	assert.Equal(t, "take", name)
}

func TestPromptForProfileSuggestsFreeDefault(t *testing.T) {
	tm := cmdiotest.StartOnPipeterm(t, func(ctx context.Context) (string, error) {
		return promptForProfile(ctx, "DEFAULT", []string{"taken"})
	})
	tm.WaitForScreen("Databricks profile name [DEFAULT]")
	tm.Type(termemu.KeyEnter)
	name, err := tm.Result()
	require.NoError(t, err)
	assert.Equal(t, "DEFAULT", name)
}

func TestPromptForProfileTrimsPastedName(t *testing.T) {
	tm := cmdiotest.StartOnPipeterm(t, func(ctx context.Context) (string, error) {
		return promptForProfile(ctx, "DEFAULT", []string{"DEFAULT", "taken"})
	})
	tm.WaitForScreen("Databricks profile name")
	// A bracketed paste arrives as a single input event, so the trailing
	// newline lands in the buffer instead of submitting the prompt.
	tm.Type("\x1b[200~taken\n\x1b[201~" + termemu.KeyEnter)
	tm.WaitForScreen(">> profile taken already exists")
	tm.Type(strings.Repeat(termemu.KeyBackspace, len("taken\n")) + "   " + termemu.KeyEnter)
	tm.WaitForScreen(">> profile name is required")
	tm.Type(" new " + termemu.KeyEnter)
	name, err := tm.Result()
	require.NoError(t, err)
	assert.Equal(t, "new", name)
}

func TestPromptForProfileRejectsMultilinePaste(t *testing.T) {
	tm := cmdiotest.StartOnPipeterm(t, func(ctx context.Context) (string, error) {
		return promptForProfile(ctx, "DEFAULT", nil)
	})
	tm.WaitForScreen("Databricks profile name [DEFAULT]")
	tm.Type("\x1b[200~foo\nbar\x1b[201~" + termemu.KeyEnter)
	tm.WaitForScreen(`>> profile name "foo\nbar" must not contain line breaks`)
	tm.Type(strings.Repeat(termemu.KeyBackspace, len("foo\nbar")) + "[foo]" + termemu.KeyEnter)
	name, err := tm.Result()
	require.NoError(t, err)
	assert.Equal(t, "[foo]", name)
}

func TestLoginCreateNewProfileRejectsTakenName(t *testing.T) {
	// See TestLoginDeviceCodePickerEmptyHost.
	if runtime.GOOS == "windows" {
		t.Skip("bubbletea cannot cancel reads on non-console input on Windows")
	}
	tm := startLogin(t, `[DEFAULT]
host = https://default.cloud.databricks.test
`)
	tm.WaitForScreen(profilePickerCreateNewLabel)
	tm.Type(termemu.KeyDown + termemu.KeyEnter)
	screen := tm.WaitForRaw("Databricks profile name")
	assert.NotContains(t, screen, "[DEFAULT]")
	tm.Type("DEFAULT" + termemu.KeyEnter)
	tm.WaitForScreen(">> profile DEFAULT already exists")
	tm.Type(termemu.KeyCtrlC)
	_, err := tm.Result()
	assert.EqualError(t, err, "^C")
}

func TestDefaultDiscoveryClientHostAccountIDIgnoresRoutingEnv(t *testing.T) {
	server := newDiscoveryServer(t, map[string]any{
		"account_id":    "metadata-account",
		"oidc_endpoint": "https://spog.example.test/oidc/accounts/metadata-account",
	})
	t.Setenv("DATABRICKS_ACCOUNT_ID", "env-account")
	t.Setenv("DATABRICKS_WORKSPACE_ID", "456")

	accountID, discoveryURL, err := (&defaultDiscoveryClient{}).HostAccountID(t.Context(), server.URL)

	require.NoError(t, err)
	assert.Equal(t, "metadata-account", accountID)
	assert.True(t, auth.HasUnifiedHostSignal(discoveryURL), discoveryURL)
}

func TestDefaultDiscoveryClientHostAccountIDReturnsLookupError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(server.Close)

	_, _, err := (&defaultDiscoveryClient{}).HostAccountID(t.Context(), server.URL)

	assert.ErrorContains(t, err, "fetching host metadata")
}

func TestDefaultDiscoveryClientHostAccountIDReportsNotFound(t *testing.T) {
	server := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(server.Close)
	// The CLI's caching resolver returns no metadata and no error for a failed
	// fetch, which would hide the 404.
	setHostMetadataResolver(t, func(context.Context, string) (*config.HostMetadata, error) { return nil, nil })

	_, _, err := (&defaultDiscoveryClient{}).HostAccountID(t.Context(), server.URL)

	assert.ErrorContains(t, err, "fetching host metadata")
	assert.NotContains(t, err.Error(), "timed out")
}

func TestDefaultDiscoveryClientHostAccountIDStopsWhenCanceled(t *testing.T) {
	server := newDiscoveryServer(t, map[string]any{
		"account_id":    "metadata-account",
		"oidc_endpoint": "https://spog.example.test/oidc/accounts/metadata-account",
	})
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	_, _, err := (&defaultDiscoveryClient{}).HostAccountID(ctx, server.URL)

	require.Error(t, err)
	assert.NotContains(t, err.Error(), "timed out")
}

func TestDefaultDiscoveryClientHostAccountIDReportsTimeout(t *testing.T) {
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(server.Close)
	t.Cleanup(func() { close(release) })
	original := spogMetadataFetchTimeout
	spogMetadataFetchTimeout = 50 * time.Millisecond
	t.Cleanup(func() { spogMetadataFetchTimeout = original })

	_, _, err := (&defaultDiscoveryClient{}).HostAccountID(t.Context(), server.URL)

	assert.EqualError(t, err, "fetching the host's metadata timed out after 50ms")
}

func TestIsWorkspaceLogin(t *testing.T) {
	wsArg, err := u2m.NewBasicWorkspaceOAuthArgument("https://ws.databricks.test")
	require.NoError(t, err)
	acctArg, err := u2m.NewBasicAccountOAuthArgument("https://accounts.cloud.databricks.test", "acct-1")
	require.NoError(t, err)
	unifiedArg, err := u2m.NewBasicUnifiedOAuthArgument("https://spog.databricks.test", "acct-1")
	require.NoError(t, err)

	tests := []struct {
		name            string
		oauthArg        u2m.OAuthArgument
		authArgs        auth.AuthArguments
		existingProfile *profile.Profile
		skipWorkspace   bool
		resources       []string
		profileName     string
		want            bool
	}{
		{
			name:        "workspace login with profile is eligible",
			oauthArg:    wsArg,
			authArgs:    auth.AuthArguments{Host: "https://ws.databricks.test"},
			profileName: "dev",
			want:        true,
		},
		{
			name:        "empty profile name is ineligible",
			oauthArg:    wsArg,
			authArgs:    auth.AuthArguments{Host: "https://ws.databricks.test"},
			profileName: "",
			want:        false,
		},
		{
			name:        "resource-scoped login is ineligible",
			oauthArg:    wsArg,
			authArgs:    auth.AuthArguments{Host: "https://ws.databricks.test"},
			resources:   []string{"https://app.databricks.test"},
			profileName: "dev",
			want:        false,
		},
		{
			name:        "classic account login is ineligible",
			oauthArg:    acctArg,
			authArgs:    auth.AuthArguments{Host: "https://accounts.cloud.databricks.test", AccountID: "acct-1"},
			profileName: "acct",
			want:        false,
		},
		{
			name:        "unified host with workspace ID is eligible",
			oauthArg:    unifiedArg,
			authArgs:    auth.AuthArguments{Host: "https://spog.databricks.test", AccountID: "acct-1", WorkspaceID: "12345"},
			profileName: "spog",
			want:        true,
		},
		{
			name:        "unified host that prompts for workspace is eligible",
			oauthArg:    unifiedArg,
			authArgs:    auth.AuthArguments{Host: "https://spog.databricks.test", AccountID: "acct-1"},
			profileName: "spog",
			want:        true,
		},
		{
			name:          "unified host with --skip-workspace is ineligible",
			oauthArg:      unifiedArg,
			authArgs:      auth.AuthArguments{Host: "https://spog.databricks.test", AccountID: "acct-1"},
			skipWorkspace: true,
			profileName:   "spog",
			want:          false,
		},
		{
			name:            "re-login into existing account-only unified profile is ineligible",
			oauthArg:        unifiedArg,
			authArgs:        auth.AuthArguments{Host: "https://spog.databricks.test", AccountID: "acct-1"},
			existingProfile: &profile.Profile{AccountID: "acct-1"},
			profileName:     "spog",
			want:            false,
		},
		{
			name:            "re-login into legacy workspace_id=none account-only unified profile is ineligible",
			oauthArg:        unifiedArg,
			authArgs:        auth.AuthArguments{Host: "https://spog.databricks.test", AccountID: "acct-1", WorkspaceID: profile.WorkspaceIDNone},
			existingProfile: &profile.Profile{AccountID: "acct-1", WorkspaceID: profile.WorkspaceIDNone},
			profileName:     "spog",
			want:            false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := isWorkspaceLogin(tc.oauthArg, &tc.authArgs, tc.existingProfile, tc.skipWorkspace, tc.resources, tc.profileName)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestValidatePerAccountURL(t *testing.T) {
	accepted := []struct {
		name          string
		perAccountURL string
		want          string
	}{
		{
			name:          "mixed case and trailing slash",
			perAccountURL: "https://My-SPOG.example.test/",
			want:          "https://my-spog.example.test",
		},
		{
			name:          "default port and path",
			perAccountURL: "https://spog.example.test:443/path",
			want:          "https://spog.example.test",
		},
		{
			name:          "trailing dot",
			perAccountURL: "https://spog.example.test.",
			want:          "https://spog.example.test",
		},
		{
			name:          "other port",
			perAccountURL: "https://spog.example.test:8443",
			want:          "https://spog.example.test:8443",
		},
		{
			// New SPOG domains need no CLI change.
			name:          "unrelated domain",
			perAccountURL: "https://acme.example.org.test",
			want:          "https://acme.example.org.test",
		},
	}
	for _, tc := range accepted {
		t.Run(tc.name, func(t *testing.T) {
			host, err := validatePerAccountURL(tc.perAccountURL)
			require.NoError(t, err)
			assert.Equal(t, tc.want, host)
		})
	}

	rejected := []struct {
		name          string
		perAccountURL string
		wantErr       string
	}{
		{
			name:          "missing",
			perAccountURL: "",
			wantErr:       "per_account_url is missing",
		},
		{
			name:          "plain http",
			perAccountURL: "http://spog.example.test",
			wantErr:       "is not an https URL",
		},
		{
			name:          "http loopback",
			perAccountURL: "http://127.0.0.1:9999",
			wantErr:       "is not an https URL",
		},
		{
			name:          "no scheme",
			perAccountURL: "spog.example.test",
			wantErr:       "is not an https URL",
		},
		{
			name:          "accounts host",
			perAccountURL: "https://accounts.example.test",
			wantErr:       "is an accounts host",
		},
		{
			name:          "accounts host spelled differently",
			perAccountURL: "https://ACCOUNTS.example.test.:443/",
			wantErr:       "is an accounts host",
		},
		{
			name:          "accounts-dod host",
			perAccountURL: "https://accounts-dod.other.test",
			wantErr:       "is an accounts host",
		},
	}
	for _, tc := range rejected {
		t.Run(tc.name, func(t *testing.T) {
			_, err := validatePerAccountURL(tc.perAccountURL)
			assert.ErrorContains(t, err, tc.wantErr)
		})
	}
}
