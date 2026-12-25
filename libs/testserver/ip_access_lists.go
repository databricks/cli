package testserver

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/netip"

	"github.com/databricks/databricks-sdk-go/service/settings"
)

func ipAccessListNotFound(id string) Response {
	return apiError(http.StatusNotFound, "RESOURCE_DOES_NOT_EXIST",
		fmt.Sprintf("IP access list %s does not exist.", id))
}

func getIPAccessList(req Request) any {
	s := req.Workspace
	defer s.LockUnlock()()

	id := req.Vars["id"]
	list, ok := s.ipAccessLists[id]
	if !ok {
		return ipAccessListNotFound(id)
	}
	return settings.FetchIpAccessListResponse{IpAccessList: &list}
}

func deleteIPAccessList(req Request) any {
	s := req.Workspace
	defer s.LockUnlock()()

	id := req.Vars["id"]
	if _, ok := s.ipAccessLists[id]; !ok {
		return ipAccessListNotFound(id)
	}
	delete(s.ipAccessLists, id)
	return Response{}
}

func writeIPAccessList(req Request) any {
	var input settings.UpdateIpAccessList
	if err := json.Unmarshal(req.Body, &input); err != nil {
		return apiError(400, "INVALID_PARAMETER_VALUE", err.Error())
	}

	s := req.Workspace
	defer s.LockUnlock()()

	id := req.Vars["id"]
	list, exists := s.ipAccessLists[id]
	if req.Method != http.MethodPost && !exists {
		return ipAccessListNotFound(id)
	}
	userID := s.currentUserID()
	now := req.nowMilli()
	if req.Method == http.MethodPatch {
		fields, errResponse := parseUpdateFields(req.Body)
		if errResponse != nil {
			return *errResponse
		}
		applyUpdatedFields(&list, input, fields)
	} else {
		// A replacement clears omitted addresses and keeps the creation metadata.
		list.Label = input.Label
		list.ListType = input.ListType
		list.IpAddresses = input.IpAddresses
		list.Enabled = input.Enabled
		if req.Method == http.MethodPost {
			list.ListId = req.Workspace.nextUUID()
			list.Enabled = true
			list.CreatedAt = now
			list.CreatedBy = userID
		}
	}

	if list.Label == "" {
		return apiError(400, "INVALID_PARAMETER_VALUE", "Label cannot be empty.")
	}
	if list.ListType != settings.ListTypeAllow && list.ListType != settings.ListTypeBlock {
		return apiError(400, "INVALID_PARAMETER_VALUE", "Expected ALLOW or BLOCK.")
	}
	for _, address := range list.IpAddresses {
		if _, err := netip.ParseAddr(address); err != nil {
			if _, err := netip.ParsePrefix(address); err != nil {
				return apiError(400, "INVALID_PARAMETER_VALUE",
					"Invalid IP address or CIDR: "+address)
			}
		}
	}
	list.AddressCount = len(list.IpAddresses)
	total := list.AddressCount
	for otherID, other := range s.ipAccessLists {
		if otherID != list.ListId {
			total += other.AddressCount
		}
	}
	if total > 1000 {
		return apiError(400, "QUOTA_EXCEEDED", "At most 1000 addresses are allowed.")
	}

	list.UpdatedAt = now
	list.UpdatedBy = userID
	// Keep disabled lists and zero address counts explicit despite omitempty.
	list.ForceSendFields = []string{"Enabled", "AddressCount"}
	s.ipAccessLists[list.ListId] = list
	if req.Method == http.MethodPost {
		return settings.CreateIpAccessListResponse{IpAccessList: &list}
	}
	return Response{}
}
