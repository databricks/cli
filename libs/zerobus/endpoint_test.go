package zerobus

import (
	"errors"
	"fmt"
	"net/http"
	"testing"

	"github.com/databricks/databricks-sdk-go"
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

func TestDeriveEndpointRefusesNonPublic(t *testing.T) {
	cases := []struct {
		name, host, cloud, region, id string
	}{
		{
			name:   "govcloud host",
			host:   "https://dbc-1234.cloud.databricks.us",
			cloud:  "aws",
			region: "us-gov-west-1",
			id:     "123",
		},
		{
			name:   "china cloud host",
			host:   "https://adb-123.4.databricks.azure.cn",
			cloud:  "azure",
			region: "chinaeast2",
			id:     "123",
		},
		{
			name:   "development host",
			host:   "https://dbc-1234.dev.databricks.com",
			cloud:  "aws",
			region: "us-west-2",
			id:     "123",
		},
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

func TestBuiltEndpointHintNamesTheRegionSource(t *testing.T) {
	b := BuiltEndpoint{Endpoint: "https://1.zerobus.us-west-9.cloud.databricks.test", WorkspaceID: "1", Cloud: "aws", Region: "us-west-9", RegionSource: FlagRegion}
	h := BuiltEndpointHint(b)
	assert.Contains(t, h, "Check that us-west-9 is the workspace's region")
	assert.Contains(t, h, "--endpoint")

	b.RegionSource = RegionFromMetastore
	assert.NotContains(t, BuiltEndpointHint(b), "Check that")
}

func TestResolveEndpointRefusesNonPublicHostBeforeAnyCall(t *testing.T) {
	for _, host := range []string{"https://dbc-1234.cloud.databricks.us", "https://adb-123.4.databricks.azure.cn", "https://dbc-1234.dev.databricks.com"} {
		w := &databricks.WorkspaceClient{Config: &config.Config{Host: host, WorkspaceID: "1"}}
		_, err := ResolveEndpoint(t.Context(), w, nil, "us-gov-west-1", FlagRegion)
		require.Error(t, err, host)
		assert.Contains(t, err.Error(), "--region and zerobus_region don't help: pass the full endpoint with --endpoint", host)
		var exit *ExitError
		require.ErrorAs(t, err, &exit)
		assert.Equal(t, ExitConfig, exit.Code)
	}
}

func TestWorkspaceIDFromEndpoint(t *testing.T) {
	id, err := WorkspaceIDFromEndpoint("https://123.zerobus.us-west-2.cloud.databricks.test")
	require.NoError(t, err)
	assert.Equal(t, "123", id)

	_, err = WorkspaceIDFromEndpoint("https://my-ws.cloud.databricks.test")
	assert.ErrorContains(t, err, "numeric workspace ID")
}
