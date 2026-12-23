package testserver

import (
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	sdktime "github.com/databricks/databricks-sdk-go/common/types/time"
	"github.com/databricks/databricks-sdk-go/service/sharing"
)

type deltaShare struct {
	info sharing.ShareInfo
	// SELECT is the only share grant. Recipient IDs survive renames.
	grants      map[string]bool
	refreshedAt int64
}

func sharingConflict(kind, name string) Response {
	return apiError(409, "RESOURCE_ALREADY_EXISTS",
		fmt.Sprintf("%s '%s' already exists.", kind, name))
}

func shareNotFound(name string) Response {
	return ucDoesNotExist("RESOURCE_DOES_NOT_EXIST", "Share", name)
}

func (s *FakeWorkspace) shareCreate(req Request) Response {
	var create sharing.CreateShare
	if err := json.Unmarshal(req.Body, &create); err != nil {
		return apiError(400, "MALFORMED_REQUEST", err.Error())
	}
	defer s.LockUnlock()()
	if _, ok := s.shares[create.Name]; ok {
		return sharingConflict("Share", create.Name)
	}
	now := req.nowMilli()
	user := s.CurrentUser().UserName
	info := sharing.ShareInfo{
		Name:        create.Name,
		Comment:     create.Comment,
		StorageRoot: create.StorageRoot,
		Owner:       user,
		CreatedBy:   user,
		UpdatedBy:   user,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	s.shares[info.Name] = &deltaShare{info: info, grants: map[string]bool{}}
	return Response{Body: info}
}

func (s *FakeWorkspace) shareGet(req Request) Response {
	defer s.LockUnlock()()

	name := req.Vars["name"]
	share, ok := s.shares[name]
	if !ok {
		return shareNotFound(name)
	}
	info := share.info
	if req.URL.Query().Get("include_shared_data") != "true" {
		info.Objects = nil
	}
	return Response{Body: info}
}

func (s *FakeWorkspace) shareDelete(req Request) Response {
	defer s.LockUnlock()()

	name := req.Vars["name"]
	if _, ok := s.shares[name]; !ok {
		return shareNotFound(name)
	}
	delete(s.shares, name)
	return Response{}
}

func (s *FakeWorkspace) shareList(req Request) Response {
	defer s.LockUnlock()()

	var items []sharing.ShareInfo
	for _, share := range listChildren(s.shares, "") {
		info := share.info
		info.Objects = nil
		items = append(items, info)
	}
	page, next, err := pageUCItems(req, items)
	if err != nil {
		return *err
	}
	return Response{Body: sharing.ListSharesResponse{
		Shares: page, NextPageToken: next,
	}}
}

func (s *FakeWorkspace) shareUpdate(req Request) Response {
	var update sharing.UpdateShare
	if err := json.Unmarshal(req.Body, &update); err != nil {
		return apiError(400, "MALFORMED_REQUEST", err.Error())
	}
	fields, err := parseUCUpdate(req.Body, "UpdateShare")
	if err != nil {
		return *err
	}

	defer s.LockUnlock()()
	name := req.Vars["name"]
	share, ok := s.shares[name]
	if !ok {
		return shareNotFound(name)
	}
	info := share.info
	if update.NewName != "" && update.NewName != name {
		if _, exists := s.shares[update.NewName]; exists {
			return sharingConflict("Share", update.NewName)
		}
		info.Name = update.NewName
	}
	applyUpdatedFields(&info, update, fields)
	info.UpdatedAt = req.nowMilli()
	info.UpdatedBy = s.CurrentUser().UserName
	// A failed change must leave all objects and the name intact.
	info.Objects = slices.Clone(info.Objects)
	for _, change := range update.Updates {
		if err := updateShareObject(&info, change); err != nil {
			return *err
		}
	}
	share.info = info
	delete(s.shares, name)
	s.shares[info.Name] = share
	return Response{Body: info}
}

func updateShareObject(
	info *sharing.ShareInfo, change sharing.SharedDataObjectUpdate,
) *Response {
	obj := change.DataObject
	if obj == nil || obj.Name == "" {
		resp := apiError(400, "INVALID_PARAMETER_VALUE", "Missing data_object.name.")
		return &resp
	}
	if obj.DataObjectType == "" {
		obj.DataObjectType = sharing.SharedDataObjectDataObjectTypeTable
	}
	i := slices.IndexFunc(info.Objects, func(o sharing.SharedDataObject) bool {
		return o.Name == obj.Name && o.DataObjectType == obj.DataObjectType
	})
	switch change.Action {
	case sharing.SharedDataObjectUpdateActionAdd:
		if i != -1 {
			resp := sharingConflict("Shared object", obj.Name)
			return &resp
		}
		obj.AddedAt, obj.AddedBy = info.UpdatedAt, info.UpdatedBy
		obj.Status = sharing.SharedDataObjectStatusActive
		if obj.SharedAs == "" && obj.StringSharedAs == "" {
			_, obj.SharedAs, _ = strings.Cut(obj.Name, ".")
		}
		info.Objects = append(info.Objects, *obj)
	case sharing.SharedDataObjectUpdateActionUpdate,
		sharing.SharedDataObjectUpdateActionRemove:
		if i == -1 {
			resp := ucDoesNotExist("RESOURCE_DOES_NOT_EXIST", "Shared object", obj.Name)
			return &resp
		}
		if change.Action == sharing.SharedDataObjectUpdateActionRemove {
			info.Objects = slices.Delete(info.Objects, i, i+1)
		} else {
			old := info.Objects[i]
			obj.AddedAt, obj.AddedBy, obj.Status = old.AddedAt, old.AddedBy, old.Status
			obj.SharedAs = cmp.Or(obj.SharedAs, old.SharedAs)
			info.Objects[i] = *obj
		}
	default:
		resp := apiError(400, "INVALID_PARAMETER_VALUE", "Invalid share update action.")
		return &resp
	}
	return nil
}

func shareGrant(recipient string) sharing.PrivilegeAssignment {
	return sharing.PrivilegeAssignment{
		Principal: recipient, Privileges: []sharing.Privilege{sharing.PrivilegeSelect},
	}
}

func (s *FakeWorkspace) shareGrants(share *deltaShare) []sharing.PrivilegeAssignment {
	var grants []sharing.PrivilegeAssignment
	for _, recipient := range listChildren(s.Recipients, "") {
		if share.grants[recipient.Id] {
			grants = append(grants, shareGrant(recipient.Name))
		}
	}
	return grants
}

func (s *FakeWorkspace) shareUpdatePermissions(req Request) Response {
	var update sharing.UpdateSharePermissions
	if err := json.Unmarshal(req.Body, &update); err != nil {
		return apiError(400, "MALFORMED_REQUEST", err.Error())
	}

	defer s.LockUnlock()()
	name := req.Vars["name"]
	share, ok := s.shares[name]
	if !ok {
		return shareNotFound(name)
	}
	grants := maps.Clone(share.grants)
	for _, change := range update.Changes {
		recipient, ok := s.Recipients[change.Principal]
		if !ok {
			return recipientDoesNotExist(change.Principal)
		}
		for _, p := range slices.Concat(change.Add, change.Remove) {
			if p != string(sharing.PrivilegeSelect) {
				return apiError(400, "INVALID_PARAMETER_VALUE",
					"Only SELECT can be granted on a share.")
			}
		}
		if len(change.Remove) > 0 {
			delete(grants, recipient.Id)
		}
		if len(change.Add) > 0 {
			grants[recipient.Id] = true
		}
	}
	share.grants = grants
	var result sharing.UpdateSharePermissionsResponse
	if !update.OmitPermissionsList {
		result.PrivilegeAssignments = s.shareGrants(share)
	}
	return Response{Body: result}
}

func (s *FakeWorkspace) sharePermissions(req Request) Response {
	defer s.LockUnlock()()

	name := req.Vars["name"]
	share, ok := s.shares[name]
	if !ok {
		return shareNotFound(name)
	}
	page, next, err := pageUCItems(req, s.shareGrants(share))
	if err != nil {
		return *err
	}
	return Response{Body: sharing.GetSharePermissionsResponse{
		PrivilegeAssignments: page, NextPageToken: next,
	}}
}

func (s *FakeWorkspace) recipientSharePermissions(req Request) Response {
	defer s.LockUnlock()()

	name := req.Vars["name"]
	recipient, ok := s.Recipients[name]
	if !ok {
		return recipientDoesNotExist(name)
	}
	var items []sharing.ShareToPrivilegeAssignment
	for _, share := range listChildren(s.shares, "") {
		if share.grants[recipient.Id] {
			items = append(items, sharing.ShareToPrivilegeAssignment{
				ShareName:            share.info.Name,
				PrivilegeAssignments: []sharing.PrivilegeAssignment{shareGrant(name)},
			})
		}
	}
	page, next, err := pageUCItems(req, items)
	if err != nil {
		return *err
	}
	return Response{Body: sharing.GetRecipientSharePermissionsResponse{
		PermissionsOut: page, NextPageToken: next,
	}}
}

// The fake distributes to each recipient metastore's region and completes
// refreshes synchronously. Objects added after a refresh stay pending.
func (s *FakeWorkspace) distributionRegions(
	share *deltaShare,
) map[string]sharing.ShareGlobalDistributionRegion {
	regions := map[string]sharing.ShareGlobalDistributionRegion{}
	for _, r := range s.Recipients {
		if share.grants[r.Id] && r.Region != "" {
			key := strings.ToLower(r.Cloud + ":" + r.Region)
			regions[key] = sharing.ShareGlobalDistributionRegion{
				Cloud: r.Cloud, Region: r.Region,
			}
		}
	}
	return regions
}

func (s *FakeWorkspace) shareRegions(req Request) Response {
	defer s.LockUnlock()()

	name := req.Vars["name"]
	share, ok := s.shares[name]
	if !ok {
		return shareNotFound(name)
	}
	regions := listChildren(s.distributionRegions(share), "")
	page, next, err := pageByOffset(req, regions, "page_size")
	if err != nil {
		return *err
	}
	return Response{Body: sharing.ListShareGlobalDistributionRegionsResponse{
		ShareGlobalDistributionRegions: page, NextPageToken: next,
	}}
}

func (s *FakeWorkspace) shareRefresh(req Request) Response {
	defer s.LockUnlock()()

	name := req.Vars["name"]
	share, ok := s.shares[name]
	if !ok {
		return shareNotFound(name)
	}
	share.refreshedAt = req.nowMilli()
	return Response{Body: sharing.RefreshShareGlobalDistributionResponse{Accepted: true}}
}

func (share *deltaShare) statuses() []sharing.AssetGlobalDistributionStatus {
	var statuses []sharing.AssetGlobalDistributionStatus
	for _, obj := range share.info.Objects {
		status := sharing.AssetGlobalDistributionStatus{
			SharedAs:       cmp.Or(obj.SharedAs, obj.StringSharedAs),
			DataObjectType: obj.DataObjectType,
			State:          sharing.AssetGlobalDistributionStatusStatePending,
		}
		if share.refreshedAt >= obj.AddedAt {
			status.State = sharing.AssetGlobalDistributionStatusStateReplicated
			status.LastReplicatedTime = sdktime.New(time.UnixMilli(share.refreshedAt))
		}
		statuses = append(statuses, status)
	}
	slices.SortFunc(statuses, func(a, b sharing.AssetGlobalDistributionStatus) int {
		return cmp.Or(cmp.Compare(a.SharedAs, b.SharedAs),
			cmp.Compare(a.DataObjectType, b.DataObjectType))
	})
	return statuses
}

func (s *FakeWorkspace) shareStatuses(req Request) Response {
	defer s.LockUnlock()()

	name := req.Vars["name"]
	share, ok := s.shares[name]
	if !ok {
		return shareNotFound(name)
	}
	query := req.URL.Query()
	key := strings.ToLower(query.Get("cloud") + ":" + query.Get("region"))
	if _, ok := s.distributionRegions(share)[key]; !ok {
		return apiError(404, "RESOURCE_DOES_NOT_EXIST",
			"Share is not distributed to "+key+".")
	}
	page, next, err := pageByOffset(req, share.statuses(), "page_size")
	if err != nil {
		return *err
	}
	return Response{Body: sharing.ListAssetGlobalDistributionStatusesResponse{
		AssetGlobalDistributionStatuses: page, NextPageToken: next,
	}}
}
