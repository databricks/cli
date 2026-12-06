package root

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/sdkerr"
	"github.com/databricks/cli/libs/sdkgo"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/config"
	"github.com/databricks/databricks-sdk-go/config/credentials"
	classicfiles "github.com/databricks/databricks-sdk-go/service/files"
	files "github.com/databricks/sdk-go/files/v2"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// runCall runs call as the RunE of a command with w's config and client on its context, as
// MustWorkspaceClient sets them, and returns what the CLI prints, its exit status and the
// error of the call.
func runCall(t *testing.T, w *databricks.WorkspaceClient, call func(context.Context) error) (string, int, error) {
	var callErr error
	cmd := &cobra.Command{
		Use:           "test",
		SilenceUsage:  true,
		SilenceErrors: true,
		PersistentPreRunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmdctx.SetConfigUsed(cmd.Context(), w.Config)
			cmd.SetContext(cmdctx.SetWorkspaceClient(ctx, w))
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			callErr = call(cmd.Context())
			return callErr
		},
	}
	stderr := &bytes.Buffer{}
	cmd.SetErr(stderr)
	err := execute(t.Context(), cmd, nil)
	return stderr.String(), ExitStatus(err), callErr
}

func TestSDKsRenderErrorResponsesAlike(t *testing.T) {
	for _, tc := range []struct {
		name        string
		status      int
		contentType string
		body        string
		// credentials authenticate the requests, a token when nil.
		credentials config.CredentialsStrategy
		// wantFirstLine is the first line that both SDKs print.
		wantFirstLine string
	}{
		{
			name:          "404 RESOURCE_DOES_NOT_EXIST",
			status:        http.StatusNotFound,
			contentType:   "application/json",
			body:          `{"error_code": "RESOURCE_DOES_NOT_EXIST", "message": "No file or directory exists on path /a."}`,
			wantFirstLine: "Error: No file or directory exists on path /a.",
		},
		{
			name:          "404 without a body",
			status:        http.StatusNotFound,
			wantFirstLine: "Error: Not Found",
		},
		{
			name:          "403 PERMISSION_DENIED",
			status:        http.StatusForbidden,
			contentType:   "application/json",
			body:          `{"error_code": "PERMISSION_DENIED", "message": "User does not have permission to write /a."}`,
			wantFirstLine: "Error: User does not have permission to write /a.",
		},
		{
			name:        "400 INVALID_PARAMETER_VALUE with details",
			status:      http.StatusBadRequest,
			contentType: "application/json",
			body: `{"error_code": "INVALID_PARAMETER_VALUE", "message": "Path must be absolute: a", "details": [` +
				`{"@type": "type.googleapis.com/google.rpc.ErrorInfo", "reason": "RELATIVE_PATH", "domain": "dbfs.databricks.com"}]}`,
			wantFirstLine: "Error: Path must be absolute: a",
		},
		{
			name:          "401 with the auth guidance",
			status:        http.StatusUnauthorized,
			contentType:   "application/json",
			body:          `{"error_code": "UNAUTHENTICATED", "message": "Invalid access token."}`,
			wantFirstLine: "Error: Invalid access token.",
		},
		{
			name:          "500 with an HTML body",
			status:        http.StatusInternalServerError,
			contentType:   "text/html",
			body:          `<html><body><pre>Internal error happened.</pre></body></html>`,
			wantFirstLine: "Error: Internal error happened",
		},
		{
			name:          "502 with a proxy's HTML page",
			status:        http.StatusBadGateway,
			contentType:   "text/html",
			body:          `<html><body><h1>502 Bad Gateway</h1></body></html>`,
			wantFirstLine: "Error: <html><body><h1>502 Bad Gateway</h1></body></html>",
		},
		{
			name:          "400 with an empty body",
			status:        http.StatusBadRequest,
			wantFirstLine: "Error: Bad Request",
		},
		{
			name:          "400 with an empty JSON object",
			status:        http.StatusBadRequest,
			contentType:   "application/json",
			body:          `{}`,
			wantFirstLine: "Error: API request failed with 400 Bad Request from POST /api/2.0/dbfs/create",
		},
		{
			name:          "credentials that fail",
			credentials:   failingCredentials{},
			wantFirstLine: "Error: failed during request visitor: token refresh failed",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				// Config resolution asks for the host's metadata.
				if r.URL.Path == "/.well-known/databricks-config" {
					_, _ = w.Write([]byte(`{}`))
					return
				}
				if tc.contentType != "" {
					w.Header().Set("Content-Type", tc.contentType)
				}
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			t.Cleanup(server.Close)

			cfg := &databricks.Config{Host: server.URL, Token: "test-token"}
			if tc.credentials != nil {
				cfg = &databricks.Config{Host: server.URL, Credentials: tc.credentials}
			}
			w, err := databricks.NewWorkspaceClient(cfg)
			require.NoError(t, err)
			opts, err := sdkgo.Options(w.Config)
			require.NoError(t, err)
			c, err := files.NewClient(t.Context(), opts...)
			require.NoError(t, err)

			classicOut, classicStatus, classicErr := runCall(t, w, func(ctx context.Context) error {
				_, err := w.Dbfs.Create(ctx, classicfiles.Create{Path: "/a"})
				return err
			})
			modularOut, modularStatus, modularErr := runCall(t, w, func(ctx context.Context) error {
				path := "/a"
				_, err := c.Create(ctx, files.CreateRequest{Path: &path})
				return err
			})

			assert.Equal(t, tc.wantFirstLine, firstLine(classicOut))
			assert.Equal(t, classicOut, modularOut)
			assert.Equal(t, 1, classicStatus)
			assert.Equal(t, classicStatus, modularStatus)
			assert.Equal(t, diag.FromErr(classicErr), diag.FromErr(modularErr))
			assert.Equal(t, apierr.IsMissing(classicErr), sdkerr.IsMissing(modularErr))
		})
	}
}

// failingCredentials resolve, as the CLI's credentials do before a command runs, and then fail
// to authenticate each request, as an expired refresh token does.
type failingCredentials struct{}

func (failingCredentials) Name() string { return "failing" }

func (failingCredentials) Configure(context.Context, *config.Config) (credentials.CredentialsProvider, error) {
	return credentials.CredentialsProviderFn(func(*http.Request) error {
		return errors.New("token refresh failed")
	}), nil
}

func firstLine(s string) string {
	line, _, _ := bytes.Cut([]byte(s), []byte("\n"))
	return string(line)
}

func TestSDKsAddTheSameAuthGuidance(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/.well-known/databricks-config" {
			_, _ = w.Write([]byte(`{}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error_code": "UNAUTHENTICATED", "message": "Invalid access token."}`))
	}))
	t.Cleanup(server.Close)

	w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "test-token"})
	require.NoError(t, err)
	opts, err := sdkgo.Options(w.Config)
	require.NoError(t, err)
	c, err := files.NewClient(t.Context(), opts...)
	require.NoError(t, err)

	out, _, _ := runCall(t, w, func(ctx context.Context) error {
		path := "/a"
		_, err := c.Create(ctx, files.CreateRequest{Path: &path})
		return err
	})
	assert.Equal(t, `Error: Invalid access token.

Host:      `+server.URL+`
Auth type: Personal Access Token (pat)

Next steps:
  - Regenerate your access token
  - Check your identity: databricks auth describe
  - Consider setting up a profile: databricks auth login --profile <name>
`, out)
}
