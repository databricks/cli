package pipelines

import (
	"testing"

	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/experimental/mocks"
	"github.com/databricks/databricks-sdk-go/service/pipelines"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

func datasetElement(name string, datasetType pipelines.DatasetType) pipelines.GraphElement {
	return pipelines.GraphElement{Identifier: name, Dataset: &pipelines.Dataset{DatasetType: datasetType}}
}

func flowElement(name, output string, inputs ...string) pipelines.GraphElement {
	return pipelines.GraphElement{Identifier: name, Flow: &pipelines.Flow{OutputDataset: output, InputDatasets: inputs}}
}

func nodeNames(nodes []*graphNode) []string {
	var names []string
	for _, n := range nodes {
		names = append(names, n.Name)
	}
	return names
}

func TestBuildPipelineGraph(t *testing.T) {
	g := buildPipelineGraph("p", "u", []pipelines.GraphElement{
		datasetElement("main.s.b", pipelines.DatasetTypeMaterializedView),
		datasetElement("main.s.a", pipelines.DatasetTypeStreamingTable),
		flowElement("main.s.a", "main.s.a"),
		flowElement("main.s.b", "main.s.b", "main.s.a", "main.s.external"),
		// A sink can share a name with a dataset.
		{Identifier: "main.s.a", Sink: &pipelines.Sink{Format: "delta"}},
		{Identifier: "to_sink", Flow: &pipelines.Flow{OutputSink: "main.s.a", InputDatasets: []string{"main.s.b"}}},
		// Kinds added to the API later have none of the known fields set.
		{Identifier: "future"},
		// Writers are taken from flows, not from input_flows.
		{Identifier: "main.s.c", Dataset: &pipelines.Dataset{InputFlows: []string{"main.s.b"}}},
	})

	require.Len(t, g.Nodes, 4)
	a, sink, b, c := g.Nodes[0], g.Nodes[1], g.Nodes[2], g.Nodes[3]
	assert.Equal(t, []string{"main.s.a", "main.s.a", "main.s.b", "main.s.c"}, nodeNames(g.Nodes))
	assert.Equal(t, nodeKindDataset, a.Kind)
	assert.Equal(t, nodeKindSink, sink.Kind)

	// main.s.external names no element, for example because the server
	// truncated it. The read is dropped and counted.
	assert.Equal(t, []graphEdge{{Flow: "main.s.b", Node: a}}, b.Inputs)
	assert.Equal(t, []graphEdge{{Flow: "to_sink", Node: b}}, sink.Inputs)
	assert.Equal(t, []graphEdge{{Flow: "main.s.b", Node: b}}, a.Outputs)
	assert.Empty(t, sink.Outputs)
	assert.Empty(t, c.Inputs)
	assert.Equal(t, 1, g.UnresolvedReferences)
}

func TestBuildPipelineGraphCountsUnresolvedReferences(t *testing.T) {
	g := buildPipelineGraph("p", "u", []pipelines.GraphElement{
		datasetElement("a", pipelines.DatasetTypeStreamingTable),
		datasetElement("b", pipelines.DatasetTypeMaterializedView),
		flowElement("b", "b", "a", "a [string truncated]"),
		// The output and both reads of this flow are lost.
		flowElement("c [string truncated]", "c [string truncated]", "a", "b"),
		// A flow stored before names were kept has no output.
		{Identifier: "old", Flow: &pipelines.Flow{}},
	})
	assert.Equal(t, 5, g.UnresolvedReferences)
}

func TestFindNode(t *testing.T) {
	g := buildPipelineGraph("p", "u", []pipelines.GraphElement{
		datasetElement("main.sales.orders", pipelines.DatasetTypeStreamingTable),
		datasetElement("main.finance.orders", pipelines.DatasetTypeStreamingTable),
		datasetElement("main.sales.customers", pipelines.DatasetTypeStreamingTable),
		datasetElement("customers", pipelines.DatasetTypeView),
		datasetElement("main.sales.my_customers", pipelines.DatasetTypeView),
		datasetElement("main.sales.my-table", pipelines.DatasetTypeView),
		datasetElement("main.sales.Mixed", pipelines.DatasetTypeView),
		datasetElement("main.sales.+events", pipelines.DatasetTypeStreamingTable),
	})

	tests := []struct {
		name    string
		arg     string
		want    string
		wantErr string
	}{
		{
			name: "fully qualified",
			arg:  "main.sales.orders",
			want: "main.sales.orders",
		},
		{
			name: "suffix of whole name parts",
			arg:  "sales.orders",
			want: "main.sales.orders",
		},
		{
			name: "operators are not part of the name",
			arg:  "2+sales.orders+",
			want: "main.sales.orders",
		},
		{
			name: "bare parts are case-insensitive",
			arg:  "MAIN.Sales.Orders",
			want: "main.sales.orders",
		},
		{
			name: "quoted parts compare literally",
			arg:  "`Mixed`",
			want: "main.sales.Mixed",
		},
		{
			name:    "a quoted part of another case does not match",
			arg:     "`mixed`",
			wantErr: "dataset \"`mixed`\" not found in update u; run `pipelines datasets` to list them",
		},
		{
			name: "a quoted part with a reserved character",
			arg:  "sales.`my-table`",
			want: "main.sales.my-table",
		},
		{
			name: "exact match wins over suffix matches",
			arg:  "customers",
			want: "customers",
		},
		{
			name:    "ambiguous",
			arg:     "orders",
			wantErr: `dataset "orders" is ambiguous, it matches: main.finance.orders (dataset), main.sales.orders (dataset)`,
		},
		{
			name:    "partial name part does not match",
			arg:     "ers",
			wantErr: `dataset "ers" not found in update u; run ` + "`pipelines datasets`" + ` to list them`,
		},
		{
			name:    "a name that looks like an operator suggests quoting",
			arg:     "+events",
			wantErr: "dataset \"events\" not found in update u; run `pipelines datasets` to list them. To select main.sales.+events, quote the name: '`+events`'",
		},
		{
			name: "a quoted name with a plus",
			arg:  "`+events`+",
			want: "main.sales.+events",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sel, err := parseLineageSelector(tt.arg)
			require.NoError(t, err)
			n, err := g.findNode(sel, tt.arg)
			if tt.wantErr != "" {
				assert.EqualError(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, n.Name)
		})
	}
}

func TestDisplayType(t *testing.T) {
	tests := []struct {
		node graphNode
		want string
	}{
		{
			node: graphNode{Kind: nodeKindDataset, DatasetType: pipelines.DatasetTypeMaterializedView},
			want: "materialized view",
		},
		{
			node: graphNode{Kind: nodeKindDataset, DatasetType: pipelines.DatasetTypeStreamingTable},
			want: "streaming table",
		},
		{
			node: graphNode{Kind: nodeKindDataset, DatasetType: pipelines.DatasetTypeView},
			want: "view",
		},
		{
			node: graphNode{Kind: nodeKindDataset, DatasetType: pipelines.DatasetTypeManagedTable},
			want: "table",
		},
		{
			node: graphNode{Kind: nodeKindDataset, DatasetType: pipelines.DatasetTypeDatasetTypeUnknown},
			want: "unknown",
		},
		{
			node: graphNode{Kind: nodeKindDataset},
			want: "unknown",
		},
		{
			node: graphNode{Kind: nodeKindDataset, DatasetType: "NEW_TYPE"},
			want: "new type",
		},
		{
			node: graphNode{Kind: nodeKindSink, Format: "kafka"},
			want: "kafka sink",
		},
		{
			node: graphNode{Kind: nodeKindSink},
			want: "sink",
		},
	}
	for _, tt := range tests {
		t.Run(tt.want, func(t *testing.T) {
			assert.Equal(t, tt.want, tt.node.displayType())
		})
	}
}

func graphNotReady(updateId string) error {
	return &apierr.APIError{
		StatusCode: 404,
		ErrorCode:  "NOT_FOUND",
		Message:    "GRAPH_NOT_READY: The graph of update " + updateId + " is not available.",
	}
}

func expectListUpdates(m *mocks.MockWorkspaceClient, updates ...pipelines.UpdateInfo) {
	m.GetMockPipelinesAPI().EXPECT().
		ListUpdates(mock.Anything, pipelines.ListUpdatesRequest{PipelineId: "p"}).
		Return(&pipelines.ListUpdatesResponse{Updates: updates}, nil)
}

func expectListGraphElements(m *mocks.MockWorkspaceClient, updateId string, elements []pipelines.GraphElement, err error) {
	m.GetMockPipelinesAPI().EXPECT().
		ListGraphElementsAll(mock.Anything, pipelines.ListGraphElementsRequest{PipelineId: "p", UpdateId: updateId}).
		Return(elements, err).
		Once()
}

func TestFetchPipelineGraphLastRunFallsBackToPreviousRun(t *testing.T) {
	ctx, stderr := cmdio.NewTestContextWithStderr(t.Context())
	m := mocks.NewMockWorkspaceClient(t)
	expectListUpdates(m,
		pipelines.UpdateInfo{UpdateId: "u4", ValidateOnly: true},
		pipelines.UpdateInfo{UpdateId: "u3"},
		pipelines.UpdateInfo{UpdateId: "u2"},
	)
	expectListGraphElements(m, "u3", nil, graphNotReady("u3"))
	expectListGraphElements(m, "u2", []pipelines.GraphElement{datasetElement("a", pipelines.DatasetTypeView)}, nil)

	g, err := fetchPipelineGraph(ctx, m.WorkspaceClient, "p", graphUpdateFlags{lastRun: true})
	require.NoError(t, err)
	assert.Equal(t, "u2", g.UpdateId)
	assert.Equal(t, []string{"a"}, nodeNames(g.Nodes))
	assert.Equal(t, "Warning: skipping update u3: GRAPH_NOT_READY: The graph of update u3 is not available.\n", stderr.String())
}

func TestFetchPipelineGraphTriesALimitedNumberOfUpdates(t *testing.T) {
	ctx, _ := cmdio.NewTestContextWithStderr(t.Context())
	m := mocks.NewMockWorkspaceClient(t)
	var updates []pipelines.UpdateInfo
	for _, id := range []string{"u7", "u6", "u5", "u4", "u3", "u2", "u1"} {
		updates = append(updates, pipelines.UpdateInfo{UpdateId: id})
	}
	expectListUpdates(m, updates...)
	// The mock fails the test on a call for u2 or u1.
	for _, u := range updates[:maxGraphUpdateCandidates] {
		expectListGraphElements(m, u.UpdateId, nil, graphNotReady(u.UpdateId))
	}

	_, err := fetchPipelineGraph(ctx, m.WorkspaceClient, "p", graphUpdateFlags{lastRun: true})
	assert.EqualError(t, err, "no graph found in the 5 most recent updates of pipeline p, skipping dry runs and test runs; pass --update-id to pick an older update")
}

func TestFetchPipelineGraphDoesNotFallBackOnOtherErrors(t *testing.T) {
	m := mocks.NewMockWorkspaceClient(t)
	expectListUpdates(m, pipelines.UpdateInfo{UpdateId: "u2"}, pipelines.UpdateInfo{UpdateId: "u1"})
	expectListGraphElements(m, "u2", nil, &apierr.APIError{StatusCode: 403, ErrorCode: "PERMISSION_DENIED", Message: "denied"})

	_, err := fetchPipelineGraph(t.Context(), m.WorkspaceClient, "p", graphUpdateFlags{lastRun: true})
	assert.EqualError(t, err, "failed to list graph elements of update u2: denied")
}

func TestFetchPipelineGraphOfGivenUpdate(t *testing.T) {
	m := mocks.NewMockWorkspaceClient(t)
	expectListGraphElements(m, "u1", nil, graphNotReady("u1"))

	_, err := fetchPipelineGraph(t.Context(), m.WorkspaceClient, "p", graphUpdateFlags{updateId: "u1"})
	assert.EqualError(t, err, "update u1 has no graph: GRAPH_NOT_READY: The graph of update u1 is not available.")
}

func TestFetchPipelineGraphWithoutUpdates(t *testing.T) {
	m := mocks.NewMockWorkspaceClient(t)
	expectListUpdates(m, pipelines.UpdateInfo{UpdateId: "u1", ValidateOnly: true})

	_, err := fetchPipelineGraph(t.Context(), m.WorkspaceClient, "p", graphUpdateFlags{lastRun: true})
	assert.EqualError(t, err, "pipeline p has no updates other than dry runs and test runs; run the pipeline first")
}

func TestFetchPipelineGraphDescribeUsesDryRun(t *testing.T) {
	tests := []struct {
		name  string
		flags graphUpdateFlags
	}{
		{
			name: "default",
		},
		{
			name:  "--describe",
			flags: graphUpdateFlags{describe: true},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := mocks.NewMockWorkspaceClient(t)
			expectListUpdates(m,
				pipelines.UpdateInfo{UpdateId: "u2", ValidateOnly: true},
				pipelines.UpdateInfo{UpdateId: "u1"},
			)
			expectListGraphElements(m, "u2", []pipelines.GraphElement{datasetElement("a", pipelines.DatasetTypeView)}, nil)

			g, err := fetchPipelineGraph(t.Context(), m.WorkspaceClient, "p", tt.flags)
			require.NoError(t, err)
			assert.Equal(t, "u2", g.UpdateId)
		})
	}
}

func TestFetchPipelineGraphDescribeFallsBackFromDryRunWithoutGraph(t *testing.T) {
	ctx, stderr := cmdio.NewTestContextWithStderr(t.Context())
	m := mocks.NewMockWorkspaceClient(t)
	expectListUpdates(m,
		pipelines.UpdateInfo{UpdateId: "u2", ValidateOnly: true},
		pipelines.UpdateInfo{UpdateId: "u1"},
	)
	expectListGraphElements(m, "u2", nil, graphNotReady("u2"))
	expectListGraphElements(m, "u1", []pipelines.GraphElement{datasetElement("a", pipelines.DatasetTypeView)}, nil)

	g, err := fetchPipelineGraph(ctx, m.WorkspaceClient, "p", graphUpdateFlags{})
	require.NoError(t, err)
	assert.Equal(t, "u1", g.UpdateId)
	assert.Equal(t, "Warning: skipping update u2: GRAPH_NOT_READY: The graph of update u2 is not available.\n", stderr.String())
}

func TestFetchPipelineGraphDescribeWithoutUpdates(t *testing.T) {
	m := mocks.NewMockWorkspaceClient(t)
	expectListUpdates(m)

	_, err := fetchPipelineGraph(t.Context(), m.WorkspaceClient, "p", graphUpdateFlags{})
	assert.EqualError(t, err, "pipeline p has no updates; run or dry-run the pipeline first")
}

func apiError(statusCode int, errorCode, message string) error {
	return &apierr.APIError{StatusCode: statusCode, ErrorCode: errorCode, Message: message}
}

func TestFetchPipelineGraphFailsFastWhenTheAPIIsDisabled(t *testing.T) {
	m := mocks.NewMockWorkspaceClient(t)
	expectListUpdates(m, pipelines.UpdateInfo{UpdateId: "u2"}, pipelines.UpdateInfo{UpdateId: "u1"})
	// The mock fails the test on a call for u1.
	expectListGraphElements(m, "u2", nil, apiError(404, "ENDPOINT_NOT_FOUND", "API is disabled"))

	_, err := fetchPipelineGraph(t.Context(), m.WorkspaceClient, "p", graphUpdateFlags{})
	assert.EqualError(t, err, "the pipeline graph API is not enabled for this workspace (Private Preview): API is disabled")
}

func TestFetchPipelineGraphFallsBackOnUpdatesNotRecordedYet(t *testing.T) {
	ctx, stderr := cmdio.NewTestContextWithStderr(t.Context())
	m := mocks.NewMockWorkspaceClient(t)
	expectListUpdates(m, pipelines.UpdateInfo{UpdateId: "u2"}, pipelines.UpdateInfo{UpdateId: "u1"})
	expectListGraphElements(m, "u2", nil, apiError(404, "RESOURCE_DOES_NOT_EXIST", "Update u2 not found or not yet recorded."))
	expectListGraphElements(m, "u1", []pipelines.GraphElement{datasetElement("a", pipelines.DatasetTypeView)}, nil)

	g, err := fetchPipelineGraph(ctx, m.WorkspaceClient, "p", graphUpdateFlags{})
	require.NoError(t, err)
	assert.Equal(t, "u1", g.UpdateId)
	assert.Equal(t, []string{"u2"}, g.SkippedUpdates)
	assert.Equal(t, "Warning: skipping update u2: Update u2 not found or not yet recorded.\n", stderr.String())
}

func TestFetchPipelineGraphOfUnknownUpdate(t *testing.T) {
	m := mocks.NewMockWorkspaceClient(t)
	expectListGraphElements(m, "u9", nil, apiError(404, "RESOURCE_DOES_NOT_EXIST", "Update u9 not found or not yet recorded."))

	_, err := fetchPipelineGraph(t.Context(), m.WorkspaceClient, "p", graphUpdateFlags{updateId: "u9"})
	assert.EqualError(t, err, "update u9 not found in pipeline p")
}

func TestFetchPipelineGraphErrorWhenNoUpdateHasAGraph(t *testing.T) {
	tests := []struct {
		name    string
		updates []pipelines.UpdateInfo
		wantErr string
	}{
		{
			name:    "one update",
			updates: []pipelines.UpdateInfo{{UpdateId: "u1"}},
			wantErr: "no graph found in the most recent update of pipeline p; pass --update-id to pick an older update",
		},
		{
			name:    "only dry runs",
			updates: []pipelines.UpdateInfo{{UpdateId: "u2", ValidateOnly: true}, {UpdateId: "u1", ValidateOnly: true}},
			wantErr: "no graph found in the 2 most recent updates of pipeline p; dry runs have no graph yet, so run the pipeline or pass --update-id",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, _ := cmdio.NewTestContextWithStderr(t.Context())
			m := mocks.NewMockWorkspaceClient(t)
			expectListUpdates(m, tt.updates...)
			for _, u := range tt.updates {
				expectListGraphElements(m, u.UpdateId, nil, graphNotReady(u.UpdateId))
			}

			_, err := fetchPipelineGraph(ctx, m.WorkspaceClient, "p", graphUpdateFlags{})
			assert.EqualError(t, err, tt.wantErr)
		})
	}
}

func TestFetchPipelineGraphLastRunReadsMorePagesAndSkipsTestRuns(t *testing.T) {
	m := mocks.NewMockWorkspaceClient(t)
	api := m.GetMockPipelinesAPI()
	api.EXPECT().
		ListUpdates(mock.Anything, pipelines.ListUpdatesRequest{PipelineId: "p"}).
		Return(&pipelines.ListUpdatesResponse{
			Updates: []pipelines.UpdateInfo{
				{UpdateId: "u4", ValidateOnly: true},
				{UpdateId: "u3", TestOnly: true},
			},
			NextPageToken: "page2",
		}, nil)
	api.EXPECT().
		ListUpdates(mock.Anything, pipelines.ListUpdatesRequest{PipelineId: "p", PageToken: "page2"}).
		Return(&pipelines.ListUpdatesResponse{Updates: []pipelines.UpdateInfo{{UpdateId: "u2"}}}, nil)
	// The mock fails the test on a call for u4 or u3.
	expectListGraphElements(m, "u2", []pipelines.GraphElement{datasetElement("a", pipelines.DatasetTypeView)}, nil)

	g, err := fetchPipelineGraph(t.Context(), m.WorkspaceClient, "p", graphUpdateFlags{lastRun: true})
	require.NoError(t, err)
	assert.Equal(t, "u2", g.UpdateId)
	assert.Empty(t, g.SkippedUpdates)
}

func TestFetchPipelineGraphWarnsAboutUnresolvedReferences(t *testing.T) {
	ctx, stderr := cmdio.NewTestContextWithStderr(t.Context())
	m := mocks.NewMockWorkspaceClient(t)
	expectListGraphElements(m, "u1", []pipelines.GraphElement{
		datasetElement("b", pipelines.DatasetTypeView),
		flowElement("b", "b", "a [string truncated]"),
	}, nil)

	_, err := fetchPipelineGraph(ctx, m.WorkspaceClient, "p", graphUpdateFlags{updateId: "u1"})
	require.NoError(t, err)
	assert.Equal(t, "Warning: some flows read or write datasets that are not in the graph (1 unresolved), for example because a name was truncated; the lineage may be incomplete.\n", stderr.String())
}
