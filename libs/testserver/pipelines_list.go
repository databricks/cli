package testserver

import (
	"maps"
	"net/http"
	"slices"
	"strconv"

	"github.com/databricks/databricks-sdk-go/service/pipelines"
)

// PipelinesList answers GET /api/2.0/pipelines: a page of the workspace's pipelines, in the
// order of their IDs. The page token is the index of the page's first pipeline. It does not
// filter or order, and says so rather than answering as if it did.
func (s *FakeWorkspace) PipelinesList(req Request) Response {
	query := req.URL.Query()
	for _, unsupported := range []string{"filter", "order_by"} {
		if query.Get(unsupported) != "" {
			return Response{StatusCode: http.StatusBadRequest, Body: map[string]string{
				"error_code": "INVALID_PARAMETER_VALUE",
				"message":    "the test server does not support " + unsupported + " when listing pipelines",
			}}
		}
	}
	size := 25
	if v, err := strconv.Atoi(query.Get("max_results")); err == nil && v > 0 {
		size = v
	}
	start := 0
	if token := query.Get("page_token"); token != "" {
		v, err := strconv.Atoi(token)
		if err != nil || v < 0 {
			return Response{StatusCode: http.StatusBadRequest, Body: map[string]string{
				"error_code": "INVALID_PARAMETER_VALUE",
				"message":    "invalid page_token",
			}}
		}
		start = v
	}

	defer s.LockUnlock()()

	ids := slices.Sorted(maps.Keys(s.Pipelines))
	var resp pipelines.ListPipelinesResponse
	for _, id := range ids[min(start, len(ids)):min(start+size, len(ids))] {
		p := s.Pipelines[id]
		resp.Statuses = append(resp.Statuses, pipelines.PipelineStateInfo{
			PipelineId:      p.PipelineId,
			Name:            p.Name,
			State:           p.State,
			CreatorUserName: p.CreatorUserName,
			RunAsUserName:   p.RunAsUserName,
			ClusterId:       p.ClusterId,
			Health:          pipelines.PipelineStateInfoHealth(p.Health),
		})
	}
	if start+size < len(ids) {
		resp.NextPageToken = strconv.Itoa(start + size)
	}
	return Response{Body: resp}
}
