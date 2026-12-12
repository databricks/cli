package phases

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/env"
	"github.com/databricks/cli/libs/diag"
	libsenv "github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/logdiag"
	"github.com/databricks/cli/libs/retry"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/httpclient"
	"github.com/databricks/databricks-sdk-go/service/iam"
	coreapierr "github.com/databricks/sdk-go/core/apierr"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestErrorClass(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want string
	}{
		{
			name: "not implemented",
			err:  &apierr.APIError{StatusCode: 501},
			want: errorClassUser,
		},
		{
			name: "rate limited",
			err:  &apierr.APIError{StatusCode: 429},
			want: errorClassService,
		},
		{
			name: "quota exceeded",
			err:  fmt.Errorf("creating cluster: %w", &apierr.APIError{StatusCode: 429, ErrorCode: "REQUEST_LIMIT_EXCEEDED"}),
			want: errorClassUser,
		},
		{
			name: "resource exhausted",
			err:  &apierr.APIError{StatusCode: 429, ErrorCode: "RESOURCE_EXHAUSTED"},
			want: errorClassService,
		},
		{
			name: "core API rate limited",
			err:  coreapierr.FromHTTPError(429, nil, nil),
			want: errorClassService,
		},
		{
			name: "core API quota exceeded",
			err:  coreapierr.FromHTTPError(429, nil, []byte(`{"error_code": "REQUEST_LIMIT_EXCEEDED"}`)),
			want: errorClassUser,
		},
		{
			name: "rate limited by error code",
			err:  &apierr.APIError{StatusCode: 429, ErrorCode: "TOO_MANY_REQUESTS"},
			want: errorClassService,
		},
		{
			name: "user error over a conflict's server error",
			err:  fmt.Errorf("resources.schemas.foo: %w", logdiag.UserError{Err: &apierr.APIError{StatusCode: 504}}),
			want: errorClassUser,
		},
		{
			name: "user error over unexpected EOF",
			err:  logdiag.UserError{Err: fmt.Errorf("response body: %w", io.ErrUnexpectedEOF)},
			want: errorClassUser,
		},
		{
			name: "request timeout",
			err:  &apierr.APIError{StatusCode: 408},
			want: errorClassService,
		},
		{
			name: "wrapped server error",
			err:  fmt.Errorf("cannot create resources.jobs.foo: %w", &apierr.APIError{StatusCode: 503}),
			want: errorClassService,
		},
		{
			name: "wrapped files API server error",
			err:  fmt.Errorf("unable to import foo.whl: %w", coreapierr.FromHTTPError(503, nil, nil)),
			want: errorClassService,
		},
		{
			name: "OAuth token sentinel for a server error",
			err:  fmt.Errorf("refreshing token: %w", apierr.ErrTemporarilyUnavailable),
			want: errorClassService,
		},
		{
			name: "OAuth token sentinel for not implemented",
			err:  fmt.Errorf("refreshing token: %w", apierr.ErrNotImplemented),
			want: errorClassUser,
		},
		{
			name: "OAuth token sentinel for backend canceled",
			err:  fmt.Errorf("refreshing token: %w", apierr.ErrCancelled),
			want: errorClassService,
		},
		{
			name: "OAuth server error",
			err: &url.Error{
				Op:  "Post",
				URL: "https://accounts.test/oidc/v1/token",
				Err: &httpclient.HttpError{
					Response: &http.Response{StatusCode: http.StatusBadGateway},
					Message:  "Bad Gateway",
				},
			},
			want: errorClassService,
		},
		{
			name: "inactivity timeout",
			err: &url.Error{
				Op:  "Post",
				URL: "https://host.test",
				Err: errors.New("request timed out after 1m30s of inactivity"),
			},
			want: errorClassService,
		},
		{
			name: "connection lost",
			err: &url.Error{
				Op:  "Post",
				URL: "https://host.test",
				Err: errors.New("http2: client connection lost"),
			},
			want: errorClassService,
		},
		{
			name: "backend canceled",
			err:  &apierr.APIError{StatusCode: 499, ErrorCode: "CANCELLED"},
			want: errorClassService,
		},
		{
			name: "stream reset",
			err:  fmt.Errorf("response body: %w", errors.New("stream error: stream ID 5; INTERNAL_ERROR; received from peer")),
			want: errorClassService,
		},
		{
			name: "build output quoting stream reset",
			err:  logdiag.UserError{Err: fmt.Errorf("build failed artifact, error: %w, output: %s", errors.New("exit status 1"), "stream error: stream ID 7; INTERNAL_ERROR; received from peer")},
			want: errorClassUser,
		},
		{
			name: "unexpected EOF reading response body",
			err:  fmt.Errorf("response body: %w", io.ErrUnexpectedEOF),
			want: errorClassService,
		},
		{
			name: "unexpected EOF reading response body in HTTP client",
			err:  fmt.Errorf("failed to read response body: %w", io.ErrUnexpectedEOF),
			want: errorClassService,
		},
		{
			name: "unexpected EOF downloading a file",
			err:  retry.CutBodyError{Err: fmt.Errorf("reading state.json: %w", io.ErrUnexpectedEOF)},
			want: errorClassService,
		},
		{
			name: "unexpected EOF parsing plan file",
			err:  fmt.Errorf("parsing plan JSON: %w", io.ErrUnexpectedEOF),
			want: errorClassUser,
		},
		{
			name: "unexpected EOF decoding variable overrides",
			err:  fmt.Errorf("error decoding JSON at variable-overrides.json: %w", io.ErrUnexpectedEOF),
			want: errorClassUser,
		},
		{
			name: "unexpected EOF",
			err:  &url.Error{Op: "Get", URL: "https://host.test", Err: errors.New("unexpected EOF")},
			want: errorClassService,
		},
		{
			name: "API error quoting stream reset",
			err:  &apierr.APIError{StatusCode: 400, Message: "stream error: stream ID 5; INTERNAL_ERROR"},
			want: errorClassUser,
		},
		{
			name: "permission denied",
			err:  &apierr.APIError{StatusCode: 403},
			want: errorClassUser,
		},
		{
			name: "other network error",
			err: &url.Error{
				Op:  "Post",
				URL: "https://host.test",
				Err: errors.New("no such host"),
			},
			want: errorClassUser,
		},
		{
			name: "not an API error",
			err:  errors.New("reference does not exist"),
			want: errorClassUser,
		},
		{
			name: "no error to inspect",
			want: errorClassUser,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			assert.Equal(t, c.want, errorClass(c.err))
		})
	}
}

func TestWriteDeployResultOnExitClassifiesAllLoggedErrors(t *testing.T) {
	cases := []struct {
		name   string
		causes []error
		want   string
	}{
		{
			name: "service then user API error",
			causes: []error{
				&apierr.APIError{StatusCode: 503},
				&apierr.APIError{StatusCode: 400},
			},
			want: errorClassUser,
		},
		{
			name: "user API error then service",
			causes: []error{
				&apierr.APIError{StatusCode: 400},
				&apierr.APIError{StatusCode: 503},
			},
			want: errorClassUser,
		},
		{
			name: "service and plain error",
			causes: []error{
				&apierr.APIError{StatusCode: 503},
				errors.New("reference does not exist"),
			},
			want: errorClassUser,
		},
		{
			name: "only service errors",
			causes: []error{
				&apierr.APIError{StatusCode: 503},
				&apierr.APIError{StatusCode: 502},
			},
			want: errorClassService,
		},
		{
			name: "follow-on error after a service error",
			causes: []error{
				&apierr.APIError{StatusCode: 503},
				logdiag.FollowOnError{Err: errors.New("planning failed")},
			},
			want: errorClassService,
		},
		{
			name: "follow-on error after a user error",
			causes: []error{
				&apierr.APIError{StatusCode: 400},
				logdiag.FollowOnError{Err: errors.New("planning failed")},
			},
			want: errorClassUser,
		},
		{
			name: "only follow-on errors",
			causes: []error{
				logdiag.FollowOnError{Err: errors.New("planning failed")},
			},
			want: errorClassUser,
		},
		{
			name: "causes carried by a migration plan check",
			causes: []error{
				fmt.Errorf("the migrated state failed its plan check: %w", logdiag.CausesError{
					Err: errors.New("planning failed"),
					Causes: []error{
						&apierr.APIError{StatusCode: 503},
						logdiag.FollowOnError{Err: errors.New("cannot plan resources.jobs.bar: dependency failed")},
						&url.Error{Op: "Get", URL: "https://host.test", Err: errors.New("request timed out after 1m30s of inactivity")},
					},
				}),
			},
			want: errorClassService,
		},
		{
			name: "carried user error",
			causes: []error{
				logdiag.CausesError{
					Err:    errors.New("planning failed"),
					Causes: []error{&apierr.APIError{StatusCode: 503}, &apierr.APIError{StatusCode: 400}},
				},
			},
			want: errorClassUser,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "result.json")
			ctx := libsenv.Set(logdiag.InitContext(t.Context()), env.AutoDeployResultFileVariable, path)
			logdiag.SetCollect(ctx, true)
			for _, cause := range c.causes {
				logdiag.LogError(ctx, cause)
			}

			var b *bundle.Bundle
			var retErr error
			WriteDeployResultOnExit(ctx, &b, &retErr)

			data, err := os.ReadFile(path)
			require.NoError(t, err)
			assert.JSONEq(t, `{"error_class":"`+c.want+`"}`, string(data))
		})
	}
}

func TestWriteDeployResultOnExitErrorCode(t *testing.T) {
	cases := []struct {
		name        string
		diagnostics []diag.Diagnostic
		want        string
	}{
		{
			name: "API error code",
			diagnostics: []diag.Diagnostic{
				{Severity: diag.Error, Cause: &apierr.APIError{StatusCode: 404, ErrorCode: "RESOURCE_DOES_NOT_EXIST"}},
			},
			want: `{"error_class":"USER","error_code":"RESOURCE_DOES_NOT_EXIST"}`,
		},
		{
			name: "diagnostic ID without API error code",
			diagnostics: []diag.Diagnostic{
				{Severity: diag.Error, ID: diag.NoSuchTarget, Cause: errors.New("target not found")},
			},
			want: `{"error_class":"USER","error_code":"NOSUCHTARGET"}`,
		},
		{
			name: "user error hides the wrapped API code",
			diagnostics: []diag.Diagnostic{
				{Severity: diag.Error, Cause: logdiag.UserError{Err: &apierr.APIError{StatusCode: 504, ErrorCode: "TEMPORARILY_UNAVAILABLE"}}},
			},
			want: `{"error_class":"USER"}`,
		},
		{
			name: "plain error",
			diagnostics: []diag.Diagnostic{
				{Severity: diag.Error, Cause: errors.New("reference does not exist")},
			},
			want: `{"error_class":"USER"}`,
		},
		{
			name: "service cause",
			diagnostics: []diag.Diagnostic{
				{Severity: diag.Error, Cause: &apierr.APIError{StatusCode: 503, ErrorCode: "TEMPORARILY_UNAVAILABLE"}},
			},
			want: `{"error_class":"SERVICE","error_code":"TEMPORARILY_UNAVAILABLE"}`,
		},
		{
			name: "core API error code",
			diagnostics: []diag.Diagnostic{
				{Severity: diag.Error, Cause: coreapierr.FromHTTPError(403, nil, []byte(`{"error_code": "PERMISSION_DENIED"}`))},
			},
			want: `{"error_class":"USER","error_code":"PERMISSION_DENIED"}`,
		},
		{
			name: "user cause's code over service cause",
			diagnostics: []diag.Diagnostic{
				{Severity: diag.Error, Cause: &apierr.APIError{StatusCode: 503, ErrorCode: "TEMPORARILY_UNAVAILABLE"}},
				{Severity: diag.Error, Cause: &apierr.APIError{StatusCode: 403, ErrorCode: "PERMISSION_DENIED"}},
			},
			want: `{"error_class":"USER","error_code":"PERMISSION_DENIED"}`,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "result.json")
			ctx := libsenv.Set(logdiag.InitContext(t.Context()), env.AutoDeployResultFileVariable, path)
			logdiag.SetCollect(ctx, true)
			for _, d := range c.diagnostics {
				logdiag.LogDiag(ctx, d)
			}

			var b *bundle.Bundle
			var retErr error
			WriteDeployResultOnExit(ctx, &b, &retErr)

			data, err := os.ReadFile(path)
			require.NoError(t, err)
			assert.JSONEq(t, c.want, string(data))
		})
	}
}

func TestWriteDeployResultOnExitDeploymentIDs(t *testing.T) {
	cases := []struct {
		name         string
		bundle       *bundle.Bundle
		deploymentID string
		versionID    int
		want         string
	}{
		{
			name: "bundle not loaded",
			want: `{}`,
		},
		{
			name:   "no history",
			bundle: &bundle.Bundle{},
			want:   `{}`,
		},
		{
			name:         "no version created",
			bundle:       &bundle.Bundle{},
			deploymentID: "dep-1",
			want:         `{"deployment_id":"dep-1"}`,
		},
		{
			name:         "version created",
			bundle:       &bundle.Bundle{},
			deploymentID: "dep-1",
			versionID:    2,
			want:         `{"deployment_id":"dep-1","version_name":"deployments/dep-1/versions/2"}`,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "result.json")
			ctx := libsenv.Set(logdiag.InitContext(t.Context()), env.AutoDeployResultFileVariable, path)
			if c.bundle != nil {
				c.bundle.DeploymentBundle.StateDB.DeploymentID = c.deploymentID
				c.bundle.DeploymentBundle.CreatedVersionID = c.versionID
			}
			var retErr error
			WriteDeployResultOnExit(ctx, &c.bundle, &retErr)

			data, err := os.ReadFile(path)
			require.NoError(t, err)
			assert.Equal(t, c.want, string(data))
		})
	}
}

func TestWriteDeployResultOnExitReportsPanicAsService(t *testing.T) {
	path := filepath.Join(t.TempDir(), "result.json")
	ctx := libsenv.Set(logdiag.InitContext(t.Context()), env.AutoDeployResultFileVariable, path)
	b := &bundle.Bundle{}
	b.DeploymentBundle.StateDB.DeploymentID = "dep-1"
	b.DeploymentBundle.CreatedVersionID = 2

	assert.PanicsWithValue(t, "boom", func() {
		var retErr error
		defer WriteDeployResultOnExit(ctx, &b, &retErr)
		panic("boom")
	})

	data, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, `{"deployment_id":"dep-1","version_name":"deployments/dep-1/versions/2","error_class":"SERVICE"}`, string(data))
}

func TestWriteDeployResultOnExitClassifiesReturnedErrorWithoutLoggedDiagnostic(t *testing.T) {
	path := filepath.Join(t.TempDir(), "result.json")
	ctx := libsenv.Set(logdiag.InitContext(t.Context()), env.AutoDeployResultFileVariable, path)

	var b *bundle.Bundle
	retErr := fmt.Errorf("cannot create resources.jobs.foo: %w", &apierr.APIError{StatusCode: 503, ErrorCode: "TEMPORARILY_UNAVAILABLE"})
	WriteDeployResultOnExit(ctx, &b, &retErr)

	data, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.JSONEq(t, `{"error_class": "SERVICE", "error_code": "TEMPORARILY_UNAVAILABLE"}`, string(data))
}

func TestErrorClassOAuthTokenServerErrorFromCredentialProvider(t *testing.T) {
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/oidc/.well-known/oauth-authorization-server":
			fmt.Fprintf(w, `{"authorization_endpoint": %q, "token_endpoint": %q}`,
				server.URL+"/oidc/v1/authorize", server.URL+"/oidc/v1/token")
		case "/oidc/v1/token":
			w.WriteHeader(http.StatusServiceUnavailable)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(server.Close)

	w, err := databricks.NewWorkspaceClient(&databricks.Config{
		Host:         server.URL,
		ClientID:     "client",
		ClientSecret: "secret",
		AuthType:     "oauth-m2m",
	})
	require.NoError(t, err)

	_, err = w.CurrentUser.Me(t.Context(), iam.MeRequest{})
	require.Error(t, err)
	assert.Equal(t, errorClassService, errorClass(err))
}
