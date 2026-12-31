package testserver

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"

	"github.com/databricks/databricks-sdk-go/service/sql"
)

func sqlWarehouseFixUps(warehouse *sql.GetWarehouseResponse, userName string) {
	if warehouse.CreatorName == "" {
		warehouse.CreatorName = userName
	}

	if warehouse.MinNumClusters == 0 {
		warehouse.MinNumClusters = 1
		warehouse.ForceSendFields = append(warehouse.ForceSendFields, "MinNumClusters")
	}

	if warehouse.WarehouseType == "" {
		warehouse.WarehouseType = sql.GetWarehouseResponseWarehouseTypeClassic
	}
}

func (s *FakeWorkspace) SqlWarehousesUpsert(req Request, warehouseId string) Response {
	var warehouse sql.GetWarehouseResponse

	if err := json.Unmarshal(req.Body, &warehouse); err != nil {
		return Response{
			Body:       fmt.Sprintf("internal error: %s", err),
			StatusCode: http.StatusInternalServerError,
		}
	}

	defer s.LockUnlock()()

	if warehouseId != "" {
		_, ok := s.SqlWarehouses[warehouseId]
		if !ok {
			return Response{
				StatusCode: 404,
			}
		}
	} else {
		// Observed on AWS, 2026-12.
		for _, existing := range s.SqlWarehouses {
			if warehouse.Name != "" && existing.Name == warehouse.Name {
				return apiError(http.StatusBadRequest, "INVALID_PARAMETER_VALUE",
					fmt.Sprintf("SQL warehouse with name `%s` already exists", warehouse.Name))
			}
		}
		warehouseId = s.nextUUID()
	}
	warehouse.Id = warehouseId
	if warehouse.Name == "" {
		warehouse.Name = warehouseId
	}
	warehouse.State = sql.StateRunning
	sqlWarehouseFixUps(&warehouse, userForToken(req.Token).UserName)
	s.SqlWarehouses[warehouseId] = warehouse

	return Response{
		StatusCode: 200,
		Body:       warehouse,
	}
}

func (s *FakeWorkspace) SqlWarehousesGet(req Request, warehouseId string) Response {
	defer s.LockUnlock()()

	warehouse, ok := s.SqlWarehouses[warehouseId]
	if !ok {
		return resourceNotFound[sql.GetWarehouseResponse](warehouseId)
	}

	// A started warehouse reports STARTING once, as the API does while it starts, so a
	// command that waits for RUNNING polls again.
	if warehouse.State == sql.StateStarting {
		running := warehouse
		running.State = sql.StateRunning
		s.SqlWarehouses[warehouseId] = running
	}

	return Response{Body: warehouse}
}

func (s *FakeWorkspace) SqlWarehousesStart(req Request, warehouseId string) Response {
	defer s.LockUnlock()()

	warehouse, ok := s.SqlWarehouses[warehouseId]
	if !ok {
		return Response{StatusCode: 404}
	}

	// A stopped warehouse reports STARTING until its next GET, and a start in any other
	// state leaves it RUNNING.
	if warehouse.State == sql.StateStopped {
		warehouse.State = sql.StateStarting
	} else {
		warehouse.State = sql.StateRunning
	}
	s.SqlWarehouses[warehouseId] = warehouse

	return Response{}
}

func (s *FakeWorkspace) SqlWarehousesStop(req Request, warehouseId string) Response {
	defer s.LockUnlock()()

	warehouse, ok := s.SqlWarehouses[warehouseId]
	if !ok {
		return Response{StatusCode: 404}
	}

	warehouse.State = sql.StateStopped
	s.SqlWarehouses[warehouseId] = warehouse

	return Response{}
}

// warehouseUseLevels are the warehouse permission levels that let a principal
// run queries; CAN_VIEW only lets it see the warehouse.
var warehouseUseLevels = []string{"CAN_USE", "CAN_MONITOR", "CAN_MANAGE", "IS_OWNER"}

// guestWarehouseLevels returns the permission levels the guest principal holds
// on a warehouse through direct ACL entries. Call with s.mu held.
func (s *FakeWorkspace) guestWarehouseLevels(warehouseId, principal string) []string {
	var levels []string
	for _, acl := range s.Permissions["/sql/warehouses/"+warehouseId].AccessControlList {
		if acl.UserName != principal && acl.ServicePrincipalName != principal {
			continue
		}
		for _, p := range acl.AllPermissions {
			levels = append(levels, string(p.PermissionLevel))
		}
	}
	return levels
}

// SqlWarehousesList lists warehouses the caller can see. The primary identity
// is an admin and sees every warehouse. The as-test-sp guest sees the
// warehouses it created (it owns them) and those its ACL grants: with only
// CAN_VIEW a warehouse is listed but not usable, and skip_cannot_use=true
// leaves such warehouses out, as on cloud.
func (s *FakeWorkspace) SqlWarehousesList(req Request) Response {
	defer s.LockUnlock()()

	skipCannotUse := req.URL.Query().Get("skip_cannot_use") == "true"
	guest := isGuestToken(req.Token)
	principal := userForToken(req.Token).UserName

	var warehouses []sql.EndpointInfo
	for _, warehouse := range s.SqlWarehouses {
		if guest {
			levels := s.guestWarehouseLevels(warehouse.Id, principal)
			canUse := warehouse.CreatorName == principal || slices.ContainsFunc(levels, func(l string) bool { return slices.Contains(warehouseUseLevels, l) })
			canView := slices.Contains(levels, "CAN_VIEW")
			if !canUse && (skipCannotUse || !canView) {
				continue
			}
		}
		// The API lists each warehouse with the fields that get returns.
		var info sql.EndpointInfo
		if err := jsonConvert(warehouse, &info); err != nil {
			return Response{
				Body:       fmt.Sprintf("internal error: %s", err),
				StatusCode: http.StatusInternalServerError,
			}
		}
		warehouses = append(warehouses, info)
	}
	slices.SortFunc(warehouses, func(a, b sql.EndpointInfo) int {
		return strings.Compare(a.Id, b.Id)
	})

	// The API pages only when page_size is set, and listUsableWarehouses in
	// libs/databrickscfg/cfgpickers relies on that.
	if req.URL.Query().Get("page_size") == "" {
		resp := sql.ListWarehousesResponse{Warehouses: warehouses}
		return Response{StatusCode: 200, Body: resp}
	}
	page, nextPageToken, invalid := pageByOffset(req, warehouses, "page_size")
	if invalid != nil {
		return *invalid
	}
	resp := sql.ListWarehousesResponse{Warehouses: page, NextPageToken: nextPageToken}
	return Response{StatusCode: 200, Body: resp}
}

func (s *FakeWorkspace) SqlDataSourcesList(req Request) Response {
	var dataSources []sql.DataSource
	for key, warehouse := range s.SqlWarehouses {
		dataSources = append(dataSources, sql.DataSource{
			Id:          key,
			Name:        "test_data_source",
			WarehouseId: warehouse.Id,
		})
	}
	sortIfRecorded(s, dataSources, func(source sql.DataSource) string { return source.Id })
	return Response{
		StatusCode: 200,
		Body:       dataSources,
	}
}

func (s *FakeWorkspace) DefaultWarehouseOverridesCreate(req Request) Response {
	var override sql.DefaultWarehouseOverride
	if err := json.Unmarshal(req.Body, &override); err != nil {
		return Response{StatusCode: http.StatusBadRequest, Body: fmt.Sprintf("request parsing error: %s", err)}
	}
	override.DefaultWarehouseOverrideId = req.URL.Query().Get("default_warehouse_override_id")
	override.Name = "default-warehouse-overrides/" + override.DefaultWarehouseOverrideId

	defer s.LockUnlock()()
	s.DefaultWarehouseOverrides[override.Name] = override
	return Response{Body: override}
}

func (s *FakeWorkspace) DefaultWarehouseOverridesList(req Request) Response {
	defer s.LockUnlock()()
	names := slices.Sorted(maps.Keys(s.DefaultWarehouseOverrides))
	page, nextPageToken, invalid := pageByOffset(req, names, "page_size")
	if invalid != nil {
		return *invalid
	}
	resp := sql.ListDefaultWarehouseOverridesResponse{NextPageToken: nextPageToken}
	for _, name := range page {
		resp.DefaultWarehouseOverrides = append(resp.DefaultWarehouseOverrides, s.DefaultWarehouseOverrides[name])
	}
	return Response{Body: resp}
}
