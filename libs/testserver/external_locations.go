package testserver

import (
	"encoding/json"
	"fmt"
	"net/http"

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

	// UC checks the name before the storage location (per the UC backend's create handler; not
	// observed on a workspace, which would need a storage credential).
	if _, exists := s.ExternalLocations[createRequest.Name]; exists {
		return apiError(http.StatusBadRequest, "EXTERNAL_LOCATION_ALREADY_EXISTS",
			fmt.Sprintf("External Location '%s' already exists", createRequest.Name))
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
		CreatedAt:         s.nowMilli(),
		CreatedBy:         s.CurrentUser().UserName,
		UpdatedBy:         s.CurrentUser().UserName,
		MetastoreId:       TestMetastore.MetastoreId,
		Owner:             s.CurrentUser().UserName,
	}
	locationInfo.UpdatedAt = locationInfo.CreatedAt

	s.ExternalLocations[createRequest.Name] = locationInfo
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
		existing.Name = updateRequest.NewName

		// Delete the old entry and create with new name
		delete(s.ExternalLocations, name)
		s.moveGrants("external_location", name, updateRequest.NewName)
		s.changeMetadata("external_location", name, updateRequest.NewName, false)
		name = updateRequest.NewName
	}

	existing.UpdatedAt = s.nowMilli()
	existing.UpdatedBy = s.CurrentUser().UserName

	s.ExternalLocations[name] = existing
	return Response{
		Body: existing,
	}
}

func (s *FakeWorkspace) ExternalLocationsDelete(name string) Response {
	defer s.LockUnlock()()

	if _, ok := s.ExternalLocations[name]; !ok {
		return Response{StatusCode: http.StatusNotFound}
	}
	delete(s.ExternalLocations, name)
	// UC drops an external location's grants with it, so a recreated one starts with none.
	delete(s.Grants, grantsKey("external_location", name))
	s.changeMetadata("external_location", name, "", false)
	return Response{}
}
