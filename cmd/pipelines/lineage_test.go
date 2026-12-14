package pipelines

import (
	"strings"
	"testing"

	"github.com/databricks/databricks-sdk-go/service/pipelines"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func mustFindNode(t *testing.T, g *pipelineGraph, name string) *graphNode {
	sel, err := parseLineageSelector(name)
	require.NoError(t, err)
	n, err := g.findNode(sel)
	require.NoError(t, err)
	return n
}

func TestNewLineageResult(t *testing.T) {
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

	// A requested direction with nothing in it is an empty list; a direction
	// not requested is left out.
	result := newLineageResult(g, mustFindNode(t, g, "a"), []lineageWalk{{upstream: true}})
	assert.NotNil(t, result.Upstream)
	assert.Empty(t, result.Upstream)
	assert.Nil(t, result.Downstream)

	// In a cycle c2 is both upstream and downstream of c1; it is counted and
	// its edges are listed once.
	result = newLineageResult(g, mustFindNode(t, g, "c1"), []lineageWalk{{upstream: true}, {}})
	assert.Equal(t, 2, result.nodeCount)
	assert.Equal(t, []lineageEdge{
		{Source: "c2", Target: "c1", Flow: "c1"},
		{Source: "c1", Target: "c2", Flow: "c2"},
	}, result.Edges)

	// An edge between two nodes of the last level is listed.
	result = newLineageResult(g, mustFindNode(t, g, "s"), []lineageWalk{{maxDepth: 1}})
	assert.Equal(t, []lineageEdge{
		{Source: "s", Target: "x", Flow: "x"},
		{Source: "s", Target: "y", Flow: "y"},
		{Source: "x", Target: "y", Flow: "y"},
	}, result.Edges)
}

func TestLineageSelectorWalks(t *testing.T) {
	tests := []struct {
		arg  string
		want []lineageWalk
	}{
		{
			arg:  "x",
			want: []lineageWalk{{upstream: true}, {upstream: false}},
		},
		{
			arg:  "x+",
			want: []lineageWalk{{upstream: false}},
		},
		{
			arg:  "+x+3",
			want: []lineageWalk{{upstream: true}, {upstream: false, maxDepth: 3}},
		},
		{
			arg:  "2+x+5",
			want: []lineageWalk{{upstream: true, maxDepth: 2}, {upstream: false, maxDepth: 5}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.arg, func(t *testing.T) {
			sel, err := parseLineageSelector(tt.arg)
			require.NoError(t, err)
			assert.Equal(t, tt.want, sel.walks())
		})
	}
}

func TestWritePipelineTreeDrawsRootlessCycles(t *testing.T) {
	// No node is without inputs, so no node is a root.
	g := buildPipelineGraph("p", "u", []pipelines.GraphElement{
		datasetElement("a", pipelines.DatasetTypeView),
		datasetElement("b", pipelines.DatasetTypeView),
		flowElement("a", "a", "b"),
		flowElement("b", "b", "a"),
	})

	var out strings.Builder
	require.NoError(t, writePipelineTree(&out, g))
	assert.Equal(t, "a (view)\n└── b (view)\n    └── a (view) (cycle)\n", out.String())
}
