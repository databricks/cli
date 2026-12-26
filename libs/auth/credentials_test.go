package auth

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/databricks/cli/libs/auth/storage"
	"github.com/databricks/cli/libs/auth/u2m"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/httptransport"
	"github.com/databricks/databricks-sdk-go/config"
	"github.com/databricks/databricks-sdk-go/config/experimental/auth"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/oauth2"
)

// hermeticAuthStorage isolates the test from the caller's real env vars and
// .databrickscfg so storage.ResolveStore sees a clean default.
func hermeticAuthStorage(t *testing.T) {
	t.Helper()
	t.Setenv(storage.EnvVar, "")
	t.Setenv("DATABRICKS_CONFIG_FILE", filepath.Join(t.TempDir(), "databrickscfg"))
}

// TestCredentialChainOrder purely exists as an extra measure to catch
// accidental change in the ordering.
func TestCredentialChainOrder(t *testing.T) {
	names := make([]string, len(credentialChain))
	for i, s := range credentialChain {
		names[i] = s.Name()
	}
	want := []string{
		"pat",
		"basic",
		"oauth-m2m",
		"databricks-cli",
		"metadata-service",
		"github-oidc",
		"azure-devops-oidc",
		"env-oidc",
		"file-oidc",
		"github-oidc-azure",
		"azure-msi",
		"azure-client-secret",
		"azure-cli",
		"runtime",
		"google-credentials",
		"google-id",
	}
	if !slices.Equal(names, want) {
		t.Errorf("credential chain order: want %v, got %v", want, names)
	}
}

func TestCredentialChainWithoutRefresh(t *testing.T) {
	chain := credentialChainWithoutRefresh()
	require.Len(t, chain, len(credentialChain))
	for i, s := range chain {
		if s.Name() != "databricks-cli" {
			assert.Equal(t, credentialChain[i], s)
			continue
		}
		assert.Equal(t, CLICredentials{noRefresh: true}, s)
	}
}

func TestCLICredentialsConfigure_NoRefresh(t *testing.T) {
	hermeticAuthStorage(t)

	var receivedOpts []u2m.PersistentAuthOption
	c := CLICredentials{
		noRefresh: true,
		persistentAuthFn: func(_ context.Context, opts ...u2m.PersistentAuthOption) (auth.TokenSource, error) {
			receivedOpts = opts
			return auth.TokenSourceFn(func(_ context.Context) (*oauth2.Token, error) {
				return &oauth2.Token{AccessToken: "tok"}, nil
			}), nil
		},
	}

	cfg := &config.Config{Host: "https://workspace.test"}
	_, err := c.Configure(t.Context(), cfg)
	require.NoError(t, err)

	// The options Configure passes must make an expired cached token fail
	// rather than refresh. The extra store holds that token; a refresh
	// attempt would fail with a different error.
	arg, err := authArgumentsFromConfig(cfg).ToOAuthArgument()
	require.NoError(t, err)
	store := storage.NewMemoryStore()
	require.NoError(t, store.Put(arg.GetCacheKey(), storage.Entry{Token: &oauth2.Token{
		AccessToken:  "expired",
		RefreshToken: "refresh",
		Expiry:       time.Now().Add(-time.Minute),
	}}))
	pa, err := u2m.NewPersistentAuth(t.Context(), append(receivedOpts, u2m.WithTokenStore(store))...)
	require.NoError(t, err)
	_, err = pa.Token()
	assert.ErrorIs(t, err, u2m.ErrRefreshDisabled)
}

func TestCLICredentialsName(t *testing.T) {
	c := CLICredentials{}
	if got := c.Name(); got != "databricks-cli" {
		t.Errorf("Name(): want %q, got %q", "databricks-cli", got)
	}
}

func TestAuthArgumentsFromConfig(t *testing.T) {
	tests := []struct {
		name string
		cfg  *config.Config
		want AuthArguments
	}{
		{
			name: "empty config",
			cfg:  &config.Config{},
			want: AuthArguments{},
		},
		{
			name: "workspace host only",
			cfg: &config.Config{
				Host: "https://myworkspace.cloud.databricks.com",
			},
			want: AuthArguments{
				Host: "https://myworkspace.cloud.databricks.com",
			},
		},
		{
			name: "account host with account ID",
			cfg: &config.Config{
				Host:      "https://accounts.cloud.databricks.com",
				AccountID: "test-account-id",
			},
			want: AuthArguments{
				Host:      "https://accounts.cloud.databricks.com",
				AccountID: "test-account-id",
			},
		},
		{
			name: "all fields",
			cfg: &config.Config{
				Host:         "https://myhost.test",
				AccountID:    "acc-123",
				WorkspaceID:  "ws-456",
				Profile:      "my-profile",
				DiscoveryURL: "https://myhost.test/oidc/accounts/acc-123/.well-known/oauth-authorization-server",
			},
			want: AuthArguments{
				Host:         "https://myhost.test",
				AccountID:    "acc-123",
				WorkspaceID:  "ws-456",
				Profile:      "my-profile",
				DiscoveryURL: "https://myhost.test/oidc/accounts/acc-123/.well-known/oauth-authorization-server",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := authArgumentsFromConfig(tt.cfg)
			if got != tt.want {
				t.Errorf("want %v, got %v", tt.want, got)
			}
		})
	}
}

func TestCLICredentialsConfigure(t *testing.T) {
	testErr := errors.New("test error")

	tests := []struct {
		name             string
		cfg              *config.Config
		persistentAuthFn func(ctx context.Context, opts ...u2m.PersistentAuthOption) (auth.TokenSource, error)
		wantErr          error
		wantToken        string
	}{
		{
			name:    "empty host returns error",
			cfg:     &config.Config{},
			wantErr: errNoHost,
		},
		{
			name: "persistentAuthFn error is propagated",
			cfg: &config.Config{
				Host: "https://myworkspace.cloud.databricks.com",
			},
			persistentAuthFn: func(_ context.Context, _ ...u2m.PersistentAuthOption) (auth.TokenSource, error) {
				return nil, testErr
			},
			wantErr: testErr,
		},
		{
			name: "workspace host",
			cfg: &config.Config{
				Host: "https://myworkspace.cloud.databricks.com",
			},
			persistentAuthFn: func(_ context.Context, _ ...u2m.PersistentAuthOption) (auth.TokenSource, error) {
				return auth.TokenSourceFn(func(_ context.Context) (*oauth2.Token, error) {
					return &oauth2.Token{AccessToken: "workspace-token"}, nil
				}), nil
			},
			wantToken: "workspace-token",
		},
		{
			name: "account host",
			cfg: &config.Config{
				Host:      "https://accounts.cloud.databricks.com",
				AccountID: "test-account-id",
			},
			persistentAuthFn: func(_ context.Context, _ ...u2m.PersistentAuthOption) (auth.TokenSource, error) {
				return auth.TokenSourceFn(func(_ context.Context) (*oauth2.Token, error) {
					return &oauth2.Token{AccessToken: "account-token"}, nil
				}), nil
			},
			wantToken: "account-token",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			hermeticAuthStorage(t)
			ctx := t.Context()
			c := CLICredentials{persistentAuthFn: tt.persistentAuthFn}

			got, err := c.Configure(ctx, tt.cfg)

			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("want error %v, got %v", tt.wantErr, err)
			}
			if tt.wantErr != nil {
				return
			}

			// Verify the credentials provider sets the correct Bearer token.
			req, err := http.NewRequest(http.MethodGet, tt.cfg.Host, nil)
			if err != nil {
				t.Fatalf("creating request: %v", err)
			}
			if err := got.SetHeaders(req); err != nil {
				t.Fatalf("SetHeaders: want no error, got %v", err)
			}
			want := "Bearer " + tt.wantToken
			if gotHeader := req.Header.Get("Authorization"); gotHeader != want {
				t.Errorf("Authorization header: want %q, got %q", want, gotHeader)
			}
		})
	}
}

// TestCLICredentialsConfigure_ThreadsResolvedTokenStore guards against a
// regression where Configure forgot to pass u2m.WithTokenStore. Without it,
// NewPersistentAuth defaults to an in-memory store, so it cannot see the token
// persisted by auth login.
func TestCLICredentialsConfigure_ThreadsResolvedTokenStore(t *testing.T) {
	hermeticAuthStorage(t)

	var receivedOpts []u2m.PersistentAuthOption
	c := CLICredentials{
		persistentAuthFn: func(_ context.Context, opts ...u2m.PersistentAuthOption) (auth.TokenSource, error) {
			receivedOpts = opts
			return auth.TokenSourceFn(func(_ context.Context) (*oauth2.Token, error) {
				return &oauth2.Token{AccessToken: "tok"}, nil
			}), nil
		},
	}

	_, err := c.Configure(t.Context(), &config.Config{Host: "https://x.cloud.databricks.com"})
	require.NoError(t, err)

	// Two opts expected: WithOAuthArgument and WithTokenStore. The length
	// check is the most resilient way to assert both were passed without
	// poking at u2m's unexported state.
	assert.Len(t, receivedOpts, 2)
}

// TestCLICredentialsConfigure_ThreadsConfiguredTransport checks that Configure
// passes u2m.WithHTTPTransport for a transport the config's owner set, and not
// for the read retries and DELETE rewrite alone that the CLI adds to a config
// without one.
func TestCLICredentialsConfigure_ThreadsConfiguredTransport(t *testing.T) {
	tests := []struct {
		name      string
		transport func(cfg *config.Config)
		wantOpts  int
	}{
		{
			name:      "owner transport",
			transport: func(cfg *config.Config) { cfg.HTTPTransport = &http.Transport{} },
			wantOpts:  3,
		},
		{
			name: "owner transport with read retries",
			transport: func(cfg *config.Config) {
				cfg.HTTPTransport = &http.Transport{}
				httptransport.RetryReads(cfg)
			},
			wantOpts: 3,
		},
		{
			name: "owner transport with DELETE rewrite and read retries",
			transport: func(cfg *config.Config) {
				cfg.HTTPTransport = httptransport.RetriedDelete(&http.Transport{}, func() bool { return false })
				httptransport.RetryReads(cfg)
			},
			wantOpts: 3,
		},
		{
			name:      "read retries only",
			transport: httptransport.RetryReads,
			wantOpts:  2,
		},
		{
			name: "DELETE rewrite and read retries only",
			transport: func(cfg *config.Config) {
				cfg.HTTPTransport = httptransport.RetriedDelete(nil, func() bool { return false })
				httptransport.RetryReads(cfg)
			},
			wantOpts: 2,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			hermeticAuthStorage(t)

			var receivedOpts []u2m.PersistentAuthOption
			c := CLICredentials{
				persistentAuthFn: func(_ context.Context, opts ...u2m.PersistentAuthOption) (auth.TokenSource, error) {
					receivedOpts = opts
					return auth.TokenSourceFn(func(_ context.Context) (*oauth2.Token, error) {
						return &oauth2.Token{AccessToken: "tok"}, nil
					}), nil
				},
			}

			cfg := &config.Config{Host: "https://x.cloud.databricks.test"}
			tt.transport(cfg)
			_, err := c.Configure(t.Context(), cfg)
			require.NoError(t, err)
			assert.Len(t, receivedOpts, tt.wantOpts)
		})
	}
}

func TestCLICredentialsConfigure_ClientID(t *testing.T) {
	tests := []struct {
		name     string
		authType string
		source   config.SourceType
		wantOpts int
	}{
		{
			name:     "U2M config file client ID",
			authType: "databricks-cli",
			source:   config.SourceFile,
			wantOpts: 3,
		},
		{
			name:     "U2M environment client ID",
			authType: "databricks-cli",
			source:   config.SourceEnv,
			wantOpts: 3,
		},
		{
			name:     "U2M dynamic client ID",
			authType: "databricks-cli",
			source:   config.SourceDynamicConfig,
			wantOpts: 3,
		},
		{
			name:     "non-U2M config file client ID",
			authType: "oauth-m2m",
			source:   config.SourceFile,
			wantOpts: 2,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			hermeticAuthStorage(t)
			cfg := &config.Config{
				Host:     "https://workspace.test",
				AuthType: tt.authType,
				ClientID: "custom-client-id",
			}
			for i := range config.ConfigAttributes {
				if config.ConfigAttributes[i].Name == "client_id" {
					cfg.SetAttrSource(&config.ConfigAttributes[i], config.Source{Type: tt.source})
					break
				}
			}

			var receivedOpts []u2m.PersistentAuthOption
			c := CLICredentials{
				persistentAuthFn: func(_ context.Context, opts ...u2m.PersistentAuthOption) (auth.TokenSource, error) {
					receivedOpts = opts
					return auth.TokenSourceFn(func(_ context.Context) (*oauth2.Token, error) {
						return &oauth2.Token{AccessToken: "tok"}, nil
					}), nil
				},
			}

			_, err := c.Configure(t.Context(), cfg)
			require.NoError(t, err)
			assert.Len(t, receivedOpts, tt.wantOpts)
		})
	}
}

// TestCLICredentialsConfigure_PropagatesStorageResolutionError confirms
// Configure surfaces invalid DATABRICKS_AUTH_STORAGE values instead of
// silently falling back to the file cache. If Configure ever stops calling
// storage.ResolveStore, this test will catch it.
func TestCLICredentialsConfigure_PropagatesStorageResolutionError(t *testing.T) {
	hermeticAuthStorage(t)
	t.Setenv(storage.EnvVar, "bogus")

	c := CLICredentials{
		persistentAuthFn: func(_ context.Context, _ ...u2m.PersistentAuthOption) (auth.TokenSource, error) {
			t.Fatal("persistentAuthFn must not be called when cache resolution fails")
			return nil, nil
		},
	}

	_, err := c.Configure(t.Context(), &config.Config{Host: "https://x.cloud.databricks.com"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "DATABRICKS_AUTH_STORAGE")
}

// Writing a throwaway config file is verbose enough that future tests may
// want it too. Keeping the helper scoped here so it stays close to use.
func writeAuthStorageConfig(t *testing.T, mode string) {
	t.Helper()
	dir := t.TempDir()
	configPath := filepath.Join(dir, "databrickscfg")
	body := "[__settings__]\nauth_storage = " + mode + "\n"
	require.NoError(t, os.WriteFile(configPath, []byte(body), 0o600))
	t.Setenv("DATABRICKS_CONFIG_FILE", configPath)
	t.Setenv(storage.EnvVar, "")
}

// TestCLICredentialsConfigure_HonorsConfigFileSecureMode proves that
// Configure picks up auth_storage = secure from .databrickscfg, not just
// from DATABRICKS_AUTH_STORAGE. Both sources flow through the same resolver,
// but the PR's user-facing docs promise both work and nothing was asserting
// that for this call site.
func TestCLICredentialsConfigure_HonorsConfigFileSecureMode(t *testing.T) {
	writeAuthStorageConfig(t, "secure")

	c := CLICredentials{
		persistentAuthFn: func(_ context.Context, opts ...u2m.PersistentAuthOption) (auth.TokenSource, error) {
			// The presence of the second opt is verified by the sibling
			// test; here we just need Configure to succeed end-to-end when
			// the config file selects secure storage.
			assert.Len(t, opts, 2)
			return auth.TokenSourceFn(func(_ context.Context) (*oauth2.Token, error) {
				return &oauth2.Token{AccessToken: "tok"}, nil
			}), nil
		},
	}

	_, err := c.Configure(t.Context(), &config.Config{Host: "https://x.cloud.databricks.com"})
	require.NoError(t, err)
}

// writeAuthStorageConfigFile writes a .databrickscfg with the given
// auth_storage under [__settings__] and returns its path.
func writeAuthStorageConfigFile(t *testing.T, mode string) string {
	t.Helper()
	configPath := filepath.Join(t.TempDir(), "databrickscfg")
	body := "[__settings__]\nauth_storage = " + mode + "\n"
	require.NoError(t, os.WriteFile(configPath, []byte(body), 0o600))
	return configPath
}

// TestCLICredentialsConfigure_StorageModeFollowsConfigFile covers a config
// whose ConfigFile differs from DATABRICKS_CONFIG_FILE. The storage mode must
// come from the file the profile was loaded from, not from the environment.
// "bogus" is an unknown mode, so reading that file fails Configure.
func TestCLICredentialsConfigure_StorageModeFollowsConfigFile(t *testing.T) {
	tests := []struct {
		name        string
		envMode     string // auth_storage in the file DATABRICKS_CONFIG_FILE names
		configMode  string // auth_storage in the file cfg.ConfigFile names
		wantErrText string
	}{
		{
			name:       "config file mode is used when env names an invalid file",
			envMode:    "bogus",
			configMode: "plaintext",
		},
		{
			name:        "env file mode is not used when config names an invalid file",
			envMode:     "plaintext",
			configMode:  "bogus",
			wantErrText: "auth_storage",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			hermeticAuthStorage(t)
			t.Setenv("DATABRICKS_CONFIG_FILE", writeAuthStorageConfigFile(t, tt.envMode))
			configPath := writeAuthStorageConfigFile(t, tt.configMode)
			ctx := env.WithUserHomeDir(t.Context(), t.TempDir())

			c := CLICredentials{
				persistentAuthFn: func(_ context.Context, _ ...u2m.PersistentAuthOption) (auth.TokenSource, error) {
					return auth.TokenSourceFn(func(_ context.Context) (*oauth2.Token, error) {
						return &oauth2.Token{AccessToken: "tok"}, nil
					}), nil
				},
			}

			_, err := c.Configure(ctx, &config.Config{
				Host:       "https://workspace.test",
				ConfigFile: configPath,
			})
			if tt.wantErrText == "" {
				require.NoError(t, err)
				return
			}
			require.ErrorContains(t, err, tt.wantErrText)
		})
	}
}
