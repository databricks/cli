package sdkgo

import (
	"context"
	"errors"
	"fmt"
	"io"
	"iter"
	"net/http"
	"net/url"
	"strconv"
	"testing"

	cliauth "github.com/databricks/cli/libs/auth"
	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/config"
	sdkgoapierr "github.com/databricks/sdk-go/core/apierr"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFormatCommandErrorDescribesAPIErrors(t *testing.T) {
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
			// FromHTTP makes no error of a 2xx or 3xx, and net/http hands a client no final
			// 1xx, so no response gives an error with a message below 400. The classic SDK
			// has no text below 400 either, so such an error keeps sdk-go's text.
			name: "status below 400",
			err:  sdkgoapierr.FromHTTP(sdkgoapierr.HTTPInput{Request: postReq, StatusCode: 101, Body: []byte(`{"message": "switching"}`)}),
			want: sdkgoapierr.FromHTTP(sdkgoapierr.HTTPInput{Request: postReq, StatusCode: 101, Body: []byte(`{"message": "switching"}`)}).Error(),
		},
		{
			name: "body isn't JSON",
			err:  sdkgoapierr.FromHTTP(sdkgoapierr.HTTPInput{Request: postReq, StatusCode: 502, Body: []byte(`<html></html>`)}),
			want: "<html></html>",
		},
		{
			name: "SCIM type without detail",
			err:  sdkgoapierr.FromHTTP(sdkgoapierr.HTTPInput{Request: postReq, StatusCode: 400, Body: []byte(`{"scimType": "invalidFilter"}`)}),
			want: "API request failed with 400 Bad Request from POST /api/2.0/x",
		},
		{
			name: "wrapped with own text",
			err:  fmt.Errorf("creating thing: %w", sdkgoapierr.FromHTTP(sdkgoapierr.HTTPInput{StatusCode: 500})),
			want: "creating thing: " + sdkgoapierr.FromHTTP(sdkgoapierr.HTTPInput{StatusCode: 500}).Error(),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := formatCommandError(t.Context(), tc.err)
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

// respondAs answers with status, a Content-Type of contentType and body. A Content-Length
// above the length of body makes the server close the connection after it, as a
// connection that drops mid-response does.
func respondAs(status int, contentType, body string, contentLength int) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", contentType)
		if contentLength > 0 {
			w.Header().Set("Content-Length", strconv.Itoa(contentLength))
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}
}

// wrapLikePrompt wraps err in the text of a command's name prompt.
func wrapLikePrompt(err error) error {
	return fmt.Errorf("failed to load names. Original error: %w", err)
}

// TestErrorsReadAsClassic sends each response to a classic and an sdk-go call and compares
// the text of their errors: alone, as a modular command returns it, and inside the name
// prompt's text, as NameToIDMap returns it.
func TestErrorsReadAsClassic(t *testing.T) {
	for _, tc := range []struct {
		name    string
		handler http.HandlerFunc
		// want is the text of the classic error, which the test checks first.
		want string
	}{
		{
			name:    "empty body",
			handler: respondAs(http.StatusBadRequest, "text/plain", "", 0),
			want:    "Bad Request",
		},
		{
			name:    "HTML",
			handler: respondAs(http.StatusBadRequest, "text/html", "<html><body><h1>Bad Request</h1></body></html>", 0),
			want:    "<html><body><h1>Bad Request</h1></body></html>",
		},
		{
			name:    "HTML with the message in <pre>",
			handler: respondAs(http.StatusBadRequest, "text/html", "<html><body><pre>The policy is locked.</pre></body></html>", 0),
			want:    "The policy is locked",
		},
		{
			name:    "plain text",
			handler: respondAs(http.StatusBadRequest, "text/plain", "The request was rejected.", 0),
			want:    "The request was rejected.",
		},
		{
			name:    "CODE: message",
			handler: respondAs(http.StatusBadRequest, "text/plain", "INVALID_STATE: The policy is locked.", 0),
			want:    "The policy is locked.",
		},
		{
			name:    "JSON array",
			handler: respondAs(http.StatusBadRequest, "application/json", `["an", "array"]`, 0),
			want:    `["an", "array"]`,
		},
		{
			name:    "SCIM with scimType",
			handler: respondAs(http.StatusBadRequest, "application/json", `{"detail": "Bad filter.", "scimType": "invalidFilter", "status": "400"}`, 0),
			want:    "invalidFilter Bad filter.",
		},
		{
			name:    "message and legacy error",
			handler: respondAs(http.StatusBadRequest, "application/json", `{"message": "new", "error": "legacy"}`, 0),
			want:    "legacy",
		},
		{
			name:    "truncated body",
			handler: respondAs(http.StatusOK, "application/json", `{"handle": 7, "na`, 100),
			want:    "response body: unexpected EOF",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := newTestServer(t)
			w, c := clients(t, server, &databricks.Config{})

			var classicErr, modularErr error
			server.record(func() { classicErr = createClassic(t.Context(), w) }, tc.handler)
			server.record(func() { modularErr = createModular(t.Context(), c) }, tc.handler)
			require.EqualError(t, classicErr, tc.want)
			require.Error(t, modularErr)
			_, isAPIError := errors.AsType[*sdkgoapierr.APIError](modularErr)

			bare := formatCommandError(t.Context(), modularErr)
			assert.Equal(t, classicErr.Error(), bare.Error())

			list := func(context.Context) iter.Seq2[*policy, error] {
				return Page[listPolicies](nil, modularErr, policies)
			}
			_, err := NameToIDMap(t.Context(), list, policyName, policyID, "Name")
			wrapped := formatCommandError(t.Context(), wrapLikePrompt(err))
			assert.Equal(t, wrapLikePrompt(classicErr).Error(), wrapped.Error())

			// The text changes, and the sdk-go error stays in the chain.
			for _, got := range []error{bare, wrapped} {
				_, ok := errors.AsType[*sdkgoapierr.APIError](got)
				assert.Equal(t, isAPIError, ok)
			}
		})
	}
}
