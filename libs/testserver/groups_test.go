package testserver

import (
	"net/url"
	"testing"

	"github.com/databricks/databricks-sdk-go/service/iam"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGroupsListUsesStoredGroups(test *testing.T) {
	workspace := NewFakeWorkspace("https://workspace.test", "test-token")
	require.Zero(test, workspace.GroupsCreate(Request{Body: []byte(`{"displayName":"team"}`)}).StatusCode)
	require.Zero(test, workspace.GroupsCreate(Request{Body: []byte(`{"displayName":"other"}`)}).StatusCode)
	requestURL, err := url.Parse("/api/2.0/preview/scim/v2/Groups?filter=displayName%20eq%20%22team%22")
	require.NoError(test, err)
	response := workspace.GroupsList(Request{URL: requestURL})
	require.Zero(test, response.StatusCode)
	groups, ok := response.Body.(iam.ListGroupsResponse)
	require.True(test, ok)
	require.Len(test, groups.Resources, 1)
	assert.Equal(test, "team", groups.Resources[0].DisplayName)
	assert.Equal(test, int64(1), groups.TotalResults)

	requestURL.RawQuery = "filter=unsupported"
	assert.Equal(test, 400, workspace.GroupsList(Request{URL: requestURL}).StatusCode)
}

func TestGroupsListPaginates(test *testing.T) {
	workspace := NewFakeWorkspace("https://workspace.test", "test-token")
	workspace.Groups = map[string]iam.Group{
		"1": {Id: "1", DisplayName: "first"},
		"2": {Id: "2", DisplayName: "second"},
	}
	requestURL, err := url.Parse("/api/2.0/preview/scim/v2/Groups?count=1&startIndex=2")
	require.NoError(test, err)
	response := workspace.GroupsList(Request{URL: requestURL})
	require.Zero(test, response.StatusCode)
	groups, ok := response.Body.(iam.ListGroupsResponse)
	require.True(test, ok)
	require.Len(test, groups.Resources, 1)
	assert.Equal(test, "second", groups.Resources[0].DisplayName)
	assert.Equal(test, int64(2), groups.TotalResults)
	assert.Equal(test, int64(2), groups.StartIndex)
	assert.Equal(test, int64(1), groups.ItemsPerPage)

	requestURL.RawQuery = "count=1&startIndex=3"
	response = workspace.GroupsList(Request{URL: requestURL})
	require.Zero(test, response.StatusCode)
	groups, ok = response.Body.(iam.ListGroupsResponse)
	require.True(test, ok)
	assert.Empty(test, groups.Resources)
	assert.Equal(test, int64(2), groups.TotalResults)
	assert.Equal(test, int64(3), groups.StartIndex)
	assert.Zero(test, groups.ItemsPerPage)

	requestURL.RawQuery = "count=-1"
	assert.Equal(test, 400, workspace.GroupsList(Request{URL: requestURL}).StatusCode)
	requestURL.RawQuery = "startIndex=0"
	assert.Equal(test, 400, workspace.GroupsList(Request{URL: requestURL}).StatusCode)
}

func TestGroupsListIncludesBuiltInGroups(test *testing.T) {
	workspace := NewFakeWorkspace("https://workspace.test", "test-token")
	for _, name := range []string{"users", "admins"} {
		requestURL, err := url.Parse("/api/2.0/preview/scim/v2/Groups")
		require.NoError(test, err)
		query := requestURL.Query()
		query.Set("filter", `displayName eq "`+name+`"`)
		requestURL.RawQuery = query.Encode()
		response := workspace.GroupsList(Request{URL: requestURL})
		require.Zero(test, response.StatusCode)
		groups, ok := response.Body.(iam.ListGroupsResponse)
		require.True(test, ok)
		require.Len(test, groups.Resources, 1)
		assert.Equal(test, name, groups.Resources[0].DisplayName)
	}
}
