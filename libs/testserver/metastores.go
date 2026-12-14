package testserver

import (
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/databricks/databricks-sdk-go/service/catalog"
)

func (s *FakeWorkspace) MetastoresCreate(req Request) Response {
	defer s.LockUnlock()()

	var createRequest catalog.CreateMetastore
	if err := json.Unmarshal(req.Body, &createRequest); err != nil {
		return Response{
			Body:       fmt.Sprintf("internal error: %s", err),
			StatusCode: http.StatusInternalServerError,
		}
	}

	metastore := catalog.MetastoreInfo{
		MetastoreId:           nextUUID(),
		Name:                  createRequest.Name,
		Region:                createRequest.Region,
		StorageRoot:           createRequest.StorageRoot,
		ExternalAccessEnabled: createRequest.ExternalAccessEnabled,
		Owner:                 s.CurrentUser().UserName,
		CreatedAt:             nowMilli(),
		CreatedBy:             s.CurrentUser().UserName,
		UpdatedBy:             s.CurrentUser().UserName,
	}
	metastore.UpdatedAt = metastore.CreatedAt

	s.Metastores[metastore.MetastoreId] = metastore
	return Response{Body: metastore}
}

func metastoreDoesNotExist(id string) Response {
	return ucDoesNotExist("METASTORE_DOES_NOT_EXIST", "Metastore", id)
}

func (s *FakeWorkspace) MetastoresGet(id string) Response {
	defer s.LockUnlock()()

	metastore, ok := s.Metastores[id]
	if !ok {
		return metastoreDoesNotExist(id)
	}
	return Response{Body: metastore}
}

func (s *FakeWorkspace) MetastoresUpdate(req Request, id string) Response {
	defer s.LockUnlock()()

	metastore, ok := s.Metastores[id]
	if !ok {
		return metastoreDoesNotExist(id)
	}

	fields, errResponse := parseUpdateFields(req.Body)
	if errResponse != nil {
		return *errResponse
	}
	var updateRequest catalog.UpdateMetastore
	if err := json.Unmarshal(req.Body, &updateRequest); err != nil {
		return Response{
			Body:       fmt.Sprintf("internal error: %s", err),
			StatusCode: http.StatusInternalServerError,
		}
	}

	applyUpdatedFields(&metastore, updateRequest, fields)
	if updateRequest.NewName != "" {
		metastore.Name = updateRequest.NewName
	}
	metastore.UpdatedAt = nowMilli()
	metastore.UpdatedBy = s.CurrentUser().UserName

	s.Metastores[id] = metastore
	return Response{Body: metastore}
}

// MetastoresDelete refuses the workspace's own metastore: UC would delete every securable
// in it and leave the workspace with no metastore, which the fake doesn't model. A
// metastore that MetastoresCreate stored holds nothing, so force changes nothing for it.
func (s *FakeWorkspace) MetastoresDelete(id string) Response {
	defer s.LockUnlock()()

	if _, ok := s.Metastores[id]; !ok {
		return metastoreDoesNotExist(id)
	}
	if id == TestMetastore.MetastoreId {
		return Response{
			StatusCode: http.StatusNotImplemented,
			Body: map[string]string{
				"error_code": "NOT_IMPLEMENTED",
				"message":    fmt.Sprintf("The test server does not model deleting the workspace's metastore '%s'.", id),
			},
		}
	}
	delete(s.Metastores, id)
	return Response{}
}

func (s *FakeWorkspace) MetastoresList(req Request) Response {
	defer s.LockUnlock()()

	page, nextPageToken, invalid := pageUC(req, s.Metastores, nil)
	if invalid != nil {
		return *invalid
	}
	return Response{Body: catalog.ListMetastoresResponse{Metastores: page, NextPageToken: nextPageToken}}
}
