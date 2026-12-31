package pipelines

import (
	"errors"
	"fmt"
	"testing"

	"github.com/databricks/databricks-sdk-go/experimental/mocks"
	"github.com/databricks/databricks-sdk-go/service/pipelines"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

// Covers what the golden doesn't: a Hive target, edition on a non-serverless
// pipeline, the run-as fallback and non-source libraries.
func TestNewDescribePipeline(t *testing.T) {
	p := newDescribePipeline(&pipelines.GetPipelineResponse{
		PipelineId: "p",
		RunAs:      &pipelines.RunAs{ServicePrincipalName: "sp-1"},
		Spec: &pipelines.PipelineSpec{
			Target:    "legacy_schema",
			Edition:   "PRO",
			Libraries: []pipelines.PipelineLibrary{{Whl: "dbfs:/lib.whl"}, {File: &pipelines.FileLibrary{Path: "/a.py"}}},
		},
	})
	assert.Equal(t, "legacy_schema", describePublishesTo(p))
	assert.Equal(t, "PRO", p.Edition)
	assert.Equal(t, "sp-1", p.RunAs)
	assert.Equal(t, []string{"/a.py"}, p.Sources)

	assert.Empty(t, describePublishesTo(newDescribePipeline(&pipelines.GetPipelineResponse{PipelineId: "p"})))
	assert.Equal(t, "main", describePublishesTo(describePipeline{Catalog: "main"}))
	assert.Equal(t, "admins", newDescribePipeline(&pipelines.GetPipelineResponse{RunAs: &pipelines.RunAs{GroupName: "admins"}}).RunAs)
}

func TestDescribeSourcesCapsTheList(t *testing.T) {
	var sources []string
	for i := range 12 {
		sources = append(sources, fmt.Sprintf("/s%d.py", i))
	}
	shown := describeSources(sources)
	assert.Len(t, shown, describeSourcesShown+1)
	assert.Equal(t, "… and 2 more", shown[describeSourcesShown])
	assert.Equal(t, sources[:describeSourcesShown], shown[:describeSourcesShown])
	// Appending the count line to a subslice of sources would overwrite
	// sources[10] in the caller's slice.
	assert.Equal(t, "/s10.py", sources[10])
}

func TestFetchDescribeResultSkipsDryRuns(t *testing.T) {
	m := mocks.NewMockWorkspaceClient(t)
	api := m.GetMockPipelinesAPI()
	api.EXPECT().Get(mock.Anything, pipelines.GetPipelineRequest{PipelineId: "p"}).Return(&pipelines.GetPipelineResponse{PipelineId: "p"}, nil)
	dryRun := pipelines.UpdateInfo{UpdateId: "dry", ValidateOnly: true}
	api.EXPECT().ListUpdates(mock.Anything, pipelines.ListUpdatesRequest{PipelineId: "p"}).Return(&pipelines.ListUpdatesResponse{
		Updates: []pipelines.UpdateInfo{{UpdateId: "u1", State: pipelines.UpdateInfoStateCompleted, CreationTime: 1640995200000}, dryRun, {UpdateId: "u2"}, {UpdateId: "u3"}, dryRun, {UpdateId: "u4"}, {UpdateId: "u5"}, {UpdateId: "u6"}},
	}, nil)

	result, err := fetchDescribeResult(t.Context(), pipelineTarget{ID: "p", URL: "https://host/pipelines/p", Client: m.WorkspaceClient})
	require.NoError(t, err)
	var ids []string
	for _, u := range result.RecentUpdates {
		ids = append(ids, u.UpdateId)
	}
	assert.Equal(t, []string{"u1", "u2", "u3", "u4", "u5"}, ids)
	assert.Equal(t, describeUpdate{UpdateId: "u1", State: "COMPLETED", CreationTime: "2022-01-01T00:00:00Z"}, result.RecentUpdates[0])
}

func TestFetchDescribeResultReadsLaterPages(t *testing.T) {
	m := mocks.NewMockWorkspaceClient(t)
	api := m.GetMockPipelinesAPI()
	api.EXPECT().Get(mock.Anything, pipelines.GetPipelineRequest{PipelineId: "p"}).Return(&pipelines.GetPipelineResponse{PipelineId: "p"}, nil)
	dryRun := pipelines.UpdateInfo{UpdateId: "dry", ValidateOnly: true}
	api.EXPECT().ListUpdates(mock.Anything, pipelines.ListUpdatesRequest{PipelineId: "p"}).Return(&pipelines.ListUpdatesResponse{
		Updates:       []pipelines.UpdateInfo{dryRun, dryRun},
		NextPageToken: "page-2",
	}, nil).Once()
	// The mock fails the test on a request for page-3: five updates are enough.
	api.EXPECT().ListUpdates(mock.Anything, pipelines.ListUpdatesRequest{PipelineId: "p", PageToken: "page-2"}).Return(&pipelines.ListUpdatesResponse{
		Updates:       []pipelines.UpdateInfo{{UpdateId: "u1"}, dryRun, {UpdateId: "u2"}, {UpdateId: "u3"}, {UpdateId: "u4"}, {UpdateId: "u5"}, {UpdateId: "u6"}},
		NextPageToken: "page-3",
	}, nil)

	result, err := fetchDescribeResult(t.Context(), pipelineTarget{ID: "p", URL: "https://host/pipelines/p", Client: m.WorkspaceClient})
	require.NoError(t, err)
	var ids []string
	for _, u := range result.RecentUpdates {
		ids = append(ids, u.UpdateId)
	}
	assert.Equal(t, []string{"u1", "u2", "u3", "u4", "u5"}, ids)
}

func TestFetchDescribeResultStopsAtLastPage(t *testing.T) {
	m := mocks.NewMockWorkspaceClient(t)
	api := m.GetMockPipelinesAPI()
	api.EXPECT().Get(mock.Anything, pipelines.GetPipelineRequest{PipelineId: "p"}).Return(&pipelines.GetPipelineResponse{PipelineId: "p"}, nil)
	dryRun := pipelines.UpdateInfo{UpdateId: "dry", ValidateOnly: true}
	api.EXPECT().ListUpdates(mock.Anything, pipelines.ListUpdatesRequest{PipelineId: "p"}).Return(&pipelines.ListUpdatesResponse{
		Updates: []pipelines.UpdateInfo{dryRun, {UpdateId: "u1"}, dryRun},
	}, nil).Once()

	result, err := fetchDescribeResult(t.Context(), pipelineTarget{ID: "p", URL: "https://host/pipelines/p", Client: m.WorkspaceClient})
	require.NoError(t, err)
	require.Len(t, result.RecentUpdates, 1)
	assert.Equal(t, "u1", result.RecentUpdates[0].UpdateId)
}

func TestFetchDescribeResultFailsOnLaterPageError(t *testing.T) {
	m := mocks.NewMockWorkspaceClient(t)
	api := m.GetMockPipelinesAPI()
	api.EXPECT().Get(mock.Anything, pipelines.GetPipelineRequest{PipelineId: "p"}).Return(&pipelines.GetPipelineResponse{PipelineId: "p"}, nil)
	api.EXPECT().ListUpdates(mock.Anything, pipelines.ListUpdatesRequest{PipelineId: "p"}).Return(&pipelines.ListUpdatesResponse{
		Updates:       []pipelines.UpdateInfo{{UpdateId: "u1"}},
		NextPageToken: "page-2",
	}, nil).Once()
	api.EXPECT().ListUpdates(mock.Anything, pipelines.ListUpdatesRequest{PipelineId: "p", PageToken: "page-2"}).Return(nil, errors.New("page 2 failed")).Once()

	result, err := fetchDescribeResult(t.Context(), pipelineTarget{ID: "p", URL: "https://host/pipelines/p", Client: m.WorkspaceClient})
	assert.EqualError(t, err, "failed to list updates of pipeline p: page 2 failed")
	assert.Zero(t, result)
}
