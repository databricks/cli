package pipelines

import (
	"fmt"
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
		flowElement("main.s.b", "main.s.b", "main.s.a", "main.s.a [string truncated]"),
		// A sink can share a name with a dataset.
		{Identifier: "main.s.a", Sink: &pipelines.Sink{Format: "delta"}},
		{Identifier: "to_sink", Flow: &pipelines.Flow{OutputSink: "main.s.a", InputDatasets: []string{"main.s.b"}}},
		// Kinds added to the API later have none of the known fields set.
		{Identifier: "future"},
		// Writers are taken from flows, not from input_flows.
		{Identifier: "main.s.c", Dataset: &pipelines.Dataset{InputFlows: []string{"main.s.b"}}},
		// The output and both reads of this flow are lost.
		flowElement("main.s.d [string truncated]", "main.s.d [string truncated]", "main.s.a", "main.s.b"),
		// A flow stored before names were kept has no output.
		{Identifier: "old", Flow: &pipelines.Flow{}},
	})

	require.Len(t, g.Nodes, 4)
	a, sink, b, c := g.Nodes[0], g.Nodes[1], g.Nodes[2], g.Nodes[3]
	assert.Equal(t, []string{"main.s.a", "main.s.a", "main.s.b", "main.s.c"}, nodeNames(g.Nodes))
	assert.Equal(t, nodeKindDataset, a.Kind)
	assert.Equal(t, nodeKindSink, sink.Kind)
	assert.Equal(t, []graphEdge{{Flow: "main.s.b", Node: a}}, b.Inputs)
	assert.Equal(t, []graphEdge{{Flow: "to_sink", Node: b}}, sink.Inputs)
	assert.Equal(t, []graphEdge{{Flow: "main.s.b", Node: b}}, a.Outputs)
	assert.Empty(t, sink.Outputs)
	assert.Empty(t, c.Inputs)
	// One truncated read, the lost flow's output and its two reads, and the old
	// flow's missing output.
	assert.Equal(t, 5, g.UnresolvedReferences)
}

func TestFindNode(t *testing.T) {
	g := buildPipelineGraph("p", "u", []pipelines.GraphElement{
		datasetElement("main.sales.orders", pipelines.DatasetTypeStreamingTable),
		datasetElement("main.sales.customers", pipelines.DatasetTypeStreamingTable),
		datasetElement("customers", pipelines.DatasetTypeView),
		datasetElement("main.sales.Mixed", pipelines.DatasetTypeView),
		datasetElement("straße", pipelines.DatasetTypeView),
		datasetElement("main.sales.kpi", pipelines.DatasetTypeView),
		datasetElement("main.sales.+events", pipelines.DatasetTypeStreamingTable),
		datasetElement("main.sales.2+events", pipelines.DatasetTypeStreamingTable),
		datasetElement("main.sales.events+3", pipelines.DatasetTypeStreamingTable),
		datasetElement("main.s.clean", pipelines.DatasetTypeStreamingTable),
	})
	tests := []struct {
		arg     string
		want    string
		wantErr string
	}{
		{
			arg:  "sales.orders",
			want: "main.sales.orders",
		},
		{
			arg:  "MAIN.Sales.Orders",
			want: "main.sales.orders",
		},
		{
			// Exact match of a letter whose case forms differ in byte length.
			arg:  "STRAẞE",
			want: "straße",
		},
		{
			// Suffix match with the Kelvin sign, which folds to k.
			arg:  "sales.Kpi",
			want: "main.sales.kpi",
		},
		{
			arg:  "`Mixed`",
			want: "main.sales.Mixed",
		},
		{
			arg:     "`mixed`",
			wantErr: notFound("`mixed`"),
		},
		{
			// An exact match wins over a suffix match.
			arg:  "customers",
			want: "customers",
		},
		{
			// A partial match is on whole parts.
			arg:     "ers",
			wantErr: notFound("ers"),
		},
		{
			arg:  "`+events`+",
			want: "main.sales.+events",
		},
		{
			// Identifiers come back unquoted, so a quoted dot spans two parts.
			arg:  "`s.clean`",
			want: "main.s.clean",
		},
		{
			arg:     "+events+",
			wantErr: notFound("events") + ". To select main.sales.+events, quote the name: '`+events`+'",
		},
		{
			arg:     "2+events",
			wantErr: notFound("events") + ". To select main.sales.2+events, quote the name: '`2+events`'",
		},
		{
			arg:     "events+3",
			wantErr: notFound("events") + ". To select main.sales.events+3, quote the name: '`events+3`'",
		},
	}
	for _, tt := range tests {
		t.Run(tt.arg, func(t *testing.T) {
			sel, err := parseLineageSelector(tt.arg)
			require.NoError(t, err)
			n, err := g.findNode(sel)
			if tt.wantErr != "" {
				assert.EqualError(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, n.Name)
		})
	}
}

func notFound(name string) string {
	return fmt.Sprintf("dataset %q not found in update u; run `pipelines datasets` to list them", name)
}

// TestDisplayType covers the types that the acceptance goldens don't show.
func TestDisplayType(t *testing.T) {
	assert.Equal(t, "unknown", (&graphNode{Kind: nodeKindDataset}).displayType())
	assert.Equal(t, "new type", (&graphNode{Kind: nodeKindDataset, DatasetType: "NEW_TYPE"}).displayType())
	assert.Equal(t, "sink", (&graphNode{Kind: nodeKindSink}).displayType())
}

func graphNotReady(updateId string) error {
	return apiError(404, "NOT_FOUND", "GRAPH_NOT_READY: The graph of update "+updateId+" is not available.")
}

func apiError(statusCode int, errorCode, message string) error {
	return &apierr.APIError{StatusCode: statusCode, ErrorCode: errorCode, Message: message}
}

func expectListUpdates(m *mocks.MockWorkspaceClient, pageToken, nextPageToken string, updates ...pipelines.UpdateInfo) {
	m.GetMockPipelinesAPI().EXPECT().
		ListUpdates(mock.Anything, pipelines.ListUpdatesRequest{PipelineId: "p", PageToken: pageToken}).
		Return(&pipelines.ListUpdatesResponse{Updates: updates, NextPageToken: nextPageToken}, nil)
}

func expectListGraphElements(m *mocks.MockWorkspaceClient, updateId string, elements []pipelines.GraphElement, err error) {
	m.GetMockPipelinesAPI().EXPECT().
		ListGraphElementsAll(mock.Anything, pipelines.ListGraphElementsRequest{PipelineId: "p", UpdateId: updateId}).
		Return(elements, err).
		Once()
}

// newestUpdates returns updates un to u1, newest first.
func newestUpdates(n int, validateOnly bool) []pipelines.UpdateInfo {
	var list []pipelines.UpdateInfo
	for i := n; i > 0; i-- {
		list = append(list, pipelines.UpdateInfo{UpdateId: fmt.Sprintf("u%d", i), ValidateOnly: validateOnly})
	}
	return list
}

// The fallback through dry runs and updates without a graph is in the
// acceptance tests; these are the cases the fake server can't produce.
func TestFetchPipelineGraphErrors(t *testing.T) {
	tests := []struct {
		name    string
		flags   graphUpdateFlags
		updates []pipelines.UpdateInfo
		// A next page of updates exists.
		morePages bool
		// Updates whose graph is requested; each is not ready.
		tried   []string
		wantErr string
	}{
		{
			name:    "no updates",
			wantErr: "pipeline p has no updates; run or dry-run the pipeline first",
		},
		{
			name:    "only dry runs with --last-run",
			flags:   graphUpdateFlags{lastRun: true},
			updates: newestUpdates(2, true),
			wantErr: "pipeline p has no updates other than dry runs and test runs; run the pipeline first",
		},
		{
			name:    "one update",
			updates: newestUpdates(1, false),
			tried:   []string{"u1"},
			wantErr: "no graph found in the most recent update of pipeline p; pass --update-id to pick an older update",
		},
		{
			name:    "only dry runs without a graph",
			updates: newestUpdates(2, true),
			tried:   []string{"u2", "u1"},
			wantErr: "no graph found in the 2 most recent updates of pipeline p; dry runs have no graph yet, so run the pipeline or pass --update-id",
		},
		{
			// The mock fails the test on a call for u2 or u1.
			name:    "at most 5 updates are tried",
			updates: newestUpdates(7, false),
			tried:   []string{"u7", "u6", "u5", "u4", "u3"},
			wantErr: "no graph found in the 5 most recent updates of pipeline p; pass --update-id to pick an older update",
		},
		{
			name:    "the whole history scanned",
			flags:   graphUpdateFlags{lastRun: true},
			updates: newestUpdates(maxGraphUpdatesScanned, true),
			wantErr: "pipeline p has no updates other than dry runs and test runs; run the pipeline first",
		},
		{
			// The mock fails the test if the next page is read.
			name:      "more history than is scanned",
			flags:     graphUpdateFlags{lastRun: true},
			updates:   newestUpdates(maxGraphUpdatesScanned, true),
			morePages: true,
			wantErr:   "no eligible update in the 100 most recent updates of pipeline p; pass --update-id to pick an older one",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, _ := cmdio.NewTestContextWithStderr(t.Context())
			m := mocks.NewMockWorkspaceClient(t)
			next := ""
			if tt.morePages {
				next = "page2"
			}
			expectListUpdates(m, "", next, tt.updates...)
			for _, id := range tt.tried {
				expectListGraphElements(m, id, nil, graphNotReady(id))
			}

			_, err := fetchPipelineGraph(ctx, m.WorkspaceClient, "p", tt.flags)
			assert.EqualError(t, err, tt.wantErr)
		})
	}
}

func TestFetchPipelineGraphDoesNotFallBackOnOtherErrors(t *testing.T) {
	m := mocks.NewMockWorkspaceClient(t)
	expectListUpdates(m, "", "", newestUpdates(2, false)...)
	expectListGraphElements(m, "u2", nil, apiError(403, "PERMISSION_DENIED", "denied"))

	_, err := fetchPipelineGraph(t.Context(), m.WorkspaceClient, "p", graphUpdateFlags{})
	assert.EqualError(t, err, "failed to list graph elements of update u2: denied")
}

func TestFetchPipelineGraphFallsBackOnUpdatesNotRecordedYet(t *testing.T) {
	ctx, stderr := cmdio.NewTestContextWithStderr(t.Context())
	m := mocks.NewMockWorkspaceClient(t)
	expectListUpdates(m, "", "", newestUpdates(2, false)...)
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
	assert.EqualError(t, err, "update u9 not found in pipeline p: Update u9 not found or not yet recorded.")
}

func TestFetchPipelineGraphLastRunFallsBack(t *testing.T) {
	ctx, stderr := cmdio.NewTestContextWithStderr(t.Context())
	m := mocks.NewMockWorkspaceClient(t)
	expectListUpdates(m, "", "",
		pipelines.UpdateInfo{UpdateId: "u4", ValidateOnly: true},
		pipelines.UpdateInfo{UpdateId: "u3"},
		pipelines.UpdateInfo{UpdateId: "u2", State: pipelines.UpdateInfoStateFailed},
	)
	// The mock fails the test on a call for the dry run u4.
	expectListGraphElements(m, "u3", nil, graphNotReady("u3"))
	// An update that failed after its graph was built still has it.
	expectListGraphElements(m, "u2", []pipelines.GraphElement{datasetElement("a", pipelines.DatasetTypeView)}, nil)

	g, err := fetchPipelineGraph(ctx, m.WorkspaceClient, "p", graphUpdateFlags{lastRun: true})
	require.NoError(t, err)
	assert.Equal(t, "u2", g.UpdateId)
	assert.Equal(t, []string{"u3"}, g.SkippedUpdates)
	assert.Equal(t, "Warning: skipping update u3: GRAPH_NOT_READY: The graph of update u3 is not available.\n", stderr.String())
}

func TestFetchPipelineGraphLastRunReadsMorePagesAndSkipsTestRuns(t *testing.T) {
	m := mocks.NewMockWorkspaceClient(t)
	expectListUpdates(m, "", "page2",
		pipelines.UpdateInfo{UpdateId: "u4", ValidateOnly: true},
		pipelines.UpdateInfo{UpdateId: "u3", TestOnly: true},
	)
	expectListUpdates(m, "page2", "", pipelines.UpdateInfo{UpdateId: "u2"})
	// The mock fails the test on a call for u4 or u3.
	expectListGraphElements(m, "u2", []pipelines.GraphElement{datasetElement("a", pipelines.DatasetTypeView)}, nil)

	g, err := fetchPipelineGraph(t.Context(), m.WorkspaceClient, "p", graphUpdateFlags{lastRun: true})
	require.NoError(t, err)
	assert.Equal(t, "u2", g.UpdateId)
	assert.Empty(t, g.SkippedUpdates)
}
