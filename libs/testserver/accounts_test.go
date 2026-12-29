package testserver_test

import (
	"net/http"
	"testing"

	"github.com/databricks/cli/libs/testserver"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/service/disasterrecovery"
	"github.com/databricks/databricks-sdk-go/service/networking"
	"github.com/databricks/databricks-sdk-go/service/oauth2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newAccountClient(t *testing.T) *databricks.AccountClient {
	server := testserver.New(t)
	testserver.AddDefaultHandlers(server)
	a, err := databricks.NewAccountClient(&databricks.Config{Host: server.URL, Token: "token", AccountID: "abc-123"})
	require.NoError(t, err)
	return a
}

func TestNetworkingEndpointsCreateAndList(t *testing.T) {
	a := newAccountClient(t)
	ctx := t.Context()
	var names []string
	for _, displayName := range []string{"first", "second", "third"} {
		endpoint, err := a.Endpoints.CreateEndpoint(ctx, networking.CreateEndpointRequest{
			Parent:   "accounts/abc-123",
			Endpoint: networking.Endpoint{DisplayName: displayName, Region: "us-west-2"},
		})
		require.NoError(t, err)
		assert.Equal(t, "abc-123", endpoint.AccountId)
		assert.Equal(t, "accounts/abc-123/endpoints/"+endpoint.EndpointId, endpoint.Name)
		assert.NotNil(t, endpoint.CreateTime)
		assert.Equal(t, networking.EndpointStatePending, endpoint.State)
		names = append(names, endpoint.Name)
	}
	_, err := a.Endpoints.CreateEndpoint(ctx, networking.CreateEndpointRequest{
		Parent:   "accounts/other",
		Endpoint: networking.Endpoint{DisplayName: "other", Region: "us-west-2"},
	})
	require.NoError(t, err)

	// A page size below the item count makes the iterator follow next_page_token.
	all, err := a.Endpoints.ListEndpointsAll(ctx, networking.ListEndpointsRequest{Parent: "accounts/abc-123", PageSize: 2})
	require.NoError(t, err)
	var listed []string
	for _, endpoint := range all {
		listed = append(listed, endpoint.Name)
	}
	assert.Equal(t, names, listed)
}

func TestAccountFederationPoliciesCreateAndList(t *testing.T) {
	a := newAccountClient(t)
	ctx := t.Context()
	policy, err := a.FederationPolicy.Create(ctx, oauth2.CreateAccountFederationPolicyRequest{
		PolicyId: "policy-1",
		Policy:   oauth2.FederationPolicy{Description: "desc"},
	})
	require.NoError(t, err)
	assert.Equal(t, "accounts/abc-123/federationPolicies/policy-1", policy.Name)
	assert.Equal(t, "policy-1", policy.PolicyId)
	assert.Equal(t, "desc", policy.Description)
	assert.NotEmpty(t, policy.Uid)
	assert.NotEmpty(t, policy.CreateTime)

	_, err = a.FederationPolicy.Create(ctx, oauth2.CreateAccountFederationPolicyRequest{PolicyId: "policy-1"})
	assert.ErrorIs(t, err, apierr.ErrResourceAlreadyExists)

	generated, err := a.FederationPolicy.Create(ctx, oauth2.CreateAccountFederationPolicyRequest{})
	require.NoError(t, err)
	assert.NotEmpty(t, generated.PolicyId)
	assert.Equal(t, "accounts/abc-123/federationPolicies/"+generated.PolicyId, generated.Name)

	all, err := a.FederationPolicy.ListAll(ctx, oauth2.ListAccountFederationPoliciesRequest{PageSize: 1})
	require.NoError(t, err)
	require.Len(t, all, 2)
	assert.ElementsMatch(t, []string{policy.Name, generated.Name}, []string{all[0].Name, all[1].Name})
}

func failoverGroupRequest(id string, validateOnly bool) disasterrecovery.CreateFailoverGroupRequest {
	return disasterrecovery.CreateFailoverGroupRequest{
		Parent:          "accounts/abc-123",
		FailoverGroupId: id,
		ValidateOnly:    validateOnly,
		FailoverGroup: disasterrecovery.FailoverGroup{
			Regions:              []string{"us-east-1", "us-west-2"},
			InitialPrimaryRegion: "us-east-1",
			WorkspaceSets:        []disasterrecovery.WorkspaceSet{{Name: "set-1", WorkspaceIds: []string{"1234", "5678"}}},
			UnityCatalogAssets: &disasterrecovery.UcReplicationConfig{
				Catalogs:                    []disasterrecovery.UcCatalog{{Name: "main"}},
				DataReplicationWorkspaceSet: "set-1",
				LocationMappings:            []disasterrecovery.LocationMapping{{Name: "mapping-1"}},
			},
		},
	}
}

func TestFailoverGroupsCreateAndList(t *testing.T) {
	a := newAccountClient(t)
	ctx := t.Context()
	preview, err := a.DisasterRecovery.CreateFailoverGroup(ctx, failoverGroupRequest("fg-0", true))
	require.NoError(t, err)
	assert.Equal(t, "accounts/abc-123/failover-groups/fg-0", preview.Name)

	for _, id := range []string{"fg-1", "fg-2", "fg-3"} {
		group, err := a.DisasterRecovery.CreateFailoverGroup(ctx, failoverGroupRequest(id, false))
		require.NoError(t, err)
		assert.Equal(t, "accounts/abc-123/failover-groups/"+id, group.Name)
		assert.Equal(t, "us-east-1", group.EffectivePrimaryRegion)
		assert.Empty(t, group.InitialPrimaryRegion)
		assert.NotNil(t, group.CreateTime)
		assert.Equal(t, disasterrecovery.FailoverGroupStateCreating, group.State)
		assert.NotEmpty(t, group.Etag)
		assert.Len(t, group.UnityCatalogAssets.LocationMappings, 1)
	}
	_, err = a.DisasterRecovery.CreateFailoverGroup(ctx, failoverGroupRequest("fg-1", true))
	assert.ErrorIs(t, err, apierr.ErrResourceAlreadyExists)

	all, err := a.DisasterRecovery.ListFailoverGroupsAll(ctx, disasterrecovery.ListFailoverGroupsRequest{Parent: "accounts/abc-123", PageSize: 2})
	require.NoError(t, err)
	var listed []string
	for _, group := range all {
		listed = append(listed, group.Name)
		assert.Empty(t, group.State)
		assert.NotEmpty(t, group.Etag)
		assert.Equal(t, "set-1", group.UnityCatalogAssets.DataReplicationWorkspaceSet)
		assert.Empty(t, group.UnityCatalogAssets.LocationMappings)
	}
	assert.Equal(t, []string{
		"accounts/abc-123/failover-groups/fg-1",
		"accounts/abc-123/failover-groups/fg-2",
		"accounts/abc-123/failover-groups/fg-3",
	}, listed)

	_, err = a.DisasterRecovery.ListFailoverGroupsAll(ctx, disasterrecovery.ListFailoverGroupsRequest{Parent: "accounts/abc-123", PageSize: -1})
	assert.ErrorIs(t, err, apierr.ErrBadRequest)
}

func TestDisasterRecoveryRejectsNonNumericPageSize(t *testing.T) {
	server := testserver.New(t)
	testserver.AddDefaultHandlers(server)
	for _, resource := range []string{"failover-groups", "stable-urls"} {
		path := "/api/disaster-recovery/v1/accounts/abc-123/" + resource
		status, _ := sendTestRequest(t, server, http.MethodGet, path+"?page_size=abc", nil)
		assert.Equal(t, http.StatusBadRequest, status, resource)
	}
}

func stableURLRequest(id string, validateOnly bool) disasterrecovery.CreateStableUrlRequest {
	return disasterrecovery.CreateStableUrlRequest{
		Parent:       "accounts/abc-123",
		StableUrlId:  id,
		ValidateOnly: validateOnly,
		StableUrl:    disasterrecovery.StableUrl{Name: "ignored", InitialWorkspaceId: "1234"},
	}
}

func TestStableUrlsCreateAndList(t *testing.T) {
	a := newAccountClient(t)
	ctx := t.Context()
	preview, err := a.DisasterRecovery.CreateStableUrl(ctx, stableURLRequest("url-0", true))
	require.NoError(t, err)
	assert.Equal(t, "accounts/abc-123/stable-urls/url-0", preview.Name)

	for _, id := range []string{"url-1", "url-2", "url-3"} {
		stableURL, err := a.DisasterRecovery.CreateStableUrl(ctx, stableURLRequest(id, false))
		require.NoError(t, err)
		assert.Equal(t, "accounts/abc-123/stable-urls/"+id, stableURL.Name)
		assert.Equal(t, "1234", stableURL.EffectiveWorkspaceId)
		assert.Empty(t, stableURL.InitialWorkspaceId)
	}
	_, err = a.DisasterRecovery.CreateStableUrl(ctx, stableURLRequest("url-1", false))
	assert.ErrorIs(t, err, apierr.ErrResourceAlreadyExists)

	all, err := a.DisasterRecovery.ListStableUrlsAll(ctx, disasterrecovery.ListStableUrlsRequest{Parent: "accounts/abc-123", PageSize: 2})
	require.NoError(t, err)
	var listed []string
	for _, stableURL := range all {
		listed = append(listed, stableURL.Name)
	}
	assert.Equal(t, []string{
		"accounts/abc-123/stable-urls/url-1",
		"accounts/abc-123/stable-urls/url-2",
		"accounts/abc-123/stable-urls/url-3",
	}, listed)

	_, err = a.DisasterRecovery.ListStableUrlsAll(ctx, disasterrecovery.ListStableUrlsRequest{Parent: "accounts/abc-123", PageSize: -1})
	assert.ErrorIs(t, err, apierr.ErrBadRequest)
}
