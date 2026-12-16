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
	"github.com/databricks/databricks-sdk-go/common/environment"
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

func TestNonInteractiveTokenKeepsU2MPathForDatabricksCLI(t *testing.T) {
	cfg := &config.Config{
		Host:          "https://workspace.test",
		AuthType:      "databricks-cli",
		HTTPTransport: failOnCallTransport{},
		Loaders:       []config.Loader{noConfigLoader{}},
	}
	setHostMetadataResolver(t, func(context.Context, string) (*config.HostMetadata, error) { return nil, nil })

	_, ok, err := nonInteractiveToken(t.Context(), cfg, time.Minute)
	require.NoError(t, err)
	assert.False(t, ok)
}

func TestNonInteractiveTokenRejectsPAT(t *testing.T) {
	cfg := &config.Config{
		Host:          "https://workspace.test",
		Token:         "dapi-test",
		HTTPTransport: failOnCallTransport{},
		Loaders:       []config.Loader{noConfigLoader{}},
	}
	setHostMetadataResolver(t, func(context.Context, string) (*config.HostMetadata, error) { return nil, nil })

	_, ok, err := nonInteractiveToken(t.Context(), cfg, time.Minute)
	assert.True(t, ok)
	assert.ErrorContains(t, err, "OAuth Token not supported for current auth type pat")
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
	tok, ok, err := nonInteractiveToken(t.Context(), cfg, time.Minute)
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

	_, ok, err := nonInteractiveToken(t.Context(), cfg, 10*time.Millisecond)
	assert.True(t, ok)
	assert.ErrorIs(t, err, context.DeadlineExceeded)
	assert.ErrorContains(t, err, "waiting for a token (--timeout 10ms)")
}
