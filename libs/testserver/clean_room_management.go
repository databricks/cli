package testserver

import (
	"encoding/json"
	"maps"
	"net/http"
	"strings"

	"github.com/databricks/databricks-sdk-go/service/catalog"
	"github.com/databricks/databricks-sdk-go/service/cleanrooms"
)

func cleanRoomInvalid(message string) Response {
	return apiError(http.StatusBadRequest, "INVALID_PARAMETER_VALUE", message)
}

func cleanRoomNotFound(name string) Response {
	return apiError(http.StatusNotFound, "RESOURCE_DOES_NOT_EXIST",
		"Clean room "+name+" does not exist")
}

func (s *FakeWorkspace) CleanRoomCreate(req Request) Response {
	var room cleanrooms.CleanRoom
	if err := json.Unmarshal(req.Body, &room); err != nil {
		return cleanRoomInvalid(err.Error())
	}
	info := room.RemoteDetailedInfo
	if room.Name == "" || info == nil || info.CloudVendor == "" || info.Region == "" {
		return cleanRoomInvalid("name, cloud_vendor and region are required")
	}
	// The creator is the one collaborator without an invitation.
	info.Creator = nil
	for i, collaborator := range info.Collaborators {
		if collaborator.GlobalMetastoreId == "" || collaborator.CollaboratorAlias == "" {
			return cleanRoomInvalid("Collaborators need a metastore ID and an alias")
		}
		if collaborator.InviteRecipientEmail == "" {
			if info.Creator != nil {
				return cleanRoomInvalid("Only one collaborator can be the creator")
			}
			info.Creator = &info.Collaborators[i]
		}
	}
	if info.Creator == nil {
		return cleanRoomInvalid("The clean room needs a creator")
	}

	defer s.LockUnlock()()

	if _, exists := s.CleanRooms[room.Name]; exists {
		return apiError(http.StatusConflict, "ALREADY_EXISTS",
			"Clean room "+room.Name+" already exists")
	}
	info.CentralCleanRoomId = s.nextUUID()
	room.LocalCollaboratorAlias = info.Creator.CollaboratorAlias
	room.Owner = s.CurrentUser().UserName
	room.CreatedAt = req.nowMilli()
	room.UpdatedAt = room.CreatedAt
	// Only CreateCleanRoomOutputCatalog sets this output-only field.
	room.OutputCatalog = nil
	room.Status = cleanrooms.CleanRoomStatusEnumActive
	s.CleanRooms[room.Name] = room

	// Provisioning completes before the first get, so the SDK waiter can finish.
	return Response{Body: cleanrooms.CleanRoom{
		Name:      room.Name,
		Owner:     room.Owner,
		Comment:   room.Comment,
		CreatedAt: room.CreatedAt,
		Status:    cleanrooms.CleanRoomStatusEnumProvisioning,
	}}
}

func (s *FakeWorkspace) CleanRoomGet(name string) Response {
	defer s.LockUnlock()()

	room, ok := s.CleanRooms[name]
	if !ok {
		return cleanRoomNotFound(name)
	}
	return Response{Body: room}
}

func (s *FakeWorkspace) CleanRoomsList(req Request) Response {
	defer s.LockUnlock()()

	rooms := listChildren(s.CleanRooms, "")
	page, next, invalid := pageWithLimits(req, rooms, 100, 1000)
	if invalid != nil {
		return *invalid
	}
	// ListCleanRooms omits the central clean room details returned by GetCleanRoom.
	for i := range page {
		page[i].RemoteDetailedInfo = nil
	}
	return Response{Body: cleanrooms.ListCleanRoomsResponse{
		CleanRooms:    page,
		NextPageToken: next,
	}}
}

func (s *FakeWorkspace) CleanRoomUpdate(req Request, name string) Response {
	var update struct {
		CleanRoom json.RawMessage `json:"clean_room"`
	}
	if err := json.Unmarshal(req.Body, &update); err != nil {
		return cleanRoomInvalid(err.Error())
	}
	if update.CleanRoom == nil {
		return cleanRoomInvalid("clean_room is required")
	}
	var patch cleanrooms.CleanRoom
	if err := json.Unmarshal(update.CleanRoom, &patch); err != nil {
		return cleanRoomInvalid(err.Error())
	}
	fields, invalid := parseUCUpdate(update.CleanRoom, "UpdateCleanRoom")
	if invalid != nil {
		return *invalid
	}
	for field := range fields {
		switch field {
		case "owner", "comment", "enable_shared_output":
		default:
			return cleanRoomInvalid("Only owner, comment and enable_shared_output can change")
		}
	}

	defer s.LockUnlock()()

	room, ok := s.CleanRooms[name]
	if !ok {
		return cleanRoomNotFound(name)
	}
	applyUpdatedFields(&room, patch, fields)
	room.UpdatedAt = req.nowMilli()
	s.CleanRooms[name] = room
	return Response{Body: room}
}

func (s *FakeWorkspace) CleanRoomDelete(name string) Response {
	defer s.LockUnlock()()

	if _, ok := s.CleanRooms[name]; !ok {
		return cleanRoomNotFound(name)
	}
	delete(s.CleanRooms, name)
	delete(s.CleanRoomRules, name)
	maps.DeleteFunc(s.CleanRoomAssets, func(key string, _ []cleanrooms.CleanRoomAsset) bool {
		return strings.HasPrefix(key, name+"/")
	})
	return Response{}
}

func (s *FakeWorkspace) CleanRoomOutputCatalogCreate(req Request, name string) Response {
	var output cleanrooms.CleanRoomOutputCatalog
	if err := json.Unmarshal(req.Body, &output); err != nil {
		return cleanRoomInvalid(err.Error())
	}
	if output.CatalogName == "" {
		return cleanRoomInvalid("catalog_name is required")
	}

	defer s.LockUnlock()()

	room, ok := s.CleanRooms[name]
	if !ok {
		return cleanRoomNotFound(name)
	}
	if room.OutputCatalog != nil {
		return apiError(http.StatusConflict, "ALREADY_EXISTS",
			"Clean room "+name+" already has an output catalog")
	}
	if _, exists := s.Catalogs[output.CatalogName]; exists {
		return apiError(http.StatusConflict, "CATALOG_ALREADY_EXISTS",
			"Catalog "+output.CatalogName+" already exists")
	}
	s.Catalogs[output.CatalogName] = catalog.CatalogInfo{
		Name:        output.CatalogName,
		FullName:    output.CatalogName,
		MetastoreId: TestMetastore.MetastoreId,
		CreatedAt:   req.nowMilli(),
		Owner:       room.Owner,
	}
	output.Status = cleanrooms.CleanRoomOutputCatalogOutputCatalogStatusCreated
	room.OutputCatalog = &output
	s.CleanRooms[name] = room
	return Response{Body: cleanrooms.CreateCleanRoomOutputCatalogResponse{
		OutputCatalog: output,
	}}
}
