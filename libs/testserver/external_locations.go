package testserver

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/databricks/databricks-sdk-go/service/catalog"
)

func (s *FakeWorkspace) ExternalLocationsCreate(req Request) Response {
	defer s.LockUnlock()()

	var createRequest catalog.CreateExternalLocation
	if err := json.Unmarshal(req.Body, &createRequest); err != nil {
		return Response{
			Body:       fmt.Sprintf("internal error: %s", err),
			StatusCode: http.StatusInternalServerError,
		}
	}

	if createRequest.Url == "" {
		return Response{
			Body:       "CreateExternalLocation Missing required field: url",
			StatusCode: http.StatusBadRequest,
		}
	}

	// UC lowercases external location names.
	createRequest.Name = strings.ToLower(createRequest.Name)

	if _, exists := s.ExternalLocations[externalLocationKey(createRequest.Name)]; exists {
		return externalLocationAlreadyExists(createRequest.Name)
	}

	locationInfo := catalog.ExternalLocationInfo{
		Name:              createRequest.Name,
		Url:               createRequest.Url,
		CredentialName:    createRequest.CredentialName,
		Comment:           createRequest.Comment,
		ReadOnly:          createRequest.ReadOnly,
		EnableFileEvents:  createRequest.EnableFileEvents,
		Fallback:          createRequest.Fallback,
		EncryptionDetails: createRequest.EncryptionDetails,
		FileEventQueue:    createRequest.FileEventQueue,
		CreatedAt:         nowMilli(),
		CreatedBy:         s.CurrentUser().UserName,
		UpdatedBy:         s.CurrentUser().UserName,
		MetastoreId:       nextUUID(),
		Owner:             s.CurrentUser().UserName,
	}
	locationInfo.UpdatedAt = locationInfo.CreatedAt

	s.ExternalLocations[externalLocationKey(createRequest.Name)] = locationInfo
	return Response{
		Body: locationInfo,
	}
}

func (s *FakeWorkspace) ExternalLocationsList(req Request) Response {
	defer s.LockUnlock()()

	page, nextPageToken, invalid := pageUC(req, s.ExternalLocations, nil)
	if invalid != nil {
		return *invalid
	}
	return Response{Body: catalog.ListExternalLocationsResponse{ExternalLocations: page, NextPageToken: nextPageToken}}
}

func (s *FakeWorkspace) ExternalLocationsUpdate(req Request, name string) Response {
	defer s.LockUnlock()()

	existing, ok := s.ExternalLocations[name]
	if !ok {
		return Response{
			StatusCode: http.StatusNotFound,
			Body:       fmt.Sprintf("external location %s not found", name),
		}
	}

	fields, errResponse := parseUpdateFields(req.Body)
	if errResponse != nil {
		return *errResponse
	}

	var updateRequest catalog.UpdateExternalLocation
	if err := json.Unmarshal(req.Body, &updateRequest); err != nil {
		return Response{
			Body:       fmt.Sprintf("internal error: %s", err),
			StatusCode: http.StatusInternalServerError,
		}
	}

	applyUpdatedFields(&existing, updateRequest, fields)

	if updateRequest.NewName != "" {
		// UC lowercases the new name, as on create.
		newName := strings.ToLower(updateRequest.NewName)
		// A rename to the location's own name, in any case, takes no other location's name.
		if _, taken := s.ExternalLocations[externalLocationKey(newName)]; taken && externalLocationKey(newName) != name {
			return externalLocationAlreadyExists(newName)
		}
		existing.Name = newName

		// Delete the old entry and create with new name
		delete(s.ExternalLocations, name)
		s.moveGrants("external_location", name, newName)
	}

	existing.UpdatedAt = nowMilli()
	existing.UpdatedBy = s.CurrentUser().UserName

	s.ExternalLocations[externalLocationKey(existing.Name)] = existing
	return Response{
		Body: existing,
	}
}

// externalLocationKey is the key an external location is stored under. UC builds every external
// location name lowercased, so it finds one under any case of its name.
func externalLocationKey(name string) string {
	return strings.ToLower(name)
}

// externalLocationAlreadyExists is UC's answer to a create or rename onto a taken name. Unlike
// most UC items, an external location has an error code of its own for it.
func externalLocationAlreadyExists(name string) Response {
	return ucAlreadyExists("EXTERNAL_LOCATION_ALREADY_EXISTS", "External Location", name)
}

func (s *FakeWorkspace) ExternalLocationsDelete(name string) Response {
	defer s.LockUnlock()()

	if _, ok := s.ExternalLocations[name]; !ok {
		return Response{StatusCode: http.StatusNotFound}
	}
	delete(s.ExternalLocations, name)
	// UC drops an external location's grants with it, so a recreated one starts with none.
	delete(s.Grants, grantsKey("external_location", name))
	return Response{}
}
