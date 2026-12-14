package pipelines

import (
	"strings"
	"testing"

	"github.com/databricks/databricks-sdk-go/service/pipelines"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// diamondGraph has two paths from a to d: a -> b -> d and a -> c -> d, and
// d -> e below the diamond.
func diamondGraph() *pipelineGraph {
	return buildPipelineGraph("p", "u", []pipelines.GraphElement{
		datasetElement("a", pipelines.DatasetTypeStreamingTable),
		datasetElement("b", pipelines.DatasetTypeMaterializedView),
		datasetElement("c", pipelines.DatasetTypeMaterializedView),
		datasetElement("d", pipelines.DatasetTypeMaterializedView),
		datasetElement("e", pipelines.DatasetTypeView),
		flowElement("b", "b", "a"),
		flowElement("c", "c", "a"),
		flowElement("d", "d", "b", "c"),
		flowElement("e", "e", "d"),
	})
}

func mustFindNode(t *testing.T, g *pipelineGraph, name string) *graphNode {
	sel, err := parseLineageSelector(name)
	require.NoError(t, err)
	n, err := g.findNode(sel, name)
	require.NoError(t, err)
	return n
}

func TestLineageWalkNodes(t *testing.T) {
	g := diamondGraph()

	tests := []struct {
		name      string
		start     string
		walk      lineageWalk
		wantNodes []lineageNode
		wantEdges []lineageEdge
	}{
		{
			name:  "upstream records each node once at its smallest depth",
			start: "e",
			walk:  lineageWalk{upstream: true},
			wantNodes: []lineageNode{
				{Name: "d", Kind: nodeKindDataset, DatasetType: pipelines.DatasetTypeMaterializedView, IsPrivate: new(false), Depth: 1},
				{Name: "b", Kind: nodeKindDataset, DatasetType: pipelines.DatasetTypeMaterializedView, IsPrivate: new(false), Depth: 2},
				{Name: "c", Kind: nodeKindDataset, DatasetType: pipelines.DatasetTypeMaterializedView, IsPrivate: new(false), Depth: 2},
				{Name: "a", Kind: nodeKindDataset, DatasetType: pipelines.DatasetTypeStreamingTable, IsPrivate: new(false), Depth: 3},
			},
			wantEdges: []lineageEdge{
				{Source: "d", Target: "e", Flow: "e"},
				{Source: "b", Target: "d", Flow: "d"},
				{Source: "c", Target: "d", Flow: "d"},
				{Source: "a", Target: "b", Flow: "b"},
				{Source: "a", Target: "c", Flow: "c"},
			},
		},
		{
			name:  "downstream with depth",
			start: "a",
			walk:  lineageWalk{maxDepth: 2},
			wantNodes: []lineageNode{
				{Name: "b", Kind: nodeKindDataset, DatasetType: pipelines.DatasetTypeMaterializedView, IsPrivate: new(false), Depth: 1},
				{Name: "c", Kind: nodeKindDataset, DatasetType: pipelines.DatasetTypeMaterializedView, IsPrivate: new(false), Depth: 1},
				{Name: "d", Kind: nodeKindDataset, DatasetType: pipelines.DatasetTypeMaterializedView, IsPrivate: new(false), Depth: 2},
			},
			wantEdges: []lineageEdge{
				{Source: "a", Target: "b", Flow: "b"},
				{Source: "a", Target: "c", Flow: "c"},
				{Source: "b", Target: "d", Flow: "d"},
				{Source: "c", Target: "d", Flow: "d"},
			},
		},
		{
			name:  "nothing upstream",
			start: "a",
			walk:  lineageWalk{upstream: true},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			nodes, edges := tt.walk.nodes(mustFindNode(t, g, tt.start))
			assert.Equal(t, tt.wantNodes, nodes)
			assert.Equal(t, tt.wantEdges, edges)
		})
	}
}

func TestLineageWalkWriteTree(t *testing.T) {
	g := diamondGraph()

	tests := []struct {
		name  string
		start string
		walk  lineageWalk
		want  string
	}{
		{
			name:  "a node reached along two paths is expanded under each",
			start: "a",
			walk:  lineageWalk{},
			want: `├── b (materialized view)
│   └── d (materialized view)
│       └── e (view)
└── c (materialized view)
    └── d (materialized view)
        └── e (view)
`,
		},
		{
			name:  "depth",
			start: "a",
			walk:  lineageWalk{maxDepth: 2},
			want: `├── b (materialized view)
│   └── d (materialized view)
└── c (materialized view)
    └── d (materialized view)
`,
		},
		{
			name:  "upstream",
			start: "d",
			walk:  lineageWalk{upstream: true, maxDepth: 1},
			want: `├── b (materialized view)
└── c (materialized view)
`,
		},
		{
			name:  "nothing to show",
			start: "e",
			walk:  lineageWalk{},
			want:  "(none)\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out strings.Builder
			require.NoError(t, tt.walk.writeTree(&out, mustFindNode(t, g, tt.start), "(none)"))
			assert.Equal(t, tt.want, out.String())
		})
	}
}

func TestNewLineageResultLeavesOutDirectionsNotRequested(t *testing.T) {
	g := diamondGraph()
	d := mustFindNode(t, g, "d")

	result := newLineageResult(g, d, []lineageWalk{{upstream: true, maxDepth: 1}})
	assert.Len(t, result.Upstream, 2)
	assert.Nil(t, result.Downstream)

	// A requested direction with nothing in it is an empty list, not left out.
	a := mustFindNode(t, g, "a")
	result = newLineageResult(g, a, []lineageWalk{{upstream: true}})
	assert.NotNil(t, result.Upstream)
	assert.Empty(t, result.Upstream)
}

func TestWritePipelineTree(t *testing.T) {
	var out strings.Builder
	require.NoError(t, writePipelineTree(&out, diamondGraph()))
	assert.Equal(t, `a (streaming table)
├── b (materialized view)
│   └── d (materialized view)
│       └── e (view)
└── c (materialized view)
    └── d (materialized view)
        └── e (view)
`, out.String())
}

func TestWritePipelineTreeDrawsCycles(t *testing.T) {
	g := buildPipelineGraph("p", "u", []pipelines.GraphElement{
		datasetElement("a", pipelines.DatasetTypeView),
		datasetElement("b", pipelines.DatasetTypeView),
		flowElement("a", "a", "b"),
		flowElement("b", "b", "a"),
	})

	var out strings.Builder
	require.NoError(t, writePipelineTree(&out, g))
	assert.Equal(t, `a (view)
└── b (view)
    └── a (view) (cycle)
`, out.String())
}

func TestWritePipelineList(t *testing.T) {
	var out strings.Builder
	require.NoError(t, writePipelineList(&out, diamondGraph()))
	assert.Equal(t, `Name  Type               Reads from
a     streaming table    -
b     materialized view  a
c     materialized view  a
d     materialized view  b, c
e     view               d
`, out.String())
}

func TestWriteLineageList(t *testing.T) {
	g := diamondGraph()
	result := newLineageResult(g, mustFindNode(t, g, "d"), []lineageWalk{{upstream: true}, {}})

	var out strings.Builder
	require.NoError(t, writeLineageList(&out, result, "No upstream or downstream datasets."))
	assert.Equal(t, `Direction   Depth  Name  Type
upstream    1      b     materialized view
upstream    1      c     materialized view
upstream    2      a     streaming table
downstream  1      e     view
`, out.String())
}

func TestNewPipelineLineageResult(t *testing.T) {
	result := newPipelineLineageResult(diamondGraph())
	assert.Nil(t, result.Dataset)
	assert.Nil(t, result.Upstream)
	assert.Nil(t, result.Downstream)
	assert.Len(t, result.Nodes, 5)
	assert.Equal(t, []lineageEdge{
		{Source: "a", Target: "b", Flow: "b"},
		{Source: "a", Target: "c", Flow: "c"},
		{Source: "b", Target: "d", Flow: "d"},
		{Source: "c", Target: "d", Flow: "d"},
		{Source: "d", Target: "e", Flow: "e"},
	}, result.Edges)
}

// shortcutGraph reaches y from s both directly and through x: s -> x, s -> y,
// x -> y and y -> z. A walk meets y at depth 1 and again at depth 2.
func shortcutGraph() *pipelineGraph {
	return buildPipelineGraph("p", "u", []pipelines.GraphElement{
		datasetElement("s", pipelines.DatasetTypeStreamingTable),
		datasetElement("x", pipelines.DatasetTypeMaterializedView),
		datasetElement("y", pipelines.DatasetTypeMaterializedView),
		datasetElement("z", pipelines.DatasetTypeMaterializedView),
		flowElement("x", "x", "s"),
		flowElement("y", "y", "s", "x"),
		flowElement("z", "z", "y"),
	})
}

func TestWriteTreeShowsEveryNodeWithinDepth(t *testing.T) {
	g := shortcutGraph()

	var out strings.Builder
	walk := lineageWalk{maxDepth: 2}
	require.NoError(t, walk.writeTree(&out, mustFindNode(t, g, "s"), "(none)"))
	assert.Equal(t, `├── x (materialized view)
│   └── y (materialized view)
└── y (materialized view)
    └── z (materialized view)
`, out.String())
}

func TestLineageWalkNodesReturnsEdgesAmongReturnedNodes(t *testing.T) {
	g := shortcutGraph()

	nodes, edges := lineageWalk{maxDepth: 1}.nodes(mustFindNode(t, g, "s"))
	assert.Equal(t, []string{"x", "y"}, []string{nodes[0].Name, nodes[1].Name})
	assert.Equal(t, []lineageEdge{
		{Source: "s", Target: "x", Flow: "x"},
		{Source: "s", Target: "y", Flow: "y"},
		{Source: "x", Target: "y", Flow: "y"},
	}, edges)
}

func TestWriteLineageListWithoutLineage(t *testing.T) {
	g := diamondGraph()
	directions := []lineageWalk{{upstream: true}}
	result := newLineageResult(g, mustFindNode(t, g, "a"), directions)

	var out strings.Builder
	require.NoError(t, writeLineageList(&out, result, noLineageMessage(directions)))
	assert.Equal(t, "No upstream datasets.\n", out.String())
}

func TestNewLineageNodeIsPrivateOnlyForDatasets(t *testing.T) {
	g := buildPipelineGraph("p", "u", []pipelines.GraphElement{
		{Identifier: "v", Dataset: &pipelines.Dataset{DatasetType: pipelines.DatasetTypeView, IsPrivate: true}},
		{Identifier: "k", Sink: &pipelines.Sink{Format: "kafka"}},
	})

	sink := newLineageNode(mustFindNode(t, g, "k"), 0)
	view := newLineageNode(mustFindNode(t, g, "v"), 0)
	assert.Nil(t, sink.IsPrivate)
	require.NotNil(t, view.IsPrivate)
	assert.True(t, *view.IsPrivate)
}
