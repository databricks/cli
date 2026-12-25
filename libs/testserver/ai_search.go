package testserver

import (
	"cmp"
	"encoding/json"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/databricks/databricks-sdk-go/service/aisearch"
)

const aiSearchRoot = "/api/2.0/ai-search/"

var searchEndpointID = sync.OnceValue(func() *regexp.Regexp {
	return regexp.MustCompile("^[a-z0-9]([a-z0-9._-]{0,48}[a-z0-9])?$")
})

type searchRow = map[string]json.RawMessage

// Error text and immediate state transitions are local fixtures for SDK comparisons.
type fakeSearchIndex struct {
	integerKey bool
	info       aisearch.Index
	rows       map[string]searchRow
}

func invalidSearchRequest(message string) Response {
	return apiError(400, "INVALID_PARAMETER_VALUE", message)
}

func createSearchEndpoint(req Request) any {
	var body aisearch.Endpoint
	if err := json.Unmarshal(req.Body, &body); err != nil {
		return invalidSearchRequest(err.Error())
	}
	id := req.URL.Query().Get("endpoint_id")
	if !searchEndpointID().MatchString(id) {
		return invalidSearchRequest("Invalid endpoint_id")
	}
	if body.EndpointType != aisearch.EndpointTypeStandard &&
		body.EndpointType != aisearch.EndpointTypeStorageOptimized {
		return invalidSearchRequest("Invalid endpoint_type")
	}
	if body.BudgetPolicyId != "" && body.UsagePolicyId != "" {
		return invalidSearchRequest("Set only one of budget_policy_id and usage_policy_id")
	}

	s := req.Workspace
	defer s.LockUnlock()()
	name := strings.TrimPrefix(req.URL.Path, aiSearchRoot) + "/" + id
	if _, ok := s.searchEndpoints[name]; ok {
		return apiError(409, "ALREADY_EXISTS", "Endpoint already exists: "+name)
	}
	endpoint := aisearch.Endpoint{
		Name:         name,
		Id:           req.Workspace.nextUUID(),
		Creator:      s.CurrentUser().UserName,
		EndpointType: body.EndpointType,
		EndpointStatus: &aisearch.EndpointStatus{
			State: aisearch.EndpointStatusStateOnline,
		},
		CustomTags:              body.CustomTags,
		EffectiveBudgetPolicyId: cmp.Or(body.BudgetPolicyId, body.UsagePolicyId),
	}
	if body.TargetQps != 0 {
		endpoint.ScalingInfo = &aisearch.EndpointScalingInfo{
			RequestedTargetQps: int64(body.TargetQps),
		}
	}
	s.searchEndpoints[name] = endpoint
	return endpoint
}

func listSearchEndpoints(req Request) any {
	s := req.Workspace
	defer s.LockUnlock()()
	prefix := strings.TrimPrefix(req.URL.Path, aiSearchRoot) + "/"
	items := listChildren(s.searchEndpoints, prefix)
	page, next, invalid := pageByOffset(req, items, "page_size")
	if invalid != nil {
		return *invalid
	}
	return aisearch.ListEndpointsResponse{Endpoints: page, NextPageToken: next}
}

func searchEndpoint(req Request) any {
	s := req.Workspace
	defer s.LockUnlock()()
	name := strings.TrimPrefix(req.URL.Path, aiSearchRoot)
	endpoint, ok := s.searchEndpoints[name]
	if !ok {
		return apiError(404, "NOT_FOUND", "Endpoint not found: "+name)
	}
	if req.Method == http.MethodDelete {
		// A recreated endpoint must not inherit the previous endpoint's indexes.
		maps.DeleteFunc(s.searchIndexes, func(key string, _ *fakeSearchIndex) bool {
			return strings.HasPrefix(key, name+"/indexes/")
		})
		delete(s.searchEndpoints, name)
		return Response{}
	}
	return endpoint
}

func searchIndexes(req Request) any {
	s := req.Workspace
	defer s.LockUnlock()()
	collection := strings.TrimPrefix(req.URL.Path, aiSearchRoot)
	parent := strings.TrimSuffix(collection, "/indexes")
	endpoint, ok := s.searchEndpoints[parent]
	if !ok {
		return apiError(404, "NOT_FOUND", "Endpoint not found: "+parent)
	}
	if req.Method == http.MethodGet {
		items := listChildren(s.searchIndexes, collection+"/")
		page, next, invalid := pageByOffset(req, items, "page_size")
		if invalid != nil {
			return *invalid
		}
		resp := aisearch.ListIndexesResponse{NextPageToken: next}
		for _, index := range page {
			// List returns summaries. Only create and get include the index spec.
			info := index.info
			info.DirectAccessIndexSpec = nil
			info.DeltaSyncIndexSpec = nil
			info.Status = nil
			resp.Indexes = append(resp.Indexes, info)
		}
		return resp
	}

	id := req.URL.Query().Get("index_id")
	if !isValidIndexName(id) {
		return invalidSearchRequest("Expected index_id in the form catalog.schema.name")
	}
	name := collection + "/" + id
	if _, ok := s.searchIndexes[name]; ok {
		return apiError(409, "ALREADY_EXISTS", "Index already exists: "+name)
	}

	var index aisearch.Index
	if err := json.Unmarshal(req.Body, &index); err != nil || index.PrimaryKey == "" {
		return invalidSearchRequest("An index with a primary key is required")
	}
	index.Name = name
	index.Endpoint = req.Vars["endpoint"]
	index.Creator = s.CurrentUser().UserName
	index.IndexSubtype = cmp.Or(index.IndexSubtype, aisearch.IndexSubtypeHybrid)
	index.Status = &aisearch.IndexStatus{Ready: true}
	var integerKey bool
	switch index.IndexType {
	case aisearch.IndexTypeDirectAccess:
		if index.DirectAccessIndexSpec == nil || index.DeltaSyncIndexSpec != nil {
			return invalidSearchRequest("Expected a Direct Access index specification")
		}
		var schema map[string]string
		raw := index.DirectAccessIndexSpec.SchemaJson
		if err := json.Unmarshal([]byte(raw), &schema); err != nil {
			return invalidSearchRequest("Invalid schema_json")
		}
		switch normalizeColumnType(schema[index.PrimaryKey]) {
		case "int", "bigint":
			integerKey = true
		case "string":
		default:
			return invalidSearchRequest("Expected a string or integer primary key")
		}
		index.Status.DetailedState = aisearch.IndexStatusStateOnlineDirectAccess
	case aisearch.IndexTypeDeltaSync:
		spec := index.DeltaSyncIndexSpec
		if spec == nil || spec.SourceTable == "" || index.DirectAccessIndexSpec != nil {
			return invalidSearchRequest("Expected a Delta Sync index specification")
		}
		switch spec.PipelineType {
		case aisearch.PipelineTypeTriggered:
			index.Status.DetailedState = aisearch.IndexStatusStateOnlineNoPendingUpdate
		case aisearch.PipelineTypeContinuous:
			index.Status.DetailedState = aisearch.IndexStatusStateOnlineContinuousUpdate
		default:
			return invalidSearchRequest("Invalid pipeline_type")
		}
	default:
		return invalidSearchRequest("Invalid index_type")
	}
	s.searchIndexes[name] = &fakeSearchIndex{
		info:       index,
		integerKey: integerKey,
		rows:       make(map[string]searchRow),
	}
	endpoint.IndexCount++
	s.searchEndpoints[parent] = endpoint
	return index
}

func searchIndex(req Request) any {
	s := req.Workspace
	defer s.LockUnlock()()
	name, action, _ := strings.Cut(strings.TrimPrefix(req.URL.Path, aiSearchRoot), ":")
	index, ok := s.searchIndexes[name]
	if !ok {
		return apiError(404, "NOT_FOUND", "Index not found: "+name)
	}
	switch req.Method {
	case http.MethodGet:
		info := index.info
		if info.DirectAccessIndexSpec != nil {
			// Create echoes the input schema. Get reads canonical types from Unity Catalog.
			spec := *info.DirectAccessIndexSpec
			spec.SchemaJson = normalizeSchemaJSON(spec.SchemaJson)
			info.DirectAccessIndexSpec = &spec
		}
		return info
	case http.MethodDelete:
		parent, _, _ := strings.Cut(name, "/indexes/")
		endpoint := s.searchEndpoints[parent]
		endpoint.IndexCount--
		s.searchEndpoints[parent] = endpoint
		delete(s.searchIndexes, name)
		return Response{}
	}

	switch action {
	case "sync":
		spec := index.info.DeltaSyncIndexSpec
		if spec == nil || spec.PipelineType != aisearch.PipelineTypeTriggered {
			return invalidSearchRequest("Sync requires a triggered Delta Sync index")
		}
		index.info.Status = &aisearch.IndexStatus{
			Ready:         true,
			DetailedState: aisearch.IndexStatusStateOnlineTriggeredUpdate,
		}
		return aisearch.SyncIndexResponse{}
	case "scan":
		return index.scan(req.Body)
	case "upsertData", "removeData":
		if index.info.IndexType != aisearch.IndexTypeDirectAccess {
			return invalidSearchRequest("Data writes require a Direct Access index")
		}
		if action == "upsertData" {
			return index.upsert(req.Body)
		}
		return index.remove(req.Body)
	}
	return apiError(404, "NOT_FOUND", "Unknown index action: "+action)
}

// Keep column values as raw JSON so a scan preserves large integers and vectors.
func (idx *fakeSearchIndex) upsert(data []byte) any {
	var body aisearch.UpsertDataRequest
	if err := json.Unmarshal(data, &body); err != nil {
		return invalidSearchRequest(err.Error())
	}
	var rows []searchRow
	if err := json.Unmarshal([]byte(body.InputsJson), &rows); err != nil || len(rows) == 0 {
		return invalidSearchRequest("inputs_json must be a non-empty array of rows")
	}
	updates := make(map[string]searchRow)
	for _, row := range rows {
		raw := row[idx.info.PrimaryKey]
		var key string
		if len(raw) == 0 || string(raw) == "null" {
			return invalidSearchRequest("Missing primary key: " + idx.info.PrimaryKey)
		}
		if idx.integerKey {
			if _, err := strconv.ParseInt(string(raw), 10, 64); err != nil {
				return invalidSearchRequest("Expected an integer primary key")
			}
			key = string(raw)
		} else if err := json.Unmarshal(raw, &key); err != nil {
			return invalidSearchRequest("Expected a string primary key")
		}
		updates[key] = row
	}
	maps.Copy(idx.rows, updates)
	idx.setRowCount()
	return aisearch.UpsertDataResponse{
		Status: aisearch.DataModificationStatusSuccess,
		Result: &aisearch.DataModificationResult{SuccessRowCount: int64(len(rows))},
	}
}

func (idx *fakeSearchIndex) remove(data []byte) any {
	var body aisearch.RemoveDataRequest
	if err := json.Unmarshal(data, &body); err != nil || len(body.PrimaryKeys) == 0 {
		return invalidSearchRequest("primary_keys must not be empty")
	}
	// Model successful deletes. Missing keys alone do not signal a per-row failure.
	for _, key := range body.PrimaryKeys {
		delete(idx.rows, key)
	}
	idx.setRowCount()
	return aisearch.RemoveDataResponse{
		Result: &aisearch.DataModificationResult{SuccessRowCount: int64(len(body.PrimaryKeys))},
		Status: aisearch.DataModificationStatusSuccess,
	}
}

func (idx *fakeSearchIndex) setRowCount() {
	// A previous response can still be encoding the old status outside the lock.
	status := *idx.info.Status
	status.IndexedRowCount = int64(len(idx.rows))
	idx.info.Status = &status
}

func (idx *fakeSearchIndex) scan(data []byte) any {
	var body aisearch.ScanIndexRequest
	if err := json.Unmarshal(data, &body); err != nil || body.PageSize < 0 {
		return invalidSearchRequest("Invalid scan request")
	}
	keys := slices.Collect(maps.Keys(idx.rows))
	if idx.integerKey {
		slices.SortFunc(keys, func(a, b string) int {
			x, _ := strconv.ParseInt(a, 10, 64)
			y, _ := strconv.ParseInt(b, 10, 64)
			return cmp.Compare(x, y)
		})
	} else {
		slices.Sort(keys)
	}
	page, next, invalid := pageFromToken(keys, cmp.Or(body.PageSize, 10), body.PageToken)
	if invalid != nil {
		return *invalid
	}
	resp := aisearch.ScanIndexResponse{NextPageToken: next}
	for _, key := range page {
		resp.Data = append(resp.Data, idx.rows[key])
	}
	return resp
}
