package auth

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/databricks/cli/libs/auth"
	"github.com/databricks/databricks-sdk-go/common/environment"
	"github.com/databricks/databricks-sdk-go/config"
	"github.com/databricks/databricks-sdk-go/config/credentials"
	sdkauth "github.com/databricks/databricks-sdk-go/config/experimental/auth"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/oauth2"
)

func TestAllAuthTypesFlagIsHidden(t *testing.T) {
	cmd := newTokenCommand(&auth.AuthArguments{})
	flag := cmd.Flag(allAuthTypesFlag)
	require.NotNil(t, flag)
	assert.True(t, flag.Hidden)
}

func TestNonInteractiveTokenWithoutAuthAttributesKeepsU2MPath(t *testing.T) {
	setHostMetadataResolver(t, func(context.Context, string) (*config.HostMetadata, error) { return nil, nil })
	// Without auth attributes, the chain doesn't run: ambient credentials,
	// such as those of `az login`, don't replace the user's login.
	cfg := &config.Config{
		Host:          "https://workspace.test",
		HTTPTransport: failOnCallTransport{},
		Credentials:   failOnConfigureStrategy{t: t},
		Loaders:       []config.Loader{noConfigLoader{}},
	}

	_, ok, err := nonInteractiveToken(t.Context(), cfg, time.Minute, false)
	assert.NoError(t, err)
	assert.False(t, ok)
}

// failOnConfigureStrategy fails the test if the credentials chain runs.
type failOnConfigureStrategy struct {
	t *testing.T
}

func (failOnConfigureStrategy) Name() string { return "fail-on-configure" }

func (s failOnConfigureStrategy) Configure(context.Context, *config.Config) (credentials.CredentialsProvider, error) {
	s.t.Error("the credentials chain ran")
	return nil, errors.New("the credentials chain ran")
}

// refreshTokenStrategy returns a token that also has a refresh token, as the
// Azure MSI token source can.
type refreshTokenStrategy struct{}

func (refreshTokenStrategy) Name() string { return "refresh-token-test" }

func (refreshTokenStrategy) Configure(context.Context, *config.Config) (credentials.CredentialsProvider, error) {
	ts := sdkauth.TokenSourceFn(func(context.Context) (*oauth2.Token, error) {
		return &oauth2.Token{AccessToken: "access", RefreshToken: "refresh", TokenType: "Bearer"}, nil
	})
	return credentials.NewOAuthCredentialsProviderFromTokenSource(ts), nil
}

func TestNonInteractiveTokenDropsRefreshToken(t *testing.T) {
	setHostMetadataResolver(t, func(context.Context, string) (*config.HostMetadata, error) { return nil, nil })
	cfg := &config.Config{
		Host:          "https://workspace.test",
		AuthType:      refreshTokenStrategy{}.Name(),
		Credentials:   refreshTokenStrategy{},
		HTTPTransport: failOnCallTransport{},
		Loaders:       []config.Loader{noConfigLoader{}},
	}

	tok, ok, err := nonInteractiveToken(t.Context(), cfg, time.Minute, false)
	require.NoError(t, err)
	assert.True(t, ok)
	assert.Equal(t, "access", tok.AccessToken)
	assert.Empty(t, tok.RefreshToken)
}

func TestNonInteractiveTokenRejectsForceRefreshForCachedAuthTypes(t *testing.T) {
	setHostMetadataResolver(t, func(context.Context, string) (*config.HostMetadata, error) { return nil, nil })
	cfg := &config.Config{
		Host:          "https://workspace.test",
		AuthType:      refreshTokenStrategy{}.Name(),
		Credentials:   refreshTokenStrategy{},
		HTTPTransport: failOnCallTransport{},
		Loaders:       []config.Loader{noConfigLoader{}},
	}

	_, ok, err := nonInteractiveToken(t.Context(), cfg, time.Minute, true)
	assert.True(t, ok)
	assert.EqualError(t, err, "--force-refresh is not supported for the refresh-token-test auth type, which can return a token from a cache that the CLI does not control. Run the command without --force-refresh")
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
	// RoundTrip runs outside the test goroutine, where require can't stop
	// the test.
	body, err := io.ReadAll(r.Body)
	if err != nil {
		return nil, err
	}
	form, err := url.ParseQuery(string(body))
	if err != nil {
		return nil, err
	}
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
	setHostMetadataResolver(t, func(context.Context, string) (*config.HostMetadata, error) { return nil, nil })
	azureEnvironment := environment.GetEnvironmentForHostname("workspace.azuredatabricks.net")
	cfg := &config.Config{
		Host: "https://workspace.test",
		// The Azure environment makes the .test host an Azure workspace.
		DatabricksEnvironment: &azureEnvironment,
		AzureClientID:         "test-client-id",
		AzureClientSecret:     "test-client-secret",
		AzureTenantID:         "test-tenant",
		HTTPTransport:         entraTokenTransport{t: t},
		Loaders:               []config.Loader{noConfigLoader{}},
	}
	tok, ok, err := nonInteractiveToken(t.Context(), cfg, time.Minute, false)
	require.NoError(t, err)
	assert.True(t, ok)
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

	_, ok, err := nonInteractiveToken(t.Context(), cfg, 10*time.Millisecond, false)
	assert.True(t, ok)
	assert.ErrorIs(t, err, context.DeadlineExceeded)
	assert.ErrorContains(t, err, "waiting for a token (--timeout 10ms)")
}
