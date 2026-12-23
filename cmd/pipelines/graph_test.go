package pipelines

import (
	"context"
	"fmt"
	"testing"

	"github.com/databricks/cli/libs/logdiag"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/experimental/mocks"
	"github.com/databricks/databricks-sdk-go/service/pipelines"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

// warningContext collects the warnings that the code under test logs.
func warningContext(t *testing.T) context.Context {
	ctx := logdiag.InitContext(t.Context())
	logdiag.SetCollect(ctx, true)
	return ctx
}

func warnings(ctx context.Context) []string {
	var summaries []string
	for _, d := range logdiag.FlushCollected(ctx) {
		summaries = append(summaries, d.Summary)
	}
	return summaries
}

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
		// A repeated identifier is one node.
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
	assert.Equal(t, []graphResultEdge{
		{Source: b.Name, Target: sink.Name, TargetKind: nodeKindSink, Flow: "to_sink"},
		{Source: a.Name, Target: b.Name, TargetKind: nodeKindDataset, Flow: "main.s.b"},
	}, newGraphResult(g, nil).Edges)
	assert.Equal(t, []reachedNode{{node: b, depth: 1}, {node: sink, depth: 2}}, (graphWalk{}).nodes(a))
	assert.Empty(t, (graphWalk{}).nodes(sink))
	assert.Empty(t, c.inputNames())
	// One truncated read, the lost flow's output and its two reads, and the old
	// flow's missing output.
	assert.Equal(t, 5, g.UnresolvedReferences)
}

func TestFindNode(t *testing.T) {
	g := buildPipelineGraph("p", "u", []pipelines.GraphElement{
		datasetElement("main.sales.orders", pipelines.DatasetTypeStreamingTable),
		datasetElement("main.sales.customers", pipelines.DatasetTypeStreamingTable),
		datasetElement("customers", pipelines.DatasetTypeView),
		datasetElement("main.sales.my-table", pipelines.DatasetTypeView),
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
			arg:  "`my-table`",
			want: "main.sales.my-table",
		},
		{
			arg:  "`My-TaBlE`",
			want: "main.sales.my-table",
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
			wantErr: notFound("events") + ". If `+` is part of a name, quote that part in backticks",
		},
		{
			arg:     "2+events",
			wantErr: notFound("events") + ". If `+` is part of a name, quote that part in backticks",
		},
		{
			arg:     "events+3",
			wantErr: notFound("events") + ". If `+` is part of a name, quote that part in backticks",
		},
	}
	for _, tt := range tests {
		t.Run(tt.arg, func(t *testing.T) {
			sel, err := parseGraphSelector(tt.arg)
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
	return fmt.Sprintf("dataset %q not found in update u; omit SELECTOR to list the datasets", name)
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
			wantErr: "no graph found in the 2 most recent updates of pipeline p; these dry runs have no graph; try --last-run to find a run, or pass --update-id",
		},
		{
			// The mock fails the test on a call for u2 or u1.
			name:    "at most 5 updates are tried",
			updates: newestUpdates(7, false),
			tried:   []string{"u7", "u6", "u5", "u4", "u3"},
			wantErr: "no graph found in the 5 most recent updates of pipeline p; pass --update-id to pick an older update",
		},
		{
			name:    "five graphless dry runs before a completed run",
			updates: append(newestUpdates(5, true), pipelines.UpdateInfo{UpdateId: "run", State: pipelines.UpdateInfoStateCompleted}),
			tried:   []string{"u5", "u4", "u3", "u2", "u1"},
			wantErr: "no graph found in the 5 most recent updates of pipeline p; these dry runs have no graph; try --last-run to find a run, or pass --update-id",
		},
		{
			name:    "the whole history scanned",
			flags:   graphUpdateFlags{lastRun: true},
			updates: newestUpdates(maxGraphUpdatesScanned, true),
			wantErr: "pipeline p has no updates other than dry runs and test runs; run the pipeline first",
		},
		{
			name:      "skipped updates, then more history than is scanned",
			flags:     graphUpdateFlags{lastRun: true},
			updates:   append([]pipelines.UpdateInfo{{UpdateId: "r1"}}, newestUpdates(maxGraphUpdatesScanned-1, true)...),
			morePages: true,
			tried:     []string{"r1"},
			wantErr:   "no graph found in the most recent update of pipeline p, skipping dry runs and test runs; the scan stopped at the 100 most recent updates; pass --update-id to pick an older update",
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
			ctx := warningContext(t)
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

	_, err := fetchPipelineGraph(warningContext(t), m.WorkspaceClient, "p", graphUpdateFlags{})
	assert.EqualError(t, err, "failed to list graph elements of update u2: denied")
}

func TestFetchPipelineGraphFallsBackOnUpdatesNotRecordedYet(t *testing.T) {
	ctx := warningContext(t)
	m := mocks.NewMockWorkspaceClient(t)
	expectListUpdates(m, "", "", newestUpdates(2, false)...)
	expectListGraphElements(m, "u2", nil, apiError(404, "RESOURCE_DOES_NOT_EXIST", "Update u2 not found or not yet recorded."))
	expectListGraphElements(m, "u1", []pipelines.GraphElement{datasetElement("a", pipelines.DatasetTypeView)}, nil)

	g, err := fetchPipelineGraph(ctx, m.WorkspaceClient, "p", graphUpdateFlags{})
	require.NoError(t, err)
	assert.Equal(t, "u1", g.UpdateId)
	assert.Equal(t, []skippedUpdate{{UpdateId: "u2", Reason: "RESOURCE_DOES_NOT_EXIST"}}, g.SkippedUpdates)
	assert.Equal(t, []string{"skipping update u2: Update u2 not found or not yet recorded."}, warnings(ctx))
}

func TestFetchPipelineGraphOfUnknownUpdate(t *testing.T) {
	m := mocks.NewMockWorkspaceClient(t)
	expectListGraphElements(m, "u9", nil, apiError(404, "RESOURCE_DOES_NOT_EXIST", "Update u9 not found or not yet recorded."))

	_, err := fetchPipelineGraph(warningContext(t), m.WorkspaceClient, "p", graphUpdateFlags{updateId: "u9"})
	assert.EqualError(t, err, "update u9 not found in pipeline p: Update u9 not found or not yet recorded.")
}

func TestUpdateIsDryRun(t *testing.T) {
	ctx := warningContext(t)
	m := mocks.NewMockWorkspaceClient(t)
	m.GetMockPipelinesAPI().EXPECT().
		GetUpdate(mock.Anything, pipelines.GetUpdateRequest{PipelineId: "p", UpdateId: "u4"}).
		Return(&pipelines.GetUpdateResponse{Update: &pipelines.UpdateInfo{UpdateId: "u4", ValidateOnly: true}}, nil)
	m.GetMockPipelinesAPI().EXPECT().
		GetUpdate(mock.Anything, pipelines.GetUpdateRequest{PipelineId: "p", UpdateId: "u5"}).
		Return(nil, apiError(403, "PERMISSION_DENIED", "denied"))

	assert.True(t, updateIsDryRun(ctx, m.WorkspaceClient, "p", "u4"))
	assert.Empty(t, warnings(ctx))
	// The graph is shown unmarked when the update can't be read.
	assert.False(t, updateIsDryRun(ctx, m.WorkspaceClient, "p", "u5"))
	assert.Equal(t, []string{"could not tell whether update u5 is a dry run: denied"}, warnings(ctx))
}

func TestFetchPipelineGraphStopsAtAnEmptyPage(t *testing.T) {
	m := mocks.NewMockWorkspaceClient(t)
	// The mock fails the test if the next page is read.
	expectListUpdates(m, "", "page2")

	_, err := fetchPipelineGraph(warningContext(t), m.WorkspaceClient, "p", graphUpdateFlags{})
	assert.EqualError(t, err, "pipeline p has no updates; run or dry-run the pipeline first")
}

func TestFetchPipelineGraphLastRunFallsBack(t *testing.T) {
	ctx := warningContext(t)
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
	assert.Equal(t, []skippedUpdate{{UpdateId: "u3", Reason: "GRAPH_NOT_READY"}}, g.SkippedUpdates)
	assert.Equal(t, []string{"skipping update u3: GRAPH_NOT_READY: The graph of update u3 is not available."}, warnings(ctx))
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

	g, err := fetchPipelineGraph(warningContext(t), m.WorkspaceClient, "p", graphUpdateFlags{lastRun: true})
	require.NoError(t, err)
	assert.Equal(t, "u2", g.UpdateId)
	assert.Empty(t, g.SkippedUpdates)
}

func TestGraphNeighborsDropRepeatedPairs(t *testing.T) {
	// Two flows write b from a, and one writes b from c; sorting puts the
	// repeated pair next to each other.
	g := buildPipelineGraph("p", "u", []pipelines.GraphElement{
		datasetElement("a", pipelines.DatasetTypeView),
		datasetElement("b", pipelines.DatasetTypeView),
		datasetElement("c", pipelines.DatasetTypeView),
		flowElement("b2", "b", "a"),
		flowElement("b3", "b", "c"),
		flowElement("b1", "b", "a"),
	})
	b := mustFindNode(t, g, "b")
	assert.Equal(t, []graphResultEdge{
		{Source: "a", Target: "b", TargetKind: nodeKindDataset, Flow: "b1"},
		{Source: "a", Target: "b", TargetKind: nodeKindDataset, Flow: "b2"},
		{Source: "c", Target: "b", TargetKind: nodeKindDataset, Flow: "b3"},
	}, newGraphResult(g, nil).Edges)
	assert.Equal(t, []string{"a", "c"}, b.inputNames())
	assert.Equal(t, []string{"b"}, nodeNames((graphWalk{}).next(mustFindNode(t, g, "a"))))
}
