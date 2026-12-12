package sdkgo

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"testing"

	cliauth "github.com/databricks/cli/libs/auth"
	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/databricks-sdk-go/config"
	sdkgoapierr "github.com/databricks/sdk-go/core/apierr"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDescribeAPIError(t *testing.T) {
	postReq := &http.Request{Method: http.MethodPost, URL: &url.URL{Path: "/api/2.0/x", RawQuery: "q=1"}}
	emptyPathReq := &http.Request{Method: http.MethodGet, URL: &url.URL{}}
	emptyMethodReq := &http.Request{URL: &url.URL{Path: "/api/2.0/x"}}

	for _, tc := range []struct {
		name string
		err  error
		want string
	}{
		{
			name: "not an API error",
			err:  errors.New("boom"),
			want: "boom",
		},
		{
			name: "has a message",
			err:  sdkgoapierr.FromHTTP(sdkgoapierr.HTTPInput{Request: postReq, StatusCode: 403, Body: []byte(`{"error_code": "PERMISSION_DENIED", "message": "no access"}`)}),
			want: "no access",
		},
		{
			name: "empty message with request",
			err:  sdkgoapierr.FromHTTP(sdkgoapierr.HTTPInput{Request: postReq, StatusCode: 500, Body: []byte(`{"error_code": "INTERNAL_ERROR"}`)}),
			want: "API request failed with 500 Internal Server Error (INTERNAL_ERROR) from POST /api/2.0/x",
		},
		{
			name: "empty message without request",
			err:  sdkgoapierr.FromHTTP(sdkgoapierr.HTTPInput{StatusCode: 500, Body: []byte(`{"error_code": "INTERNAL_ERROR"}`)}),
			want: "API request failed with 500 Internal Server Error (INTERNAL_ERROR)",
		},
		{
			name: "legacy integer error code",
			err:  sdkgoapierr.FromHTTP(sdkgoapierr.HTTPInput{Request: postReq, StatusCode: 400, Body: []byte(`{"error_code": 400}`)}),
			want: "API request failed with 400 Bad Request (400) from POST /api/2.0/x",
		},
		{
			name: "no error code",
			err:  sdkgoapierr.FromHTTP(sdkgoapierr.HTTPInput{StatusCode: 499, Body: []byte(`{}`)}),
			want: "API request failed with 499",
		},
		{
			name: "request missing path omits endpoint",
			err:  sdkgoapierr.FromHTTP(sdkgoapierr.HTTPInput{Request: emptyPathReq, StatusCode: 500, Body: []byte(`{}`)}),
			want: "API request failed with 500 Internal Server Error",
		},
		{
			name: "request missing method omits endpoint",
			err:  sdkgoapierr.FromHTTP(sdkgoapierr.HTTPInput{Request: emptyMethodReq, StatusCode: 500, Body: []byte(`{}`)}),
			want: "API request failed with 500 Internal Server Error",
		},
		{
			name: "whitespace message",
			err:  sdkgoapierr.FromHTTP(sdkgoapierr.HTTPInput{Request: postReq, StatusCode: 500, Body: []byte(`{"message": "\n"}`)}),
			want: "API request failed with 500 Internal Server Error from POST /api/2.0/x",
		},
		{
			name: "not an HTTP error",
			err:  &sdkgoapierr.APIError{},
			want: (&sdkgoapierr.APIError{}).Error(),
		},
		{
			name: "body isn't JSON",
			err:  sdkgoapierr.FromHTTP(sdkgoapierr.HTTPInput{Request: postReq, StatusCode: 502, Body: []byte(`<html></html>`)}),
			want: "API request failed with 502 Bad Gateway from POST /api/2.0/x",
		},
		{
			name: "wrapped with own text",
			err:  fmt.Errorf("creating thing: %w", sdkgoapierr.FromHTTP(sdkgoapierr.HTTPInput{StatusCode: 500})),
			want: "creating thing: " + sdkgoapierr.FromHTTP(sdkgoapierr.HTTPInput{StatusCode: 500}).Error(),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := describeAPIError(tc.err)
			assert.Equal(t, tc.want, got.Error())
			assert.ErrorIs(t, got, tc.err)
		})
	}
}

func TestNewCommandFormatsModularErrors(t *testing.T) {
	cfg := &config.Config{Host: "https://example.test", AuthType: cliauth.AuthTypePat}
	authLines := "\nHost:      https://example.test" +
		"\nAuth type: Personal Access Token (pat)" +
		"\n\nNext steps:"
	unauthGuidance := authLines +
		"\n  - Regenerate your access token" +
		"\n  - Check your identity: databricks auth describe" +
		"\n  - Consider setting up a profile: databricks auth login --profile <name>"
	forbidGuidance := authLines +
		"\n  - Verify you have the required permissions for this operation" +
		"\n  - Check your identity: databricks auth describe" +
		"\n  - Consider setting up a profile: databricks auth login --profile <name>"

	truncated := &url.Error{
		Op:  "Get",
		URL: "https://example.test/api/2.0/policies/clusters/get",
		Err: transportError{err: fmt.Errorf("response body: %w", io.ErrUnexpectedEOF)},
	}
	connErr := &url.Error{
		Op:  "Get",
		URL: "https://example.test/api/2.0/policies/clusters/list",
		Err: errors.New("connection refused"),
	}

	getReq := &http.Request{Method: http.MethodGet, URL: &url.URL{Path: "/api/2.0/policies/clusters/get"}}

	for _, tc := range []struct {
		name      string
		sdk       string
		err       error
		want      string
		wantChain error
	}{
		{
			name: "modular 400 with message",
			sdk:  "modular",
			err:  sdkgoapierr.FromHTTP(sdkgoapierr.HTTPInput{StatusCode: http.StatusBadRequest, Body: []byte(`{"message": "Invalid policy."}`)}),
			want: "Invalid policy.",
		},
		{
			name: "modular 401 with message",
			sdk:  "modular",
			err:  sdkgoapierr.FromHTTP(sdkgoapierr.HTTPInput{StatusCode: http.StatusUnauthorized, Body: []byte(`{"message": "Invalid token."}`)}),
			want: "Invalid token.\n" + unauthGuidance,
		},
		{
			name: "modular 403 without message",
			sdk:  "modular",
			err:  sdkgoapierr.FromHTTP(sdkgoapierr.HTTPInput{Request: getReq, StatusCode: http.StatusForbidden, Body: []byte(`{"error_code": "PERMISSION_DENIED"}`)}),
			want: "API request failed with 403 Forbidden (PERMISSION_DENIED) from GET /api/2.0/policies/clusters/get\n" + forbidGuidance,
		},
		{
			name: "modular wrapped 403 keeps wrapper text and adds guidance",
			sdk:  "modular",
			err:  fmt.Errorf("loading names: %w", sdkgoapierr.FromHTTP(sdkgoapierr.HTTPInput{StatusCode: http.StatusForbidden, Body: []byte(`{"message": "Denied."}`)})),
			want: "loading names: databricks-api error: Denied.\n" + forbidGuidance,
		},
		{
			name:      "modular bare transport error drops URL prefix",
			sdk:       "modular",
			err:       truncated,
			want:      "response body: unexpected EOF",
			wantChain: io.ErrUnexpectedEOF,
		},
		{
			name: "modular wrapped transport error keeps wrapper text",
			sdk:  "modular",
			err:  fmt.Errorf("loading names: %w", truncated),
			want: `loading names: Get "https://example.test/api/2.0/policies/clusters/get": response body: unexpected EOF`,
		},
		{
			name: "modular non-transport url error keeps URL prefix",
			sdk:  "modular",
			err:  connErr,
			want: `Get "https://example.test/api/2.0/policies/clusters/list": connection refused`,
		},
		{
			name: "legacy command does not rewrite sdk-go error",
			sdk:  "legacy",
			err:  sdkgoapierr.FromHTTP(sdkgoapierr.HTTPInput{StatusCode: http.StatusForbidden, Body: []byte(`{"message": "Denied."}`)}),
			want: "databricks-api error: Denied.",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			buildCmd := func() *cobra.Command {
				return &cobra.Command{
					Use:  "test",
					RunE: func(*cobra.Command, []string) error { return tc.err },
				}
			}
			buildCtx := env.Set(t.Context(), EnvVar, tc.sdk)
			cmd := newCommand(buildCtx, "cluster-policies", nil, buildCmd, buildCmd)
			cmd.SetContext(cmdctx.SetConfigUsed(t.Context(), cfg))

			got := cmd.RunE(cmd, nil)
			require.Error(t, got)
			assert.Equal(t, tc.want, got.Error())
			wantChain := tc.wantChain
			if wantChain == nil {
				wantChain = tc.err
			}
			assert.ErrorIs(t, got, wantChain)
		})
	}
}

func TestNewCommandReturnsNilOnModularSuccess(t *testing.T) {
	buildCmd := func() *cobra.Command {
		return &cobra.Command{
			Use:  "test",
			RunE: func(*cobra.Command, []string) error { return nil },
		}
	}
	cmd := newCommand(env.Set(t.Context(), EnvVar, "modular"), "cluster-policies", nil, buildCmd, buildCmd)
	cmd.SetContext(t.Context())
	assert.NoError(t, cmd.RunE(cmd, nil))
}
