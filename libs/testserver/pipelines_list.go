package testserver

import (
	"maps"
	"slices"

	"github.com/databricks/databricks-sdk-go/service/pipelines"
)

// PipelinesList answers GET /api/2.0/pipelines: a page of the workspace's pipelines, in the
// order of their IDs. It does not filter or order, and says so rather than answering as if it
// did.
func (s *FakeWorkspace) PipelinesList(req Request) Response {
	query := req.URL.Query()
	if bad := unsupportedParam(query, "pipelines", "filter", "order_by"); bad != nil {
		return *bad
	}

	defer s.LockUnlock()()

	ids := slices.Sorted(maps.Keys(s.Pipelines))
	start, end, next, bad := tokenPage(query, len(ids), "max_results", 25)
	if bad != nil {
		return *bad
	}
	resp := pipelines.ListPipelinesResponse{NextPageToken: next}
	for _, id := range ids[start:end] {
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
	return Response{Body: resp}
}
