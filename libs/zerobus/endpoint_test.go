package zerobus

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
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
	for _, host := range []string{"https://dbc-1234.cloud.databricks.us", "https://adb-123.4.databricks.azure.cn", "https://dbc-1234.dev.databricks.com"} {
		w := &databricks.WorkspaceClient{Config: &config.Config{Host: host, WorkspaceID: "1"}}
		_, err := ResolveEndpoint(t.Context(), w, nil, "us-gov-west-1", FlagRegion)
		require.Error(t, err, host)
		assert.Contains(t, err.Error(), "--region and zerobus_region don't help: pass the full endpoint with --endpoint", host)
		exit, ok := errors.AsType[*ExitError](err)
		require.True(t, ok, host)
		assert.Equal(t, ExitConfig, exit.Code)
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
