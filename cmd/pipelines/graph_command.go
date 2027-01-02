package pipelines

import (
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"text/tabwriter"
	"uuid"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/cli/libs/textutil"
	"github.com/spf13/cobra"
)

const (
	directionUpstream   = "upstream"
	directionDownstream = "downstream"
)

// graphResult is the JSON output: the whole pipeline, or with a SELECTOR the
// selected node and the nodes reached from it.
type graphResult struct {
	PipelineId string            `json:"pipeline_id"`
	UpdateId   string            `json:"update_id"`
	Nodes      []graphResultNode `json:"nodes"`
	// The flows between the nodes, one entry per flow and input.
	Edges []graphResultEdge `json:"edges"`
	// Newer updates without a graph that were skipped to reach UpdateId.
	SkippedUpdates []skippedUpdate `json:"skipped_updates"`
}

type graphResultNode struct {
	Name string `json:"name"`
	Kind string `json:"kind"`
	Type string `json:"type"`
	// A pointer so that JSON has private for every dataset and for no sink.
	Private *bool `json:"private,omitempty"`
	// With a SELECTOR, the levels from the selected node: negative upstream,
	// positive downstream and 0 for the node itself.
	Depth *int `json:"depth,omitempty"`
}

type graphResultEdge struct {
	Source     string `json:"source"`
	Target     string `json:"target"`
	TargetKind string `json:"target_kind"`
	Flow       string `json:"flow"`
}

func newGraphResultNode(n *graphNode, depth *int) graphResultNode {
	node := graphResultNode{Name: n.Name, Kind: n.Kind, Type: n.displayType(), Depth: depth}
	if n.Kind == nodeKindDataset {
		node.Private = &n.IsPrivate
	}
	return node
}

func newGraphResult(g *pipelineGraph, selection *graphSelection) graphResult {
	nodes := g.Nodes
	var selected map[*graphNode]int
	if selection != nil {
		selected = selection.firstVisit
		nodes = make([]*graphNode, 0, len(selected))
		for i, visit := range selection.visits {
			if selected[visit.node] == i {
				nodes = append(nodes, visit.node)
			}
		}
	}
	result := graphResult{
		PipelineId:     g.PipelineId,
		UpdateId:       g.UpdateId,
		Nodes:          make([]graphResultNode, 0, len(nodes)),
		Edges:          edgesAmong(nodes, selected),
		SkippedUpdates: g.SkippedUpdates,
	}
	if result.SkippedUpdates == nil {
		result.SkippedUpdates = []skippedUpdate{}
	}
	for _, n := range nodes {
		var depth *int
		if selection != nil {
			depth = &selection.visits[selected[n]].depth
		}
		result.Nodes = append(result.Nodes, newGraphResultNode(n, depth))
	}
	return result
}

// graphWalk visits the nodes reachable from a start node, following upstream
// or downstream neighbors, up to maxDepth levels; 0 means no limit.
type graphWalk struct {
	upstream bool
	maxDepth int
}

func (w graphWalk) next(n *graphNode) []*graphNode {
	if w.upstream {
		return n.Upstream
	}
	return n.Downstream
}

func (w graphWalk) withinDepth(depth int) bool {
	return w.maxDepth == 0 || depth <= w.maxDepth
}

type reachedNode struct {
	node  *graphNode
	depth int
}

// nodes returns every node reachable from start in breadth-first order, so
// each node is recorded at its smallest depth.
func (w graphWalk) nodes(start *graphNode) []reachedNode {
	var reached []reachedNode
	seen := map[*graphNode]bool{start: true}
	level := []*graphNode{start}
	for depth := 1; len(level) > 0 && w.withinDepth(depth); depth++ {
		var nextLevel []*graphNode
		for _, n := range level {
			for _, child := range w.next(n) {
				if seen[child] {
					continue
				}
				seen[child] = true
				reached = append(reached, reachedNode{node: child, depth: depth})
				nextLevel = append(nextLevel, child)
			}
		}
		level = nextLevel
	}
	return reached
}

// graphSelection is what a SELECTOR selects: the start node and the nodes
// reached in each direction walked.
type graphSelection struct {
	start      *graphNode
	directions []graphWalk
	// Start first, then upstream (negative depth), then downstream (positive).
	// A node in a cycle keeps both directional visits for list output.
	visits []reachedNode
	// The first visit gives each distinct node its JSON depth and order.
	firstVisit map[*graphNode]int
}

func newGraphSelection(start *graphNode, directions []graphWalk) graphSelection {
	s := graphSelection{
		start:      start,
		directions: directions,
		visits:     []reachedNode{{node: start}},
		firstVisit: map[*graphNode]int{start: 0},
	}
	for _, walk := range directions {
		for _, r := range walk.nodes(start) {
			if walk.upstream {
				r.depth = -r.depth
			}
			if _, ok := s.firstVisit[r.node]; !ok {
				s.firstVisit[r.node] = len(s.visits)
			}
			s.visits = append(s.visits, r)
		}
	}
	return s
}

// edgesAmong returns each edge between two of the nodes once, ordered by
// target in the order given. A nil selected includes all inputs.
func edgesAmong(nodes []*graphNode, selected map[*graphNode]int) []graphResultEdge {
	// Non-nil, so that JSON has [] when there are no edges.
	edges := make([]graphResultEdge, 0, len(nodes))
	for _, n := range nodes {
		for _, e := range n.Inputs {
			if _, ok := selected[e.Node]; selected == nil || ok {
				edges = append(edges, graphResultEdge{Source: e.Node.Name, Target: n.Name, TargetKind: n.Kind, Flow: e.Flow})
			}
		}
	}
	return edges
}

// writeTree writes the nodes reachable from start as a tree. A node reached
// along several paths appears, with its children, under each parent; trees
// are only drawn for a few nodes, so this stays small. A node that is already
// on the path to it closes a cycle and is marked instead of expanded.
func (w graphWalk) writeTree(out io.Writer, start *graphNode, empty string) error {
	var sb strings.Builder
	w.writeChildren(&sb, start, "", 1, map[*graphNode]bool{start: true})
	if sb.Len() == 0 {
		sb.WriteString(empty + "\n")
	}
	_, err := io.WriteString(out, sb.String())
	return err
}

func (w graphWalk) writeChildren(sb *strings.Builder, n *graphNode, prefix string, depth int, onPath map[*graphNode]bool) {
	if !w.withinDepth(depth) {
		return
	}
	children := w.next(n)
	for i, child := range children {
		branch, indent := "├── ", "│   "
		if i == len(children)-1 {
			branch, indent = "└── ", "    "
		}
		fmt.Fprintf(sb, "%s%s%s (%s)", prefix, branch, child.shownName(), child.shownType())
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

// Text output draws a selection as a tree when it has at most this many
// nodes, and lists it otherwise, since a tree of a large graph is hard to read.
const maxGraphTreeNodes = 5

func writeSelectionList(out io.Writer, s graphSelection, empty string) error {
	if len(s.visits) == 1 {
		// The walk doesn't revisit the start node, so a flow that reads and
		// writes it reaches nothing else.
		if slices.Contains(s.start.Upstream, s.start) {
			empty = fmt.Sprintf("Only a cycle: %s reads itself.", s.start.shownName())
		}
		_, err := fmt.Fprintln(out, empty)
		return err
	}
	tw := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "Direction\tDepth\tName\tType")
	for _, r := range s.visits[1:] {
		direction, depth := directionDownstream, r.depth
		if depth < 0 {
			direction, depth = directionUpstream, -depth
		}
		fmt.Fprintf(tw, "%s\t%d\t%s\t%s\n", direction, depth, r.node.shownName(), r.node.shownType())
	}
	return tw.Flush()
}

// noSelectionMessage is shown when no dataset is found in the directions walked.
func noSelectionMessage(directions []graphWalk) string {
	if len(directions) == 2 {
		return "No upstream or downstream datasets."
	}
	if directions[0].upstream {
		return "No upstream datasets."
	}
	return "No downstream datasets."
}

// graphTable is what the text template of the whole pipeline renders.
type graphTable struct {
	Header string
	Rows   []graphTableRow
}

type graphTableRow struct {
	Name    string
	Type    string
	Private string
	// Datasets of the pipeline read by the flows that write this one.
	Inputs []string
}

const graphTableTemplate = `{{.Header}}
{{if .Rows}}{{header "Name"}}	{{header "Type"}}	{{header "Private"}}	{{header "Reads from"}}
{{range .Rows}}{{.Name}}	{{.Type}}	{{.Private}}	{{if .Inputs}}{{join .Inputs ", "}}{{else}}-{{end}}
{{end}}{{else}}No datasets found.
{{end}}`

func newGraphTable(header string, g *pipelineGraph) graphTable {
	table := graphTable{Header: header}
	for _, n := range g.Nodes {
		// Only datasets can be private.
		private := "-"
		if n.Kind == nodeKindDataset {
			private = "no"
			if n.IsPrivate {
				private = "yes"
			}
		}
		table.Rows = append(table.Rows, graphTableRow{Name: n.Name, Type: n.displayType(), Private: private, Inputs: n.inputNames()})
	}
	return table
}

func graphHeader(g *pipelineGraph) string {
	dryRun := ""
	if g.DryRun {
		dryRun = " (dry run)"
	}
	return fmt.Sprintf("Graph of pipeline %s in update %s%s:", textutil.EscapeControlOneLine(g.PipelineId), textutil.EscapeControlOneLine(g.UpdateId), dryRun)
}

// selectionHeader starts the text output of a selection.
func selectionHeader(g *pipelineGraph, start *graphNode) string {
	return fmt.Sprintf("%s\n\nSelected: %s (%s)\n", graphHeader(g), start.shownName(), start.shownType())
}

// shownName and shownType are the node's name and type as the tree and list views print them,
// which they write directly rather than through cmdio. Both are the server's text.
func (n *graphNode) shownName() string { return textutil.EscapeControlOneLine(n.Name) }

func (n *graphNode) shownType() string { return textutil.EscapeControlOneLine(n.displayType()) }

func graphCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "graph [flags] [KEY|PIPELINE_ID] [SELECTOR]",
		Args:  root.MaximumNArgs(2),
		Short: "*Private Preview* Show the datasets of a pipeline and the dependencies between them",
		Long: graphPreviewNotice + `

Show the data flow graph inside a single pipeline: its datasets and sinks, and
the flows between them. This is not end-to-end lineage; it stops at the
pipeline's boundary.

The pipeline is identified by KEY, the unique name of the pipeline as defined
in its YAML file, or by PIPELINE_ID, the unique identifier of the pipeline.

Without SELECTOR, list every dataset and sink of the pipeline with its type,
whether it is private, and the datasets of the pipeline it reads from.

With SELECTOR, show what is upstream and downstream of one dataset or sink.
SELECTOR is a full or partial name with graph operators:

  +NAME       NAME and everything upstream
  NAME+       NAME and everything downstream
  N+NAME      NAME and N levels upstream
  NAME+M      NAME and M levels downstream
  N+NAME+M    NAME, N levels upstream and M levels downstream
  NAME        NAME, all levels upstream and downstream

Quote a name part in backticks when it has characters other than letters,
digits and underscores, or is all digits. A small result is drawn as a tree
and a larger one as a list; --list always lists it.

` + graphUpdateHelp,
		Example: `  # List the datasets of the pipeline my_pipeline
  databricks experimental pipelines graph my_pipeline

  # Show main.sales.orders and 2 levels upstream of it
  databricks experimental pipelines graph my_pipeline 2+main.sales.orders

  # Quote a name in backticks, and in single quotes in a shell
  databricks experimental pipelines graph my_pipeline '` + "`my-table`+'" + `

  # As JSON, from the most recent update that is not a dry run
  databricks experimental pipelines graph my_pipeline --last-run --output json`,
	}

	var updateFlags graphUpdateFlags
	var list bool
	updateFlags.register(cmd)
	cmd.Flags().BoolVar(&list, "list", false, "With SELECTOR, show a list even when the result is small enough for a tree.")

	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		if err := updateFlags.validate(cmd); err != nil {
			return err
		}
		var sel *graphSelector
		if len(args) == 2 {
			parsed, err := parseGraphSelector(args[1])
			if err != nil {
				return err
			}
			sel, args = &parsed, args[:1]
		}
		if list && sel == nil {
			return errors.New("--list needs a SELECTOR; without one, the pipeline is shown as a table")
		}
		if list && root.OutputType(cmd) != flags.OutputText {
			return errors.New("--list only applies to text output")
		}
		// Variables only apply to a pipeline of the project.
		if f := cmd.Flag("var"); f != nil && f.Changed && len(args) == 1 {
			if _, err := uuid.Parse(args[0]); err == nil {
				return errors.New("--var needs a pipeline of the project; pass its KEY instead of a PIPELINE_ID")
			}
		}

		target, err := resolvePipelineTarget(cmd, args)
		if err != nil {
			return err
		}
		ctx := cmd.Context()

		g, err := fetchPipelineGraph(ctx, target.Client, target.ID, updateFlags)
		if err != nil {
			return err
		}
		// Only the text header says whether the update is a dry run.
		if updateFlags.updateId != "" && root.OutputType(cmd) == flags.OutputText {
			g.DryRun = updateIsDryRun(ctx, target.Client, target.ID, updateFlags.updateId)
		}

		if sel == nil {
			if root.OutputType(cmd) != flags.OutputText {
				return cmdio.Render(ctx, newGraphResult(g, nil))
			}
			return cmdio.RenderWithTemplate(ctx, newGraphTable(graphHeader(g), g), "", graphTableTemplate)
		}

		start, err := g.findNode(*sel)
		if err != nil {
			return err
		}
		s := newGraphSelection(start, sel.walks())
		if root.OutputType(cmd) != flags.OutputText {
			return cmdio.Render(ctx, newGraphResult(g, &s))
		}

		out := cmd.OutOrStdout()
		fmt.Fprint(out, selectionHeader(g, start))
		if list || len(s.firstVisit) > maxGraphTreeNodes {
			fmt.Fprintln(out)
			return writeSelectionList(out, s, noSelectionMessage(s.directions))
		}
		for _, walk := range s.directions {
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

// NewExperimentalCommand returns the pipelines group of databricks
// experimental, for commands that may change or be removed.
func NewExperimentalCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "pipelines",
		Short: "Experimental Lakeflow Spark Declarative Pipelines commands",
		Long: `Experimental commands for Lakeflow Spark Declarative Pipelines.

These commands are still under development and may change without notice.`,
	}
	// As under databricks pipelines, for KEY arguments in a project.
	cmd.PersistentFlags().StringSlice("var", []string{}, `set values for variables defined in project config. Example: --var="foo=bar"`)
	cmd.AddCommand(graphCommand())
	return cmd
}
