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
