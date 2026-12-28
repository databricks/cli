package auth

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/config"
	sdkgoapierr "github.com/databricks/sdk-go/core/apierr"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBuildLoginCommandForResolvedConfig(t *testing.T) {
	tests := []struct {
		name string
		cfg  *config.Config
		want string
	}{
		{
			name: "profile with spaces",
			cfg:  &config.Config{Profile: "my profile"},
			want: "databricks auth login --profile 'my profile'",
		},
		{
			name: "profile that cannot be quoted",
			cfg:  &config.Config{Profile: "my\nprofile"},
		},
		{
			name: "host that does not support OAuth",
			cfg:  &config.Config{Host: "http://workspace.test"},
		},
		{
			name: "host already resolved without a discovery URL",
			cfg:  &config.Config{Host: "https://workspace.test"},
			want: "databricks auth login --host https://workspace.test",
		},
		{
			name: "unified host",
			cfg: &config.Config{
				Host:         "https://workspace.test",
				AccountID:    "account-id",
				DiscoveryURL: "https://workspace.test/oidc/accounts/account-id/.well-known/oauth-authorization-server",
			},
			want: "databricks auth login --host https://workspace.test --account-id account-id",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, BuildLoginCommandForResolvedConfig("linux", tt.cfg))
		})
	}
}

func TestBuildLoginCommandForResolvedConfigDoesNotDiscoverHost(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("building a login hint must not send a request")
		http.NotFound(w, r)
	}))
	t.Cleanup(server.Close)

	cfg := &config.Config{Host: server.URL}
	assert.Equal(t, "databricks auth login --host "+server.URL, BuildLoginCommandForResolvedConfig("linux", cfg))
}

func TestBuildDescribeCommand(t *testing.T) {
	assert.Equal(t,
		"databricks auth describe --profile my-profile",
		BuildDescribeCommand(&config.Config{Profile: "my-profile"}),
	)
	assert.Equal(t,
		"databricks auth describe",
		BuildDescribeCommand(&config.Config{Host: "https://example.com"}),
	)
	assert.Equal(t,
		"databricks auth describe",
		BuildDescribeCommand(&config.Config{}),
	)
}

func TestAuthTypeDisplayName(t *testing.T) {
	assert.Equal(t, "Personal Access Token (pat)", AuthTypeDisplayName("pat"))
	assert.Equal(t, "OAuth (databricks-cli)", AuthTypeDisplayName("databricks-cli"))
	assert.Equal(t, "Azure CLI (azure-cli)", AuthTypeDisplayName("azure-cli"))
	assert.Equal(t, "OAuth Machine-to-Machine (oauth-m2m)", AuthTypeDisplayName("oauth-m2m"))
	assert.Equal(t, "some-future-auth", AuthTypeDisplayName("some-future-auth"))
}

func TestEnrichAuthError_NonAPIError(t *testing.T) {
	cfg := &config.Config{Profile: "test", Host: "https://example.com"}
	original := errors.New("some random error")
	result := EnrichAuthError(t.Context(), cfg, original)
	assert.Equal(t, original, result)
}

func TestEnrichAuthError_NonAuthStatusCode(t *testing.T) {
	cfg := &config.Config{Profile: "test", Host: "https://example.com"}
	original := &apierr.APIError{StatusCode: 404, Message: "not found"}
	result := EnrichAuthError(t.Context(), cfg, original)
	assert.Equal(t, original, result)
}

func TestEnrichAuthError_PreservesOriginalError(t *testing.T) {
	cfg := &config.Config{Host: "https://example.com", AuthType: "pat"}
	original := &apierr.APIError{
		StatusCode: 403,
		ErrorCode:  "PERMISSION_DENIED",
		Message:    "User does not have permission",
	}
	result := EnrichAuthError(t.Context(), cfg, original)

	var unwrapped *apierr.APIError
	require.ErrorAs(t, result, &unwrapped)
	assert.Equal(t, 403, unwrapped.StatusCode)
	assert.Equal(t, "PERMISSION_DENIED", unwrapped.ErrorCode)
}

func TestEnrichAuthError(t *testing.T) {
	tests := []struct {
		name       string
		cfg        *config.Config
		statusCode int
		wantMsg    string
	}{
		{
			name: "401 with profile and databricks-cli auth",
			cfg: &config.Config{
				Host:     "https://my-workspace.cloud.databricks.com",
				Profile:  "dev",
				AuthType: AuthTypeDatabricksCli,
			},
			statusCode: 401,
			wantMsg: "test error message\n" +
				"\nProfile:   dev" +
				"\nHost:      https://my-workspace.cloud.databricks.com" +
				"\nAuth type: OAuth (databricks-cli)" +
				"\n\nNext steps:" +
				"\n  - Re-authenticate: databricks auth login --profile dev" +
				"\n  - Check your identity: databricks auth describe --profile dev",
		},
		{
			name: "401 with profile and pat auth",
			cfg: &config.Config{
				Host:     "https://my-workspace.cloud.databricks.com",
				Profile:  "dev",
				AuthType: AuthTypePat,
			},
			statusCode: 401,
			wantMsg: "test error message\n" +
				"\nProfile:   dev" +
				"\nHost:      https://my-workspace.cloud.databricks.com" +
				"\nAuth type: Personal Access Token (pat)" +
				"\n\nNext steps:" +
				"\n  - Regenerate your access token or run: databricks auth login --profile dev" +
				"\n  - Check your identity: databricks auth describe --profile dev",
		},
		{
			name: "401 with profile and azure-cli auth",
			cfg: &config.Config{
				Host:     "https://adb-123.azuredatabricks.net",
				Profile:  "azure",
				AuthType: AuthTypeAzureCli,
			},
			statusCode: 401,
			wantMsg: "test error message\n" +
				"\nProfile:   azure" +
				"\nHost:      https://adb-123.azuredatabricks.net" +
				"\nAuth type: Azure CLI (azure-cli)" +
				"\n\nNext steps:" +
				"\n  - Re-authenticate with Azure: az login" +
				"\n  - Check your identity: databricks auth describe --profile azure",
		},
		{
			name: "401 with profile and oauth-m2m auth",
			cfg: &config.Config{
				Host:     "https://my-workspace.cloud.databricks.com",
				Profile:  "sp",
				AuthType: AuthTypeOAuthM2M,
			},
			statusCode: 401,
			wantMsg: "test error message\n" +
				"\nProfile:   sp" +
				"\nHost:      https://my-workspace.cloud.databricks.com" +
				"\nAuth type: OAuth Machine-to-Machine (oauth-m2m)" +
				"\n\nNext steps:" +
				"\n  - Check your service principal client ID and secret" +
				"\n  - Check your identity: databricks auth describe --profile sp",
		},
		{
			name: "401 with profile and basic auth",
			cfg: &config.Config{
				Host:     "https://my-workspace.cloud.databricks.com",
				Profile:  "basic-profile",
				AuthType: AuthTypeBasic,
			},
			statusCode: 401,
			wantMsg: "test error message\n" +
				"\nProfile:   basic-profile" +
				"\nHost:      https://my-workspace.cloud.databricks.com" +
				"\nAuth type: Basic" +
				"\n\nNext steps:" +
				"\n  - Check your username/password or run: databricks auth login --profile basic-profile" +
				"\n  - Check your identity: databricks auth describe --profile basic-profile",
		},
		{
			name: "401 with unknown auth type falls back to raw name",
			cfg: &config.Config{
				Host:     "https://my-workspace.cloud.databricks.com",
				Profile:  "dev",
				AuthType: "some-future-auth",
			},
			statusCode: 401,
			wantMsg: "test error message\n" +
				"\nProfile:   dev" +
				"\nHost:      https://my-workspace.cloud.databricks.com" +
				"\nAuth type: some-future-auth" +
				"\n\nNext steps:" +
				"\n  - Check your authentication credentials" +
				"\n  - Check your identity: databricks auth describe --profile dev",
		},
		{
			name: "403 with profile",
			cfg: &config.Config{
				Host:     "https://my-workspace.cloud.databricks.com",
				Profile:  "dev",
				AuthType: AuthTypePat,
			},
			statusCode: 403,
			wantMsg: "test error message\n" +
				"\nProfile:   dev" +
				"\nHost:      https://my-workspace.cloud.databricks.com" +
				"\nAuth type: Personal Access Token (pat)" +
				"\n\nNext steps:" +
				"\n  - Verify you have the required permissions for this operation" +
				"\n  - Check your identity: databricks auth describe --profile dev",
		},
		{
			name: "401 without profile (env var auth)",
			cfg: &config.Config{
				Host:     "https://my-workspace.cloud.databricks.com",
				AuthType: AuthTypePat,
			},
			statusCode: 401,
			wantMsg: "test error message\n" +
				"\nHost:      https://my-workspace.cloud.databricks.com" +
				"\nAuth type: Personal Access Token (pat)" +
				"\n\nNext steps:" +
				"\n  - Regenerate your access token" +
				"\n  - Check your identity: databricks auth describe" +
				"\n  - Consider setting up a profile: databricks auth login --profile <name>",
		},
		{
			name: "403 without profile (env var auth)",
			cfg: &config.Config{
				Host:     "https://my-workspace.cloud.databricks.com",
				AuthType: AuthTypePat,
			},
			statusCode: 403,
			wantMsg: "test error message\n" +
				"\nHost:      https://my-workspace.cloud.databricks.com" +
				"\nAuth type: Personal Access Token (pat)" +
				"\n\nNext steps:" +
				"\n  - Verify you have the required permissions for this operation" +
				"\n  - Check your identity: databricks auth describe" +
				"\n  - Consider setting up a profile: databricks auth login --profile <name>",
		},
		{
			name: "401 with account host and no profile",
			cfg: &config.Config{
				Host:      "https://accounts.cloud.databricks.com",
				AccountID: "abc123",
				AuthType:  AuthTypeDatabricksCli,
			},
			statusCode: 401,
			wantMsg: "test error message\n" +
				"\nHost:      https://accounts.cloud.databricks.com" +
				"\nAuth type: OAuth (databricks-cli)" +
				"\n\nNext steps:" +
				"\n  - Re-authenticate: databricks auth login --host https://accounts.cloud.databricks.com --account-id abc123" +
				"\n  - Check your identity: databricks auth describe" +
				"\n  - Consider setting up a profile: databricks auth login --profile <name>",
		},
		{
			name: "401 with unified host (resolved DiscoveryURL) and no profile",
			cfg: &config.Config{
				Host:         "https://unified.cloud.databricks.com",
				AccountID:    "acc-123",
				WorkspaceID:  "ws-456",
				AuthType:     AuthTypeDatabricksCli,
				DiscoveryURL: "https://unified.cloud.databricks.com/oidc/accounts/acc-123/.well-known/oauth-authorization-server",
			},
			statusCode: 401,
			wantMsg: "test error message\n" +
				"\nHost:      https://unified.cloud.databricks.com" +
				"\nAuth type: OAuth (databricks-cli)" +
				"\n\nNext steps:" +
				"\n  - Re-authenticate: databricks auth login --host https://unified.cloud.databricks.com --account-id acc-123" +
				"\n  - Check your identity: databricks auth describe" +
				"\n  - Consider setting up a profile: databricks auth login --profile <name>",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			original := &apierr.APIError{
				StatusCode: tt.statusCode,
				ErrorCode:  "TEST_ERROR",
				Message:    "test error message",
			}

			result := EnrichAuthError(t.Context(), tt.cfg, original)
			assert.Equal(t, tt.wantMsg, result.Error())
		})
	}
}

func TestAppendAccountHostHint(t *testing.T) {
	tests := []struct {
		name string
		cfg  *config.Config
		want string
	}{
		{
			name: "account console host with profile",
			cfg:  &config.Config{Host: "https://accounts.test", Profile: "acc"},
			want: "base error\n\n" +
				"Note: profile \"acc\" points to a Databricks account console host (https://accounts.test), which serves only account-level APIs.\n" +
				"Workspace commands need a workspace host: run `databricks auth login --host https://<workspace-url>`, or use `databricks account ...` commands with this profile",
		},
		{
			name: "account console host without profile",
			cfg:  &config.Config{Host: "https://accounts.test"},
			want: "base error\n\n" +
				"Note: this configuration points to a Databricks account console host (https://accounts.test), which serves only account-level APIs.\n" +
				"Workspace commands need a workspace host: run `databricks auth login --host https://<workspace-url>`, or use `databricks account ...` commands",
		},
		{
			name: "workspace host is left unchanged",
			cfg:  &config.Config{Host: "https://adb-123.test", Profile: "ws"},
			want: "base error",
		},
		{
			name: "empty host is left unchanged",
			cfg:  &config.Config{},
			want: "base error",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := AppendAccountHostHint(tt.cfg, errors.New("base error"))
			assert.Equal(t, tt.want, result.Error())
		})
	}
}

func TestAppendAccountHostHintPreservesErrorChain(t *testing.T) {
	cfg := &config.Config{Host: "https://accounts.test", Profile: "acc"}
	original := &apierr.APIError{StatusCode: 400, Message: "Unable to load OAuth Config"}

	result := AppendAccountHostHint(cfg, original)

	var unwrapped *apierr.APIError
	require.ErrorAs(t, result, &unwrapped)
	assert.Equal(t, 400, unwrapped.StatusCode)
}

func TestAppendAccountHostHintComposesWithEnrichAuthError(t *testing.T) {
	cfg := &config.Config{Host: "https://accounts.test", Profile: "acc", AuthType: AuthTypePat}
	original := &apierr.APIError{StatusCode: 403, Message: "permission denied"}

	// Same composition order as cmd/root.Execute: enrichment first, hint last.
	result := AppendAccountHostHint(cfg, EnrichAuthError(t.Context(), cfg, original))

	msg := result.Error()
	assert.Contains(t, msg, "permission denied")
	assert.Contains(t, msg, "Next steps:")
	assert.Contains(t, msg, "Note: profile \"acc\" points to a Databricks account console host")
	assert.Less(t, strings.Index(msg, "Next steps:"), strings.Index(msg, "Note:"))
}

func TestEnrichAuthError_SDKGo(t *testing.T) {
	cfg := &config.Config{Host: "https://example.test", AuthType: AuthTypePat}

	t.Run("401 adds reauth guidance", func(t *testing.T) {
		original := sdkgoapierr.FromHTTP(sdkgoapierr.HTTPInput{StatusCode: http.StatusUnauthorized, Body: []byte(`{"message": "Invalid token."}`)})
		got := EnrichAuthError(t.Context(), cfg, original)
		assert.EqualError(t, got, "databricks-api error: Invalid token.\n"+
			"\nHost:      https://example.test"+
			"\nAuth type: Personal Access Token (pat)"+
			"\n\nNext steps:"+
			"\n  - Regenerate your access token"+
			"\n  - Check your identity: databricks auth describe"+
			"\n  - Consider setting up a profile: databricks auth login --profile <name>")
		assert.ErrorIs(t, got, original)
	})

	t.Run("wrapped 403 adds permission guidance", func(t *testing.T) {
		original := sdkgoapierr.FromHTTP(sdkgoapierr.HTTPInput{StatusCode: http.StatusForbidden, Body: []byte(`{"message": "Denied."}`)})
		wrapped := fmt.Errorf("loading names: %w", original)
		got := EnrichAuthError(t.Context(), cfg, wrapped)
		assert.EqualError(t, got, "loading names: databricks-api error: Denied.\n"+
			"\nHost:      https://example.test"+
			"\nAuth type: Personal Access Token (pat)"+
			"\n\nNext steps:"+
			"\n  - Verify you have the required permissions for this operation"+
			"\n  - Check your identity: databricks auth describe"+
			"\n  - Consider setting up a profile: databricks auth login --profile <name>")
		assert.ErrorIs(t, got, original)
	})

	t.Run("non-auth status is unchanged", func(t *testing.T) {
		original := sdkgoapierr.FromHTTP(sdkgoapierr.HTTPInput{StatusCode: http.StatusBadRequest, Body: []byte(`{"message": "Bad input."}`)})
		assert.Equal(t, original, EnrichAuthError(t.Context(), cfg, original))
	})
}
