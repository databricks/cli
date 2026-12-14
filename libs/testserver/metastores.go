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

func (s *FakeWorkspace) MetastoresList(req Request) Response {
	defer s.LockUnlock()()

	page, nextPageToken, invalid := pageUC(req, s.Metastores, nil)
	if invalid != nil {
		return *invalid
	}
	return Response{Body: catalog.ListMetastoresResponse{Metastores: page, NextPageToken: nextPageToken}}
}
