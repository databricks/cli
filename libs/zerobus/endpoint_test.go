package zerobus

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/config"
	"golang.org/x/oauth2"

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
		name, host, cloud, region, id string
	}{
		{
			name:   "unknown cloud",
			host:   "https://dbc-1234.cloud.databricks.com",
			cloud:  "oracle",
			region: "us-west-2",
			id:     "123",
		},
		{
			name:   "no region",
			host:   "https://dbc-1234.cloud.databricks.com",
			cloud:  "aws",
			region: "",
			id:     "123",
		},
		{
			name:   "non-numeric workspace ID",
			host:   "https://dbc-1234.cloud.databricks.com",
			cloud:  "aws",
			region: "us-west-2",
			id:     "abc",
		},
		{
			name:   "host without a scheme",
			host:   "dbc-1234.cloud.databricks.com",
			cloud:  "aws",
			region: "us-west-2",
			id:     "123",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := deriveEndpoint(c.host, c.id, c.cloud, c.region)
			assert.Error(t, err)
		})
	}
}

func TestCredentialsRejected(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want bool
	}{
		{
			name: "401 with no error code",
			err:  &oauth2.RetrieveError{Response: &http.Response{StatusCode: http.StatusUnauthorized}},
			want: true,
		},
		{
			name: "401 with an unknown error code",
			err:  &oauth2.RetrieveError{Response: &http.Response{StatusCode: http.StatusUnauthorized}, ErrorCode: "unauthorized_client"},
			want: true,
		},
		{
			name: "invalid client",
			err:  &oauth2.RetrieveError{Response: &http.Response{StatusCode: http.StatusBadRequest}, ErrorCode: oauthInvalidClient},
			want: true,
		},
		{
			name: "invalid grant",
			err:  &oauth2.RetrieveError{Response: &http.Response{StatusCode: http.StatusBadRequest}, ErrorCode: oauthInvalidGrant},
			want: true,
		},
		{
			name: "403 access denied",
			err:  &oauth2.RetrieveError{Response: &http.Response{StatusCode: http.StatusForbidden}, ErrorCode: "access_denied"},
			want: false,
		},
		{
			name: "500 with no error code",
			err:  &oauth2.RetrieveError{Response: &http.Response{StatusCode: http.StatusInternalServerError}},
			want: false,
		},
		{
			// The SDK can wrap the OAuth error returned by a lookup.
			name: "wrapped invalid grant",
			err:  fmt.Errorf("lookup failed: %w", &oauth2.RetrieveError{Response: &http.Response{StatusCode: http.StatusBadRequest}, ErrorCode: oauthInvalidGrant}),
			want: true,
		},
		{
			name: "400 invalid request",
			err:  &oauth2.RetrieveError{Response: &http.Response{StatusCode: http.StatusBadRequest}, ErrorCode: "invalid_request"},
			want: false,
		},
		{
			name: "plain error",
			err:  errors.New("lookup failed"),
			want: false,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, credentialsRejected(tc.err) != nil)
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

func TestBuiltEndpointHintNamesTheRegionSource(t *testing.T) {
	b := BuiltEndpoint{Endpoint: "https://1.zerobus.us-west-9.cloud.databricks.test", WorkspaceID: "1", Cloud: "aws", Region: "us-west-9", RegionSource: FlagRegion}
	h := BuiltEndpointHint(b)
	assert.Contains(t, h, "Check that us-west-9 is the workspace's region")
	assert.Contains(t, h, "--endpoint")

	b.RegionSource = regionFromMetastore
	assert.NotContains(t, BuiltEndpointHint(b), "Check that")
}

func TestRejectedCredentialsTextIsShared(t *testing.T) {
	retrieveErr := &oauth2.RetrieveError{
		Response:         &http.Response{StatusCode: http.StatusBadRequest},
		ErrorCode:        oauthInvalidClient,
		ErrorDescription: "Client authentication failed",
	}
	lookup := rejectedCredentials(&config.Config{Profile: "P"}, retrieveErr)
	exit, ok := errors.AsType[*ExitError](lookup)
	require.True(t, ok)
	assert.Equal(t, ExitCredentialsRejected, exit.Code)
	assert.Contains(t, lookup.Error(), "(Client authentication failed)")

	mint := &TokenError{Source: "profile P", StatusCode: http.StatusBadRequest}
	mint.oauth.Code = oauthInvalidClient
	mint.oauth.Description = "Client authentication failed"
	assert.Equal(t, rejectedCredentialsMessage("profile P", "Client authentication failed"), mint.Error())
	assert.Equal(t, rejectedCredentialsMessage("profile P", "Client authentication failed"), exit.Err.Error())
}

func TestResolveEndpointRefusesNonPublicHostBeforeAnyCall(t *testing.T) {
	for _, host := range []string{"https://dbc-1234.cloud.databricks.us", "https://adb-123.4.databricks.azure.cn", "https://dbc-1234.dev.databricks.com", "https://dbc-1234.cloud.databricks.com.evil.test"} {
		// Counts the requests the lookups would send, through the SDK and the raw client.
		calls := 0
		counting := roundTripFunc(func(*http.Request) (*http.Response, error) {
			calls++
			return nil, errors.New("unexpected request")
		})
		w := &databricks.WorkspaceClient{Config: &config.Config{Host: host, WorkspaceID: "1", HTTPTransport: counting}}
		_, err := ResolveEndpoint(t.Context(), w, &http.Client{Transport: counting}, "us-gov-west-1", FlagRegion)
		require.Error(t, err, host)
		assert.Contains(t, err.Error(), "--region and zerobus_region don't help: pass the full endpoint with --endpoint", host)
		exit, ok := errors.AsType[*ExitError](err)
		require.True(t, ok, host)
		assert.Equal(t, ExitConfig, exit.Code)
		assert.Zero(t, calls, host)
	}
}

func TestLookupUnavailable(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want bool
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
			name: "token endpoint 503",
			err:  &oauth2.RetrieveError{Response: &http.Response{StatusCode: http.StatusServiceUnavailable}},
			want: true,
		},
		{
			name: "token endpoint 401 is a rejected credential, not unavailable",
			err:  &oauth2.RetrieveError{Response: &http.Response{StatusCode: http.StatusUnauthorized}, ErrorCode: oauthInvalidClient},
			want: false,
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
			name: "plain error",
			err:  errors.New("lookup failed"),
			want: false,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, lookupUnavailable(tc.err))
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

func replyWith(status int, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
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
		wantMe            bool
		routes            map[string]http.HandlerFunc
		wantExit          int
		wantID            string
	}{
		{name: "ID in the profile: no Me call", workspaceID: "42", wantID: "42"},
		{name: "ID from the Me header", routes: map[string]http.HandlerFunc{pathMe: meWorkspaceID("42")}, wantMe: true, wantID: "42"},
		{name: "Me without the header", routes: map[string]http.HandlerFunc{pathMe: meWorkspaceID("")}, wantMe: true, wantExit: 10},
		{name: "Me with a bad header", routes: map[string]http.HandlerFunc{pathMe: meWorkspaceID("abc")}, wantMe: true, wantExit: 10},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			routes := map[string]http.HandlerFunc{pathWellKnown: replyWith(http.StatusOK, `{"cloud_provider":"aws"}`)}
			maps.Copy(routes, c.routes)
			srv, calls := newLookupServer(t, routes)
			w := lookupClient(t, srv.URL, c.workspaceID)
			b, err := resolveBuiltEndpoint(t.Context(), w, srv.Client(), "us-west-2", FlagRegion)
			assertExit(t, err, c.wantExit)
			assert.Equal(t, c.wantID, b.WorkspaceID)
			assert.Equal(t, c.wantID, w.Config.WorkspaceID)
			assert.Equal(t, c.wantMe, hasLookup(*calls, pathMe))
		})
	}
}

func TestResolveBuiltEndpointCloud(t *testing.T) {
	const aws = "https://42.zerobus.us-west-2.cloud.databricks.com"
	const azure = "https://42.zerobus.us-west-2.azuredatabricks.net"
	cases := []struct {
		name, wantEndpoint string
		wellKnown          http.HandlerFunc
		wantSummary        bool
	}{
		{name: "cloud_provider from .well-known: no metastore call", wellKnown: replyWith(http.StatusOK, `{"cloud_provider":"aws"}`), wantEndpoint: aws},
		{name: "no cloud_provider: the metastore's cloud", wellKnown: replyWith(http.StatusOK, `{}`), wantEndpoint: azure, wantSummary: true},
		{name: ".well-known fails with 500: the metastore's cloud", wellKnown: replyWith(http.StatusInternalServerError, ""), wantEndpoint: azure, wantSummary: true},
		{name: ".well-known is not JSON: the metastore's cloud", wellKnown: replyWith(http.StatusOK, "not json"), wantEndpoint: azure, wantSummary: true},
		{name: ".well-known has no response: the metastore's cloud", wellKnown: dropConnection, wantEndpoint: azure, wantSummary: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			srv, calls := newLookupServer(t, map[string]http.HandlerFunc{
				pathWellKnown: c.wellKnown,
				pathMe:        meWorkspaceID("42"),
				pathSummary:   replyWith(http.StatusOK, `{"cloud":"azure"}`),
			})
			w := lookupClient(t, srv.URL, "")
			b, err := resolveBuiltEndpoint(t.Context(), w, srv.Client(), "us-west-2", FlagRegion)
			require.NoError(t, err)
			assert.Equal(t, c.wantEndpoint, b.Endpoint)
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

func TestResolveBuiltEndpointRegionFromMetastore(t *testing.T) {
	cases := []struct {
		name, wantEndpoint string
		routes             map[string]http.HandlerFunc
		wantExit           int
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
		},
		{
			name:     "no region",
			routes:   map[string]http.HandlerFunc{pathSummary: replyWith(http.StatusOK, `{}`)},
			wantExit: 10,
		},
		{
			name:     "invalid metastore region",
			routes:   map[string]http.HandlerFunc{pathSummary: replyWith(http.StatusOK, `{"region":"US West 2"}`)},
			wantExit: 10,
		},
		{
			name: "unknown cloud",
			routes: map[string]http.HandlerFunc{
				pathWellKnown: replyWith(http.StatusOK, `{}`),
				pathSummary:   replyWith(http.StatusOK, `{"region":"us-west-2","cloud":"oracle"}`),
			},
			wantExit: 10,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			routes := map[string]http.HandlerFunc{pathWellKnown: replyWith(http.StatusOK, `{"cloud_provider":"aws"}`)}
			maps.Copy(routes, c.routes)
			srv, _ := newLookupServer(t, routes)
			// The workspace ID is in the profile, so only the region and cloud lookups run.
			w := lookupClient(t, srv.URL, "42")
			b, err := resolveBuiltEndpoint(t.Context(), w, srv.Client(), "", "")
			assertExit(t, err, c.wantExit)
			assert.Equal(t, c.wantEndpoint, b.Endpoint)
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
