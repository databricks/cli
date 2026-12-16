package auth

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/databricks/cli/libs/auth"
	"github.com/databricks/databricks-sdk-go/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAllAuthTypesFlagIsHidden(t *testing.T) {
	cmd := newTokenCommand(&auth.AuthArguments{})
	flag := cmd.Flag(allAuthTypesFlag)
	require.NotNil(t, flag)
	assert.True(t, flag.Hidden)
}

func TestUsesNonInteractiveAuth(t *testing.T) {
	tests := []struct {
		name string
		cfg  *config.Config
		want bool
	}{
		{
			name: "databricks-cli auth type with a client secret",
			cfg: &config.Config{
				AuthType:     "databricks-cli",
				ClientID:     "id",
				ClientSecret: "secret",
			},
			want: false,
		},
		{
			name: "oauth-m2m auth type",
			cfg:  &config.Config{AuthType: "oauth-m2m"},
			want: true,
		},
		{
			name: "github-oidc auth type",
			cfg:  &config.Config{AuthType: "github-oidc"},
			want: true,
		},
		{
			name: "client secret without an auth type",
			cfg: &config.Config{
				ClientID:     "id",
				ClientSecret: "secret",
			},
			want: true,
		},
		{
			name: "Azure client secret without an auth type",
			cfg: &config.Config{
				AzureClientID:     "id",
				AzureClientSecret: "secret",
				AzureTenantID:     "tenant",
			},
			want: true,
		},
		{
			name: "client ID without a secret or an auth type",
			cfg:  &config.Config{ClientID: "id"},
			want: false,
		},
		{
			name: "host only",
			cfg:  &config.Config{Host: "https://workspace.test"},
			want: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, usesNonInteractiveAuth(tt.cfg))
		})
	}
}

// entraTokenTransport answers the Microsoft Entra ID token requests of the
// azure-client-secret auth type. The local test server can't serve them
// because the SDK sends them to the fixed login.microsoftonline.com host.
type entraTokenTransport struct {
	t *testing.T
}

func (tr entraTokenTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Host != "login.microsoftonline.com" || r.URL.Path != "/test-tenant/oauth2/token" {
		return &http.Response{StatusCode: http.StatusNotFound, Body: http.NoBody, Request: r}, nil
	}
	body, err := io.ReadAll(r.Body)
	require.NoError(tr.t, err)
	form, err := url.ParseQuery(string(body))
	require.NoError(tr.t, err)
	assert.Equal(tr.t, "client_credentials", form.Get("grant_type"))

	clientID, clientSecret, ok := r.BasicAuth()
	if !ok {
		clientID, clientSecret = form.Get("client_id"), form.Get("client_secret")
	}
	assert.Equal(tr.t, "test-client-id", clientID)
	assert.Equal(tr.t, "test-client-secret", clientSecret)

	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": {"application/json"}},
		Body:       io.NopCloser(bytes.NewBufferString(`{"access_token": "entra-token", "token_type": "Bearer", "expires_in": "3600"}`)),
		Request:    r,
	}, nil
}

func TestNonInteractiveTokenAzureClientSecret(t *testing.T) {
	// No host metadata: the test must not resolve the real host name.
	setHostMetadataResolver(t, func(context.Context, string) (*config.HostMetadata, error) { return nil, nil })
	cfg := &config.Config{
		Host:              "https://adb-1234567890123456.7.azuredatabricks.net",
		AzureClientID:     "test-client-id",
		AzureClientSecret: "test-client-secret",
		AzureTenantID:     "test-tenant",
		HTTPTransport:     entraTokenTransport{t: t},
		Loaders:           []config.Loader{noConfigLoader{}},
	}
	require.NoError(t, cfg.EnsureResolved())
	require.True(t, usesNonInteractiveAuth(cfg))

	tok, err := nonInteractiveToken(t.Context(), cfg, time.Minute)
	require.NoError(t, err)
	assert.Equal(t, "entra-token", tok.AccessToken)
	assert.Equal(t, "Bearer", tok.TokenType)
	assert.False(t, tok.Expiry.IsZero())
}

// blockingTransport never answers until the test ends.
type blockingTransport struct {
	release chan struct{}
}

func (tr blockingTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	<-tr.release
	return nil, http.ErrServerClosed
}

func TestNonInteractiveTokenTimeout(t *testing.T) {
	setHostMetadataResolver(t, func(context.Context, string) (*config.HostMetadata, error) { return nil, nil })
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	cfg := &config.Config{
		Host:          "https://workspace.test",
		AuthType:      "oauth-m2m",
		ClientID:      "test-client-id",
		ClientSecret:  "test-client-secret",
		HTTPTransport: blockingTransport{release: release},
		Loaders:       []config.Loader{noConfigLoader{}},
	}

	_, err := nonInteractiveToken(t.Context(), cfg, 10*time.Millisecond)
	assert.EqualError(t, err, "timed out after 10ms waiting for a token")
}
