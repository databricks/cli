package pipelines

import (
	"strings"
	"testing"

	"github.com/databricks/databricks-sdk-go/service/pipelines"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func mustFindNode(t *testing.T, g *pipelineGraph, name string) *graphNode {
	sel, err := parseGraphSelector(name)
	require.NoError(t, err)
	n, err := g.findNode(sel)
	require.NoError(t, err)
	return n
}

func TestNewGraphSelection(t *testing.T) {
	// a -> b; c1 and c2 read each other; s reaches y directly and through x.
	g := buildPipelineGraph("p", "u", []pipelines.GraphElement{
		datasetElement("a", pipelines.DatasetTypeStreamingTable),
		datasetElement("b", pipelines.DatasetTypeMaterializedView),
		datasetElement("c1", pipelines.DatasetTypeView),
		datasetElement("c2", pipelines.DatasetTypeView),
		datasetElement("s", pipelines.DatasetTypeStreamingTable),
		datasetElement("x", pipelines.DatasetTypeView),
		datasetElement("y", pipelines.DatasetTypeView),
		flowElement("b", "b", "a"),
		flowElement("c1", "c1", "c2"),
		flowElement("c2", "c2", "c1"),
		flowElement("x", "x", "s"),
		flowElement("y", "y", "s", "x"),
	})

	// A direction with nothing in it selects only the start node.
	s := newGraphSelection(mustFindNode(t, g, "a"), []graphWalk{{upstream: true}})
	result := newGraphResult(g, &s)
	zero := 0
	assert.Equal(t, []graphResultNode{{Name: "a", Kind: nodeKindDataset, Type: "streaming table", Private: new(false), Depth: &zero}}, result.Nodes)
	assert.Equal(t, []graphResultEdge{}, result.Edges)
	assert.Equal(t, []skippedUpdate{}, result.SkippedUpdates)

	// In a cycle c2 is both upstream and downstream of c1; it is listed once,
	// at its upstream depth, and its edges are listed once.
	s = newGraphSelection(mustFindNode(t, g, "c1"), []graphWalk{{upstream: true}, {}})
	result = newGraphResult(g, &s)
	require.Len(t, result.Nodes, 2)
	assert.Equal(t, "c2", result.Nodes[1].Name)
	assert.Equal(t, new(-1), result.Nodes[1].Depth)
	var list strings.Builder
	require.NoError(t, writeSelectionList(&list, s, ""))
	assert.Equal(t, "Direction   Depth  Name  Type\nupstream    1      c2    view\ndownstream  1      c2    view\n", list.String())
	assert.Equal(t, []graphResultEdge{
		{Source: "c2", Target: "c1", TargetKind: nodeKindDataset, Flow: "c1"},
		{Source: "c1", Target: "c2", TargetKind: nodeKindDataset, Flow: "c2"},
	}, result.Edges)

	// An edge between two nodes of the last level is listed.
	s = newGraphSelection(mustFindNode(t, g, "s"), []graphWalk{{maxDepth: 1}})
	assert.Equal(t, []graphResultEdge{
		{Source: "s", Target: "x", TargetKind: nodeKindDataset, Flow: "x"},
		{Source: "s", Target: "y", TargetKind: nodeKindDataset, Flow: "y"},
		{Source: "x", Target: "y", TargetKind: nodeKindDataset, Flow: "y"},
	}, newGraphResult(g, &s).Edges)
}

func TestGraphSelectorWalks(t *testing.T) {
	tests := []struct {
		arg  string
		want []graphWalk
	}{
		{
			arg:  "x",
			want: []graphWalk{{upstream: true}, {upstream: false}},
		},
		{
			arg:  "x+",
			want: []graphWalk{{upstream: false}},
		},
		{
			arg:  "+x+3",
			want: []graphWalk{{upstream: true}, {upstream: false, maxDepth: 3}},
		},
		{
			arg:  "2+x+5",
			want: []graphWalk{{upstream: true, maxDepth: 2}, {upstream: false, maxDepth: 5}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.arg, func(t *testing.T) {
			sel, err := parseGraphSelector(tt.arg)
			require.NoError(t, err)
			assert.Equal(t, tt.want, sel.walks())
		})
	}
}

// The tree and list views write the server's dataset names directly, not through cmdio.
func findGraphNode(t *testing.T, g *pipelineGraph, name, kind string) *graphNode {
	for _, n := range g.Nodes {
		if n.Name == name && n.Kind == kind {
			return n
		}
	}
	require.FailNow(t, "node not found", name)
	return nil
}

func TestGraphTextViewsEscapeControlCharacters(t *testing.T) {
	const name = "main.s.a\x1b]0;pwned\x07\x1b[31m\nx"
	const escapedName = `main.s.a\u001b]0;pwned\u0007\u001b[31m\nx`
	const sinkName = "out\x1b[2J"
	const escapedSinkName = `out\u001b[2J`
	const escapedSinkType = `delta\u001b[31m\r sink`
	g := buildPipelineGraph("p\x1b[2J", "u\x1b[2J", []pipelines.GraphElement{
		datasetElement("b", pipelines.DatasetTypeView),
		datasetElement(name, pipelines.DatasetTypeView),
		flowElement(name, name, "b"),
		{Identifier: sinkName, Sink: &pipelines.Sink{Format: "delta\x1b[31m\r"}},
		{Identifier: "to_sink", Flow: &pipelines.Flow{OutputSink: sinkName, InputDatasets: []string{name}}},
	})
	start := findGraphNode(t, g, "b", nodeKindDataset)
	s := newGraphSelection(start, []graphWalk{{}})

	var tree strings.Builder
	require.NoError(t, s.directions[0].writeTree(&tree, start, ""))
	var list strings.Builder
	require.NoError(t, writeSelectionList(&list, s, ""))
	for _, out := range []string{tree.String(), list.String()} {
		assert.NotContains(t, out, "\x1b")
		assert.Contains(t, out, escapedName+" ")
		assert.Contains(t, out, escapedSinkName+" ")
		assert.Contains(t, out, escapedSinkType)
	}

	assert.Equal(t, `Graph of pipeline p\u001b[2J in update u\u001b[2J:`, graphHeader(g))

	sink := findGraphNode(t, g, sinkName, nodeKindSink)
	assert.Equal(t, "Graph of pipeline p\\u001b[2J in update u\\u001b[2J:\n\nSelected: "+escapedSinkName+" ("+escapedSinkType+")\n", selectionHeader(g, sink))
	dataset := findGraphNode(t, g, name, nodeKindDataset)
	assert.Contains(t, selectionHeader(g, dataset), "Selected: "+escapedName+" (view)\n")
}

func TestGraphSelfCycleMessageEscapesControlCharacters(t *testing.T) {
	const name = "loop\x1b[2J\x07"
	g := buildPipelineGraph("p", "u", []pipelines.GraphElement{
		datasetElement(name, pipelines.DatasetTypeMaterializedView),
		flowElement(name, name, name),
	})
	start := findGraphNode(t, g, name, nodeKindDataset)
	var out strings.Builder
	require.NoError(t, writeSelectionList(&out, newGraphSelection(start, []graphWalk{{}}), ""))
	assert.Equal(t, "Only a cycle: loop\\u001b[2J\\u0007 reads itself.\n", out.String())
}
