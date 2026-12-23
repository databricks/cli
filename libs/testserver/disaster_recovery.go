package testserver

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"

	"github.com/databricks/databricks-sdk-go/service/disasterrecovery"
)

// disasterRecoveryPage is pageByOffset for the Disaster Recovery list APIs, which reject a
// negative page_size instead of using their default page size.
func disasterRecoveryPage[T any](req Request, items []T) ([]T, string, *Response) {
	if pageSize, err := strconv.Atoi(req.URL.Query().Get("page_size")); err == nil && pageSize < 0 {
		invalid := apiError(http.StatusBadRequest, "INVALID_PARAMETER_VALUE", "page_size must not be negative")
		return nil, "", &invalid
	}
	return pageByOffset(req, items, "page_size")
}

func (s *FakeWorkspace) FailoverGroupsCreate(req Request, accountID string) Response {
	var group disasterrecovery.FailoverGroup
	if err := json.Unmarshal(req.Body, &group); err != nil {
		return Response{StatusCode: http.StatusBadRequest, Body: fmt.Sprintf("request parsing error: %s", err)}
	}

	query := req.URL.Query()
	group.Name = "accounts/" + accountID + "/failover-groups/" + query.Get("failover_group_id")
	// The API reads initial_primary_region only on create, and the group starts with it
	// as its effective primary region.
	group.EffectivePrimaryRegion = group.InitialPrimaryRegion
	group.InitialPrimaryRegion = ""
	group.CreateTime = nowTime()

	defer s.LockUnlock()()

	if _, exists := s.FailoverGroups[group.Name]; exists {
		return apiError(http.StatusConflict, "RESOURCE_ALREADY_EXISTS", "Failover group "+group.Name+" already exists")
	}
	if query.Get("validate_only") == "true" {
		return Response{Body: group}
	}
	group.State = disasterrecovery.FailoverGroupStateCreating
	group.Etag = nextUUID()
	// Creation completes before the next request, but create returns CREATING.
	created := group
	group.State = disasterrecovery.FailoverGroupStateActive
	s.FailoverGroups[group.Name] = group
	return Response{Body: created}
}

func (s *FakeWorkspace) RefreshAssetReplicationConfig(req Request) Response {
	var refresh disasterrecovery.RefreshAssetReplicationConfigRequest
	if err := json.Unmarshal(req.Body, &refresh); err != nil {
		return apiError(http.StatusBadRequest, "INVALID_PARAMETER_VALUE", err.Error())
	}

	defer s.LockUnlock()()

	name := "accounts/" + req.Vars["account_id"] + "/failover-groups/" +
		req.Vars["group_id"]
	group, ok := s.FailoverGroups[name]
	if !ok {
		return apiError(http.StatusNotFound, "RESOURCE_DOES_NOT_EXIST",
			"Failover group "+name+" does not exist")
	}
	if group.State != disasterrecovery.FailoverGroupStateActive {
		return apiError(http.StatusBadRequest, "INVALID_STATE",
			"Failover group must be ACTIVE")
	}
	if !refresh.ValidateOnly {
		// The API doesn't expose the set of default asset types. Model the
		// completed refresh through the group's version and modification time.
		group.Etag = nextUUID()
		group.UpdateTime = nowTime()
		s.FailoverGroups[name] = group
	}
	return Response{Body: disasterrecovery.RefreshAssetReplicationConfigResponse{
		FailoverGroup: &group,
	}}
}

func (s *FakeWorkspace) FailoverGroupsList(req Request, accountID string) Response {
	defer s.LockUnlock()()

	groups := listChildren(s.FailoverGroups, "accounts/"+accountID+"/failover-groups/")
	page, nextPageToken, invalid := disasterRecoveryPage(req, groups)
	if invalid != nil {
		return *invalid
	}
	// List entries leave out state, replication_point and
	// unity_catalog_assets.location_mappings, which only a get returns.
	for i, group := range page {
		page[i].State = ""
		page[i].ReplicationPoint = nil
		if group.UnityCatalogAssets != nil {
			assets := *group.UnityCatalogAssets
			assets.LocationMappings = nil
			page[i].UnityCatalogAssets = &assets
		}
	}
	return Response{Body: disasterrecovery.ListFailoverGroupsResponse{FailoverGroups: page, NextPageToken: nextPageToken}}
}

func (s *FakeWorkspace) StableUrlsCreate(req Request, accountID string) Response {
	var stableURL disasterrecovery.StableUrl
	if err := json.Unmarshal(req.Body, &stableURL); err != nil {
		return Response{StatusCode: http.StatusBadRequest, Body: fmt.Sprintf("request parsing error: %s", err)}
	}

	query := req.URL.Query()
	// The API builds the name from stable_url_id, ignoring the request's, reads
	// initial_workspace_id only on create and starts the URL routing to that workspace.
	// The fake generates no url or stable_workspace_id, whose form depends on whether the
	// workspace uses Private Link.
	stableURL.Name = "accounts/" + accountID + "/stable-urls/" + query.Get("stable_url_id")
	stableURL.EffectiveWorkspaceId = stableURL.InitialWorkspaceId
	stableURL.InitialWorkspaceId = ""

	defer s.LockUnlock()()

	if _, exists := s.StableUrls[stableURL.Name]; exists {
		return apiError(http.StatusConflict, "RESOURCE_ALREADY_EXISTS", "Stable URL "+stableURL.Name+" already exists")
	}
	if query.Get("validate_only") == "true" {
		return Response{Body: stableURL}
	}
	s.StableUrls[stableURL.Name] = stableURL
	return Response{Body: stableURL}
}

func (s *FakeWorkspace) StableUrlsList(req Request, accountID string) Response {
	defer s.LockUnlock()()

	stableURLs := listChildren(s.StableUrls, "accounts/"+accountID+"/stable-urls/")
	page, nextPageToken, invalid := disasterRecoveryPage(req, stableURLs)
	if invalid != nil {
		return *invalid
	}
	return Response{Body: disasterrecovery.ListStableUrlsResponse{StableUrls: page, NextPageToken: nextPageToken}}
}
