package pipelines

import (
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"text/tabwriter"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/databricks-sdk-go/service/pipelines"
	"github.com/spf13/cobra"
)

const (
	directionUpstream   = "upstream"
	directionDownstream = "downstream"
)

type lineageResult struct {
	PipelineId string `json:"pipeline_id"`
	UpdateId   string `json:"update_id"`
	// Newer updates without a graph that were skipped to reach UpdateId.
	SkippedUpdates []string `json:"skipped_updates,omitempty"`

	// Without a DATASET: every dataset and sink of the pipeline.
	Nodes []lineageNode `json:"nodes,omitzero"`

	// With a DATASET: the dataset, and each node reachable in a direction,
	// once, at the depth of its shortest path. A direction that wasn't
	// requested is left out.
	Dataset    *lineageNode  `json:"dataset,omitempty"`
	Upstream   []lineageNode `json:"upstream,omitzero"`
	Downstream []lineageNode `json:"downstream,omitzero"`

	// The flows between the nodes above, one entry per flow and input.
	Edges []lineageEdge `json:"edges"`

	// The distinct nodes above, DATASET included; a node in a cycle is both
	// upstream and downstream.
	nodeCount int
}

type lineageNode struct {
	Name        string                `json:"name"`
	Kind        string                `json:"kind"`
	DatasetType pipelines.DatasetType `json:"dataset_type,omitempty"`
	// A pointer so that JSON has is_private for every dataset and for no sink.
	IsPrivate *bool  `json:"is_private,omitempty"`
	Format    string `json:"format,omitempty"`
	// Levels from DATASET; left out for DATASET itself and without one.
	Depth int `json:"depth,omitempty"`
}

type lineageEdge struct {
	Source string `json:"source"`
	Target string `json:"target"`
	Flow   string `json:"flow"`
}

// lineageWalk visits the nodes reachable from a start node, following Inputs
// (upstream) or Outputs (downstream), up to maxDepth levels; 0 means no limit.
type lineageWalk struct {
	upstream bool
	maxDepth int
}

func (w lineageWalk) next(n *graphNode) []graphEdge {
	if w.upstream {
		return n.Inputs
	}
	return n.Outputs
}

func (w lineageWalk) withinDepth(depth int) bool {
	return w.maxDepth == 0 || depth <= w.maxDepth
}

// nodes returns every node reachable from start in breadth-first order, so
// each node is recorded at its smallest depth.
func (w lineageWalk) nodes(start *graphNode) ([]lineageNode, []*graphNode) {
	var nodes []lineageNode
	var reached []*graphNode
	seen := map[*graphNode]bool{start: true}
	level := []*graphNode{start}
	for depth := 1; len(level) > 0 && w.withinDepth(depth); depth++ {
		var nextLevel []*graphNode
		for _, n := range level {
			for _, e := range w.next(n) {
				if seen[e.Node] {
					continue
				}
				seen[e.Node] = true
				nodes = append(nodes, newLineageNode(e.Node, depth))
				reached = append(reached, e.Node)
				nextLevel = append(nextLevel, e.Node)
			}
		}
		level = nextLevel
	}
	return nodes, reached
}

// edgesAmong returns each edge between two of the nodes once, ordered by
// target in the order given.
func edgesAmong(nodes []*graphNode) []lineageEdge {
	selected := map[*graphNode]bool{}
	for _, n := range nodes {
		selected[n] = true
	}
	// Non-nil, so that JSON has [] when there are no edges.
	edges := make([]lineageEdge, 0, len(nodes))
	for _, n := range nodes {
		for _, e := range n.Inputs {
			if selected[e.Node] {
				edges = append(edges, lineageEdge{Source: e.Node.Name, Target: n.Name, Flow: e.Flow})
			}
		}
	}
	return edges
}

// writeTree writes the nodes reachable from start as a tree. A node reached
// along several paths appears, with its children, under each parent; trees
// are only drawn for a few nodes, so this stays small. A node that is already
// on the path to it closes a cycle and is marked instead of expanded.
func (w lineageWalk) writeTree(out io.Writer, start *graphNode, empty string) error {
	var sb strings.Builder
	w.writeChildren(&sb, start, "", 1, map[*graphNode]bool{start: true})
	if sb.Len() == 0 {
		sb.WriteString(empty + "\n")
	}
	_, err := io.WriteString(out, sb.String())
	return err
}

func (w lineageWalk) writeChildren(sb *strings.Builder, n *graphNode, prefix string, depth int, onPath map[*graphNode]bool) {
	if !w.withinDepth(depth) {
		return
	}
	children := distinctNodes(w.next(n))
	for i, child := range children {
		branch, indent := "├── ", "│   "
		if i == len(children)-1 {
			branch, indent = "└── ", "    "
		}
		fmt.Fprintf(sb, "%s%s%s (%s)", prefix, branch, child.Name, child.displayType())
		if onPath[child] {
			sb.WriteString(" (cycle)\n")
			continue
		}
		sb.WriteString("\n")
		onPath[child] = true
		w.writeChildren(sb, child, prefix+indent, depth+1, onPath)
		delete(onPath, child)
	}
}

// distinctNodes drops repeated nodes: several flows can connect the same pair.
func distinctNodes(edges []graphEdge) []*graphNode {
	var nodes []*graphNode
	for _, e := range edges {
		if !slices.Contains(nodes, e.Node) {
			nodes = append(nodes, e.Node)
		}
	}
	return nodes
}

func newLineageNode(n *graphNode, depth int) lineageNode {
	node := lineageNode{
		Name:        n.Name,
		Kind:        n.Kind,
		DatasetType: n.DatasetType,
		Format:      n.Format,
		Depth:       depth,
	}
	if n.Kind == nodeKindDataset {
		node.IsPrivate = &n.IsPrivate
	}
	return node
}

func newLineageResult(g *pipelineGraph, start *graphNode, directions []lineageWalk) lineageResult {
	dataset := newLineageNode(start, 0)
	result := lineageResult{
		PipelineId:     g.PipelineId,
		UpdateId:       g.UpdateId,
		SkippedUpdates: g.SkippedUpdates,
		Dataset:        &dataset,
	}
	selected := []*graphNode{start}
	for _, walk := range directions {
		nodes, reached := walk.nodes(start)
		// An empty list says the direction was walked and is empty; nil leaves
		// the direction out.
		if nodes == nil {
			nodes = []lineageNode{}
		}
		if walk.upstream {
			result.Upstream = nodes
		} else {
			result.Downstream = nodes
		}
		for _, n := range reached {
			if !slices.Contains(selected, n) {
				selected = append(selected, n)
			}
		}
	}
	result.Edges = edgesAmong(selected)
	result.nodeCount = len(selected)
	return result
}

func newPipelineLineageResult(g *pipelineGraph) lineageResult {
	result := lineageResult{
		PipelineId:     g.PipelineId,
		UpdateId:       g.UpdateId,
		SkippedUpdates: g.SkippedUpdates,
		Nodes:          make([]lineageNode, 0, len(g.Nodes)),
		Edges:          edgesAmong(g.Nodes),
	}
	for _, n := range g.Nodes {
		result.Nodes = append(result.Nodes, newLineageNode(n, 0))
	}
	return result
}

// Text output draws the lineage as a tree when it has at most this many
// nodes, and lists it otherwise, since a tree of a large graph is hard to read.
const maxLineageTreeNodes = 5

// writePipelineTree draws the pipeline from the nodes that read nothing in it
// down to the nodes that nothing reads.
func writePipelineTree(out io.Writer, g *pipelineGraph) error {
	walk := lineageWalk{}
	drawn := map[*graphNode]bool{}
	var sb strings.Builder
	for _, n := range g.Nodes {
		if len(n.Inputs) == 0 {
			writeTreeRoot(&sb, walk, n, drawn)
		}
	}
	// No node of a cycle is without inputs; draw what is left from any node.
	for _, n := range g.Nodes {
		if !drawn[n] {
			writeTreeRoot(&sb, walk, n, drawn)
		}
	}
	_, err := io.WriteString(out, sb.String())
	return err
}

func writeTreeRoot(sb *strings.Builder, walk lineageWalk, n *graphNode, drawn map[*graphNode]bool) {
	fmt.Fprintf(sb, "%s (%s)\n", n.Name, n.displayType())
	walk.writeChildren(sb, n, "", 1, map[*graphNode]bool{n: true})
	markDownstream(n, drawn)
}

func markDownstream(n *graphNode, drawn map[*graphNode]bool) {
	if drawn[n] {
		return
	}
	drawn[n] = true
	for _, e := range n.Outputs {
		markDownstream(e.Node, drawn)
	}
}

func writePipelineList(out io.Writer, g *pipelineGraph) error {
	tw := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "Name\tType\tReads from")
	for _, n := range g.Nodes {
		inputs := "-"
		if names := n.inputNames(); len(names) > 0 {
			inputs = strings.Join(names, ", ")
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\n", n.Name, n.displayType(), inputs)
	}
	return tw.Flush()
}

func writeLineageList(out io.Writer, result lineageResult, empty string) error {
	if len(result.Upstream)+len(result.Downstream) == 0 {
		_, err := fmt.Fprintln(out, empty)
		return err
	}
	tw := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "Direction\tDepth\tName\tType")
	for _, section := range []struct {
		direction string
		nodes     []lineageNode
	}{
		{directionUpstream, result.Upstream},
		{directionDownstream, result.Downstream},
	} {
		for _, n := range section.nodes {
			fmt.Fprintf(tw, "%s\t%d\t%s\t%s\n", section.direction, n.Depth, n.Name, nodeDisplayType(n.Kind, n.DatasetType, n.Format))
		}
	}
	return tw.Flush()
}

// noLineageMessage is shown when no dataset is found in the directions walked.
func noLineageMessage(directions []lineageWalk) string {
	if len(directions) == 2 {
		return "No upstream or downstream datasets."
	}
	if directions[0].upstream {
		return "No upstream datasets."
	}
	return "No downstream datasets."
}

func lineageCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "lineage [flags] [KEY|PIPELINE_ID] [DATASET]",
		Args:  root.MaximumNArgs(2),
		Short: "*Private Preview* Show the dependencies between the datasets of a pipeline",
		Long: graphPreviewNotice + `

Show the dependencies between the datasets of a pipeline identified by KEY, the
unique name of the pipeline as defined in its YAML file, or by PIPELINE_ID, the
unique identifier of the pipeline. Without DATASET, show each dataset with the
datasets it reads from. DATASET is a full or partial dataset name with graph
operators:

  +DATASET      DATASET and everything upstream
  DATASET+      DATASET and everything downstream
  N+DATASET     DATASET and N levels upstream
  DATASET+N     DATASET and N levels downstream
  N+DATASET+M   DATASET, N levels upstream and M downstream
  DATASET       both directions, all levels (the default for lineage)

` + graphUpdateHelp,
		Example: `  # Show the dependencies of every dataset of the pipeline my_pipeline
  databricks pipelines lineage my_pipeline

  # Show main.sales.orders and 2 levels upstream of it
  databricks pipelines lineage my_pipeline 2+main.sales.orders

  # Quote a name in backticks, and in single quotes in a shell
  databricks pipelines lineage my_pipeline '` + "`my-table`+'",
	}

	var updateFlags graphUpdateFlags
	var list bool
	updateFlags.register(cmd)
	cmd.Flags().BoolVar(&list, "list", false, "Show a list even when the lineage is small enough for a tree.")

	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		if err := updateFlags.validate(cmd); err != nil {
			return err
		}
		var datasetArg string
		var sel lineageSelector
		if len(args) == 2 {
			datasetArg = args[1]
			var err error
			sel, err = parseLineageSelector(datasetArg)
			if err != nil {
				return err
			}
			args = args[:1]
		}
		if list && root.OutputType(cmd) != flags.OutputText {
			return errors.New("--list only applies to text output")
		}

		// A lone argument that names no pipeline may be meant as DATASET, so
		// the hint shows it after the bundle's pipeline.
		usageArgs := args
		if datasetArg != "" {
			usageArgs = []string{datasetArg}
		}
		_, pipelineId, w, err := resolvePipeline(cmd, args, usageArgs)
		if err != nil {
			return err
		}
		ctx := cmd.Context()

		g, err := fetchPipelineGraph(ctx, w, pipelineId, updateFlags)
		if err != nil {
			return err
		}

		if datasetArg == "" {
			if root.OutputType(cmd) == flags.OutputJSON {
				return cmdio.Render(ctx, newPipelineLineageResult(g))
			}
			out := cmd.OutOrStdout()
			fmt.Fprintf(out, "Lineage of pipeline %s in update %s:\n\n", g.PipelineId, g.UpdateId)
			if len(g.Nodes) == 0 {
				fmt.Fprintln(out, "No datasets found.")
				return nil
			}
			if list || len(g.Nodes) > maxLineageTreeNodes {
				return writePipelineList(out, g)
			}
			return writePipelineTree(out, g)
		}

		start, err := g.findNode(sel)
		if err != nil {
			return err
		}
		directions := sel.walks()
		result := newLineageResult(g, start, directions)
		if root.OutputType(cmd) == flags.OutputJSON {
			return cmdio.Render(ctx, result)
		}

		out := cmd.OutOrStdout()
		fmt.Fprintf(out, "Lineage of %s (%s) in update %s:\n", start.Name, start.displayType(), g.UpdateId)
		if list || result.nodeCount > maxLineageTreeNodes {
			fmt.Fprintln(out)
			return writeLineageList(out, result, noLineageMessage(directions))
		}
		for _, walk := range directions {
			title := "Downstream"
			if walk.upstream {
				title = "Upstream"
			}
			fmt.Fprintf(out, "\n%s:\n", title)
			if err := walk.writeTree(out, start, "(none)"); err != nil {
				return err
			}
		}
		return nil
	}

	return cmd
}
