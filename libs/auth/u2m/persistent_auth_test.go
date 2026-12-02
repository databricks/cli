package u2m

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/databricks/cli/libs/auth/storage"
	"github.com/databricks/databricks-sdk-go/httpclient"
	"github.com/databricks/databricks-sdk-go/httpclient/fixtures"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/oauth2"
)

type tokenStoreMock struct {
	store  func(key string, t *oauth2.Token) error
	lookup func(key string) (*oauth2.Token, error)
}

func (m *tokenStoreMock) Put(key string, e storage.Entry) error {
	return m.store(key, e.Token)
}

func (m *tokenStoreMock) Lookup(key string) (storage.Entry, error) {
	t, err := m.lookup(key)
	return storage.Entry{Token: t}, err
}

func (m *tokenStoreMock) Delete(string) error { return nil }

func TestToken(t *testing.T) {
	cache := &tokenStoreMock{
		lookup: func(key string) (*oauth2.Token, error) {
			if key != "https://abc/oidc/accounts/xyz" {
				t.Fatalf("lookup(): want key 'https://abc/oidc/accounts/xyz', got %s", key)
			}
			return &oauth2.Token{
				AccessToken: "bcd",
				Expiry:      time.Now().Add(1 * time.Hour),
			}, nil
		},
	}
	arg, err := NewBasicAccountOAuthArgument("https://abc", "xyz")
	if err != nil {
		t.Fatalf("NewBasicAccountOAuthArgument(): want no error, got %v", err)
	}
	p, err := NewPersistentAuth(t.Context(), WithTokenStore(cache), WithOAuthArgument(arg))
	if err != nil {
		t.Fatalf("NewPersistentAuth(): want no error, got %v", err)
	}
	defer p.Close()

	tok, err := p.Token()
	if err != nil {
		t.Fatalf("p.Token(): want no error, got %v", err)
	}
	if tok.AccessToken != "bcd" {
		t.Errorf("p.Token(): want access token 'bcd', got %s", tok.AccessToken)
	}
	if tok.RefreshToken != "" {
		t.Errorf("p.Token(): want refresh token '', got %s", tok.RefreshToken)
	}
}

func TestToken_EntryWithoutToken(t *testing.T) {
	cache := &tokenStoreMock{
		lookup: func(key string) (*oauth2.Token, error) {
			return nil, nil
		},
	}
	arg, err := NewBasicAccountOAuthArgument("https://abc", "xyz")
	if err != nil {
		t.Fatalf("NewBasicAccountOAuthArgument(): want no error, got %v", err)
	}
	p, err := NewPersistentAuth(t.Context(), WithTokenStore(cache), WithOAuthArgument(arg))
	if err != nil {
		t.Fatalf("NewPersistentAuth(): want no error, got %v", err)
	}
	defer p.Close()

	for name, get := range map[string]func() (*oauth2.Token, error){
		"Token":             p.Token,
		"ForceRefreshToken": p.ForceRefreshToken,
	} {
		if _, err := get(); !errors.Is(err, storage.ErrNotFound) {
			t.Errorf("p.%s(): want storage.ErrNotFound, got %v", name, err)
		}
	}
}

func TestToken_WithProfile(t *testing.T) {
	profileKey := "my-profile"
	cache := &tokenStoreMock{
		lookup: func(key string) (*oauth2.Token, error) {
			if key != profileKey {
				t.Fatalf("lookup(): want key %q, got %q", profileKey, key)
			}
			return &oauth2.Token{
				AccessToken: "profile-token",
				Expiry:      time.Now().Add(1 * time.Hour),
			}, nil
		},
	}
	arg, err := NewProfileAccountOAuthArgument("https://accounts.cloud.databricks.test", "xyz", profileKey)
	if err != nil {
		t.Fatalf("NewProfileAccountOAuthArgument(): want no error, got %v", err)
	}
	p, err := NewPersistentAuth(t.Context(), WithTokenStore(cache), WithOAuthArgument(arg))
	if err != nil {
		t.Fatalf("NewPersistentAuth(): want no error, got %v", err)
	}
	defer p.Close()

	tok, err := p.Token()
	if err != nil {
		t.Fatalf("p.Token(): want no error, got %v", err)
	}
	if tok.AccessToken != "profile-token" {
		t.Errorf("p.Token(): want access token 'profile-token', got %s", tok.AccessToken)
	}
}

type MockOAuthEndpointSupplier struct{}

func (m MockOAuthEndpointSupplier) GetAccountOAuthEndpoints(ctx context.Context, accountHost, accountId string) (*OAuthAuthorizationServer, error) {
	return &OAuthAuthorizationServer{
		AuthorizationEndpoint: fmt.Sprintf("%s/oidc/accounts/%s/v1/authorize", accountHost, accountId),
		TokenEndpoint:         fmt.Sprintf("%s/oidc/accounts/%s/v1/token", accountHost, accountId),
	}, nil
}

func (m MockOAuthEndpointSupplier) GetWorkspaceOAuthEndpoints(ctx context.Context, workspaceHost string) (*OAuthAuthorizationServer, error) {
	return &OAuthAuthorizationServer{
		AuthorizationEndpoint: workspaceHost + "/oidc/v1/authorize",
		TokenEndpoint:         workspaceHost + "/oidc/v1/token",
	}, nil
}

func (m MockOAuthEndpointSupplier) GetUnifiedOAuthEndpoints(ctx context.Context, host, accountId string) (*OAuthAuthorizationServer, error) {
	return &OAuthAuthorizationServer{
		AuthorizationEndpoint: fmt.Sprintf("%s/oidc/accounts/%s/v1/authorize", host, accountId),
		TokenEndpoint:         fmt.Sprintf("%s/oidc/accounts/%s/v1/token", host, accountId),
	}, nil
}

func (m MockOAuthEndpointSupplier) GetEndpointsFromURL(_ context.Context, _ string) (*OAuthAuthorizationServer, error) {
	return nil, ErrOAuthNotSupported
}

func TestPersistentAuthClientID(t *testing.T) {
	tests := []struct {
		name string
		opts []PersistentAuthOption
		want string
	}{
		{
			name: "default",
			want: appClientID,
		},
		{
			name: "custom",
			opts: []PersistentAuthOption{WithClientID("custom-client-id")},
			want: "custom-client-id",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			arg, err := NewBasicWorkspaceOAuthArgument("https://workspace.test")
			if err != nil {
				t.Fatalf("NewBasicWorkspaceOAuthArgument(): %v", err)
			}
			opts := append([]PersistentAuthOption{
				WithOAuthArgument(arg),
				WithOAuthEndpointSupplier(MockOAuthEndpointSupplier{}),
			}, tt.opts...)
			p, err := NewPersistentAuth(t.Context(), opts...)
			if err != nil {
				t.Fatalf("NewPersistentAuth(): %v", err)
			}
			cfg, err := p.oauth2Config(t.Context())
			if err != nil {
				t.Fatalf("oauth2Config(): %v", err)
			}
			if cfg.ClientID != tt.want {
				t.Errorf("client ID = %q, want %q", cfg.ClientID, tt.want)
			}
		})
	}
}

func TestPersistentAuthResources(t *testing.T) {
	tests := []struct {
		name string
		opts []PersistentAuthOption
		want []string
	}{
		{
			name: "none",
			want: nil,
		},
		{
			name: "single",
			opts: []PersistentAuthOption{WithResources([]string{"https://workspace.test/ai-gateway/mcp-services/system.ai.github"})},
			want: []string{"https://workspace.test/ai-gateway/mcp-services/system.ai.github"},
		},
		{
			name: "multiple",
			opts: []PersistentAuthOption{WithResources([]string{"https://a.test/r1", "https://b.test/r2"})},
			want: []string{"https://a.test/r1", "https://b.test/r2"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			arg, err := NewBasicWorkspaceOAuthArgument("https://workspace.test")
			if err != nil {
				t.Fatalf("NewBasicWorkspaceOAuthArgument(): %v", err)
			}
			opts := append([]PersistentAuthOption{
				WithOAuthArgument(arg),
				WithOAuthEndpointSupplier(MockOAuthEndpointSupplier{}),
			}, tt.opts...)
			p, err := NewPersistentAuth(t.Context(), opts...)
			if err != nil {
				t.Fatalf("NewPersistentAuth(): %v", err)
			}
			cfg, err := p.oauth2Config(t.Context())
			if err != nil {
				t.Fatalf("oauth2Config(): %v", err)
			}
			parsed, err := url.Parse(cfg.Endpoint.AuthURL)
			if err != nil {
				t.Fatalf("parsing AuthURL %q: %v", cfg.Endpoint.AuthURL, err)
			}

			got := parsed.Query()["resource"]

			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("resource params = %v, want %v (AuthURL=%q)", got, tt.want, cfg.Endpoint.AuthURL)
			}
		})
	}
}

func TestToken_RefreshesExpiredAccessToken(t *testing.T) {
	ctx := t.Context()
	expectedKey := "https://accounts.cloud.databricks.test/oidc/accounts/xyz"
	cache := &tokenStoreMock{
		lookup: func(key string) (*oauth2.Token, error) {
			if key != expectedKey {
				t.Fatalf("lookup(): want key %s, got %s", expectedKey, key)
			}
			return &oauth2.Token{
				AccessToken:  "expired",
				RefreshToken: "cde",
				Expiry:       time.Now().Add(-1 * time.Minute),
			}, nil
		},
		store: func(key string, tok *oauth2.Token) error {
			if key != expectedKey {
				t.Fatalf("store(): want key %s, got %s", expectedKey, key)
			}
			if tok.RefreshToken != "def" {
				t.Fatalf("store(): want refresh token 'def', got %s", tok.RefreshToken)
			}
			return nil
		},
	}
	arg, err := NewBasicAccountOAuthArgument("https://accounts.cloud.databricks.test", "xyz")
	if err != nil {
		t.Fatalf("NewBasicAccountOAuthArgument(): want no error, got %v", err)
	}
	p, err := NewPersistentAuth(
		ctx,
		WithTokenStore(cache),
		WithHttpClient(&http.Client{
			Transport: fixtures.SliceTransport{
				{
					Method:          "POST",
					Resource:        "/oidc/accounts/xyz/v1/token",
					ExpectedRequest: url.Values{"client_id": {"custom-client-id"}, "grant_type": {"refresh_token"}, "refresh_token": {"cde"}},
					Response:        `access_token=refreshed&refresh_token=def`,
					ResponseHeaders: map[string][]string{
						"Content-Type": {"application/x-www-form-urlencoded"},
					},
				},
			},
		}),
		WithOAuthEndpointSupplier(MockOAuthEndpointSupplier{}),
		WithOAuthArgument(arg),
		WithClientID("custom-client-id"),
	)
	if err != nil {
		t.Errorf("NewPersistentAuth(): want no error, got %v", err)
	}
	defer p.Close()

	tok, err := p.Token()
	if err != nil {
		t.Fatalf("p.Token(): want no error, got %v", err)
	}
	if tok.AccessToken != "refreshed" {
		t.Errorf("p.Token(): want access token 'refreshed', got %s", tok.AccessToken)
	}
	if tok.RefreshToken != "" {
		t.Errorf("p.Token(): want refresh token '', got %s", tok.RefreshToken)
	}
}

func TestToken_RefreshesTokenExpiringSoon(t *testing.T) {
	ctx := t.Context()
	expectedKey := "https://accounts.cloud.databricks.test/oidc/accounts/xyz"
	c := &tokenStoreMock{
		lookup: func(key string) (*oauth2.Token, error) {
			if key != expectedKey {
				t.Fatalf("lookup(): want key %s, got %s", expectedKey, key)
			}
			return &oauth2.Token{
				AccessToken:  "expiring-soon",
				RefreshToken: "cde",
				Expiry:       time.Now().Add(4 * time.Minute),
			}, nil
		},
		store: func(key string, tok *oauth2.Token) error {
			return nil
		},
	}
	arg, err := NewBasicAccountOAuthArgument("https://accounts.cloud.databricks.test", "xyz")
	if err != nil {
		t.Fatalf("NewBasicAccountOAuthArgument(): want no error, got %v", err)
	}
	p, err := NewPersistentAuth(
		ctx,
		WithTokenStore(c),
		WithHttpClient(&http.Client{
			Transport: fixtures.SliceTransport{
				{
					Method:   "POST",
					Resource: "/oidc/accounts/xyz/v1/token",
					Response: `access_token=refreshed&refresh_token=def`,
					ResponseHeaders: map[string][]string{
						"Content-Type": {"application/x-www-form-urlencoded"},
					},
				},
			},
		}),
		WithOAuthEndpointSupplier(MockOAuthEndpointSupplier{}),
		WithOAuthArgument(arg),
	)
	if err != nil {
		t.Fatalf("NewPersistentAuth(): want no error, got %v", err)
	}
	defer p.Close()

	tok, err := p.Token()
	if err != nil {
		t.Fatalf("p.Token(): want no error, got %v", err)
	}
	if tok.AccessToken != "refreshed" {
		t.Errorf("p.Token(): want access token 'refreshed', got %s", tok.AccessToken)
	}
}

func TestToken_WithoutRefresh(t *testing.T) {
	tests := []struct {
		name        string
		accessToken string
		expiry      time.Duration
		wantTok     string
		wantErr     error
	}{
		{name: "valid token is returned", accessToken: "cached", expiry: time.Hour, wantTok: "cached"},
		{name: "token expiring soon is returned, not refreshed", accessToken: "cached", expiry: 4 * time.Minute, wantTok: "cached"},
		{name: "expired token fails, not refreshed", accessToken: "cached", expiry: -time.Minute, wantErr: ErrRefreshDisabled},
		// The keyring store returns a token without its access token when the
		// parts of a split access token are missing or stale.
		{name: "token without access token fails, not refreshed", expiry: time.Hour, wantErr: ErrRefreshDisabled},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cache := &tokenStoreMock{
				lookup: func(string) (*oauth2.Token, error) {
					return &oauth2.Token{
						AccessToken:  tt.accessToken,
						RefreshToken: "cde",
						Expiry:       time.Now().Add(tt.expiry),
					}, nil
				},
				store: func(string, *oauth2.Token) error {
					t.Fatal("store(): must not store a token")
					return nil
				},
			}
			arg, err := NewBasicAccountOAuthArgument("https://accounts.cloud.databricks.test", "xyz")
			if err != nil {
				t.Fatalf("NewBasicAccountOAuthArgument(): want no error, got %v", err)
			}
			p, err := NewPersistentAuth(
				t.Context(),
				WithTokenStore(cache),
				// An empty SliceTransport fails any request, so a refresh fails the test.
				WithHttpClient(&http.Client{Transport: fixtures.SliceTransport{}}),
				WithOAuthEndpointSupplier(MockOAuthEndpointSupplier{}),
				WithOAuthArgument(arg),
				WithoutRefresh(),
			)
			if err != nil {
				t.Fatalf("NewPersistentAuth(): want no error, got %v", err)
			}
			defer p.Close()

			tok, err := p.Token()
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("p.Token(): want error %v, got %v", tt.wantErr, err)
			}
			if tt.wantErr != nil {
				return
			}
			if tok.AccessToken != tt.wantTok {
				t.Errorf("p.Token(): want access token %q, got %q", tt.wantTok, tok.AccessToken)
			}
			if tok.RefreshToken != "" {
				t.Errorf("p.Token(): want refresh token '', got %s", tok.RefreshToken)
			}
		})
	}
}

// The keyring store returns a token without its access token when the parts
// of a split access token are missing or stale. Such a token is not valid, so
// Token refreshes it although it has not expired.
func TestToken_RefreshesTokenWithoutAccessToken(t *testing.T) {
	const key = "https://accounts.cloud.databricks.test/oidc/accounts/xyz"
	tokenStore := storage.NewMemoryStore()
	err := tokenStore.Put(key, storage.Entry{Token: &oauth2.Token{
		RefreshToken: "cde",
		Expiry:       time.Now().Add(time.Hour),
	}})
	if err != nil {
		t.Fatalf("Put(): want no error, got %v", err)
	}
	arg, err := NewBasicAccountOAuthArgument("https://accounts.cloud.databricks.test", "xyz")
	if err != nil {
		t.Fatalf("NewBasicAccountOAuthArgument(): want no error, got %v", err)
	}
	p, err := NewPersistentAuth(
		t.Context(),
		WithTokenStore(tokenStore),
		WithHttpClient(&http.Client{
			Transport: fixtures.SliceTransport{
				{
					Method:          "POST",
					Resource:        "/oidc/accounts/xyz/v1/token",
					ExpectedRequest: url.Values{"client_id": {"databricks-cli"}, "grant_type": {"refresh_token"}, "refresh_token": {"cde"}},
					Response:        `access_token=refreshed&refresh_token=def&expires_in=3600`,
					ResponseHeaders: map[string][]string{
						"Content-Type": {"application/x-www-form-urlencoded"},
					},
				},
			},
		}),
		WithOAuthEndpointSupplier(MockOAuthEndpointSupplier{}),
		WithOAuthArgument(arg),
	)
	if err != nil {
		t.Fatalf("NewPersistentAuth(): want no error, got %v", err)
	}
	defer p.Close()

	tok, err := p.Token()
	if err != nil {
		t.Fatalf("p.Token(): want no error, got %v", err)
	}
	if tok.AccessToken != "refreshed" {
		t.Errorf("p.Token(): want access token 'refreshed', got %q", tok.AccessToken)
	}
	stored, err := tokenStore.Lookup(key)
	if err != nil {
		t.Fatalf("Lookup(): want no error, got %v", err)
	}
	if stored.Token.AccessToken != "refreshed" || stored.Token.RefreshToken != "def" {
		t.Errorf("Lookup(): want the refreshed token stored, got access token %q and refresh token %q", stored.Token.AccessToken, stored.Token.RefreshToken)
	}
}

// accessTokenPartFailingStore stands in for the keyring store when it fails
// to write a part of a split access token: the entry keeps the new refresh
// token but not the access token, and Put returns err wrapped in
// storage.ErrAccessTokenNotStored.
type accessTokenPartFailingStore struct {
	storage.Store
	err error
}

func (s *accessTokenPartFailingStore) Put(key string, e storage.Entry) error {
	if s.err == nil || e.Token == nil {
		return s.Store.Put(key, e)
	}
	rest := *e.Token
	rest.AccessToken = ""
	if err := s.Store.Put(key, storage.Entry{Token: &rest}); err != nil {
		return err
	}
	return fmt.Errorf("%w: %w", storage.ErrAccessTokenNotStored, s.err)
}

// A refresh whose access token cannot be stored still succeeds, because the
// new refresh token was stored, and the next call refreshes with it.
// Refreshing with the old one would fail, because the server replaces the
// refresh token on every refresh.
func TestToken_RefreshesWithRefreshTokenStoredByFailedStoreUpdate(t *testing.T) {
	const key = "https://accounts.cloud.databricks.test/oidc/accounts/xyz"
	memory := storage.NewMemoryStore()
	err := memory.Put(key, storage.Entry{Token: &oauth2.Token{
		AccessToken:  "expired",
		RefreshToken: "first",
		Expiry:       time.Now().Add(-time.Minute),
	}})
	if err != nil {
		t.Fatalf("Put(): want no error, got %v", err)
	}
	storeErr := errors.New("keyring set timed out")
	tokenStore := &accessTokenPartFailingStore{Store: memory, err: storeErr}
	arg, err := NewBasicAccountOAuthArgument("https://accounts.cloud.databricks.test", "xyz")
	if err != nil {
		t.Fatalf("NewBasicAccountOAuthArgument(): want no error, got %v", err)
	}
	headers := map[string][]string{"Content-Type": {"application/x-www-form-urlencoded"}}
	p, err := NewPersistentAuth(
		t.Context(),
		WithTokenStore(tokenStore),
		WithHttpClient(&http.Client{
			Transport: fixtures.SliceTransport{
				{
					Method:          "POST",
					Resource:        "/oidc/accounts/xyz/v1/token",
					ExpectedRequest: url.Values{"client_id": {"databricks-cli"}, "grant_type": {"refresh_token"}, "refresh_token": {"first"}},
					Response:        `access_token=second-access&refresh_token=second&expires_in=3600`,
					ResponseHeaders: headers,
				},
				{
					Method:          "POST",
					Resource:        "/oidc/accounts/xyz/v1/token",
					ExpectedRequest: url.Values{"client_id": {"databricks-cli"}, "grant_type": {"refresh_token"}, "refresh_token": {"second"}},
					Response:        `access_token=third-access&refresh_token=third&expires_in=3600`,
					ResponseHeaders: headers,
				},
			},
		}),
		WithOAuthEndpointSupplier(MockOAuthEndpointSupplier{}),
		WithOAuthArgument(arg),
	)
	if err != nil {
		t.Fatalf("NewPersistentAuth(): want no error, got %v", err)
	}
	defer p.Close()

	tok, err := p.Token()
	if err != nil {
		t.Fatalf("first p.Token(): want no error, got %v", err)
	}
	if tok.AccessToken != "second-access" {
		t.Errorf("first p.Token(): want access token 'second-access', got %q", tok.AccessToken)
	}

	tokenStore.err = nil
	tok, err = p.Token()
	if err != nil {
		t.Fatalf("second p.Token(): want no error, got %v", err)
	}
	if tok.AccessToken != "third-access" {
		t.Errorf("second p.Token(): want access token 'third-access', got %q", tok.AccessToken)
	}
	stored, err := memory.Lookup(key)
	if err != nil {
		t.Fatalf("Lookup(): want no error, got %v", err)
	}
	if stored.Token.RefreshToken != "third" {
		t.Errorf("Lookup(): want refresh token 'third', got %q", stored.Token.RefreshToken)
	}
}

func TestToken_ReturnsStillValidTokenWhenProactiveRefreshFails(t *testing.T) {
	ctx := t.Context()
	expectedKey := "https://accounts.cloud.databricks.test/oidc/accounts/xyz"
	transport := fixtures.SliceTransport{
		{
			Method:   "POST",
			Resource: "/oidc/accounts/xyz/v1/token",
			Response: `{"error": "temporarily_unavailable", "error_description": "temporarily unavailable"}`,
			Status:   503,
		},
	}
	c := &tokenStoreMock{
		lookup: func(key string) (*oauth2.Token, error) {
			if key != expectedKey {
				t.Fatalf("lookup(): want key %s, got %s", expectedKey, key)
			}
			return &oauth2.Token{
				AccessToken:  "still-valid",
				RefreshToken: "cde",
				Expiry:       time.Now().Add(4 * time.Minute),
			}, nil
		},
		store: func(key string, tok *oauth2.Token) error {
			t.Fatalf("store(): unexpected call - refresh should not succeed")
			return nil
		},
	}
	arg, err := NewBasicAccountOAuthArgument("https://accounts.cloud.databricks.test", "xyz")
	if err != nil {
		t.Fatalf("NewBasicAccountOAuthArgument(): want no error, got %v", err)
	}
	p, err := NewPersistentAuth(
		ctx,
		WithTokenStore(c),
		WithHttpClient(&http.Client{Transport: transport}),
		WithOAuthEndpointSupplier(MockOAuthEndpointSupplier{}),
		WithOAuthArgument(arg),
	)
	if err != nil {
		t.Fatalf("NewPersistentAuth(): want no error, got %v", err)
	}
	defer p.Close()

	tok, err := p.Token()
	if err != nil {
		t.Fatalf("p.Token(): want no error, got %v", err)
	}
	if tok.AccessToken != "still-valid" {
		t.Errorf("p.Token(): want access token 'still-valid', got %s", tok.AccessToken)
	}
	if tok.RefreshToken != "" {
		t.Errorf("p.Token(): want refresh token '', got %s", tok.RefreshToken)
	}
	if transport[0].Method != "" {
		t.Errorf("refresh(): want proactive refresh attempt, but request was not sent")
	}
}

func TestToken_DoesNotRefreshTokenNotExpiringSoon(t *testing.T) {
	transport := fixtures.SliceTransport{}
	c := &tokenStoreMock{
		lookup: func(key string) (*oauth2.Token, error) {
			return &oauth2.Token{
				AccessToken: "still-valid",
				Expiry:      time.Now().Add(6 * time.Minute),
			}, nil
		},
		store: func(key string, tok *oauth2.Token) error {
			t.Fatalf("store(): unexpected call — token should not be refreshed")
			return nil
		},
	}
	arg, err := NewBasicAccountOAuthArgument("https://accounts.cloud.databricks.test", "xyz")
	if err != nil {
		t.Fatalf("NewBasicAccountOAuthArgument(): want no error, got %v", err)
	}
	p, err := NewPersistentAuth(
		t.Context(),
		WithTokenStore(c),
		WithHttpClient(&http.Client{Transport: transport}),
		WithOAuthEndpointSupplier(MockOAuthEndpointSupplier{}),
		WithOAuthArgument(arg),
	)
	if err != nil {
		t.Fatalf("NewPersistentAuth(): want no error, got %v", err)
	}
	defer p.Close()

	tok, err := p.Token()
	if err != nil {
		t.Fatalf("p.Token(): want no error, got %v", err)
	}
	if tok.AccessToken != "still-valid" {
		t.Errorf("p.Token(): want access token 'still-valid', got %s", tok.AccessToken)
	}
}

func TestToken_ZeroExpiryDoesNotTriggerRefresh(t *testing.T) {
	transport := fixtures.SliceTransport{}
	c := &tokenStoreMock{
		lookup: func(key string) (*oauth2.Token, error) {
			return &oauth2.Token{
				AccessToken: "no-expiry",
			}, nil
		},
		store: func(key string, tok *oauth2.Token) error {
			t.Fatalf("store(): unexpected call — zero-expiry token should not be refreshed")
			return nil
		},
	}
	arg, err := NewBasicAccountOAuthArgument("https://accounts.cloud.databricks.test", "xyz")
	if err != nil {
		t.Fatalf("NewBasicAccountOAuthArgument(): want no error, got %v", err)
	}
	p, err := NewPersistentAuth(
		t.Context(),
		WithTokenStore(c),
		WithHttpClient(&http.Client{Transport: transport}),
		WithOAuthEndpointSupplier(MockOAuthEndpointSupplier{}),
		WithOAuthArgument(arg),
	)
	if err != nil {
		t.Fatalf("NewPersistentAuth(): want no error, got %v", err)
	}
	defer p.Close()

	tok, err := p.Token()
	if err != nil {
		t.Fatalf("p.Token(): want no error, got %v", err)
	}
	if tok.AccessToken != "no-expiry" {
		t.Errorf("p.Token(): want access token 'no-expiry', got %s", tok.AccessToken)
	}
}

func TestToken_ReturnsError(t *testing.T) {
	ctx := t.Context()
	cache := &tokenStoreMock{
		lookup: func(key string) (*oauth2.Token, error) {
			if key != "https://accounts.cloud.databricks.test/oidc/accounts/xyz" {
				t.Fatalf("lookup(): want key 'https://accounts.cloud.databricks.test/oidc/accounts/xyz', got %s", key)
			}
			return &oauth2.Token{
				AccessToken:  "expired",
				RefreshToken: "cde",
				Expiry:       time.Now().Add(-1 * time.Minute),
			}, nil
		},
	}
	arg, err := NewBasicAccountOAuthArgument("https://accounts.cloud.databricks.test", "xyz")
	if err != nil {
		t.Fatalf("NewBasicAccountOAuthArgument(): want no error, got %v", err)
	}
	p, err := NewPersistentAuth(
		ctx,
		WithTokenStore(cache),
		WithHttpClient(&http.Client{
			Transport: fixtures.SliceTransport{
				{
					Method:   "POST",
					Resource: "/oidc/accounts/xyz/v1/token",
					Response: `{"error": "invalid_grant", "error_description": "Invalid Client"}`,
					Status:   401,
				},
			},
		}),
		WithOAuthEndpointSupplier(MockOAuthEndpointSupplier{}),
		WithOAuthArgument(arg),
	)
	if err != nil {
		t.Errorf("NewPersistentAuth(): want no error, got %v", err)
	}
	defer p.Close()
	tok, err := p.Token()

	if tok != nil {
		t.Errorf("p.Token(): want nil, got %v", tok)
	}
	if !strings.Contains(err.Error(), "Invalid Client (error code: invalid_grant)") {
		t.Errorf("p.Token(): want error containing 'Invalid Client (error code: invalid_grant)', got %v", err)
	}
}

func TestToken_ReturnsInvalidRefreshTokenError(t *testing.T) {
	ctx := t.Context()
	cache := &tokenStoreMock{
		lookup: func(key string) (*oauth2.Token, error) {
			if key != "https://accounts.cloud.databricks.test/oidc/accounts/xyz" {
				t.Fatalf("lookup(): want key 'https://accounts.cloud.databricks.test/oidc/accounts/xyz', got %s", key)
			}
			return &oauth2.Token{
				AccessToken:  "expired",
				RefreshToken: "cde",
				Expiry:       time.Now().Add(-1 * time.Minute),
			}, nil
		},
	}
	arg, err := NewBasicAccountOAuthArgument("https://accounts.cloud.databricks.test", "xyz")
	if err != nil {
		t.Fatalf("NewBasicAccountOAuthArgument(): want no error, got %v", err)
	}
	p, err := NewPersistentAuth(
		ctx,
		WithTokenStore(cache),
		WithHttpClient(&http.Client{
			Transport: fixtures.SliceTransport{
				{
					Method:   "POST",
					Resource: "/oidc/accounts/xyz/v1/token",
					Response: `{"error": "invalid_grant", "error_description": "Refresh token is invalid"}`,
					Status:   401,
				},
			},
		}),
		WithOAuthEndpointSupplier(MockOAuthEndpointSupplier{}),
		WithOAuthArgument(arg),
	)
	if err != nil {
		t.Errorf("NewPersistentAuth(): want no error, got %v", err)
	}
	defer p.Close()
	tok, err := p.Token()
	if tok != nil {
		t.Fatalf("p.Token(): want nil, got %v", tok)
	}
	if _, ok := errors.AsType[*InvalidRefreshTokenError](err); !ok {
		t.Fatalf("p.Token(): want error of type InvalidRefreshTokenError, got %v", err)
	}
}

func TestToken_ReturnsErrorWithoutErrorCode(t *testing.T) {
	// The default ApiClient transport returns an error response as an
	// *httpclient.HttpError, which is returned as is without an error code.
	for _, body := range []string{"<html>Bad Gateway</html>", `{"error_description": "Bad Gateway"}`} {
		t.Run(body, func(t *testing.T) {
			arg, err := NewBasicAccountOAuthArgument("https://accounts.cloud.databricks.test", "xyz")
			if err != nil {
				t.Fatalf("NewBasicAccountOAuthArgument(): want no error, got %v", err)
			}
			p, err := NewPersistentAuth(
				t.Context(),
				WithTokenStore(&tokenStoreMock{lookup: func(string) (*oauth2.Token, error) {
					return &oauth2.Token{AccessToken: "expired", RefreshToken: "cde", Expiry: time.Now().Add(-time.Minute)}, nil
				}}),
				WithHttpClient(&http.Client{Transport: httpclient.NewApiClient(httpclient.ClientConfig{
					Transport: fixtures.SliceTransport{{Method: "POST", Resource: "/oidc/accounts/xyz/v1/token", Response: body, Status: 502}},
				})}),
				WithOAuthEndpointSupplier(MockOAuthEndpointSupplier{}),
				WithOAuthArgument(arg),
			)
			if err != nil {
				t.Fatalf("NewPersistentAuth(): want no error, got %v", err)
			}
			defer p.Close()
			_, err = p.Token()
			want := `token refresh: Post "https://accounts.cloud.databricks.test/oidc/accounts/xyz/v1/token": http 502: ` + body
			if err == nil || err.Error() != want {
				t.Errorf("p.Token(): want error %q, got %v", want, err)
			}
		})
	}
}

func TestToken_ReturnsMissingRefreshTokenErrorWhenExpired(t *testing.T) {
	c := &tokenStoreMock{
		lookup: func(key string) (*oauth2.Token, error) {
			return &oauth2.Token{
				AccessToken: "expired",
				Expiry:      time.Now().Add(-1 * time.Minute),
			}, nil
		},
		store: func(key string, tok *oauth2.Token) error {
			t.Fatalf("store(): unexpected call — Token() should fail before writing when refresh token is missing")
			return nil
		},
	}
	arg, err := NewBasicAccountOAuthArgument("https://accounts.cloud.databricks.test", "xyz")
	if err != nil {
		t.Fatalf("NewBasicAccountOAuthArgument(): %v", err)
	}
	p, err := NewPersistentAuth(
		t.Context(),
		WithTokenStore(c),
		WithHttpClient(&http.Client{Transport: fixtures.SliceTransport{}}),
		WithOAuthEndpointSupplier(MockOAuthEndpointSupplier{}),
		WithOAuthArgument(arg),
	)
	if err != nil {
		t.Fatalf("NewPersistentAuth(): %v", err)
	}
	defer p.Close()

	tok, err := p.Token()
	if err == nil {
		t.Fatal("Token(): want error when refresh token is missing, got nil")
	}
	if tok != nil {
		t.Errorf("Token(): want nil token on error, got %v", tok)
	}
	if !errors.Is(err, ErrMissingRefreshToken) {
		t.Fatalf("Token(): want ErrMissingRefreshToken, got %v", err)
	}
	want := "token refresh: cached token has no refresh token"
	if got := err.Error(); got != want {
		t.Errorf("Token(): want error %q, got %q", want, got)
	}
}

func TestToken_ReturnsExistingTokenWhenNearExpiryAndNoRefreshToken(t *testing.T) {
	// Token is still valid but within the proactive refresh window (5 min).
	// Token() attempts refresh, refresh() returns ErrMissingRefreshToken.
	// Token() falls back to the existing token since it is still valid.
	c := &tokenStoreMock{
		lookup: func(key string) (*oauth2.Token, error) {
			return &oauth2.Token{
				AccessToken: "near-expiry",
				Expiry:      time.Now().Add(3 * time.Minute), // within tokenRefreshBuffer
			}, nil
		},
		store: func(key string, tok *oauth2.Token) error {
			t.Fatalf("store(): unexpected call — Token() should return existing token without migrating")
			return nil
		},
	}
	arg, err := NewBasicAccountOAuthArgument("https://accounts.cloud.databricks.test", "xyz")
	if err != nil {
		t.Fatalf("NewBasicAccountOAuthArgument(): %v", err)
	}
	p, err := NewPersistentAuth(
		t.Context(),
		WithTokenStore(c),
		WithHttpClient(&http.Client{Transport: fixtures.SliceTransport{}}),
		WithOAuthEndpointSupplier(MockOAuthEndpointSupplier{}),
		WithOAuthArgument(arg),
	)
	if err != nil {
		t.Fatalf("NewPersistentAuth(): %v", err)
	}
	defer p.Close()

	tok, err := p.Token()
	if err != nil {
		t.Fatalf("Token(): want no error when falling back to valid token, got %v", err)
	}
	if tok == nil {
		t.Fatal("Token(): want token, got nil")
	}
	if tok.AccessToken != "near-expiry" {
		t.Errorf("Token(): want access token 'near-expiry', got %s", tok.AccessToken)
	}
}

func TestForceRefreshToken_RefreshesValidToken(t *testing.T) {
	refreshCalled := false
	c := &tokenStoreMock{
		lookup: func(key string) (*oauth2.Token, error) {
			return &oauth2.Token{
				AccessToken:  "still-valid",
				RefreshToken: "refresh-me",
				Expiry:       time.Now().Add(1 * time.Hour),
			}, nil
		},
		store: func(key string, tok *oauth2.Token) error {
			refreshCalled = true
			return nil
		},
	}
	arg, err := NewBasicAccountOAuthArgument("https://accounts.cloud.databricks.test", "xyz")
	if err != nil {
		t.Fatalf("NewBasicAccountOAuthArgument(): %v", err)
	}
	p, err := NewPersistentAuth(
		t.Context(),
		WithTokenStore(c),
		WithHttpClient(&http.Client{
			Transport: fixtures.SliceTransport{
				{
					Method:   "POST",
					Resource: "/oidc/accounts/xyz/v1/token",
					Response: `access_token=force-refreshed&refresh_token=new-refresh`,
					ResponseHeaders: map[string][]string{
						"Content-Type": {"application/x-www-form-urlencoded"},
					},
				},
			},
		}),
		WithOAuthEndpointSupplier(MockOAuthEndpointSupplier{}),
		WithOAuthArgument(arg),
	)
	if err != nil {
		t.Fatalf("NewPersistentAuth(): %v", err)
	}
	defer p.Close()

	tok, err := p.ForceRefreshToken()
	if err != nil {
		t.Fatalf("ForceRefreshToken(): want no error, got %v", err)
	}
	if tok.AccessToken != "force-refreshed" {
		t.Errorf("ForceRefreshToken(): want access token 'force-refreshed', got %s", tok.AccessToken)
	}
	if tok.RefreshToken != "" {
		t.Errorf("ForceRefreshToken(): want refresh token redacted, got %s", tok.RefreshToken)
	}
	if !refreshCalled {
		t.Error("ForceRefreshToken(): want refresh to be called for valid token, but it was not")
	}
}

func TestForceRefreshToken_RecoversConcurrentCacheUpdate(t *testing.T) {
	now := time.Date(2100, time.January, 1, 0, 0, 0, 0, time.UTC)
	old := &oauth2.Token{
		AccessToken:  "old-access",
		RefreshToken: "old-refresh",
		Expiry:       now.Add(time.Hour),
	}
	winner := &oauth2.Token{
		AccessToken:  "winner-access",
		RefreshToken: "winner-refresh",
		Expiry:       now.Add(time.Hour - 30*time.Second),
	}
	lookupCalls := 0
	c := &tokenStoreMock{
		lookup: func(key string) (*oauth2.Token, error) {
			lookupCalls++
			if lookupCalls <= 2 {
				return old, nil
			}
			return winner, nil
		},
		store: func(key string, tok *oauth2.Token) error {
			if tok.AccessToken != "candidate-access" {
				t.Fatalf("store(): want candidate access token, got %q", tok.AccessToken)
			}
			return errors.New("concurrent cache update")
		},
	}
	arg, err := NewBasicAccountOAuthArgument("https://accounts.cloud.databricks.test", "xyz")
	if err != nil {
		t.Fatalf("NewBasicAccountOAuthArgument(): %v", err)
	}
	p, err := NewPersistentAuth(
		t.Context(),
		WithTokenStore(c),
		WithHttpClient(&http.Client{
			Transport: fixtures.SliceTransport{
				{
					Method:   "POST",
					Resource: "/oidc/accounts/xyz/v1/token",
					Response: `access_token=candidate-access&refresh_token=candidate-refresh&expires_in=3600`,
					ResponseHeaders: map[string][]string{
						"Content-Type": {"application/x-www-form-urlencoded"},
					},
				},
			},
		}),
		WithOAuthEndpointSupplier(MockOAuthEndpointSupplier{}),
		WithOAuthArgument(arg),
	)
	if err != nil {
		t.Fatalf("NewPersistentAuth(): %v", err)
	}
	defer p.Close()

	tok, err := p.ForceRefreshToken()
	if err != nil {
		t.Fatalf("ForceRefreshToken(): want no error, got %v", err)
	}
	if tok.AccessToken != winner.AccessToken {
		t.Errorf("ForceRefreshToken(): want winner access token %q, got %q", winner.AccessToken, tok.AccessToken)
	}
	if tok.RefreshToken != "" {
		t.Errorf("ForceRefreshToken(): want refresh token redacted, got %q", tok.RefreshToken)
	}
	if lookupCalls != 3 {
		t.Errorf("Lookup(): want 3 calls, got %d", lookupCalls)
	}
}

func TestIsFreshReplacement(t *testing.T) {
	now := time.Date(2100, time.January, 1, 0, 0, 0, 0, time.UTC)
	old := &oauth2.Token{AccessToken: "old", Expiry: now.Add(time.Hour)}
	candidate := &oauth2.Token{AccessToken: "candidate", Expiry: now.Add(time.Hour)}

	tests := []struct {
		name      string
		candidate *oauth2.Token
		cached    *oauth2.Token
		want      bool
	}{
		{
			name:      "same token",
			candidate: candidate,
			cached:    &oauth2.Token{AccessToken: "old", Expiry: now.Add(time.Hour)},
			want:      false,
		},
		{
			name:      "expired replacement",
			candidate: candidate,
			cached:    &oauth2.Token{AccessToken: "winner", Expiry: time.Date(2000, time.January, 1, 0, 0, 0, 0, time.UTC)},
			want:      false,
		},
		{
			name:      "replacement expires too soon",
			candidate: candidate,
			cached:    &oauth2.Token{AccessToken: "winner", Expiry: candidate.Expiry.Add(-time.Minute - time.Second)},
			want:      false,
		},
		{
			name:      "replacement expiry within tolerance",
			candidate: candidate,
			cached:    &oauth2.Token{AccessToken: "winner", Expiry: candidate.Expiry.Add(-time.Minute)},
			want:      true,
		},
		{
			name:      "replacement expires later",
			candidate: candidate,
			cached:    &oauth2.Token{AccessToken: "winner", Expiry: candidate.Expiry.Add(time.Minute)},
			want:      true,
		},
		{
			name:      "expiring candidate and non-expiring replacement",
			candidate: candidate,
			cached:    &oauth2.Token{AccessToken: "winner"},
			want:      true,
		},
		{
			name:      "non-expiring candidate and replacement inside refresh buffer",
			candidate: &oauth2.Token{AccessToken: "candidate"},
			cached:    &oauth2.Token{AccessToken: "winner", Expiry: now.Add(time.Minute)},
			want:      false,
		},
		{
			name:      "non-expiring candidate and replacement",
			candidate: &oauth2.Token{AccessToken: "candidate"},
			cached:    &oauth2.Token{AccessToken: "winner"},
			want:      true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := isFreshReplacement(old, tt.candidate, tt.cached); got != tt.want {
				t.Errorf("isFreshReplacement(): want %t, got %t", tt.want, got)
			}
		})
	}
}

func TestForceRefreshToken_WithMemoryStorePreservesCachedRefreshToken(t *testing.T) {
	tokenStore := storage.NewMemoryStore()
	arg, err := NewBasicAccountOAuthArgument("https://accounts.cloud.databricks.test", "xyz")
	if err != nil {
		t.Fatalf("NewBasicAccountOAuthArgument(): %v", err)
	}
	if err := tokenStore.Put(arg.GetCacheKey(), storage.Entry{Token: &oauth2.Token{
		AccessToken:  "still-valid",
		RefreshToken: "refresh-me",
		Expiry:       time.Now().Add(1 * time.Hour),
	}}); err != nil {
		t.Fatalf("Put(): %v", err)
	}

	p, err := NewPersistentAuth(
		t.Context(),
		WithTokenStore(tokenStore),
		WithHttpClient(&http.Client{
			Transport: fixtures.SliceTransport{
				{
					Method:   "POST",
					Resource: "/oidc/accounts/xyz/v1/token",
					Response: `access_token=force-refreshed&refresh_token=new-refresh`,
					ResponseHeaders: map[string][]string{
						"Content-Type": {"application/x-www-form-urlencoded"},
					},
				},
			},
		}),
		WithOAuthEndpointSupplier(MockOAuthEndpointSupplier{}),
		WithOAuthArgument(arg),
	)
	if err != nil {
		t.Fatalf("NewPersistentAuth(): %v", err)
	}
	defer p.Close()

	tok, err := p.ForceRefreshToken()
	if err != nil {
		t.Fatalf("ForceRefreshToken(): want no error, got %v", err)
	}
	if tok.RefreshToken != "" {
		t.Fatalf("ForceRefreshToken(): want refresh token redacted, got %q", tok.RefreshToken)
	}

	cached, err := tokenStore.Lookup(arg.GetCacheKey())
	if err != nil {
		t.Fatalf("Lookup(): want cached token, got %v", err)
	}
	if cached.Token.RefreshToken != "new-refresh" {
		t.Fatalf("Lookup(): want cached refresh token %q, got %q", "new-refresh", cached.Token.RefreshToken)
	}
}

func TestForceRefreshToken_FailsWithoutRefreshToken(t *testing.T) {
	c := &tokenStoreMock{
		lookup: func(key string) (*oauth2.Token, error) {
			return &oauth2.Token{
				AccessToken: "still-valid",
				Expiry:      time.Now().Add(1 * time.Hour),
			}, nil
		},
		store: func(key string, tok *oauth2.Token) error {
			t.Fatalf("store(): unexpected call — ForceRefreshToken() should fail before writing when refresh token is missing")
			return nil
		},
	}
	arg, err := NewBasicAccountOAuthArgument("https://accounts.cloud.databricks.test", "xyz")
	if err != nil {
		t.Fatalf("NewBasicAccountOAuthArgument(): %v", err)
	}
	p, err := NewPersistentAuth(
		t.Context(),
		WithTokenStore(c),
		WithHttpClient(&http.Client{Transport: fixtures.SliceTransport{}}),
		WithOAuthEndpointSupplier(MockOAuthEndpointSupplier{}),
		WithOAuthArgument(arg),
	)
	if err != nil {
		t.Fatalf("NewPersistentAuth(): %v", err)
	}
	defer p.Close()

	tok, err := p.ForceRefreshToken()
	if err == nil {
		t.Fatal("ForceRefreshToken(): want error when refresh token is missing, got nil")
	}
	if tok != nil {
		t.Errorf("ForceRefreshToken(): want nil token on error, got %v", tok)
	}
	if !errors.Is(err, ErrMissingRefreshToken) {
		t.Fatalf("ForceRefreshToken(): want ErrMissingRefreshToken, got %v", err)
	}
	want := "forced token refresh: cached token has no refresh token"
	if got := err.Error(); got != want {
		t.Errorf("ForceRefreshToken(): want error %q, got %q", want, got)
	}
}

func TestForceRefreshToken_FailsOnRefreshError(t *testing.T) {
	c := &tokenStoreMock{
		lookup: func(key string) (*oauth2.Token, error) {
			return &oauth2.Token{
				AccessToken:  "still-valid",
				RefreshToken: "bad-refresh",
				Expiry:       time.Now().Add(1 * time.Hour),
			}, nil
		},
		store: func(key string, tok *oauth2.Token) error {
			t.Fatalf("store(): unexpected call — refresh should not succeed")
			return nil
		},
	}
	arg, err := NewBasicAccountOAuthArgument("https://accounts.cloud.databricks.test", "xyz")
	if err != nil {
		t.Fatalf("NewBasicAccountOAuthArgument(): %v", err)
	}
	p, err := NewPersistentAuth(
		t.Context(),
		WithTokenStore(c),
		WithHttpClient(&http.Client{
			Transport: fixtures.SliceTransport{
				{
					Method:   "POST",
					Resource: "/oidc/accounts/xyz/v1/token",
					Response: `{"error": "temporarily_unavailable", "error_description": "temporarily unavailable"}`,
					Status:   503,
				},
			},
		}),
		WithOAuthEndpointSupplier(MockOAuthEndpointSupplier{}),
		WithOAuthArgument(arg),
	)
	if err != nil {
		t.Fatalf("NewPersistentAuth(): %v", err)
	}
	defer p.Close()

	tok, err := p.ForceRefreshToken()
	if err == nil {
		t.Fatal("ForceRefreshToken(): want error when refresh fails, got nil")
	}
	if tok != nil {
		t.Errorf("ForceRefreshToken(): want nil token on error, got %v", tok)
	}
	want := "forced token refresh: temporarily unavailable (error code: temporarily_unavailable)"
	if got := err.Error(); got != want {
		t.Errorf("ForceRefreshToken(): want error %q, got %q", want, got)
	}
	if _, ok := errors.AsType[*oauth2.RetrieveError](err); !ok {
		t.Errorf("ForceRefreshToken(): want error wrapping *oauth2.RetrieveError, got %v", err)
	}
}

func TestForceRefreshToken_InvalidRefreshTokenError(t *testing.T) {
	c := &tokenStoreMock{
		lookup: func(key string) (*oauth2.Token, error) {
			return &oauth2.Token{
				AccessToken:  "expired",
				RefreshToken: "bad-refresh",
				Expiry:       time.Now().Add(-1 * time.Minute),
			}, nil
		},
		store: func(key string, tok *oauth2.Token) error {
			t.Fatalf("store(): unexpected call — refresh should not succeed")
			return nil
		},
	}
	arg, err := NewBasicAccountOAuthArgument("https://accounts.cloud.databricks.test", "xyz")
	if err != nil {
		t.Fatalf("NewBasicAccountOAuthArgument(): %v", err)
	}
	p, err := NewPersistentAuth(
		t.Context(),
		WithTokenStore(c),
		WithHttpClient(&http.Client{
			Transport: fixtures.SliceTransport{
				{
					Method:   "POST",
					Resource: "/oidc/accounts/xyz/v1/token",
					Response: `{"error": "invalid_grant", "error_description": "Refresh token is invalid"}`,
					Status:   401,
				},
			},
		}),
		WithOAuthEndpointSupplier(MockOAuthEndpointSupplier{}),
		WithOAuthArgument(arg),
	)
	if err != nil {
		t.Fatalf("NewPersistentAuth(): %v", err)
	}
	defer p.Close()

	tok, err := p.ForceRefreshToken()
	if tok != nil {
		t.Fatalf("ForceRefreshToken(): want nil token, got %v", tok)
	}
	if _, ok := errors.AsType[*InvalidRefreshTokenError](err); !ok {
		t.Fatalf("ForceRefreshToken(): want InvalidRefreshTokenError, got %v", err)
	}
}

func TestChallenge(t *testing.T) {
	ctx := t.Context()

	browserOpened := make(chan string)
	browser := func(redirect string) error {
		u, err := url.ParseRequestURI(redirect)
		if err != nil {
			return err
		}
		if u.Path != "/oidc/accounts/xyz/v1/authorize" {
			t.Fatalf("browser(): want path '/oidc/accounts/xyz/v1/authorize', got %s", u.Path)
		}
		query := u.Query()
		if query.Get("client_id") != "custom-client-id" {
			t.Fatalf("browser(): client_id = %q, want %q", query.Get("client_id"), "custom-client-id")
		}
		browserOpened <- query.Get("state")
		return nil
	}
	storeWrites := 0
	store := &tokenStoreMock{
		store: func(string, *oauth2.Token) error {
			storeWrites++
			return nil
		},
	}
	arg, err := NewBasicAccountOAuthArgument("https://accounts.cloud.databricks.test", "xyz")
	if err != nil {
		t.Fatalf("NewBasicAccountOAuthArgument(): want no error, got %v", err)
	}

	p, err := NewPersistentAuth(
		ctx,
		WithTokenStore(store),
		WithBrowser(browser),
		WithHttpClient(&http.Client{
			Transport: fixtures.SliceTransport{
				{
					Method:   "POST",
					Resource: "/oidc/accounts/xyz/v1/token",
					Response: `access_token=__THAT__&refresh_token=__SOMETHING__`,
					ResponseHeaders: map[string][]string{
						"Content-Type": {"application/x-www-form-urlencoded"},
					},
				},
			},
		}),
		WithOAuthEndpointSupplier(MockOAuthEndpointSupplier{}),
		WithOAuthArgument(arg),
		WithClientID("custom-client-id"),
	)
	if err != nil {
		t.Errorf("NewPersistentAuth(): want no error, got %v", err)
	}
	defer p.Close()

	type challengeResult struct {
		token *oauth2.Token
		err   error
	}
	resultc := make(chan challengeResult)
	go func() {
		token, err := p.Challenge()
		resultc <- challengeResult{token: token, err: err}
	}()

	state := <-browserOpened
	resp, err := http.Get("http://" + p.redirectAddr + "?code=__THIS__&state=" + state)
	if err != nil {
		t.Fatalf("http.Get(): want no error, got %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("http.Get(): want status code 200, got %d", resp.StatusCode)
	}

	result := <-resultc
	if result.err != nil {
		t.Fatalf("p.Challenge(): want no error, got %v", result.err)
	}
	if result.token.AccessToken != "__THAT__" {
		t.Errorf("p.Challenge(): want access token '__THAT__', got %s", result.token.AccessToken)
	}
	if result.token.RefreshToken != "__SOMETHING__" {
		t.Errorf("p.Challenge(): want refresh token '__SOMETHING__', got %s", result.token.RefreshToken)
	}
	if storeWrites != 0 {
		t.Errorf("p.Challenge(): want no store writes, got %d", storeWrites)
	}
}

func TestChallenge_ReturnsErrorOnFailure(t *testing.T) {
	ctx := t.Context()
	browserOpened := make(chan string)
	browser := func(redirect string) error {
		u, err := url.ParseRequestURI(redirect)
		if err != nil {
			return err
		}
		if u.Path != "/oidc/accounts/xyz/v1/authorize" {
			t.Fatalf("browser(): want path '/oidc/accounts/xyz/v1/authorize', got %s", u.Path)
		}
		// for now we're ignoring asserting the fields of the redirect
		query := u.Query()
		browserOpened <- query.Get("state")
		return nil
	}
	arg, err := NewBasicAccountOAuthArgument("https://accounts.cloud.databricks.test", "xyz")
	if err != nil {
		t.Fatalf("NewBasicAccountOAuthArgument(): want no error, got %v", err)
	}

	p, err := NewPersistentAuth(ctx, WithBrowser(browser), WithOAuthArgument(arg))
	if err != nil {
		t.Errorf("NewPersistentAuth(): want no error, got %v", err)
	}
	defer p.Close()

	errc := make(chan error)
	go func() {
		_, err := p.Challenge()
		errc <- err
		close(errc)
	}()

	<-browserOpened
	resp, err := http.Get("http://" + p.redirectAddr + "?error=access_denied&error_description=Policy%20evaluation%20failed%20for%20this%20request")
	if err != nil {
		t.Fatalf("http.Get(): want no error, got %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("http.Get(): want status code 400, got %d", resp.StatusCode)
	}

	err = <-errc
	if err == nil {
		t.Fatalf("p.Challenge(): want error, got nil")
	}
	if !strings.Contains(err.Error(), "authorize: access_denied: Policy evaluation failed for this request") {
		t.Fatalf("p.Challenge(): want error containing 'authorize: access_denied: Policy evaluation failed for this request', got %v", err)
	}
}

func TestPersistentAuth_startListener_startFrom8020(t *testing.T) {
	pa := &PersistentAuth{}
	pa.netListen = func(_, address string) (net.Listener, error) {
		return nil, nil
	}

	gotErr := pa.startListener(t.Context())

	if gotErr != nil {
		t.Fatalf("pa.startListener(): want no error, got %v", gotErr)
	}
	if pa.redirectAddr != "localhost:8020" {
		t.Errorf("pa.redirectAddr should be localhost:8020, got %s", pa.redirectAddr)
	}
}

func TestPersistentAuth_startListener_incrementalFallBack(t *testing.T) {
	pa := &PersistentAuth{}
	pa.netListen = func(_, address string) (net.Listener, error) {
		if address == "localhost:8020" {
			return nil, errors.New("address already in use")
		}
		if address == "localhost:8021" {
			return nil, errors.New("address already in use")
		}
		return nil, nil
	}

	gotErr := pa.startListener(t.Context())

	if gotErr != nil {
		t.Fatalf("pa.startListener(): want no error, got %v", gotErr)
	}
	if pa.redirectAddr != "localhost:8022" {
		t.Errorf("pa.redirectAddr should be localhost:8022, got %s", pa.redirectAddr)
	}
}

func TestPersistentAuth_startListener_noAvailablePort(t *testing.T) {
	pa := &PersistentAuth{}
	pa.netListen = func(_, address string) (net.Listener, error) {
		return nil, errors.New("address already in use")
	}

	gotErr := pa.startListener(t.Context())

	if !errors.Is(gotErr, errNoPortAvailable) {
		t.Fatalf("pa.startListener(): want error %v, got %v", errNoPortAvailable, gotErr)
	}
}

func TestPersistentAuth_startListener_maxPortFallbackIncluded(t *testing.T) {
	maxAddress := fmt.Sprintf("localhost:%d", maxPortFallback)
	pa := &PersistentAuth{}
	pa.netListen = func(_, address string) (net.Listener, error) {
		if address == maxAddress {
			return nil, nil
		}
		return nil, errors.New("address already in use")
	}

	gotErr := pa.startListener(t.Context())

	if gotErr != nil {
		t.Fatalf("pa.startListener(): want no error, got %v", gotErr)
	}
	if pa.redirectAddr != maxAddress {
		t.Errorf("pa.redirectAddr should be %s, got %s", maxAddress, pa.redirectAddr)
	}
}

func TestPersistentAuth_startListener_explicitPort(t *testing.T) {
	explicitPort := 1337
	pa := &PersistentAuth{port: explicitPort}
	pa.netListen = func(_, address string) (net.Listener, error) {
		return nil, nil
	}

	gotErr := pa.startListener(t.Context())

	if gotErr != nil {
		t.Fatalf("pa.startListener(): want no error, got %v", gotErr)
	}
	if pa.redirectAddr != "localhost:1337" {
		t.Errorf("pa.redirectAddr should be localhost:1337, got %s", pa.redirectAddr)
	}
}

func TestPersistentAuth_startListener_explicitPortNoFallBack(t *testing.T) {
	testError := errors.New("test error")
	explicitPort := 1337
	pa := &PersistentAuth{port: explicitPort}
	pa.netListen = func(_, address string) (net.Listener, error) {
		if address == "localhost:1337" {
			return nil, testError
		}
		return nil, nil
	}

	gotErr := pa.startListener(t.Context())

	if !errors.Is(gotErr, testError) {
		t.Fatalf("pa.startListener(): want error %v, got %v", testError, gotErr)
	}
}

// TestU2M_ScopesAndOfflineAccess verifies that OAuth scopes are correctly configured
// and sent during the authorization flow, and that the disableOfflineAccess flag
// correctly controls whether offline_access is added to the scope.
func TestU2M_ScopesAndOfflineAccess(t *testing.T) {
	const (
		testWorkspaceHost = "https://workspace.cloud.databricks.test"
		testTokenEndpoint = "/oidc/v1/token"
	)

	tests := []struct {
		name           string
		scopes         []string
		disableOffline bool
		want           string
	}{
		{
			name:           "nil scopes uses default with offline_access",
			scopes:         nil,
			disableOffline: false,
			want:           "offline_access all-apis",
		},
		{
			name:           "empty scopes uses default with offline_access",
			scopes:         []string{},
			disableOffline: false,
			want:           "offline_access all-apis",
		},
		{
			name:           "single scope with offline_access",
			scopes:         []string{"dashboards"},
			disableOffline: false,
			want:           "offline_access dashboards",
		},
		{
			name:           "multiple scopes with offline_access",
			scopes:         []string{"files", "jobs", "mlflow:read"},
			disableOffline: false,
			want:           "offline_access files jobs mlflow:read",
		},
		{
			name:           "disable offline_access",
			scopes:         []string{"files", "jobs"},
			disableOffline: true,
			want:           "files jobs",
		},
		{
			name:           "nil scopes with disable offline_access",
			scopes:         nil,
			disableOffline: true,
			want:           "all-apis",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := t.Context()

			var scopeReceived, stateReceived string
			browserCalled := make(chan struct{})
			defer close(browserCalled)
			browser := func(redirect string) error {
				u, err := url.ParseRequestURI(redirect)
				if err != nil {
					return err
				}
				query := u.Query()
				scopeReceived = query.Get("scope")
				stateReceived = query.Get("state")
				browserCalled <- struct{}{}
				return nil
			}

			cache := &tokenStoreMock{
				store: func(key string, tok *oauth2.Token) error {
					return nil
				},
			}

			arg, err := NewBasicWorkspaceOAuthArgument(testWorkspaceHost)
			if err != nil {
				t.Fatalf("NewBasicWorkspaceOAuthArgument(): want no error, got %v", err)
			}

			var tokenResponse string
			if tt.disableOffline {
				tokenResponse = `access_token=token`
			} else {
				tokenResponse = `access_token=token&refresh_token=refresh`
			}

			opts := []PersistentAuthOption{
				WithTokenStore(cache),
				WithBrowser(browser),
				WithHttpClient(&http.Client{
					Transport: fixtures.SliceTransport{
						{
							Method:   "POST",
							Resource: testTokenEndpoint,
							Response: tokenResponse,
							ResponseHeaders: map[string][]string{
								"Content-Type": {"application/x-www-form-urlencoded"},
							},
						},
					},
				}),
				WithOAuthEndpointSupplier(MockOAuthEndpointSupplier{}),
				WithOAuthArgument(arg),
				WithDisableOfflineAccess(tt.disableOffline),
				WithScopes(tt.scopes),
			}

			p, err := NewPersistentAuth(ctx, opts...)
			if err != nil {
				t.Fatalf("NewPersistentAuth(): want no error, got %v", err)
			}
			defer p.Close()

			errc := make(chan error)
			defer close(errc)
			go func() {
				_, err := p.Challenge()
				errc <- err
			}()

			select {
			case <-browserCalled:
			case <-time.After(5 * time.Second):
				t.Fatal("timed out waiting for browser to be called")
			}

			if scopeReceived != tt.want {
				t.Errorf("scope: want %q, got %q", tt.want, scopeReceived)
			}

			resp, err := http.Get(fmt.Sprintf("http://%s?code=__CODE__&state=%s", p.redirectAddr, stateReceived))
			if err != nil {
				t.Fatalf("http.Get(): want no error, got %v", err)
			}
			defer resp.Body.Close()

			select {
			case err = <-errc:
			case <-time.After(5 * time.Second):
				t.Fatal("timed out waiting for Challenge() to complete")
			}
			if err != nil {
				t.Fatalf("p.Challenge(): want no error, got %v", err)
			}
		})
	}
}

func TestChallenge_Discovery(t *testing.T) {
	// Mock token server that responds to POST /oidc/v1/token.
	tokenServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("token server: want POST, got %s", r.Method)
		}
		if r.URL.Path != "/oidc/v1/token" {
			t.Errorf("token server: want path /oidc/v1/token, got %s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"access_token":"discovery-access-token","refresh_token":"discovery-refresh-token","token_type":"Bearer","expires_in":3600}`)
	}))
	defer tokenServer.Close()

	// The issuer is the mock server URL + /oidc.
	issuer := tokenServer.URL + "/oidc"

	browserOpened := make(chan string, 1)
	browserMock := func(u string) error {
		browserOpened <- u
		return nil
	}

	storedTokens := map[string]*oauth2.Token{}
	cacheMock := &tokenStoreMock{
		store: func(key string, tok *oauth2.Token) error {
			storedTokens[key] = tok
			return nil
		},
	}

	arg, err := NewBasicDiscoveryOAuthArgument("discovery-profile")
	if err != nil {
		t.Fatalf("NewBasicDiscoveryOAuthArgument(): %v", err)
	}

	p, err := NewPersistentAuth(
		t.Context(),
		WithTokenStore(cacheMock),
		WithBrowser(browserMock),
		WithHttpClient(tokenServer.Client()),
		WithOAuthEndpointSupplier(MockOAuthEndpointSupplier{}),
		WithOAuthArgument(arg),
		WithDiscoveryLogin(),
	)
	if err != nil {
		t.Fatalf("NewPersistentAuth(): %v", err)
	}
	defer p.Close()

	errc := make(chan error, 1)
	tokenc := make(chan *oauth2.Token, 1)
	go func() {
		token, err := p.Challenge()
		tokenc <- token
		errc <- err
	}()

	// Wait for browser to be called and extract state from the authorize URL.
	var state string
	select {
	case authURL := <-browserOpened:
		u, err := url.Parse(authURL)
		if err != nil {
			t.Fatalf("parsing auth URL: %v", err)
		}
		destURL := u.Query().Get("destination_url")
		dest, err := url.Parse(destURL)
		if err != nil {
			t.Fatalf("parsing destination_url: %v", err)
		}
		state = dest.Query().Get("state")
		if state == "" {
			t.Fatal("state is empty in authorize URL")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for browser to be called")
	}

	// Fire the callback with code, state, and iss.
	callbackURL := fmt.Sprintf("http://%s?code=test-code&state=%s&iss=%s",
		p.redirectAddr, url.QueryEscape(state), url.QueryEscape(issuer))
	resp, err := http.Get(callbackURL)
	if err != nil {
		t.Fatalf("callback GET: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("callback: want status 200, got %d", resp.StatusCode)
	}

	// Wait for Challenge to complete.
	select {
	case err := <-errc:
		if err != nil {
			t.Fatalf("Challenge(): %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for Challenge to complete")
	}

	// Verify discovered host was set on the argument.
	expectedHost, err := DeriveHostFromIssuer(issuer)
	if err != nil {
		t.Fatalf("DeriveHostFromIssuer(%q): %v", issuer, err)
	}
	if arg.GetDiscoveredHost() != expectedHost {
		t.Errorf("discovered host = %q, want %q", arg.GetDiscoveredHost(), expectedHost)
	}
	if len(storedTokens) != 0 {
		t.Fatalf("store count: want 0, got %d", len(storedTokens))
	}
	returnedToken := <-tokenc
	if returnedToken == nil {
		t.Fatal("returned token is nil")
	}
	if returnedToken.AccessToken != "discovery-access-token" {
		t.Errorf("access token = %q, want %q", returnedToken.AccessToken, "discovery-access-token")
	}
	if returnedToken.RefreshToken != "discovery-refresh-token" {
		t.Errorf("refresh token = %q, want %q", returnedToken.RefreshToken, "discovery-refresh-token")
	}
}

type deadlineRecordingTransport struct {
	http.RoundTripper
	deadlines []time.Time
}

func (transport *deadlineRecordingTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	if request.Method == http.MethodPost {
		deadline, ok := request.Context().Deadline()
		if !ok {
			return nil, errors.New("token request has no deadline")
		}
		transport.deadlines = append(transport.deadlines, deadline)
	}
	return transport.RoundTripper.RoundTrip(request)
}

func TestPersistentAuthRefresh_RetriesTransientProviderErrors(t *testing.T) {
	testCases := []struct {
		name               string
		firstStatus        int
		force              bool
		wantError          bool
		cancel             bool
		callerTimeout      time.Duration
		httpTimeout        time.Duration
		wantCallerDeadline bool
	}{
		{
			name:        "forced rate limit",
			firstStatus: http.StatusTooManyRequests,
			force:       true,
		},
		{
			name:        "expired rate limit",
			firstStatus: http.StatusTooManyRequests,
		},
		{
			name:        "forced gateway timeout",
			firstStatus: http.StatusGatewayTimeout,
			force:       true,
		},
		{
			name:        "invalid grant is not retried",
			firstStatus: http.StatusBadRequest,
			force:       true,
			wantError:   true,
		},
		{
			name:        "unavailable status is not added to retry policy",
			firstStatus: http.StatusServiceUnavailable,
			force:       true,
			wantError:   true,
		},
		{
			name:        "cancellation stops refresh",
			firstStatus: http.StatusTooManyRequests,
			force:       true,
			wantError:   true,
			cancel:      true,
		},
		{
			name:               "caller deadline is not shortened",
			firstStatus:        http.StatusTooManyRequests,
			force:              true,
			callerTimeout:      2 * time.Minute,
			wantCallerDeadline: true,
		},
		{
			name:          "HTTP timeout spans retries",
			firstStatus:   http.StatusTooManyRequests,
			force:         true,
			callerTimeout: 10 * time.Minute,
			httpTimeout:   2 * time.Minute,
		},
		{
			name:               "caller deadline limits HTTP timeout",
			firstStatus:        http.StatusTooManyRequests,
			force:              true,
			callerTimeout:      10 * time.Second,
			httpTimeout:        2 * time.Minute,
			wantCallerDeadline: true,
		},
		{
			name:        "immediate success",
			firstStatus: http.StatusOK,
			force:       true,
		},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			timeout := testCase.callerTimeout
			if timeout == 0 {
				timeout = 10 * time.Second
			}
			ctx, cancel := context.WithTimeout(t.Context(), timeout)
			defer cancel()
			var tokenRequests atomic.Int32
			// The provider is external; the CLI, SDK transport and token store run normally.
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if r.Method == http.MethodGet {
					fmt.Fprintf(w, `{"authorization_endpoint":"http://%s/authorize","token_endpoint":"http://%s/token"}`, r.Host, r.Host)
					return
				}
				if err := r.ParseForm(); err != nil {
					t.Errorf("token form: %v", err)
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				if r.Form.Get("grant_type") != "refresh_token" || r.Form.Get("refresh_token") != "fixture-refresh" || r.Form.Get("client_id") != "omnigent" {
					t.Errorf("refresh request changed the original grant or custom client")
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				if tokenRequests.Add(1) == 1 && testCase.firstStatus != http.StatusOK {
					if testCase.cancel {
						cancel()
					}
					w.WriteHeader(testCase.firstStatus)
					if testCase.firstStatus == http.StatusBadRequest {
						fmt.Fprint(w, `{"error":"invalid_grant","error_description":"Refresh token is invalid"}`)
					} else {
						fmt.Fprint(w, `{"error_code":"RESOURCE_EXHAUSTED","message":"fixture transient failure"}`)
					}
					return
				}
				fmt.Fprint(w, `{"access_token":"new-token","refresh_token":"rotated-refresh","token_type":"Bearer","expires_in":3600}`)
			}))
			defer server.Close()
			arg, err := NewProfileWorkspaceOAuthArgument(server.URL, "fixture-profile")
			require.NoError(t, err)
			store := storage.NewMemoryStore()
			require.NoError(t, store.Put(arg.GetCacheKey(), storage.Entry{Token: &oauth2.Token{
				AccessToken: "old-token", RefreshToken: "fixture-refresh", Expiry: time.Now().Add(-time.Hour),
			}}))
			transport := &deadlineRecordingTransport{RoundTripper: http.DefaultTransport}
			client := httpclient.NewApiClient(httpclient.ClientConfig{Transport: transport})
			p, err := NewPersistentAuth(ctx, WithTokenStore(store), WithOAuthArgument(arg), WithClientID("omnigent"),
				WithHttpClient(&http.Client{Transport: client, Timeout: testCase.httpTimeout}),
				WithOAuthEndpointSupplier(&BasicOAuthEndpointSupplier{Client: client}))
			require.NoError(t, err)
			defer p.Close()
			var token *oauth2.Token
			if testCase.force {
				token, err = p.ForceRefreshToken()
			} else {
				token, err = p.Token()
			}
			entry, storeErr := store.Lookup(arg.GetCacheKey())
			require.NoError(t, storeErr)
			require.NotNil(t, entry.Token)
			if testCase.wantError {
				assert.Error(t, err)
				if testCase.firstStatus == http.StatusBadRequest {
					_, invalidGrant := errors.AsType[*InvalidRefreshTokenError](err)
					assert.True(t, invalidGrant, "error=%v", err)
				}
				if testCase.cancel {
					assert.ErrorIs(t, err, context.Canceled)
				}
				assert.EqualValues(t, 1, tokenRequests.Load())
				assert.Equal(t, "old-token", entry.Token.AccessToken)
				return
			}
			require.NoError(t, err, "refresh failed after %d request(s)", tokenRequests.Load())
			require.NotNil(t, token)
			assert.Equal(t, "new-token", token.AccessToken)
			assert.Empty(t, token.RefreshToken)
			assert.Equal(t, "rotated-refresh", entry.Token.RefreshToken)
			wantRequests := int32(2)
			if testCase.firstStatus == http.StatusOK {
				wantRequests = 1
			}
			assert.Equal(t, wantRequests, tokenRequests.Load())
			if testCase.callerTimeout != 0 {
				require.Len(t, transport.deadlines, 2)
				assert.True(t, transport.deadlines[0].Equal(transport.deadlines[1]), "a retry must not restart the total HTTP budget")
				callerDeadline, _ := ctx.Deadline()
				if testCase.wantCallerDeadline {
					assert.True(t, callerDeadline.Equal(transport.deadlines[0]), "the caller deadline must be preserved")
				} else {
					assert.True(t, transport.deadlines[0].Before(callerDeadline), "the HTTP timeout must bound the total refresh")
				}
			}
		})
	}
}
