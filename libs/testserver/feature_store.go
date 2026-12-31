package testserver

import (
	"encoding/json"
	"net/http"

	"github.com/databricks/databricks-sdk-go/service/ml"
)

func (s *FakeWorkspace) OnlineStoresCreate(req Request) Response {
	var store ml.OnlineStore
	if err := json.Unmarshal(req.Body, &store); err != nil {
		return apiError(http.StatusBadRequest, "INVALID_PARAMETER_VALUE", err.Error())
	}

	defer s.LockUnlock()()

	if _, ok := s.OnlineStores[store.Name]; ok {
		return apiError(http.StatusConflict, "ALREADY_EXISTS",
			"Online store "+store.Name+" already exists.")
	}
	store.Creator = s.CurrentUser().UserName
	store.CreationTime = s.nextTimestamp()
	store.State = ml.OnlineStoreStateAvailable
	s.OnlineStores[store.Name] = store
	return Response{Body: store}
}

func (s *FakeWorkspace) OnlineStoresList(req Request) Response {
	defer s.LockUnlock()()

	stores := listChildren(s.OnlineStores, "")
	page, token, invalid := pageByOffset(req, stores, "page_size")
	if invalid != nil {
		return *invalid
	}
	return Response{Body: ml.ListOnlineStoresResponse{
		OnlineStores:  page,
		NextPageToken: token,
	}}
}

type publishedTable struct {
	source     string
	store      string
	pipelineID string
}

func (s *FakeWorkspace) PublishTable(req Request, source string) Response {
	var request ml.PublishTableRequest
	if err := json.Unmarshal(req.Body, &request); err != nil {
		return apiError(http.StatusBadRequest, "INVALID_PARAMETER_VALUE", err.Error())
	}
	spec := request.PublishSpec

	defer s.LockUnlock()()

	if _, ok := s.OnlineStores[spec.OnlineStore]; !ok {
		return resourceNotFound[ml.OnlineStore](spec.OnlineStore)
	}

	// Republishing to the same table reuses the sync pipeline.
	table, exists := s.PublishedTables[spec.OnlineTableName]
	if !exists {
		table = publishedTable{
			source:     source,
			store:      spec.OnlineStore,
			pipelineID: s.nextUUID(),
		}
		s.PublishedTables[spec.OnlineTableName] = table
	} else if table.source != source || table.store != spec.OnlineStore {
		return apiError(http.StatusConflict, "ALREADY_EXISTS",
			"Online table "+spec.OnlineTableName+" already exists.")
	}
	return Response{Body: ml.PublishTableResponse{
		OnlineTableName: spec.OnlineTableName,
		PipelineId:      table.pipelineID,
	}}
}
