package testserver

import (
	"encoding/json"
	"fmt"
	"strconv"

	"github.com/databricks/databricks-sdk-go/service/pipelines"
)

// The server's default and maximum ListGraphElements page size.
const pipelineGraphMaxPageSize = 50

func pipelineGraphKey(pipelineId, updateId string) string {
	return pipelineId + "/" + updateId
}

func pipelineGraphError(statusCode int, errorCode, message string) Response {
	return Response{
		StatusCode: statusCode,
		Body:       map[string]string{"error_code": errorCode, "message": message},
	}
}

// PipelineGraphRecord stores the graph of an update, as the pipeline would
// when the update finishes. The fake has no execution engine to derive one.
func (s *FakeWorkspace) PipelineGraphRecord(req Request) Response {
	var body pipelines.ListGraphElementsResponse
	if err := json.Unmarshal(req.Body, &body); err != nil {
		return pipelineGraphError(400, "INVALID_PARAMETER_VALUE", fmt.Sprintf("cannot unmarshal request body: %s", err))
	}

	defer s.LockUnlock()()
	s.PipelineGraphs[pipelineGraphKey(req.Vars["pipeline_id"], req.Vars["update_id"])] = body.GraphElements
	return Response{Body: map[string]any{}}
}

// PipelineListGraphElements pages through a recorded graph. The page token is
// the offset of the next element.
func (s *FakeWorkspace) PipelineListGraphElements(req Request) Response {
	query := req.URL.Query()
	pageSize := pipelineGraphMaxPageSize
	if v := query.Get("page_size"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n <= 0 {
			return pipelineGraphError(400, "INVALID_PARAMETER_VALUE", "Invalid page size. The page size must be positive.")
		}
		// Larger page sizes are capped, not rejected.
		pageSize = min(n, pipelineGraphMaxPageSize)
	}

	defer s.LockUnlock()()
	updateId := req.Vars["update_id"]
	elements, ok := s.PipelineGraphs[pipelineGraphKey(req.Vars["pipeline_id"], updateId)]
	if !ok {
		// The real server answers RESOURCE_DOES_NOT_EXIST for an unknown update.
		// Updates the fake doesn't know may come from test stubs, so every
		// update without a recorded graph is treated as not ready.
		return pipelineGraphError(404, "NOT_FOUND", fmt.Sprintf("GRAPH_NOT_READY: The graph of update %s is not available.", updateId))
	}

	offset := 0
	if v := query.Get("page_token"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 || n > len(elements) {
			return pipelineGraphError(400, "INVALID_PARAMETER_VALUE", "Invalid page token.")
		}
		offset = n
	}

	end := min(offset+pageSize, len(elements))
	resp := pipelines.ListGraphElementsResponse{GraphElements: elements[offset:end]}
	if end < len(elements) {
		resp.NextPageToken = strconv.Itoa(end)
	}
	return Response{Body: resp}
}
