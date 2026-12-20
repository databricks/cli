package zerobus

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/databricks/cli/libs/auth"
	"github.com/databricks/databricks-sdk-go/useragent"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestTokenSourceReusesAndInvalidatesToken(t *testing.T) {
	mints := 0
	ctx := useragent.InContext(t.Context(), "ingest-test", "1")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mints++
		assert.Equal(t, http.MethodPost, r.Method)
		assert.Equal(t, "/oidc/v1/token", r.URL.Path)
		assert.Equal(t, useragent.FromContext(ctx), r.Header.Get("User-Agent"))
		assert.Equal(t, "1", r.Header.Get(auth.WorkspaceIDHeader))
		id, secret, ok := r.BasicAuth()
		assert.True(t, ok)
		// Basic auth carries form-encoded credentials, as golang.org/x/oauth2 sends them.
		assert.Equal(t, "a%3Ab%2Bc", id)
		assert.Equal(t, "s%2Fe", secret)
		assert.NoError(t, r.ParseForm())
		assert.Equal(t, "client_credentials", r.Form.Get("grant_type"))
		assert.Equal(t, "all-apis", r.Form.Get("scope"))
		assert.Equal(t, "api://databricks/workspaces/1/zerobusDirectWriteApi", r.Form.Get("resource"))
		assert.JSONEq(t, `[
			{"type":"unity_catalog_privileges","privileges":["USE CATALOG"],"object_type":"CATALOG","object_full_path":"c"},
			{"type":"unity_catalog_privileges","privileges":["USE SCHEMA"],"object_type":"SCHEMA","object_full_path":"c.s"},
			{"type":"unity_catalog_privileges","privileges":["SELECT","MODIFY"],"object_type":"TABLE","object_full_path":"c.s.t","operations":["zerobuswrite"]}
		]`, r.Form.Get("authorization_details"))
		_, _ = fmt.Fprintf(w, `{"access_token":"tok%d"}`, mints)
	}))
	defer srv.Close()

	s := &TokenSource{Host: srv.URL, WorkspaceID: "1", Table: "c.s.t", Creds: Credentials{ClientID: "a:b+c", ClientSecret: "s/e"}, HTTPClient: srv.Client()}
	headers, err := s.GetHeaders(ctx, "c.s.t")
	require.NoError(t, err)
	assert.Equal(t, "Bearer tok1", headers["authorization"])
	assert.Equal(t, "c.s.t", headers["x-databricks-zerobus-table-name"])
	headers, err = s.GetHeaders(ctx, "c.s.t")
	require.NoError(t, err)
	assert.Equal(t, "Bearer tok1", headers["authorization"])
	// The token is kept in memory for the run, so a third call does not mint.
	token, err := s.Token(ctx)
	require.NoError(t, err)
	assert.Equal(t, "tok1", token)
	assert.Equal(t, 1, mints)
	s.Invalidate(ctx, "c.s.t")
	headers, err = s.GetHeaders(ctx, "c.s.t")
	require.NoError(t, err)
	assert.Equal(t, "Bearer tok2", headers["authorization"])
	assert.Equal(t, 2, mints)

	// A new TokenSource (a new command run) starts empty and mints again.
	s2 := &TokenSource{Host: srv.URL, WorkspaceID: "1", Table: "c.s.t", Creds: Credentials{ClientID: "a:b+c", ClientSecret: "s/e"}, HTTPClient: srv.Client()}
	token, err = s2.Token(ctx)
	require.NoError(t, err)
	assert.Equal(t, "tok3", token)
	assert.Equal(t, 3, mints)
}

func TestTokenSourceMintResponses(t *testing.T) {
	for name, tc := range map[string]struct {
		status    int
		body      string
		retryable bool
		exitCode  int
		token     string
	}{
		"invalid grant is credentials rejected": {
			status:   http.StatusBadRequest,
			body:     `{"error":"invalid_grant"}`,
			exitCode: 12,
		},
		"401 without an OAuth error is credentials rejected": {
			status:   http.StatusUnauthorized,
			exitCode: 12,
		},
		// The token endpoint answers a table that the service principal may not
		// use with 401 and invalid_authorization_details.
		"401 with invalid_authorization_details is not authorized": {
			status:   http.StatusUnauthorized,
			body:     `{"error":"invalid_authorization_details","error_description":"User is not authorized to the requested authorizations"}`,
			exitCode: 13,
		},
		"403 is not authorized": {
			status:   http.StatusForbidden,
			exitCode: 13,
		},
		"other 4xx is an unexpected error": {
			status:   http.StatusBadRequest,
			body:     `{"error":"unsupported_grant_type"}`,
			exitCode: 1,
		},
		"throttled is retried": {
			status:    http.StatusTooManyRequests,
			retryable: true,
			exitCode:  17,
		},
		"server error is retried": {
			status:    http.StatusInternalServerError,
			retryable: true,
			exitCode:  17,
		},
		"string expires_in": {
			status: http.StatusOK,
			body:   `{"access_token":"tok","expires_in":"3600"}`,
			token:  "tok",
		},
		"no access token": {
			status:   http.StatusOK,
			body:     `{"token_type":"Bearer"}`,
			exitCode: 1,
		},
	} {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = fmt.Fprint(w, tc.body)
			}))
			defer srv.Close()

			s := &TokenSource{Host: srv.URL, WorkspaceID: "1", Table: "c.s.t", Creds: Credentials{ClientID: "id", ClientSecret: "secret"}, HTTPClient: srv.Client()}
			token, err := s.Token(t.Context())
			if tc.token != "" {
				require.NoError(t, err)
				assert.Equal(t, tc.token, token)
				return
			}
			tokenErr, ok := errors.AsType[*TokenError](err)
			require.True(t, ok, "%v", err)
			assert.Equal(t, tc.retryable, tokenErr.IsRetryable())
			assert.Equal(t, tc.exitCode, tokenErr.exitCode())
			// The response body goes to the debug log, not to the message.
			assert.NotContains(t, tokenErr.Error(), "User is not authorized")
		})
	}
}

func TestTokenErrorMessages(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		oauth  string
		want   string
	}{
		{
			name:   "credentials rejected",
			status: http.StatusUnauthorized,
			oauth:  "invalid_client",
			want:   "the workspace rejected the client ID or secret in profile SERVICE_PRINCIPAL. Fix client_id and client_secret, or create a new secret if it expired",
		},
		{
			name:   "table denied",
			status: http.StatusUnauthorized,
			oauth:  "invalid_authorization_details",
			want:   "the service principal in profile SERVICE_PRINCIPAL may not write to c.s.t, or the table doesn't exist. Check the table name, or ask the table owner to grant the service principal USE CATALOG, USE SCHEMA, SELECT and MODIFY",
		},
		{
			name:   "credentials rejected without an OAuth error",
			status: http.StatusUnauthorized,
			want:   "the workspace rejected the client ID or secret in profile SERVICE_PRINCIPAL. Fix client_id and client_secret, or create a new secret if it expired. Run the command with --debug to see the response",
		},
		{
			name:   "denied without an OAuth error",
			status: http.StatusForbidden,
			want:   "the service principal in profile SERVICE_PRINCIPAL may not write to c.s.t, or the table doesn't exist. Check the table name, or ask the table owner to grant the service principal USE CATALOG, USE SCHEMA, SELECT and MODIFY. Run the command with --debug to see the response",
		},
		{
			name:   "throttled",
			status: http.StatusTooManyRequests,
			want:   "the workspace token endpoint is throttling requests (HTTP 429). Wait a few minutes",
		},
		{
			name:   "server error",
			status: http.StatusInternalServerError,
			want:   "the workspace token endpoint failed (HTTP 500). Wait a few minutes",
		},
		{
			name:   "missing access token",
			status: http.StatusOK,
			want:   "the workspace token endpoint returned no access token. Check the host in profile SERVICE_PRINCIPAL",
		},
		{
			name:   "unexpected error",
			status: http.StatusBadRequest,
			oauth:  "unsupported_grant_type",
			want:   "the workspace token endpoint refused the Zerobus token request (HTTP 400, OAuth error unsupported_grant_type). Check the host and the service principal in profile SERVICE_PRINCIPAL. Run the command with --debug to see the response",
		},
		{
			name:   "unexpected error without an OAuth error",
			status: http.StatusBadRequest,
			want:   "the workspace token endpoint refused the Zerobus token request (HTTP 400). Check the host and the service principal in profile SERVICE_PRINCIPAL. Run the command with --debug to see the response",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := &TokenError{Source: "profile SERVICE_PRINCIPAL", Host: "https://ws.test", Table: "c.s.t", StatusCode: tc.status}
			err.oauth.Code = tc.oauth
			assert.EqualError(t, err, tc.want)
		})
	}
}

func TestTokenErrorTruncatesOAuthCode(t *testing.T) {
	err := &TokenError{StatusCode: http.StatusBadRequest}
	err.oauth.Code = strings.Repeat("a", 64) + strings.Repeat("b", 10)
	assert.Contains(t, err.Error(), strings.Repeat("a", 64)+"...")
	assert.NotContains(t, err.Error(), "ab")
}

func TestTokenSourceTransportErrorIsRetried(t *testing.T) {
	transportErr := errors.New("connection failed")
	s := &TokenSource{Host: "https://ws.test", WorkspaceID: "1", Table: "c.s.t", HTTPClient: &http.Client{
		Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			return nil, transportErr
		}),
	}}
	_, err := s.Token(t.Context())
	tokenErr, ok := errors.AsType[*TokenError](err)
	require.True(t, ok, "%v", err)
	assert.ErrorIs(t, err, transportErr)
	assert.True(t, tokenErr.IsRetryable())
	assert.Equal(t, 17, tokenErr.exitCode())
	assert.NotContains(t, err.Error(), "connection failed")
}

func TestTokenSourceBodyReadError(t *testing.T) {
	for name, tc := range map[string]struct {
		status    int
		retryable bool
		exitCode  int
	}{
		"a 200 is retried": {
			status:    http.StatusOK,
			retryable: true,
			exitCode:  17,
		},
		// A 401 or 403 fails the same way on every try, even when its body was cut, so it is final.
		"a 401 is credentials rejected": {
			status:   http.StatusUnauthorized,
			exitCode: 12,
		},
		"a 403 is not authorized": {
			status:   http.StatusForbidden,
			exitCode: 13,
		},
	} {
		t.Run(name, func(t *testing.T) {
			readErr := errors.New("connection reset")
			s := &TokenSource{Host: "https://ws.test", WorkspaceID: "1", Table: "c.s.t", HTTPClient: &http.Client{
				Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
					return &http.Response{StatusCode: tc.status, Body: io.NopCloser(iotest.ErrReader(readErr))}, nil
				}),
			}}
			_, err := s.Token(t.Context())
			tokenErr, ok := errors.AsType[*TokenError](err)
			require.True(t, ok, "%v", err)
			assert.ErrorIs(t, err, readErr)
			assert.NotContains(t, err.Error(), "connection reset")
			assert.Equal(t, tc.retryable, tokenErr.IsRetryable())
			assert.Equal(t, tc.exitCode, tokenErr.exitCode())
		})
	}
}

func TestTokenSourceKeepsDecodeErrorOutOfMessage(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprint(w, `{"access_token":"leaked-token"`)
	}))
	defer srv.Close()

	s := &TokenSource{Host: srv.URL, WorkspaceID: "1", Table: "c.s.t", Creds: Credentials{ClientID: "id", ClientSecret: "secret"}, HTTPClient: srv.Client()}
	_, err := s.Token(t.Context())
	tokenErr, ok := errors.AsType[*TokenError](err)
	require.True(t, ok, "%v", err)
	// The decode error is kept for errors.As but stays out of the message, since it could echo the body.
	syntaxErr, ok := errors.AsType[*json.SyntaxError](err)
	require.True(t, ok, "%v", err)
	assert.NotContains(t, err.Error(), syntaxErr.Error())
	assert.NotContains(t, err.Error(), "leaked-token")
	assert.False(t, tokenErr.IsRetryable())
	assert.Equal(t, 1, tokenErr.exitCode())
}

func TestValidateTable(t *testing.T) {
	for table, wantErr := range map[string]bool{
		"main.default.events":   false,
		"main.events":           true,
		"a.b.c.d":               true,
		"main..events":          true,
		".default.events":       true,
		"main.default.":         true,
		"main. default.events":  true,
		"main.default.events ":  true,
		"main.default.events\r": true,
		"main.\tdefault.events": true,
	} {
		t.Run(table, func(t *testing.T) {
			err := ValidateTable(table)
			if wantErr {
				assert.Error(t, err)
			} else {
				assert.NoError(t, err)
			}
		})
	}
}
