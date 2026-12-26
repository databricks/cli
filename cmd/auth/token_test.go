package auth

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/databricks/cli/libs/auth"
	"github.com/databricks/cli/libs/auth/storage"
	"github.com/databricks/cli/libs/auth/u2m"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/cmdio/cmdiotest"
	"github.com/databricks/cli/libs/databrickscfg/profile"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/termemu"
	"github.com/databricks/databricks-sdk-go/httpclient/fixtures"
	"github.com/stretchr/testify/assert"
	"golang.org/x/oauth2"
)

// upgradeHintStore returns a notFoundHint-wrapped ErrNotFound on
// Lookup, mirroring what storage.notFoundHintCache produces in
// production when ~/.databricks/token-cache.json has entries and the
// resolver picked secure mode by default. Used by TestToken_loadToken
// to verify that auth token surfaces the upgrade-specific hint instead
// of dropping it for the SDK-compat constant string.
type upgradeHintStore struct{}

func (upgradeHintStore) Put(string, storage.Entry) error { return nil }
func (upgradeHintStore) Delete(string) error             { return nil }
func (upgradeHintStore) Lookup(string) (storage.Entry, error) {
	return storage.Entry{}, storage.NewNotFoundHint(
		"stored credentials from older CLI versions are no longer used; run `databricks auth login` to sign in again, or set DATABRICKS_AUTH_STORAGE=plaintext to keep using the file cache",
	)
}

var _ storage.Store = upgradeHintStore{}

type failOnCallTransport struct{}

func (failOnCallTransport) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, errors.New("unexpected HTTP call")
}

var refreshFailureTokenResponse = fixtures.HTTPFixture{
	MatchAny: true,
	Status:   401,
	Response: map[string]string{
		"error":             "invalid_request",
		"error_description": "Refresh token is invalid",
	},
}

var refreshFailureInvalidResponse = fixtures.HTTPFixture{
	MatchAny: true,
	Status:   200,
	Response: "Not json",
}

var refreshFailureOtherError = fixtures.HTTPFixture{
	MatchAny: true,
	Status:   401,
	Response: map[string]string{
		"error":             "other_error",
		"error_description": "Databricks is down",
	},
}

var refreshSuccessTokenResponse = fixtures.HTTPFixture{
	MatchAny: true,
	Status:   200,
	Response: map[string]string{
		"access_token": "new-access-token",
		"token_type":   "Bearer",
		"expires_in":   "3600",
	},
}

type MockApiClient struct{}

// GetAccountOAuthEndpoints implements u2m.OAuthEndpointSupplier.
func (m *MockApiClient) GetAccountOAuthEndpoints(ctx context.Context, accountHost, accountId string) (*u2m.OAuthAuthorizationServer, error) {
	return &u2m.OAuthAuthorizationServer{
		TokenEndpoint:         accountHost + "/token",
		AuthorizationEndpoint: accountHost + "/authorize",
	}, nil
}

// GetWorkspaceOAuthEndpoints implements u2m.OAuthEndpointSupplier.
func (m *MockApiClient) GetWorkspaceOAuthEndpoints(ctx context.Context, workspaceHost string) (*u2m.OAuthAuthorizationServer, error) {
	return &u2m.OAuthAuthorizationServer{
		TokenEndpoint:         workspaceHost + "/token",
		AuthorizationEndpoint: workspaceHost + "/authorize",
	}, nil
}

// GetUnifiedOAuthEndpoints implements u2m.OAuthEndpointSupplier.
func (m *MockApiClient) GetUnifiedOAuthEndpoints(ctx context.Context, host, accountId string) (*u2m.OAuthAuthorizationServer, error) {
	return &u2m.OAuthAuthorizationServer{
		TokenEndpoint:         host + "/token",
		AuthorizationEndpoint: host + "/authorize",
	}, nil
}

// GetEndpointsFromURL implements u2m.OAuthEndpointSupplier.
func (m *MockApiClient) GetEndpointsFromURL(_ context.Context, _ string) (*u2m.OAuthAuthorizationServer, error) {
	return nil, u2m.ErrOAuthNotSupported
}

var _ u2m.OAuthEndpointSupplier = (*MockApiClient)(nil)

func TestToken_loadToken(t *testing.T) {
	profiler := profile.InMemoryProfiler{
		Profiles: profile.Profiles{
			{
				Name:      "expired",
				Host:      "https://accounts.cloud.databricks.com",
				AccountID: "expired",
			},
			{
				Name:      "active",
				Host:      "https://accounts.cloud.databricks.com",
				AccountID: "active",
			},
			{
				Name: "workspace-a",
				Host: "https://workspace-a.cloud.databricks.com",
			},
			{
				Name: "dup1",
				Host: "https://shared.cloud.databricks.com",
			},
			{
				Name: "dup2",
				Host: "https://shared.cloud.databricks.com",
			},
			{
				Name:      "acct-dup1",
				Host:      "https://accounts.cloud.databricks.com",
				AccountID: "same-account",
			},
			{
				Name:      "acct-dup2",
				Host:      "https://accounts.cloud.databricks.com",
				AccountID: "same-account",
			},
			{
				Name: "default.dev",
				Host: "https://dev.cloud.databricks.com",
			},
			{
				Name: "unique-ws",
				Host: "https://unique-ws.cloud.databricks.com",
			},
			{
				Name: "legacy-ws",
				Host: "https://legacy-ws.cloud.databricks.com",
			},
			{
				Name:                 "m2m-profile",
				Host:                 "https://m2m.cloud.databricks.com",
				HasClientCredentials: true,
			},
			{
				Name: "valid-token",
				Host: "https://valid-token.cloud.databricks.com",
			},
			{
				Name:      "custom-client",
				Host:      "https://accounts.cloud.databricks.com",
				AccountID: "custom-client",
				AuthType:  authTypeDatabricksCLI,
				ClientID:  "custom-client-id",
			},
		},
	}
	tokenStore := &inMemoryStore{
		Tokens: map[string]*oauth2.Token{
			"https://accounts.cloud.databricks.com/oidc/accounts/expired": {
				RefreshToken: "expired",
			},
			"https://accounts.cloud.databricks.com/oidc/accounts/active": {
				RefreshToken: "active",
				Expiry:       time.Now().Add(1 * time.Hour), // Hopefully unit tests don't take an hour to run
			},
			"expired": {
				RefreshToken: "expired",
			},
			"active": {
				RefreshToken: "active",
				Expiry:       time.Now().Add(1 * time.Hour),
			},
			"workspace-a": {
				RefreshToken: "workspace-a",
				Expiry:       time.Now().Add(1 * time.Hour),
			},
			"https://workspace-a.cloud.databricks.com": {
				RefreshToken: "workspace-a",
				Expiry:       time.Now().Add(1 * time.Hour),
			},
			"default.dev": {
				RefreshToken: "default.dev",
				Expiry:       time.Now().Add(1 * time.Hour),
			},
			"unique-ws": {
				RefreshToken: "unique-ws",
				Expiry:       time.Now().Add(1 * time.Hour),
			},
			"https://no-profile.cloud.databricks.com": {
				RefreshToken: "no-profile",
				Expiry:       time.Now().Add(1 * time.Hour),
			},
			"https://legacy-ws.cloud.databricks.com": {
				RefreshToken: "legacy-ws",
				Expiry:       time.Now().Add(1 * time.Hour),
			},
			"dup1": {
				RefreshToken: "dup1",
				Expiry:       time.Now().Add(1 * time.Hour),
			},
			"valid-token": {
				AccessToken:  "cached-access-token",
				RefreshToken: "valid-token",
				Expiry:       time.Now().Add(1 * time.Hour),
			},
			"custom-client": {
				RefreshToken: "custom-refresh-token",
			},
		},
		// Profile-keyed entries record the host of their profile, as a login does.
		Hosts: map[string]string{
			"expired":       "https://accounts.cloud.databricks.com/oidc/accounts/expired",
			"active":        "https://accounts.cloud.databricks.com/oidc/accounts/active",
			"workspace-a":   "https://workspace-a.cloud.databricks.com",
			"default.dev":   "https://dev.cloud.databricks.com",
			"unique-ws":     "https://unique-ws.cloud.databricks.com",
			"dup1":          "https://shared.cloud.databricks.com",
			"valid-token":   "https://valid-token.cloud.databricks.com",
			"custom-client": "https://accounts.cloud.databricks.com/oidc/accounts/custom-client",
		},
	}
	validateToken := func(got *oauth2.Token) {
		assert.Equal(t, "new-access-token", got.AccessToken)
		assert.Equal(t, "Bearer", got.TokenType)
	}

	cases := []struct {
		name                string
		setupCtx            func(context.Context) context.Context
		args                loadTokenArgs
		validateToken       func(*oauth2.Token)
		wantErr             string
		wantUnauthenticated bool
	}{
		{
			name: "prints helpful login message on refresh failure when profile is specified",
			args: loadTokenArgs{
				authArguments: &auth.AuthArguments{},
				profileName:   "expired",
				args:          []string{},
				tokenTimeout:  1 * time.Hour,
				profiler:      profiler,
				tokenStore:    tokenStore,
				persistentAuthOpts: []u2m.PersistentAuthOption{
					u2m.WithTokenStore(tokenStore),
					u2m.WithOAuthEndpointSupplier(&MockApiClient{}),
					u2m.WithHttpClient(&http.Client{Transport: fixtures.SliceTransport{refreshFailureTokenResponse}}),
				},
			},
			wantErr: `A new access token could not be retrieved because the refresh token is invalid. To reauthenticate, run the following command:
  $ databricks auth login --profile expired`,
			wantUnauthenticated: true,
		},
		{
			name: "prints helpful login message on refresh failure when host is specified",
			args: loadTokenArgs{
				authArguments: &auth.AuthArguments{
					Host:      "https://accounts.cloud.databricks.com",
					AccountID: "expired",
				},
				profileName:  "",
				args:         []string{},
				tokenTimeout: 1 * time.Hour,
				profiler:     profiler,
				tokenStore:   tokenStore,
				persistentAuthOpts: []u2m.PersistentAuthOption{
					u2m.WithTokenStore(tokenStore),
					u2m.WithOAuthEndpointSupplier(&MockApiClient{}),
					u2m.WithHttpClient(&http.Client{Transport: fixtures.SliceTransport{refreshFailureTokenResponse}}),
				},
			},
			wantErr: `A new access token could not be retrieved because the refresh token is invalid. To reauthenticate, run the following command:
  $ databricks auth login --profile expired`,
			wantUnauthenticated: true,
		},
		{
			name: "prints helpful login message on invalid response",
			args: loadTokenArgs{
				authArguments: &auth.AuthArguments{},
				profileName:   "active",
				args:          []string{},
				tokenTimeout:  1 * time.Hour,
				profiler:      profiler,
				tokenStore:    tokenStore,
				persistentAuthOpts: []u2m.PersistentAuthOption{
					u2m.WithTokenStore(tokenStore),
					u2m.WithOAuthEndpointSupplier(&MockApiClient{}),
					u2m.WithHttpClient(&http.Client{Transport: fixtures.SliceTransport{refreshFailureInvalidResponse}}),
				},
			},
			wantErr: "token refresh: oauth2: cannot parse json: invalid character 'N' looking for beginning of value. Try logging in again with " +
				"`databricks auth login --profile active` before retrying. If this fails, please report this issue to the Databricks CLI maintainers at https://github.com/databricks/cli/issues/new",
		},
		{
			name: "prints helpful login message on other error response",
			args: loadTokenArgs{
				authArguments: &auth.AuthArguments{},
				profileName:   "active",
				args:          []string{},
				tokenTimeout:  1 * time.Hour,
				profiler:      profiler,
				tokenStore:    tokenStore,
				persistentAuthOpts: []u2m.PersistentAuthOption{
					u2m.WithTokenStore(tokenStore),
					u2m.WithOAuthEndpointSupplier(&MockApiClient{}),
					u2m.WithHttpClient(&http.Client{Transport: fixtures.SliceTransport{refreshFailureOtherError}}),
				},
			},
			wantErr: "token refresh: Databricks is down (error code: other_error). Try logging in again with " +
				"`databricks auth login --profile active` before retrying. If this fails, please report this issue to the Databricks CLI maintainers at https://github.com/databricks/cli/issues/new",
		},
		{
			name: "succeeds with profile",
			args: loadTokenArgs{
				authArguments: &auth.AuthArguments{},
				profileName:   "active",
				args:          []string{},
				tokenTimeout:  1 * time.Hour,
				profiler:      profiler,
				tokenStore:    tokenStore,
				persistentAuthOpts: []u2m.PersistentAuthOption{
					u2m.WithTokenStore(tokenStore),
					u2m.WithOAuthEndpointSupplier(&MockApiClient{}),
					u2m.WithHttpClient(&http.Client{Transport: fixtures.SliceTransport{refreshSuccessTokenResponse}}),
				},
			},
			validateToken: validateToken,
		},
		{
			name: "profile client ID is used for refresh",
			args: loadTokenArgs{
				authArguments: &auth.AuthArguments{},
				profileName:   "custom-client",
				args:          []string{},
				tokenTimeout:  time.Hour,
				profiler:      profiler,
				tokenStore:    tokenStore,
				persistentAuthOpts: []u2m.PersistentAuthOption{
					u2m.WithTokenStore(tokenStore),
					u2m.WithOAuthEndpointSupplier(&MockApiClient{}),
					u2m.WithHttpClient(&http.Client{Transport: fixtures.SliceTransport{{
						MatchAny: true,
						ExpectedRequest: url.Values{
							"client_id":     {"custom-client-id"},
							"grant_type":    {"refresh_token"},
							"refresh_token": {"custom-refresh-token"},
						},
						Response: map[string]string{
							"access_token": "new-access-token",
							"token_type":   "Bearer",
							"expires_in":   "3600",
						},
					}}}),
				},
			},
			validateToken: validateToken,
		},
		{
			name: "succeeds with host",
			args: loadTokenArgs{
				authArguments: &auth.AuthArguments{Host: "https://accounts.cloud.databricks.com", AccountID: "active"},
				profileName:   "",
				args:          []string{},
				tokenTimeout:  1 * time.Hour,
				profiler:      profiler,
				tokenStore:    tokenStore,
				persistentAuthOpts: []u2m.PersistentAuthOption{
					u2m.WithTokenStore(tokenStore),
					u2m.WithOAuthEndpointSupplier(&MockApiClient{}),
					u2m.WithHttpClient(&http.Client{Transport: fixtures.SliceTransport{refreshSuccessTokenResponse}}),
				},
			},
			validateToken: validateToken,
		},
		{
			name: "host with trailing slash is stripped",
			args: loadTokenArgs{
				authArguments: &auth.AuthArguments{Host: "https://accounts.cloud.databricks.com/", AccountID: "active"},
				profileName:   "",
				args:          []string{},
				tokenTimeout:  1 * time.Hour,
				profiler:      profiler,
				tokenStore:    tokenStore,
				persistentAuthOpts: []u2m.PersistentAuthOption{
					u2m.WithTokenStore(tokenStore),
					u2m.WithOAuthEndpointSupplier(&MockApiClient{}),
					u2m.WithHttpClient(&http.Client{Transport: fixtures.SliceTransport{refreshSuccessTokenResponse}}),
				},
			},
			validateToken: validateToken,
		},
		{
			name: "positional arg resolved as profile name",
			args: loadTokenArgs{
				authArguments: &auth.AuthArguments{},
				profileName:   "",
				args:          []string{"workspace-a"},
				tokenTimeout:  1 * time.Hour,
				profiler:      profiler,
				tokenStore:    tokenStore,
				persistentAuthOpts: []u2m.PersistentAuthOption{
					u2m.WithTokenStore(tokenStore),
					u2m.WithOAuthEndpointSupplier(&MockApiClient{}),
					u2m.WithHttpClient(&http.Client{Transport: fixtures.SliceTransport{refreshSuccessTokenResponse}}),
				},
			},
			validateToken: validateToken,
		},
		{
			name: "positional arg with dot treated as host when no profile matches",
			args: loadTokenArgs{
				authArguments: &auth.AuthArguments{},
				profileName:   "",
				args:          []string{"workspace-a.cloud.databricks.com"},
				tokenTimeout:  1 * time.Hour,
				profiler:      profiler,
				tokenStore:    tokenStore,
				persistentAuthOpts: []u2m.PersistentAuthOption{
					u2m.WithTokenStore(tokenStore),
					u2m.WithOAuthEndpointSupplier(&MockApiClient{}),
					u2m.WithHttpClient(&http.Client{Transport: fixtures.SliceTransport{refreshSuccessTokenResponse}}),
				},
			},
			validateToken: validateToken,
		},
		{
			name: "dotted profile name resolved as profile not host",
			args: loadTokenArgs{
				authArguments: &auth.AuthArguments{},
				profileName:   "",
				args:          []string{"default.dev"},
				tokenTimeout:  1 * time.Hour,
				profiler:      profiler,
				tokenStore:    tokenStore,
				persistentAuthOpts: []u2m.PersistentAuthOption{
					u2m.WithTokenStore(tokenStore),
					u2m.WithOAuthEndpointSupplier(&MockApiClient{}),
					u2m.WithHttpClient(&http.Client{Transport: fixtures.SliceTransport{refreshSuccessTokenResponse}}),
				},
			},
			validateToken: validateToken,
		},
		{
			name: "positional arg not a profile falls through to host",
			args: loadTokenArgs{
				authArguments: &auth.AuthArguments{},
				profileName:   "",
				args:          []string{"nonexistent.cloud.databricks.com"},
				tokenTimeout:  1 * time.Hour,
				profiler:      profiler,
				tokenStore:    tokenStore,
				persistentAuthOpts: []u2m.PersistentAuthOption{
					u2m.WithTokenStore(tokenStore),
					u2m.WithOAuthEndpointSupplier(&MockApiClient{}),
				},
			},
			wantErr: "cache: databricks OAuth is not configured for this host. " +
				"Try logging in again with `databricks auth login --host https://nonexistent.cloud.databricks.com` before retrying. " +
				"If this fails, please report this issue to the Databricks CLI maintainers at https://github.com/databricks/cli/issues/new",
			wantUnauthenticated: true,
		},
		{
			// Regression test: when notFoundHintCache wraps ErrNotFound
			// with the upgrade copy (post-upgrade default-secure user
			// with a populated token-cache.json), `auth token` must
			// surface that hint instead of dropping it for the SDK-compat
			// constant string. The combined message keeps the
			// "OAuth is not configured for this host" substring older
			// SDK versions look for and skips the generic "Try logging
			// in again ... If this fails, please report this issue"
			// trailer, which would mislead users into reporting expected
			// post-upgrade behavior.
			name: "ErrNotFound carrying upgrade hint surfaces it",
			args: loadTokenArgs{
				authArguments: &auth.AuthArguments{},
				profileName:   "",
				args:          []string{"nonexistent.cloud.databricks.com"},
				tokenTimeout:  1 * time.Hour,
				profiler:      profiler,
				tokenStore:    upgradeHintStore{},
				persistentAuthOpts: []u2m.PersistentAuthOption{
					u2m.WithTokenStore(upgradeHintStore{}),
					u2m.WithOAuthEndpointSupplier(&MockApiClient{}),
				},
			},
			wantErr: "cache: databricks OAuth is not configured for this host. " +
				"stored credentials from older CLI versions are no longer used; " +
				"run `databricks auth login` to sign in again, " +
				"or set DATABRICKS_AUTH_STORAGE=plaintext to keep using the file cache",
			wantUnauthenticated: true,
		},
		{
			name: "errors with clear message for non-host non-profile positional arg",
			args: loadTokenArgs{
				authArguments: &auth.AuthArguments{},
				profileName:   "",
				args:          []string{"e2-logfood"},
				tokenTimeout:  1 * time.Hour,
				profiler:      profiler,
			},
			wantErr: `no matching profile found: "e2-logfood"`,
		},
		{
			name: "scheme-less account host ambiguity detected correctly",
			args: loadTokenArgs{
				authArguments: &auth.AuthArguments{
					Host:      "accounts.cloud.databricks.com",
					AccountID: "same-account",
				},
				profileName:  "",
				args:         []string{},
				tokenTimeout: 1 * time.Hour,
				profiler:     profiler,
				tokenStore:   tokenStore,
				persistentAuthOpts: []u2m.PersistentAuthOption{
					u2m.WithTokenStore(tokenStore),
					u2m.WithOAuthEndpointSupplier(&MockApiClient{}),
				},
			},
			wantErr: "acct-dup1 and acct-dup2 match accounts.cloud.databricks.com in <in memory>. Use --profile to specify which profile to use",
		},
		{
			name: "workspace host ambiguity — multiple profiles, non-interactive",
			args: loadTokenArgs{
				authArguments: &auth.AuthArguments{
					Host: "https://shared.cloud.databricks.com",
				},
				profileName:  "",
				args:         []string{},
				tokenTimeout: 1 * time.Hour,
				profiler:     profiler,
				tokenStore:   tokenStore,
				persistentAuthOpts: []u2m.PersistentAuthOption{
					u2m.WithTokenStore(tokenStore),
					u2m.WithOAuthEndpointSupplier(&MockApiClient{}),
				},
			},
			wantErr: "dup1 and dup2 match https://shared.cloud.databricks.com in <in memory>. Use --profile to specify which profile to use",
		},
		{
			name: "account host — same host, different account IDs — no ambiguity",
			args: loadTokenArgs{
				authArguments: &auth.AuthArguments{
					Host:      "https://accounts.cloud.databricks.com",
					AccountID: "active",
				},
				profileName:  "",
				args:         []string{},
				tokenTimeout: 1 * time.Hour,
				profiler:     profiler,
				tokenStore:   tokenStore,
				persistentAuthOpts: []u2m.PersistentAuthOption{
					u2m.WithTokenStore(tokenStore),
					u2m.WithOAuthEndpointSupplier(&MockApiClient{}),
					u2m.WithHttpClient(&http.Client{Transport: fixtures.SliceTransport{refreshSuccessTokenResponse}}),
				},
			},
			validateToken: validateToken,
		},
		{
			name: "account host — same host AND same account ID — ambiguity",
			args: loadTokenArgs{
				authArguments: &auth.AuthArguments{
					Host:      "https://accounts.cloud.databricks.com",
					AccountID: "same-account",
				},
				profileName:  "",
				args:         []string{},
				tokenTimeout: 1 * time.Hour,
				profiler:     profiler,
				tokenStore:   tokenStore,
				persistentAuthOpts: []u2m.PersistentAuthOption{
					u2m.WithTokenStore(tokenStore),
					u2m.WithOAuthEndpointSupplier(&MockApiClient{}),
				},
			},
			wantErr: "acct-dup1 and acct-dup2 match https://accounts.cloud.databricks.com in <in memory>. Use --profile to specify which profile to use",
		},
		{
			name: "host with one matching profile resolves to profile key",
			args: loadTokenArgs{
				authArguments: &auth.AuthArguments{
					Host: "https://unique-ws.cloud.databricks.com",
				},
				profileName:  "",
				args:         []string{},
				tokenTimeout: 1 * time.Hour,
				profiler:     profiler,
				tokenStore:   tokenStore,
				persistentAuthOpts: []u2m.PersistentAuthOption{
					u2m.WithTokenStore(tokenStore),
					u2m.WithOAuthEndpointSupplier(&MockApiClient{}),
					u2m.WithHttpClient(&http.Client{Transport: fixtures.SliceTransport{refreshSuccessTokenResponse}}),
				},
			},
			validateToken: validateToken,
		},
		{
			name: "host with no matching profile uses host key",
			args: loadTokenArgs{
				authArguments: &auth.AuthArguments{
					Host: "https://no-profile.cloud.databricks.com",
				},
				profileName:  "",
				args:         []string{},
				tokenTimeout: 1 * time.Hour,
				profiler:     profiler,
				tokenStore:   tokenStore,
				persistentAuthOpts: []u2m.PersistentAuthOption{
					u2m.WithTokenStore(tokenStore),
					u2m.WithOAuthEndpointSupplier(&MockApiClient{}),
					u2m.WithHttpClient(&http.Client{Transport: fixtures.SliceTransport{refreshSuccessTokenResponse}}),
				},
			},
			validateToken: validateToken,
		},
		{
			name: "profile flag + positional non-host arg still errors",
			args: loadTokenArgs{
				authArguments: &auth.AuthArguments{},
				profileName:   "active",
				args:          []string{"workspace-a"},
				tokenTimeout:  1 * time.Hour,
				profiler:      profiler,
				tokenStore:    tokenStore,
				persistentAuthOpts: []u2m.PersistentAuthOption{
					u2m.WithTokenStore(tokenStore),
					u2m.WithOAuthEndpointSupplier(&MockApiClient{}),
				},
			},
			wantErr: `argument "workspace-a" cannot be combined with --host or --profile. Use the --host and --profile flags instead`,
		},
		{
			name: "no args, profiles exist, non-interactive — error with profile hint",
			args: loadTokenArgs{
				authArguments:      &auth.AuthArguments{},
				profileName:        "",
				args:               []string{},
				tokenTimeout:       1 * time.Hour,
				profiler:           profiler,
				tokenStore:         tokenStore,
				persistentAuthOpts: nil,
			},
			wantErr: "no profile specified. Use --profile <name> to specify which profile to use",
		},
		{
			name: "no args, no profiles, non-interactive — error with login hint",
			args: loadTokenArgs{
				authArguments:      &auth.AuthArguments{},
				profileName:        "",
				args:               []string{},
				tokenTimeout:       1 * time.Hour,
				profiler:           profile.InMemoryProfiler{},
				tokenStore:         tokenStore,
				persistentAuthOpts: nil,
			},
			wantErr: "no profiles configured. Run 'databricks auth login' to create a profile",
		},
		{
			name: "no args, no config file, non-interactive — error with login hint",
			args: loadTokenArgs{
				authArguments:      &auth.AuthArguments{},
				profileName:        "",
				args:               []string{},
				tokenTimeout:       1 * time.Hour,
				profiler:           errProfiler{err: profile.ErrNoConfiguration},
				tokenStore:         tokenStore,
				persistentAuthOpts: nil,
			},
			wantErr: "no profiles configured. Run 'databricks auth login' to create a profile",
		},
		{
			name: "M2M profile returns clear error",
			args: loadTokenArgs{
				authArguments: &auth.AuthArguments{},
				profileName:   "m2m-profile",
				args:          []string{},
				tokenTimeout:  1 * time.Hour,
				profiler:      profiler,
			},
			wantErr: `profile "m2m-profile" uses M2M authentication (client_id/client_secret). ` +
				"`databricks auth token` only supports U2M (user-to-machine) authentication tokens. " +
				"To authenticate as a service principal, use the Databricks SDK directly",
		},
		{
			name: "M2M profile detected via positional arg",
			args: loadTokenArgs{
				authArguments: &auth.AuthArguments{},
				profileName:   "",
				args:          []string{"m2m-profile"},
				tokenTimeout:  1 * time.Hour,
				profiler:      profiler,
			},
			wantErr: `profile "m2m-profile" uses M2M authentication (client_id/client_secret). ` +
				"`databricks auth token` only supports U2M (user-to-machine) authentication tokens. " +
				"To authenticate as a service principal, use the Databricks SDK directly",
		},
		{
			name: "M2M profile detected via host resolution",
			args: loadTokenArgs{
				authArguments: &auth.AuthArguments{
					Host: "https://m2m.cloud.databricks.com",
				},
				profileName:  "",
				args:         []string{},
				tokenTimeout: 1 * time.Hour,
				profiler:     profiler,
			},
			wantErr: `profile "m2m-profile" uses M2M authentication (client_id/client_secret). ` +
				"`databricks auth token` only supports U2M (user-to-machine) authentication tokens. " +
				"To authenticate as a service principal, use the Databricks SDK directly",
		},
		{
			name: "no args, DATABRICKS_HOST env resolves",
			setupCtx: func(ctx context.Context) context.Context {
				ctx = env.Set(ctx, "DATABRICKS_HOST", "https://workspace-a.cloud.databricks.com")
				return ctx
			},
			args: loadTokenArgs{
				authArguments: &auth.AuthArguments{},
				profileName:   "",
				args:          []string{},
				tokenTimeout:  1 * time.Hour,
				profiler:      profiler,
				tokenStore:    tokenStore,
				persistentAuthOpts: []u2m.PersistentAuthOption{
					u2m.WithTokenStore(tokenStore),
					u2m.WithOAuthEndpointSupplier(&MockApiClient{}),
					u2m.WithHttpClient(&http.Client{Transport: fixtures.SliceTransport{refreshSuccessTokenResponse}}),
				},
			},
			validateToken: validateToken,
		},
		{
			name: "no args, DATABRICKS_HOST env with trailing slash resolves",
			setupCtx: func(ctx context.Context) context.Context {
				ctx = env.Set(ctx, "DATABRICKS_HOST", "https://workspace-a.cloud.databricks.com/")
				return ctx
			},
			args: loadTokenArgs{
				authArguments: &auth.AuthArguments{},
				profileName:   "",
				args:          []string{},
				tokenTimeout:  1 * time.Hour,
				profiler:      profiler,
				tokenStore:    tokenStore,
				persistentAuthOpts: []u2m.PersistentAuthOption{
					u2m.WithTokenStore(tokenStore),
					u2m.WithOAuthEndpointSupplier(&MockApiClient{}),
					u2m.WithHttpClient(&http.Client{Transport: fixtures.SliceTransport{refreshSuccessTokenResponse}}),
				},
			},
			validateToken: validateToken,
		},
		{
			name: "no args, DATABRICKS_CONFIG_PROFILE env resolves",
			setupCtx: func(ctx context.Context) context.Context {
				ctx = env.Set(ctx, "DATABRICKS_CONFIG_PROFILE", "active")
				return ctx
			},
			args: loadTokenArgs{
				authArguments: &auth.AuthArguments{},
				profileName:   "",
				args:          []string{},
				tokenTimeout:  1 * time.Hour,
				profiler:      profiler,
				tokenStore:    tokenStore,
				persistentAuthOpts: []u2m.PersistentAuthOption{
					u2m.WithTokenStore(tokenStore),
					u2m.WithOAuthEndpointSupplier(&MockApiClient{}),
					u2m.WithHttpClient(&http.Client{Transport: fixtures.SliceTransport{refreshSuccessTokenResponse}}),
				},
			},
			validateToken: validateToken,
		},
		{
			name: "no args, DATABRICKS_CONFIG_PROFILE env takes precedence over DATABRICKS_HOST",
			setupCtx: func(ctx context.Context) context.Context {
				ctx = env.Set(ctx, "DATABRICKS_HOST", "https://workspace-a.cloud.databricks.com")
				ctx = env.Set(ctx, "DATABRICKS_CONFIG_PROFILE", "expired")
				return ctx
			},
			args: loadTokenArgs{
				authArguments: &auth.AuthArguments{},
				profileName:   "",
				args:          []string{},
				tokenTimeout:  1 * time.Hour,
				profiler:      profiler,
				tokenStore:    tokenStore,
				persistentAuthOpts: []u2m.PersistentAuthOption{
					u2m.WithTokenStore(tokenStore),
					u2m.WithOAuthEndpointSupplier(&MockApiClient{}),
					u2m.WithHttpClient(&http.Client{Transport: fixtures.SliceTransport{refreshSuccessTokenResponse}}),
				},
			},
			validateToken: validateToken,
		},
		{
			name: "DATABRICKS_CONFIG_PROFILE with positional typo runs resolver first",
			setupCtx: func(ctx context.Context) context.Context {
				return env.Set(ctx, "DATABRICKS_CONFIG_PROFILE", "active")
			},
			args: loadTokenArgs{
				authArguments: &auth.AuthArguments{},
				profileName:   "",
				args:          []string{"e2-logfood"},
				tokenTimeout:  1 * time.Hour,
				profiler:      profiler,
			},
			wantErr: `no matching profile found: "e2-logfood"`,
		},
		{
			name: "host flag with profile env var disambiguates multi-profile",
			setupCtx: func(ctx context.Context) context.Context {
				return env.Set(ctx, "DATABRICKS_CONFIG_PROFILE", "dup1")
			},
			args: loadTokenArgs{
				authArguments: &auth.AuthArguments{
					Host: "https://shared.cloud.databricks.com",
				},
				profileName:  "",
				args:         []string{},
				tokenTimeout: 1 * time.Hour,
				profiler:     profiler,
				tokenStore:   tokenStore,
				persistentAuthOpts: []u2m.PersistentAuthOption{
					u2m.WithTokenStore(tokenStore),
					u2m.WithOAuthEndpointSupplier(&MockApiClient{}),
					u2m.WithHttpClient(&http.Client{Transport: fixtures.SliceTransport{refreshSuccessTokenResponse}}),
				},
			},
			validateToken: validateToken,
		},
		{
			name: "default path reuses valid cached token without refresh",
			args: loadTokenArgs{
				authArguments: &auth.AuthArguments{},
				profileName:   "valid-token",
				args:          []string{},
				tokenTimeout:  1 * time.Hour,
				profiler:      profiler,
				tokenStore:    tokenStore,
				persistentAuthOpts: []u2m.PersistentAuthOption{
					u2m.WithTokenStore(tokenStore),
					u2m.WithOAuthEndpointSupplier(&MockApiClient{}),
					u2m.WithHttpClient(&http.Client{Transport: failOnCallTransport{}}),
				},
			},
			validateToken: func(got *oauth2.Token) {
				assert.Equal(t, "cached-access-token", got.AccessToken)
			},
		},
		{
			name: "force refresh refreshes valid cached token",
			args: loadTokenArgs{
				authArguments: &auth.AuthArguments{},
				profileName:   "valid-token",
				args:          []string{},
				tokenTimeout:  1 * time.Hour,
				forceRefresh:  true,
				profiler:      profiler,
				tokenStore:    tokenStore,
				persistentAuthOpts: []u2m.PersistentAuthOption{
					u2m.WithTokenStore(tokenStore),
					u2m.WithOAuthEndpointSupplier(&MockApiClient{}),
					u2m.WithHttpClient(&http.Client{Transport: fixtures.SliceTransport{refreshSuccessTokenResponse}}),
				},
			},
			validateToken: validateToken,
		},
		{
			name: "force refresh preserves error handling on refresh failure",
			args: loadTokenArgs{
				authArguments: &auth.AuthArguments{},
				profileName:   "valid-token",
				args:          []string{},
				tokenTimeout:  1 * time.Hour,
				forceRefresh:  true,
				profiler:      profiler,
				tokenStore:    tokenStore,
				persistentAuthOpts: []u2m.PersistentAuthOption{
					u2m.WithTokenStore(tokenStore),
					u2m.WithOAuthEndpointSupplier(&MockApiClient{}),
					u2m.WithHttpClient(&http.Client{Transport: fixtures.SliceTransport{refreshFailureTokenResponse}}),
				},
			},
			wantErr: `A new access token could not be retrieved because the refresh token is invalid. To reauthenticate, run the following command:
  $ databricks auth login --profile valid-token`,
			wantUnauthenticated: true,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ctx := cmdio.MockDiscard(t.Context())
			if c.setupCtx != nil {
				ctx = c.setupCtx(ctx)
			}
			got, err := loadToken(ctx, c.args)
			if c.wantErr != "" {
				assert.Equal(t, c.wantErr, err.Error())
				assert.Equal(t, c.wantUnauthenticated, u2m.NeedsLogin(err))
			} else {
				assert.NoError(t, err)
				c.validateToken(got)
			}
		})
	}
}

// errProfiler is a Profiler that always returns the configured error.
type errProfiler struct {
	err error
}

func (e errProfiler) LoadProfiles(context.Context, profile.ProfileMatchFunction) (profile.Profiles, error) {
	return nil, e.err
}

func (e errProfiler) GetPath(context.Context) (string, error) {
	return "<error>", nil
}

func TestWriteTokenOutput(t *testing.T) {
	token := &oauth2.Token{
		AccessToken: "my-access-token",
		TokenType:   "Bearer",
	}

	t.Run("json mode", func(t *testing.T) {
		var buf bytes.Buffer
		err := writeTokenOutput(&buf, token, false)
		assert.NoError(t, err)

		raw, err := json.MarshalIndent(token, "", "  ")
		assert.NoError(t, err)
		assert.Equal(t, string(raw), buf.String())
	})

	t.Run("text mode", func(t *testing.T) {
		var buf bytes.Buffer
		err := writeTokenOutput(&buf, token, true)
		assert.NoError(t, err)
		assert.Equal(t, "my-access-token\n", buf.String())
	})
}

func TestWriteTokenErrorOutput(t *testing.T) {
	var buf bytes.Buffer
	err := writeTokenErrorOutput(&buf, errors.New("refresh token is invalid"))
	assert.NoError(t, err)

	var got tokenErrorOutput
	assert.NoError(t, json.Unmarshal(buf.Bytes(), &got))
	assert.Equal(t, unauthenticatedErrorCode, got.ErrorCode)
	assert.Equal(t, "refresh token is invalid", got.Message)
}

func TestResolveNoArgsTokenCreateNewProfileRejectsTakenName(t *testing.T) {
	// See TestLoginDeviceCodePickerEmptyHost.
	if runtime.GOOS == "windows" {
		t.Skip("bubbletea cannot cancel reads on non-console input on Windows")
	}
	// Either one would resolve the profile before the picker is shown.
	t.Setenv("DATABRICKS_HOST", "")
	t.Setenv("DATABRICKS_CONFIG_PROFILE", "")
	t.Setenv("DATABRICKS_CONFIG_FILE", writeTempConfig(t, `[prod]
host = https://prod.cloud.databricks.test

[hostless]
cluster_id = abc
`))
	tm := cmdiotest.StartOnPipeterm(t, func(ctx context.Context) (string, error) {
		name, _, err := resolveNoArgsToken(ctx, profile.DefaultProfiler, &auth.AuthArguments{}, func(context.Context) (storage.Store, storage.StorageMode, error) {
			return nil, storage.StorageModePlaintext, nil
		}, defaultTimeout)
		return name, err
	})
	tm.WaitForScreen(profilePickerCreateNewLabel)
	tm.Type(termemu.KeyDown + termemu.KeyEnter)
	tm.WaitForScreen("Databricks profile name [DEFAULT]")
	tm.Type("prod" + termemu.KeyEnter)
	tm.WaitForScreen(">> profile prod already exists")
	tm.Type(strings.Repeat(termemu.KeyBackspace, len("prod")) + "hostless" + termemu.KeyEnter)
	tm.WaitForScreen(">> profile hostless already exists")
	tm.Type(termemu.KeyCtrlC)
	_, err := tm.Result()
	assert.EqualError(t, err, "^C")
}

func TestLoadTokenCreateNewProfileAppliesTimeout(t *testing.T) {
	// See TestLoginDeviceCodePickerEmptyHost.
	if runtime.GOOS == "windows" {
		t.Skip("bubbletea cannot cancel reads on non-console input on Windows")
	}
	// Either one would resolve the profile before the picker is shown.
	t.Setenv("DATABRICKS_HOST", "")
	t.Setenv("DATABRICKS_CONFIG_PROFILE", "")
	t.Setenv("DATABRICKS_CONFIG_FILE", writeTempConfig(t, `[prod]
host = https://prod.cloud.databricks.test
`))
	t.Setenv("BROWSER", "none")

	// Host discovery runs before the login timeout starts and has its own 5s
	// limit, so answer it immediately. Every other request blocks until the
	// login's context is done.
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/.well-known/databricks-config" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		<-r.Context().Done()
	}))
	t.Cleanup(server.Close)

	tm := cmdiotest.StartOnPipeterm(t, func(ctx context.Context) (*oauth2.Token, error) {
		return loadToken(ctx, loadTokenArgs{
			authArguments: &auth.AuthArguments{},
			tokenTimeout:  100 * time.Millisecond,
			profiler:      profile.DefaultProfiler,
			tokenStore:    storage.NewMemoryStore(),
			mode:          storage.StorageModePlaintext,
		})
	})
	tm.WaitForScreen(profilePickerCreateNewLabel)
	tm.Type(termemu.KeyDown + termemu.KeyEnter)
	tm.WaitForScreen("Databricks profile name [DEFAULT]")
	tm.Type("new" + termemu.KeyEnter)
	tm.WaitForScreen("Databricks host")
	tm.Type(server.URL + termemu.KeyEnter)
	_, err := tm.Result()
	assert.ErrorIs(t, err, context.DeadlineExceeded)
}

// lookupErrStore returns err from every Lookup.
type lookupErrStore struct{ err error }

func (lookupErrStore) Put(string, storage.Entry) error { return nil }
func (lookupErrStore) Delete(string) error             { return nil }
func (s lookupErrStore) Lookup(string) (storage.Entry, error) {
	return storage.Entry{}, s.err
}

func TestHasHostKeyToken(t *testing.T) {
	// DiscoveryURL keeps ToOAuthArgument from fetching host metadata.
	args := auth.AuthArguments{Host: "https://h.test", DiscoveryURL: "https://h.test/oidc"}
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{
			name: "token found",
			want: true,
		},
		{
			name: "not found",
			err:  storage.ErrNotFound,
			want: false,
		},
		{
			name: "read error keeps the host-key lookup",
			err:  errors.New("keyring locked"),
			want: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, hasHostKeyToken(lookupErrStore{err: tc.err}, args))
		})
	}
}

func TestHostProfilesWithoutConflictingIDsPrefersHostSpelling(t *testing.T) {
	cases := []struct {
		name     string
		profiles profile.Profiles
		host     string
		want     []string
	}{
		{
			name: "no IDs, host without port",
			profiles: profile.Profiles{
				{Name: "plain", Host: "https://h.test", AuthType: authTypeDatabricksCLI},
				{Name: "port", Host: "https://h.test:443", AuthType: authTypeDatabricksCLI},
			},
			host: "https://h.test",
			want: []string{"plain"},
		},
		{
			name: "no IDs, host with port",
			profiles: profile.Profiles{
				{Name: "plain", Host: "https://h.test", AuthType: authTypeDatabricksCLI},
				{Name: "port", Host: "https://h.test:443", AuthType: authTypeDatabricksCLI},
			},
			host: "https://h.test:443",
			want: []string{"port"},
		},
		{
			name: "spelling before recorded IDs",
			profiles: profile.Profiles{
				{Name: "plain", Host: "https://h.test", AuthType: authTypeDatabricksCLI},
				{Name: "port", Host: "https://h.test:443", WorkspaceID: "1001", AuthType: authTypeDatabricksCLI},
			},
			host: "https://h.test",
			want: []string{"plain"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			profiler := profile.InMemoryProfiler{Profiles: tc.profiles}
			got, err := hostProfilesWithoutConflictingIDs(t.Context(), profiler, &auth.AuthArguments{Host: tc.host, AccountID: "acc-123", WorkspaceID: "1001"})
			assert.NoError(t, err)
			assert.Equal(t, tc.want, got.Names())
		})
	}
}

func TestIsWorkspaceProfileForReadsHostAsLogin(t *testing.T) {
	cases := []struct {
		host string
		want bool
	}{
		{host: "https://h.test/?o=1001/", want: true},
		{host: "https://h.test/?o=1002/", want: false},
		{host: "https://h.test/?o=ws-1001", want: false},
		{host: "https://h.test/?o=&o=1002", want: false},
		{host: "https://h.test/?x=100%", want: true},
		{host: "10.0.0.5:8443", want: true},
		{host: "10.0.0.5:8443/?o=1001", want: true},
		{host: "10.0.0.5:8443/?o=1002", want: false},
		{host: "https://h.test/?a=&a=acc-2", want: false},
		{host: "https://h.test/#?o=1002", want: true},
	}
	for _, tc := range cases {
		t.Run(tc.host, func(t *testing.T) {
			p := profile.Profile{Name: "p", Host: tc.host, AuthType: authTypeDatabricksCLI}
			assert.Equal(t, tc.want, isWorkspaceProfileFor(p, &auth.AuthArguments{AccountID: "acc-123", WorkspaceID: "1001"}))
		})
	}
}
