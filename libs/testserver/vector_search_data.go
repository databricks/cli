package testserver

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"

	"github.com/databricks/databricks-sdk-go/service/vectorsearch"
)

func vectorIndexAction(
	action func(*fakeVectorSearchIndex, Request) Response,
) HandlerFunc {
	return func(req Request) any {
		s := req.Workspace
		defer s.LockUnlock()()

		name := req.Vars["index_name"]
		index, ok := s.VectorSearchIndexes[name]
		if !ok {
			return resourceNotFound[vectorsearch.VectorIndex](name)
		}
		endpoint, ok := s.VectorSearchEndpoints[index.EndpointName]
		if !ok || endpoint.Id != index.EndpointUuid ||
			endpoint.EndpointStatus.State != vectorsearch.EndpointStatusStateOnline {
			return apiError(http.StatusBadRequest, "INVALID_STATE",
				"Index endpoint is not online")
		}

		response := action(&index, req)
		s.VectorSearchIndexes[name] = index
		return response
	}
}

func invalidVectorRequest(message string) Response {
	return apiError(http.StatusBadRequest, "INVALID_PARAMETER_VALUE", message)
}

func (index *fakeVectorSearchIndex) sync(_ Request) Response {
	if index.IndexType != vectorsearch.VectorIndexTypeDeltaSync ||
		index.DeltaSyncIndexSpec == nil ||
		index.DeltaSyncIndexSpec.PipelineType != vectorsearch.PipelineTypeTriggered {
		return invalidVectorRequest("Sync requires a triggered Delta Sync index")
	}
	// A triggered pipeline finishes synchronously in the fake.
	index.Status = &vectorsearch.VectorIndexStatus{
		Ready:         true,
		DetailedState: vectorsearch.IndexStatusOnlineNoPendingUpdate,
	}
	return Response{}
}

func (index *fakeVectorSearchIndex) updateRowCount() {
	// GET can still be encoding the previous status after releasing the lock.
	status := *index.Status
	status.IndexedRowCount = int64(len(index.rows))
	index.Status = &status
}

func (index *fakeVectorSearchIndex) upsert(req Request) Response {
	if index.IndexType != vectorsearch.VectorIndexTypeDirectAccess {
		return invalidVectorRequest("Upsert requires a Direct Vector Access index")
	}
	var input vectorsearch.UpsertDataVectorIndexRequest
	if err := json.Unmarshal(req.Body, &input); err != nil {
		return invalidVectorRequest(err.Error())
	}
	var rows []map[string]any
	decoder := json.NewDecoder(strings.NewReader(input.InputsJson))
	decoder.UseNumber()
	if err := decoder.Decode(&rows); err != nil {
		return invalidVectorRequest(err.Error())
	}
	for _, row := range rows {
		if row[index.PrimaryKey] == nil {
			return invalidVectorRequest("Missing primary key: " + index.PrimaryKey)
		}
	}
	for _, row := range rows {
		index.rows[fmt.Sprint(row[index.PrimaryKey])] = row
	}
	index.updateRowCount()
	return Response{Body: vectorsearch.UpsertDataVectorIndexResponse{
		Status: vectorsearch.UpsertDataStatusSuccess,
		Result: &vectorsearch.UpsertDataResult{SuccessRowCount: int64(len(rows))},
	}}
}

func (index *fakeVectorSearchIndex) deleteData(req Request) Response {
	if index.IndexType != vectorsearch.VectorIndexTypeDirectAccess {
		return invalidVectorRequest("Delete requires a Direct Vector Access index")
	}
	keys := req.URL.Query()["primary_keys"]
	if len(keys) == 0 {
		return invalidVectorRequest("At least one primary key is required")
	}
	before := len(index.rows)
	for _, key := range keys {
		delete(index.rows, key)
	}
	index.updateRowCount()
	return Response{Body: vectorsearch.DeleteDataVectorIndexResponse{
		Status: vectorsearch.DeleteDataStatusSuccess,
		Result: &vectorsearch.DeleteDataResult{
			SuccessRowCount: int64(before - len(index.rows)),
		},
	}}
}

// Scan returns tagged values, including an explicit tag for zero and false.
func scanValue(value any) *vectorsearch.Value {
	switch v := value.(type) {
	case json.Number:
		number, _ := v.Float64()
		return &vectorsearch.Value{
			NumberValue:     number,
			ForceSendFields: []string{"NumberValue"},
		}
	case string:
		return &vectorsearch.Value{
			StringValue:     v,
			ForceSendFields: []string{"StringValue"},
		}
	case bool:
		return &vectorsearch.Value{
			BoolValue:       v,
			ForceSendFields: []string{"BoolValue"},
		}
	case []any:
		var list vectorsearch.ListValue
		for _, item := range v {
			list.Values = append(list.Values, *scanValue(item))
		}
		return &vectorsearch.Value{ListValue: &list}
	}
	return &vectorsearch.Value{}
}

func (index *fakeVectorSearchIndex) scan(req Request) Response {
	var input vectorsearch.ScanVectorIndexRequest
	if err := json.Unmarshal(req.Body, &input); err != nil {
		return invalidVectorRequest(err.Error())
	}
	if input.NumResults == 0 {
		input.NumResults = 10
	}
	var result vectorsearch.ScanVectorIndexResponse
	for _, key := range slices.Sorted(maps.Keys(index.rows)) {
		if key <= input.LastPrimaryKey {
			continue
		}
		row := index.rows[key]
		var entry vectorsearch.Struct
		for _, column := range slices.Sorted(maps.Keys(row)) {
			entry.Fields = append(entry.Fields, vectorsearch.MapStringValueEntry{
				Key:   column,
				Value: scanValue(row[column]),
			})
		}
		result.Data = append(result.Data, entry)
		result.LastPrimaryKey = key
		if len(result.Data) == input.NumResults {
			break
		}
	}
	return Response{Body: result}
}

// The fake supports a single-column full-text search in primary key order.
// One row per page exercises continuation without a thousand-row fixture.
func (index *fakeVectorSearchIndex) query(req Request) Response {
	var input vectorsearch.QueryVectorIndexRequest
	if err := json.Unmarshal(req.Body, &input); err != nil {
		return invalidVectorRequest(err.Error())
	}
	if input.QueryType != "FULL_TEXT" || input.QueryText == "" ||
		len(input.QueryColumns) != 1 || len(input.Columns) == 0 ||
		index.DirectAccessIndexSpec == nil {
		return invalidVectorRequest("Expected a full-text query on one column")
	}
	var schema map[string]string
	rawSchema := index.DirectAccessIndexSpec.SchemaJson
	if err := json.Unmarshal([]byte(rawSchema), &schema); err != nil {
		return invalidVectorRequest(err.Error())
	}
	manifest := &vectorsearch.ResultManifest{ColumnCount: len(input.Columns)}
	for _, column := range input.Columns {
		manifest.Columns = append(manifest.Columns, vectorsearch.ColumnInfo{
			Name:     column,
			TypeText: schema[column],
		})
	}

	if input.NumResults == 0 {
		input.NumResults = 10
	}
	query := strings.ToLower(input.QueryText)
	var rows [][]string
	for _, key := range slices.Sorted(maps.Keys(index.rows)) {
		row := index.rows[key]
		text, _ := row[input.QueryColumns[0]].(string)
		if !strings.Contains(strings.ToLower(text), query) {
			continue
		}
		var values []string
		for _, column := range input.Columns {
			values = append(values, fmt.Sprint(row[column]))
		}
		rows = append(rows, values)
		if len(rows) == input.NumResults {
			break
		}
	}

	page := vectorsearch.QueryVectorIndexResponse{Manifest: manifest}
	if len(rows) == 0 {
		page.Result = &vectorsearch.ResultData{}
	}
	// Save the remaining pages as a snapshot so later upserts cannot change them.
	for i, row := range slices.Backward(rows) {
		page.Result = &vectorsearch.ResultData{DataArray: [][]string{row}, RowCount: 1}
		if i > 0 {
			token := req.Workspace.nextUUID()
			index.pages[token] = page
			page.NextPageToken = token
		}
	}
	return Response{Body: page}
}

func (index *fakeVectorSearchIndex) queryNextPage(req Request) Response {
	var input vectorsearch.QueryVectorIndexNextPageRequest
	if err := json.Unmarshal(req.Body, &input); err != nil {
		return invalidVectorRequest(err.Error())
	}
	page, ok := index.pages[input.PageToken]
	if !ok || (input.EndpointName != "" && input.EndpointName != index.EndpointName) {
		return invalidVectorRequest("Invalid query page token or endpoint")
	}
	return Response{Body: page}
}
