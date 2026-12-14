package zerobus

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/config"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The hosts below end in a public Databricks domain on purpose: the refusal
// rules under test match on that suffix. These tests only pass strings around
// and never dial a host.
func TestDeriveEndpoint(t *testing.T) {
	cases := []struct {
		name, host, cloud, region, id, want string
	}{
		{
			name:   "aws production host",
			host:   "https://dbc-1234.cloud.databricks.com",
			cloud:  "aws",
			region: "us-east-1",
			id:     "123",
			want:   "https://123.zerobus.us-east-1.cloud.databricks.com",
		},
		{
			name:   "aws staging host with the staging domain",
			host:   "https://dbc-1234.staging.cloud.databricks.com",
			cloud:  "aws",
			region: "us-west-2",
			id:     "123",
			want:   "https://123.zerobus.us-west-2.staging.cloud.databricks.com",
		},
		{
			name:   "aws staging host without the cloud label",
			host:   "https://dbc-1234.staging.databricks.com",
			cloud:  "aws",
			region: "us-west-2",
			id:     "123",
			want:   "https://123.zerobus.us-west-2.staging.cloud.databricks.com",
		},
		{
			name:   "azure host",
			host:   "https://adb-123.4.azuredatabricks.net",
			cloud:  "azure",
			region: "eastus2",
			id:     "123",
			want:   "https://123.zerobus.eastus2.azuredatabricks.net",
		},
		{
			name:   "gcp host",
			host:   "https://123.0.gcp.databricks.com",
			cloud:  "gcp",
			region: "us-east1",
			id:     "123",
			want:   "https://123.zerobus.us-east1.gcp.databricks.com",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := deriveEndpoint(c.host, c.id, c.cloud, c.region)
			require.NoError(t, err)
			assert.Equal(t, c.want, got)
		})
	}
}

func TestCheckPublicHost(t *testing.T) {
	cases := []struct {
		name, host, wantErr string
	}{
		{
			name: "aws production host",
			host: "https://dbc-1234.cloud.databricks.com",
		},
		{
			name:    "govcloud host",
			host:    "https://dbc-1234.cloud.databricks.us",
			wantErr: "is not in a public Databricks cloud",
		},
		{
			name:    "china cloud host",
			host:    "https://adb-123.4.databricks.azure.cn",
			wantErr: "is not in a public Databricks cloud",
		},
		{
			name:    "development host",
			host:    "https://dbc-1234.dev.databricks.com",
			wantErr: "is a development workspace",
		},
		{
			name:    "host without a scheme",
			host:    "dbc-1234.cloud.databricks.com",
			wantErr: "is not a valid URL",
		},
		{
			name:    "lookalike domain",
			host:    "https://evildatabricks.com",
			wantErr: "is not in a public Databricks cloud",
		},
		{
			name:    "public domain followed by a non-public one",
			host:    "https://x.databricks.com.evil.test",
			wantErr: "is not in a public Databricks cloud",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := checkPublicHost(c.host)
			if c.wantErr == "" {
				require.NoError(t, err)
				return
			}
			assert.ErrorContains(t, err, c.wantErr)
		})
	}
}

func TestDeriveEndpointRefusesInvalid(t *testing.T) {
	cases := []struct {
		name, host, cloud, region, id, wantErr string
	}{
		{
			name:    "unknown cloud",
			host:    "https://dbc-1234.cloud.databricks.com",
			cloud:   "oracle",
			region:  "us-west-2",
			id:      "123",
			wantErr: `unknown cloud "oracle"`,
		},
		{
			name:    "no region",
			host:    "https://dbc-1234.cloud.databricks.com",
			cloud:   "aws",
			region:  "",
			id:      "123",
			wantErr: "reports no region",
		},
		{
			name:    "non-numeric workspace ID",
			host:    "https://dbc-1234.cloud.databricks.com",
			cloud:   "aws",
			region:  "us-west-2",
			id:      "abc",
			wantErr: "is not numeric",
		},
		{
			name:    "host without a scheme",
			host:    "dbc-1234.cloud.databricks.com",
			cloud:   "aws",
			region:  "us-west-2",
			id:      "123",
			wantErr: "is not a valid URL",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := deriveEndpoint(c.host, c.id, c.cloud, c.region)
			assert.ErrorContains(t, err, c.wantErr)
		})
	}
}

func TestCredentialsRejected(t *testing.T) {
	// The errors have the shape the SDK returns: the token endpoint's status is
	// mapped to an apierr sentinel, and an API error unwraps to one by status.
	for _, tc := range []struct {
		name string
		err  error
		want bool
	}{
		{
			name: "API 401",
			err:  &apierr.APIError{StatusCode: http.StatusUnauthorized},
			want: true,
		},
		{
			name: "API 403",
			err:  &apierr.APIError{StatusCode: http.StatusForbidden},
			want: false,
		},
		{
			name: "plain error",
			err:  errors.New("lookup failed"),
			want: false,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, credentialsRejected(tc.err))
		})
	}
}

func TestValidRegion(t *testing.T) {
	for _, r := range []string{"us-west-2", "eu-central-1", "us-gov-west-1", "eastus2", "westeurope", "eastus", "us-east1", "europe-west3"} {
		assert.True(t, ValidRegion(r), r)
	}
	for _, r := range []string{"", "US-WEST-2", "us west 2", "us_west_2", "https://x", "-us", "us-"} {
		assert.False(t, ValidRegion(r), r)
	}
}

func TestValidWorkspaceID(t *testing.T) {
	for _, id := range []string{"1", "00042", "123456789012345678901234567890"} {
		assert.True(t, ValidWorkspaceID(id), id)
	}
	for _, id := range []string{"", "0x123", "12 3", "-123", "１２３"} {
		assert.False(t, ValidWorkspaceID(id), id)
	}
}

func TestValidCloud(t *testing.T) {
	for _, cloud := range []string{"aws", "Azure", "GCP"} {
		assert.True(t, ValidCloud(cloud), cloud)
	}
	for _, cloud := range []string{"", "oracle", "aws "} {
		assert.False(t, ValidCloud(cloud), cloud)
	}
	assert.ErrorContains(t, InvalidCloudError("oracle", FlagCloud), "Use aws, azure or gcp with --cloud")
}

func TestBuiltEndpointHintNamesPartSources(t *testing.T) {
	b := BuiltEndpoint{
		Endpoint:          "https://1.zerobus.us-west-9.cloud.databricks.test",
		WorkspaceID:       "1",
		WorkspaceIDSource: FlagWorkspaceID,
		Cloud:             "aws",
		CloudSource:       FlagCloud,
		Region:            "us-west-9",
		RegionSource:      FlagRegion,
	}
	h := BuiltEndpointHint(b)
	assert.Contains(t, h, "Check that workspace ID 1 (from --workspace-id) is correct")
	assert.Contains(t, h, "Check that cloud aws (from --cloud) is correct")
	assert.Contains(t, h, "Check that us-west-9 (from --region) is the workspace's region")
	assert.Contains(t, h, "--endpoint")

	// Lookups and the SDK's configuration are not the user's values.
	for _, source := range []string{workspaceIDFromLookup, WorkspaceIDFromConfig} {
		b.WorkspaceIDSource = source
		assert.NotContains(t, BuiltEndpointHint(b), "Check that workspace ID", source)
	}
	b.WorkspaceIDSource = workspaceIDFromLookup
	b.CloudSource = cloudFromWellKnown
	b.RegionSource = regionFromMetastore
	assert.NotContains(t, BuiltEndpointHint(b), "Check that")
	b.CloudSource = cloudFromMetastore
	assert.False(t, b.cloudFromUser())
	b.WorkspaceIDSource = ProfileKeySource(ProfileKeyWorkspaceID)
	b.CloudSource = ProfileKeySource(ProfileKeyCloud)
	assert.True(t, b.workspaceIDFromUser())
	assert.True(t, b.cloudFromUser())
	h = BuiltEndpointHint(b)
	assert.Contains(t, h, "Check that workspace ID 1 (from profile key workspace_id) is correct")
	assert.Contains(t, h, "Check that cloud aws (from profile key zerobus_cloud) is correct")
}

func TestInvalidWorkspaceIDErrorAdviceFollowsSource(t *testing.T) {
	flagErr := InvalidWorkspaceIDError("abc", FlagWorkspaceID)
	assert.ErrorContains(t, flagErr, "(from --workspace-id)")
	assert.ErrorContains(t, flagErr, "Pass a numeric ID with --workspace-id")
	profileErr := InvalidWorkspaceIDError("abc", ProfileKeySource(ProfileKeyWorkspaceID))
	assert.ErrorContains(t, profileErr, "Set workspace_id in the profile to the number after ?o=")
	configErr := InvalidWorkspaceIDError("abc", WorkspaceIDFromConfig)
	assert.ErrorContains(t, configErr, "Fix or unset DATABRICKS_WORKSPACE_ID")
}

func TestRejectedCredentialsTextIsShared(t *testing.T) {
	lookup := rejectedCredentials(&config.Config{Profile: "P"}, apierr.ErrUnauthenticated)
	exit, ok := errors.AsType[*ExitError](lookup)
	require.True(t, ok)
	assert.Equal(t, 12, exit.Code)
	// The cause stays visible after the shared text, so a 401 for another reason shows it.
	assert.Equal(t, rejectedCredentialsMessage("profile P", "")+" ("+apierr.ErrUnauthenticated.Error()+")", exit.Err.Error())

	mint := &TokenError{Source: "profile P", StatusCode: http.StatusBadRequest}
	mint.oauth.Code = oauthInvalidClient
	mint.oauth.Description = "Client authentication failed"
	assert.Equal(t, rejectedCredentialsMessage("profile P", "Client authentication failed"), mint.Error())
}

func TestResolveEndpointRefusesNonPublicHostBeforeAnyCall(t *testing.T) {
	for _, host := range []string{"https://dbc-1234.cloud.databricks.us", "https://adb-123.4.databricks.azure.cn", "https://dbc-1234.dev.databricks.com", "https://dbc-1234.cloud.databricks.com.evil.test"} {
		// Counts the requests the raw client would send.
		calls := 0
		counting := roundTripFunc(func(*http.Request) (*http.Response, error) {
			calls++
			return nil, errors.New("unexpected request")
		})
		// Counts the requests the workspace client would send.
		sdkCalls := 0
		sdkCounting := roundTripFunc(func(*http.Request) (*http.Response, error) {
			sdkCalls++
			return nil, errors.New("unexpected request")
		})
		w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: host, Token: "t", WorkspaceID: "1", HTTPTransport: sdkCounting})
		require.NoError(t, err, host)
		sdkCalls = 0
		_, err = ResolveEndpoint(t.Context(), w, &http.Client{Transport: counting}, BuiltEndpoint{WorkspaceID: "1", WorkspaceIDSource: WorkspaceIDFromConfig, Region: "us-gov-west-1", RegionSource: FlagRegion})
		require.Error(t, err, host)
		assert.Contains(t, err.Error(), "pass the full endpoint with --endpoint", host)
		exit, ok := errors.AsType[*ExitError](err)
		require.True(t, ok, host)
		assert.Equal(t, 10, exit.Code)
		assert.Zero(t, calls, host)
		assert.Zero(t, sdkCalls, host)
	}
}

func TestLookupUnavailable(t *testing.T) {
	for _, tc := range []struct {
		name     string
		err      error
		canceled bool
		want     bool
	}{
		{
			name: "API 503",
			err:  &apierr.APIError{StatusCode: http.StatusServiceUnavailable},
			want: true,
		},
		{
			name: "API 429",
			err:  &apierr.APIError{StatusCode: http.StatusTooManyRequests},
			want: true,
		},
		{
			name: "API 404",
			err:  &apierr.APIError{StatusCode: http.StatusNotFound},
			want: false,
		},
		{
			name: "API 502 has no sentinel",
			err:  &apierr.APIError{StatusCode: http.StatusBadGateway},
			want: true,
		},
		{
			name: "timeout",
			err:  &url.Error{Op: http.MethodGet, URL: "https://ws.test", Err: context.DeadlineExceeded},
			want: true,
		},
		{
			name: "DNS failure",
			err:  &net.DNSError{Err: "no such host", Name: "ws.test"},
			want: true,
		},
		{
			name: "SDK token retry timed out, our context alive",
			err:  fmt.Errorf("failed during request visitor: error getting token: %w", context.DeadlineExceeded),
			want: true,
		},
		{
			name:     "our context done while the SDK waited for a token",
			err:      fmt.Errorf("failed during request visitor: error getting token: %w", context.DeadlineExceeded),
			canceled: true,
			want:     false,
		},
		{
			name: "SDK gave up on the token endpoint, our context alive",
			err:  fmt.Errorf("waiting for token refresh: %w", context.Canceled),
			want: true,
		},
		{
			name:     "user canceled",
			err:      fmt.Errorf("waiting for token refresh: %w", context.Canceled),
			canceled: true,
			want:     false,
		},
		{
			name: "plain error",
			err:  errors.New("lookup failed"),
			want: false,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if tc.canceled {
				cancel()
			}
			assert.Equal(t, tc.want, lookupUnavailable(ctx, tc.err))
		})
	}
}

func TestWorkspaceIDFromEndpoint(t *testing.T) {
	id, err := WorkspaceIDFromEndpoint("https://123.zerobus.us-west-2.cloud.databricks.test")
	require.NoError(t, err)
	assert.Equal(t, "123", id)

	_, err = WorkspaceIDFromEndpoint("https://my-ws.cloud.databricks.test")
	assert.ErrorContains(t, err, "numeric workspace ID")
}

const (
	pathMe        = "GET /api/2.0/preview/scim/v2/Me"
	pathWellKnown = "GET /.well-known/databricks-config"
	pathSummary   = "GET /api/2.1/unity-catalog/metastore_summary"
)

// lookupCall is a request the lookups sent, with its workspace routing header.
type lookupCall struct{ route, workspaceID string }

// newLookupServer serves routes, keyed by "METHOD path"; other paths get 404. It
// returns the requests in order.
func newLookupServer(t *testing.T, routes map[string]http.HandlerFunc) (*httptest.Server, *[]lookupCall) {
	mux := http.NewServeMux()
	for route, h := range routes {
		mux.HandleFunc(route, h)
	}
	var calls []lookupCall
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, lookupCall{route: r.Method + " " + r.URL.Path, workspaceID: r.Header.Get("X-Databricks-Workspace-Id")})
		mux.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv, &calls
}

// lookupClient returns a workspace client for host that authenticates with a token.
func lookupClient(t *testing.T, host, workspaceID string) *databricks.WorkspaceClient {
	w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: host, WorkspaceID: workspaceID, Token: "t"})
	require.NoError(t, err)
	return w
}

// m2mClient returns a client that authenticates with oauth-m2m and its server.
// The token endpoint answers with status and body. The server also serves the
// OIDC metadata.
func m2mClient(t *testing.T, routes map[string]http.HandlerFunc, tokenStatus int, tokenBody, workspaceID string) (*databricks.WorkspaceClient, *httptest.Server) {
	var srv *httptest.Server
	routes["GET /oidc/.well-known/oauth-authorization-server"] = func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprintf(w, `{"authorization_endpoint":%q,"token_endpoint":%q}`, srv.URL+"/oidc/v1/authorize", srv.URL+"/oidc/v1/token")
	}
	routes["POST /oidc/v1/token"] = replyWith(tokenStatus, tokenBody)
	srv, _ = newLookupServer(t, routes)
	// The SDK needs the named profile to exist in the config file.
	cfgFile := filepath.Join(t.TempDir(), ".databrickscfg")
	require.NoError(t, os.WriteFile(cfgFile, []byte("[test-profile]\nhost = https://profile.test\n"), 0o600))
	w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: srv.URL, WorkspaceID: workspaceID, ClientID: "c", ClientSecret: "s", AuthType: "oauth-m2m", Profile: "test-profile", ConfigFile: cfgFile, RetryTimeoutSeconds: 1})
	require.NoError(t, err)
	return w, srv
}

// replyWith answers every request with status and the JSON body.
func replyWith(status int, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = fmt.Fprint(w, body)
	}
}

// meWorkspaceID answers the Me lookup with id in the workspace ID header.
func meWorkspaceID(id string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("X-Databricks-Org-Id", id)
		_, _ = fmt.Fprint(w, "{}")
	}
}

// dropConnection closes the connection without a response, a transport error.
func dropConnection(w http.ResponseWriter, _ *http.Request) {
	conn, _, _ := w.(http.Hijacker).Hijack()
	_ = conn.Close()
}

// hasLookup reports whether one of calls went to route.
func hasLookup(calls []lookupCall, route string) bool {
	return slices.ContainsFunc(calls, func(c lookupCall) bool { return c.route == route })
}

// assertExit checks that err is an exit error with code, or no error for code 0.
func assertExit(t *testing.T, err error, code int) {
	t.Helper()
	if code == 0 {
		require.NoError(t, err)
		return
	}
	exit, ok := errors.AsType[*ExitError](err)
	require.True(t, ok, "%v", err)
	assert.Equal(t, code, exit.Code)
}

func TestResolveBuiltEndpointWorkspaceID(t *testing.T) {
	cases := []struct {
		name, workspaceID string
		inputWorkspaceID  string
		inputSource       string
		wantMe            bool
		routes            map[string]http.HandlerFunc
		wantExit          int
		wantErr           string
		// wantFlag, when set, is a flag the error must name.
		wantFlag   string
		wantSource string
		wantID     string
	}{
		{
			name:             "ID from the configuration: no Me call",
			workspaceID:      "42",
			inputWorkspaceID: "42",
			inputSource:      WorkspaceIDFromConfig,
			wantSource:       WorkspaceIDFromConfig,
			wantID:           "42",
		},
		{
			name:             "ID from the flag: no Me call",
			inputWorkspaceID: "42",
			inputSource:      FlagWorkspaceID,
			wantSource:       FlagWorkspaceID,
			wantID:           "42",
		},
		{
			name:       "ID from the Me header",
			routes:     map[string]http.HandlerFunc{pathMe: meWorkspaceID("42")},
			wantMe:     true,
			wantSource: workspaceIDFromLookup,
			wantID:     "42",
		},
		{
			name:     "Me without the header",
			routes:   map[string]http.HandlerFunc{pathMe: meWorkspaceID("")},
			wantMe:   true,
			wantExit: 10,
			wantErr:  "can't find the workspace ID",
			wantFlag: FlagWorkspaceID,
		},
		{
			name:     "Me with a bad header",
			routes:   map[string]http.HandlerFunc{pathMe: meWorkspaceID("abc")},
			wantMe:   true,
			wantExit: 10,
			wantErr:  "can't find the workspace ID",
			wantFlag: FlagWorkspaceID,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			routes := map[string]http.HandlerFunc{pathWellKnown: replyWith(http.StatusOK, `{"cloud_provider":"aws"}`)}
			maps.Copy(routes, c.routes)
			srv, calls := newLookupServer(t, routes)
			w := lookupClient(t, srv.URL, c.workspaceID)
			hc := srv.Client()
			var wellKnownWorkspaceID string
			if c.inputWorkspaceID != "" {
				hc = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
					wellKnownWorkspaceID = r.Header.Get("X-Databricks-Workspace-Id")
					return &http.Response{
						StatusCode: http.StatusOK,
						Header:     make(http.Header),
						Body:       io.NopCloser(strings.NewReader(`{"cloud_provider":"aws"}`)),
						Request:    r,
					}, nil
				})}
			}
			b, err := resolveBuiltEndpoint(t.Context(), w, hc, BuiltEndpoint{WorkspaceID: c.inputWorkspaceID, WorkspaceIDSource: c.inputSource, Region: "us-west-2", RegionSource: FlagRegion})
			assertExit(t, err, c.wantExit)
			if c.wantErr != "" {
				assert.ErrorContains(t, err, c.wantErr)
			}
			if c.wantFlag != "" {
				assert.ErrorContains(t, err, c.wantFlag)
			}
			if c.wantSource != "" {
				assert.Equal(t, c.wantSource, b.WorkspaceIDSource)
			}
			assert.Equal(t, c.wantID, b.WorkspaceID)
			assert.Equal(t, c.wantID, w.Config.WorkspaceID)
			assert.Equal(t, c.wantMe, hasLookup(*calls, pathMe))
			if c.inputWorkspaceID != "" {
				assert.Equal(t, c.inputWorkspaceID, wellKnownWorkspaceID)
			}
		})
	}
}

func TestResolveBuiltEndpointTokenOutcomes(t *testing.T) {
	// No workspace ID in the profile, so the Me call runs; with one, the metastore call runs.
	cases := []struct {
		name        string
		workspaceID string
		tokenStatus int
		tokenBody   string
		// apiStatus, when set, is the status of the Me lookup that follows the token call.
		apiStatus int
		wantExit  int
		// wantErr, when set, is the full user-facing error text.
		wantErr string
		// wantMsg, when set, is a fragment of the error text.
		wantMsg string
		// canceled cancels the caller's context before the lookup.
		canceled bool
	}{
		{
			name:        "token 401 invalid_client, Me path",
			workspaceID: "",
			tokenStatus: http.StatusUnauthorized,
			tokenBody:   `{"error":"invalid_client"}`,
			wantExit:    12,
			// The server's text follows the shared message, in parentheses.
			wantMsg: "the service principal credentials from profile test-profile were rejected: the client ID or secret is wrong, or the secret expired; fix client_id and client_secret in profile test-profile (",
		},
		{
			name:        "token 401 invalid_client, Summary path",
			workspaceID: "42",
			tokenStatus: http.StatusUnauthorized,
			tokenBody:   `{"error":"invalid_client"}`,
			wantExit:    12,
		},
		{
			name:        "token 503, Me path",
			workspaceID: "",
			tokenStatus: http.StatusServiceUnavailable,
			wantExit:    17,
		},
		{
			name:        "token 429, Me path",
			workspaceID: "",
			tokenStatus: http.StatusTooManyRequests,
			wantExit:    17,
		},
		{
			name:        "token ok, API 503, Me path",
			workspaceID: "",
			tokenStatus: http.StatusOK,
			tokenBody:   `{"access_token":"x","token_type":"Bearer","expires_in":3600}`,
			apiStatus:   http.StatusServiceUnavailable,
			wantExit:    17,
			wantMsg:     "stayed unavailable while the CLI looked up its workspace ID",
		},
		{
			name:        "token 400 invalid_grant",
			workspaceID: "",
			tokenStatus: http.StatusBadRequest,
			tokenBody:   `{"error":"invalid_grant"}`,
			wantExit:    10,
			wantMsg:     "invalid_grant",
		},
		{
			name:        "token 500, Me path",
			workspaceID: "",
			tokenStatus: http.StatusInternalServerError,
			wantExit:    17,
		},
		{
			name:        "token 504, Me path",
			workspaceID: "",
			tokenStatus: http.StatusGatewayTimeout,
			wantExit:    17,
		},
		{
			// A canceled context from the user is not the SDK giving up, so it
			// must not be reported as unavailable. No request is made.
			name:        "user canceled before the Me lookup",
			workspaceID: "",
			tokenStatus: http.StatusOK,
			tokenBody:   `{"access_token":"x","token_type":"Bearer","expires_in":3600}`,
			canceled:    true,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			routes := map[string]http.HandlerFunc{pathWellKnown: replyWith(http.StatusOK, `{}`)}
			if c.apiStatus != 0 {
				// The Bearer header shows the lookup ran after a good token.
				routes[pathMe] = func(w http.ResponseWriter, r *http.Request) {
					assert.Equal(t, "Bearer x", r.Header.Get("Authorization"))
					replyWith(c.apiStatus, `{}`)(w, r)
				}
			}
			w, srv := m2mClient(t, routes, c.tokenStatus, c.tokenBody, c.workspaceID)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if c.canceled {
				cancel()
			}
			_, err := resolveBuiltEndpoint(ctx, w, srv.Client(), BuiltEndpoint{WorkspaceID: c.workspaceID, WorkspaceIDSource: WorkspaceIDFromConfig})
			if c.canceled {
				// A canceled run keeps its own error, with no configuration exit code.
				require.ErrorIs(t, err, context.Canceled)
				_, isExit := errors.AsType[*ExitError](err)
				assert.False(t, isExit, "%v", err)
				return
			}
			assertExit(t, err, c.wantExit)
			if c.wantErr != "" {
				assert.EqualError(t, err, c.wantErr)
			}
			if c.wantMsg != "" {
				assert.ErrorContains(t, err, c.wantMsg)
			}
		})
	}
}

func TestResolveBuiltEndpointCloud(t *testing.T) {
	const aws = "https://42.zerobus.us-west-2.cloud.databricks.com"
	const azure = "https://42.zerobus.us-west-2.azuredatabricks.net"
	cases := []struct {
		name            string
		wantEndpoint    string
		wantCloud       string
		wantCloudSource string
		wellKnown       http.HandlerFunc
		// summary, when nil, answers with the metastore's lower-case azure cloud.
		summary     http.HandlerFunc
		wantSummary bool
		wantExit    int
		wantErr     string
	}{
		{
			name:            "cloud_provider from .well-known: no metastore call",
			wellKnown:       replyWith(http.StatusOK, `{"cloud_provider":"aws"}`),
			wantEndpoint:    aws,
			wantCloud:       "aws",
			wantCloudSource: cloudFromWellKnown,
		},
		{
			name:            "no cloud_provider: the metastore's cloud",
			wellKnown:       replyWith(http.StatusOK, `{}`),
			wantEndpoint:    azure,
			wantCloud:       "azure",
			wantCloudSource: cloudFromMetastore,
			wantSummary:     true,
		},
		{
			name:            ".well-known fails with 500: the metastore's cloud",
			wellKnown:       replyWith(http.StatusInternalServerError, ""),
			wantEndpoint:    azure,
			wantCloud:       "azure",
			wantCloudSource: cloudFromMetastore,
			wantSummary:     true,
		},
		{
			name:            ".well-known is not JSON: the metastore's cloud",
			wellKnown:       replyWith(http.StatusOK, "not json"),
			wantEndpoint:    azure,
			wantCloud:       "azure",
			wantCloudSource: cloudFromMetastore,
			wantSummary:     true,
		},
		{
			name:            ".well-known has no response: the metastore's cloud",
			wellKnown:       dropConnection,
			wantEndpoint:    azure,
			wantCloud:       "azure",
			wantCloudSource: cloudFromMetastore,
			wantSummary:     true,
		},
		{
			name:            "the metastore's cloud in upper case: lowered",
			wellKnown:       replyWith(http.StatusOK, `{}`),
			summary:         replyWith(http.StatusOK, `{"cloud":"AZURE"}`),
			wantEndpoint:    azure,
			wantCloud:       "azure",
			wantCloudSource: cloudFromMetastore,
			wantSummary:     true,
		},
		{
			name:      "an unknown cloud_provider from .well-known",
			wellKnown: replyWith(http.StatusOK, `{"cloud_provider":"oracle"}`),
			wantExit:  10,
			wantErr:   `the cloud "oracle" (from ` + cloudFromWellKnown + ")",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			summary := c.summary
			if summary == nil {
				summary = replyWith(http.StatusOK, `{"cloud":"azure"}`)
			}
			srv, calls := newLookupServer(t, map[string]http.HandlerFunc{
				pathWellKnown: c.wellKnown,
				pathMe:        meWorkspaceID("42"),
				pathSummary:   summary,
			})
			w := lookupClient(t, srv.URL, "")
			b, err := resolveBuiltEndpoint(t.Context(), w, srv.Client(), BuiltEndpoint{Region: "us-west-2", RegionSource: FlagRegion})
			assertExit(t, err, c.wantExit)
			if c.wantErr != "" {
				assert.ErrorContains(t, err, c.wantErr)
			}
			if c.wantEndpoint != "" {
				assert.Equal(t, c.wantEndpoint, b.Endpoint)
			}
			if c.wantCloud != "" {
				assert.Equal(t, c.wantCloud, b.Cloud)
			}
			if c.wantCloudSource != "" {
				assert.Equal(t, c.wantCloudSource, b.CloudSource)
			}
			assert.Equal(t, c.wantSummary, hasLookup(*calls, pathSummary))
			// Every lookup after the Me call carries the resolved workspace ID. The SDK
			// fetches the host metadata itself before the Me call, without the ID.
			meSeen := false
			for _, call := range *calls {
				if call.route == pathMe {
					meSeen = true
				} else if meSeen {
					assert.Equal(t, "42", call.workspaceID, call.route)
				}
			}
			assert.True(t, meSeen)
		})
	}
}

func TestResolveBuiltEndpointSkipsLookupsWhenAllPartsAreKnown(t *testing.T) {
	srv, calls := newLookupServer(t, nil)
	w := lookupClient(t, srv.URL, "")
	n := len(*calls)
	wellKnownCalls := 0
	hc := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		wellKnownCalls++
		return nil, errors.New("unexpected public cloud lookup")
	})}
	// The given cloud is lower-cased, as the lookups' values are.
	b, err := resolveBuiltEndpoint(t.Context(), w, hc, BuiltEndpoint{
		WorkspaceID:       "42",
		WorkspaceIDSource: FlagWorkspaceID,
		Region:            "us-west-2",
		RegionSource:      FlagRegion,
		Cloud:             "AWS",
		CloudSource:       FlagCloud,
	})
	require.NoError(t, err)
	assert.Equal(t, "https://42.zerobus.us-west-2.cloud.databricks.com", b.Endpoint)
	assert.Equal(t, "aws", b.Cloud)
	assert.Equal(t, "42", w.Config.WorkspaceID)
	// No lookup ran at all, on any route.
	assert.Len(t, *calls, n)
	assert.Zero(t, wellKnownCalls)
	assert.False(t, hasLookup(*calls, pathMe))
	assert.False(t, hasLookup(*calls, pathSummary))
}

func TestResolveBuiltEndpointCloudSkipsWellKnownLookup(t *testing.T) {
	// The metastore also reports a cloud, but the user's cloud wins.
	srv, calls := newLookupServer(t, map[string]http.HandlerFunc{
		pathSummary: replyWith(http.StatusOK, `{"region":"us-west-2","cloud":"azure"}`),
	})
	w := lookupClient(t, srv.URL, "42")
	wellKnownCalls := 0
	hc := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		wellKnownCalls++
		return &http.Response{
			StatusCode: http.StatusNotFound,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader("")),
			Request:    r,
		}, nil
	})}
	b, err := resolveBuiltEndpoint(t.Context(), w, hc, BuiltEndpoint{WorkspaceID: "42", WorkspaceIDSource: WorkspaceIDFromConfig, Cloud: "aws", CloudSource: FlagCloud})
	require.NoError(t, err)
	assert.Equal(t, "https://42.zerobus.us-west-2.cloud.databricks.com", b.Endpoint)
	assert.Equal(t, "aws", b.Cloud)
	assert.Equal(t, FlagCloud, b.CloudSource)
	assert.Equal(t, "us-west-2", b.Region)
	assert.Equal(t, regionFromMetastore, b.RegionSource)
	assert.True(t, hasLookup(*calls, pathSummary))
	assert.False(t, hasLookup(*calls, pathMe))
	assert.Zero(t, wellKnownCalls)
}

func TestResolveBuiltEndpointLooksUpOnlyWorkspaceID(t *testing.T) {
	srv, calls := newLookupServer(t, map[string]http.HandlerFunc{
		pathMe: meWorkspaceID("42"),
	})
	w := lookupClient(t, srv.URL, "")
	wellKnownCalls := 0
	hc := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		wellKnownCalls++
		return nil, errors.New("unexpected public cloud lookup")
	})}
	b, err := resolveBuiltEndpoint(t.Context(), w, hc, BuiltEndpoint{
		Region:       "us-west-2",
		RegionSource: FlagRegion,
		Cloud:        "aws",
		CloudSource:  FlagCloud,
	})
	require.NoError(t, err)
	assert.Equal(t, "https://42.zerobus.us-west-2.cloud.databricks.com", b.Endpoint)
	assert.Equal(t, "42", b.WorkspaceID)
	assert.Equal(t, workspaceIDFromLookup, b.WorkspaceIDSource)
	assert.Equal(t, "42", w.Config.WorkspaceID)
	assert.True(t, hasLookup(*calls, pathMe))
	assert.False(t, hasLookup(*calls, pathSummary))
	assert.Zero(t, wellKnownCalls)
}

func TestResolveBuiltEndpointRegionFromMetastore(t *testing.T) {
	cases := []struct {
		name, wantEndpoint string
		region             string
		routes             map[string]http.HandlerFunc
		wantExit           int
		wantErr            string
		wantCloudSource    string
	}{
		{
			name:         "region from the metastore",
			routes:       map[string]http.HandlerFunc{pathSummary: replyWith(http.StatusOK, `{"region":"us-west-2"}`)},
			wantEndpoint: "https://42.zerobus.us-west-2.cloud.databricks.com",
		},
		{
			name:     "summary forbidden",
			routes:   map[string]http.HandlerFunc{pathSummary: replyWith(http.StatusForbidden, `{"error_code":"PERMISSION_DENIED"}`)},
			wantExit: 10,
			wantErr:  "The service principal has no workspace access",
		},
		{
			name:     "no region",
			routes:   map[string]http.HandlerFunc{pathSummary: replyWith(http.StatusOK, `{}`)},
			wantExit: 10,
			wantErr:  `the metastore reports the region ""`,
		},
		{
			name:     "invalid metastore region",
			routes:   map[string]http.HandlerFunc{pathSummary: replyWith(http.StatusOK, `{"region":"US West 2"}`)},
			wantExit: 10,
			wantErr:  `the metastore reports the region "US West 2"`,
		},
		{
			name: "unknown cloud",
			routes: map[string]http.HandlerFunc{
				pathWellKnown: replyWith(http.StatusOK, `{}`),
				pathSummary:   replyWith(http.StatusOK, `{"region":"us-west-2","cloud":"oracle"}`),
			},
			wantExit: 10,
			wantErr:  `the cloud "oracle"`,
		},
		{
			name:   "the metastore reports no cloud",
			region: "us-west-2",
			routes: map[string]http.HandlerFunc{
				pathWellKnown: replyWith(http.StatusOK, `{}`),
				pathSummary:   replyWith(http.StatusOK, `{"region":"us-west-2"}`),
			},
			wantExit:        10,
			wantCloudSource: cloudFromMetastore,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			routes := map[string]http.HandlerFunc{pathWellKnown: replyWith(http.StatusOK, `{"cloud_provider":"aws"}`)}
			maps.Copy(routes, c.routes)
			srv, _ := newLookupServer(t, routes)
			// The workspace ID is in the profile, so only the region and cloud lookups run.
			w := lookupClient(t, srv.URL, "42")
			parts := BuiltEndpoint{WorkspaceID: "42", WorkspaceIDSource: WorkspaceIDFromConfig}
			if c.region != "" {
				parts.Region = c.region
				parts.RegionSource = FlagRegion
			}
			b, err := resolveBuiltEndpoint(t.Context(), w, srv.Client(), parts)
			assertExit(t, err, c.wantExit)
			if c.wantErr != "" {
				assert.ErrorContains(t, err, c.wantErr)
			}
			assert.Equal(t, c.wantEndpoint, b.Endpoint)
			if c.wantCloudSource != "" {
				assert.Equal(t, c.wantCloudSource, b.CloudSource)
			}
			if c.wantEndpoint != "" {
				assert.Equal(t, regionFromMetastore, b.RegionSource)
			}
		})
	}
}

func TestRegionLookupErrorOffersRegion(t *testing.T) {
	for _, c := range []struct {
		name       string
		haveRegion bool
		wantFlag   bool
	}{
		{name: "region not given", haveRegion: false, wantFlag: true},
		{name: "region given", haveRegion: true, wantFlag: false},
	} {
		t.Run(c.name, func(t *testing.T) {
			err := regionLookupError(errors.New("lookup failed"), c.haveRegion)
			assert.Equal(t, c.wantFlag, strings.Contains(err.Error(), FlagRegion))
		})
	}
}
