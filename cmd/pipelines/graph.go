package pipelines

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/shellquote"
	databricks "github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/service/pipelines"
	"github.com/spf13/cobra"
)

// The graph commands are built on ListGraphElements, which is in Private Preview.
const graphPreviewNotice = "This command is in Private Preview and may change without notice."

// Without --update-id, updates are tried newest first. An update that failed
// before its graph was built returns 404 forever, and so does a dry run until
// the server records dry-run graphs, so we stop after this many instead of
// walking the whole history.
const maxGraphUpdateCandidates = 5

// maxGraphUpdatesScanned bounds the ListUpdates paging when --last-run skips
// most updates, for example in a pipeline that an agent mostly dry-runs.
const maxGraphUpdatesScanned = 100

// The 404 error codes of ListGraphElements.
const (
	// The update exists but its graph is not created yet. The message starts
	// with GRAPH_NOT_READY.
	errorCodeNotFound = "NOT_FOUND"
	// The update is unknown, or so new that it is not recorded yet.
	errorCodeResourceDoesNotExist = "RESOURCE_DOES_NOT_EXIST"
	// The API is not enabled for the workspace.
	errorCodeEndpointNotFound = "ENDPOINT_NOT_FOUND"
)

// pipelineGraph is the graph of one pipeline update.
type pipelineGraph struct {
	PipelineId string
	UpdateId   string

	// Newer updates that were tried first and had no graph, newest first.
	SkippedUpdates []string

	// Datasets and sinks, sorted by name. The API only guarantees identifiers
	// are unique per kind, so a dataset and a sink can share a name.
	Nodes []*graphNode

	// Flow inputs and outputs that name no dataset or sink of the graph. The
	// server truncates long names and caps a flow's inputs, so such a
	// reference is lost rather than pointing outside the pipeline.
	UnresolvedReferences int
}

type graphNode struct {
	Name string
	Kind string // nodeKindDataset or nodeKindSink.

	// For datasets.
	DatasetType pipelines.DatasetType
	IsPrivate   bool

	// For sinks.
	Format string

	// Edges from the flows that write to this node (upstream) and the flows
	// that read it (downstream).
	Inputs  []graphEdge
	Outputs []graphEdge
}

type graphEdge struct {
	Flow string
	Node *graphNode
}

const (
	nodeKindDataset = "dataset"
	nodeKindSink    = "sink"
)

// displayType is the type shown in text output.
func (n *graphNode) displayType() string {
	return nodeDisplayType(n.Kind, n.DatasetType, n.Format)
}

func nodeDisplayType(kind string, datasetType pipelines.DatasetType, format string) string {
	if kind == nodeKindSink {
		if format != "" {
			return format + " sink"
		}
		return "sink"
	}
	switch datasetType {
	case pipelines.DatasetTypeMaterializedView:
		return "materialized view"
	case pipelines.DatasetTypeStreamingTable:
		return "streaming table"
	case pipelines.DatasetTypeView:
		return "view"
	case pipelines.DatasetTypeManagedTable:
		return "table"
	case pipelines.DatasetTypeDatasetTypeUnknown, "":
		return "unknown"
	default:
		return strings.ToLower(strings.ReplaceAll(string(datasetType), "_", " "))
	}
}

// inputNames returns the distinct names this node reads from, sorted.
func (n *graphNode) inputNames() []string {
	var names []string
	for _, e := range n.Inputs {
		if !slices.Contains(names, e.Node.Name) {
			names = append(names, e.Node.Name)
		}
	}
	slices.Sort(names)
	return names
}

// buildPipelineGraph links datasets and sinks through the flows that write
// them. Dataset.input_flows and Sink.input_flows are not used because the
// server leaves them empty; each flow's inputs and output carry the same edges.
func buildPipelineGraph(pipelineId, updateId string, elements []pipelines.GraphElement) *pipelineGraph {
	g := &pipelineGraph{PipelineId: pipelineId, UpdateId: updateId}
	datasets := map[string]*graphNode{}
	sinks := map[string]*graphNode{}
	var flows []pipelines.GraphElement

	for _, e := range elements {
		switch {
		case e.Dataset != nil:
			n := &graphNode{
				Name:        e.Identifier,
				Kind:        nodeKindDataset,
				DatasetType: e.Dataset.DatasetType,
				IsPrivate:   e.Dataset.IsPrivate,
			}
			datasets[n.Name] = n
			g.Nodes = append(g.Nodes, n)
		case e.Sink != nil:
			n := &graphNode{
				Name:   e.Identifier,
				Kind:   nodeKindSink,
				Format: e.Sink.Format,
			}
			sinks[n.Name] = n
			g.Nodes = append(g.Nodes, n)
		case e.Flow != nil:
			flows = append(flows, e)
		}
		// Kinds added to the API later are skipped.
	}

	for _, f := range flows {
		var target *graphNode
		switch {
		case f.Flow.OutputDataset != "":
			target = datasets[f.Flow.OutputDataset]
		case f.Flow.OutputSink != "":
			target = sinks[f.Flow.OutputSink]
		}
		if target == nil {
			// The output and the reads of this flow are both lost.
			g.UnresolvedReferences += 1 + len(f.Flow.InputDatasets)
			continue
		}
		for _, in := range f.Flow.InputDatasets {
			source, ok := datasets[in]
			if !ok {
				g.UnresolvedReferences++
				continue
			}
			target.Inputs = append(target.Inputs, graphEdge{Flow: f.Identifier, Node: source})
			source.Outputs = append(source.Outputs, graphEdge{Flow: f.Identifier, Node: target})
		}
	}

	slices.SortFunc(g.Nodes, compareNodes)
	for _, n := range g.Nodes {
		slices.SortFunc(n.Inputs, compareEdges)
		slices.SortFunc(n.Outputs, compareEdges)
	}
	return g
}

func compareNodes(a, b *graphNode) int {
	if c := strings.Compare(a.Name, b.Name); c != 0 {
		return c
	}
	return strings.Compare(a.Kind, b.Kind)
}

func compareEdges(a, b graphEdge) int {
	if c := compareNodes(a.Node, b.Node); c != 0 {
		return c
	}
	return strings.Compare(a.Flow, b.Flow)
}

// findNode resolves the selector's name to a dataset or sink: an exact match,
// or else the only name that ends with it at a part boundary.
func (g *pipelineGraph) findNode(sel lineageSelector) (*graphNode, error) {
	matches := g.matchNodes(sel.name)
	switch len(matches) {
	case 0:
		err := fmt.Errorf("dataset %q not found in update %s; run `pipelines datasets` to list them", sel.name.String(), g.UpdateId)
		// "+" is an operator only outside backticks, so a dataset whose name
		// has a "+" at either end must be quoted.
		for _, alt := range sel.quotedAlternatives() {
			if literal := g.matchNodes(alt.name); len(literal) == 1 {
				return nil, fmt.Errorf("%w. To select %s, quote the name: %s", err, literal[0].Name, shellquote.BashArg(alt.selector))
			}
		}
		return nil, err
	case 1:
		return matches[0], nil
	default:
		var names []string
		for _, n := range matches {
			names = append(names, fmt.Sprintf("%s (%s)", n.Name, n.Kind))
		}
		return nil, fmt.Errorf("dataset %q is ambiguous, it matches: %s", sel.name.String(), strings.Join(names, ", "))
	}
}

func (g *pipelineGraph) matchNodes(name datasetName) []*graphNode {
	var exact, partial []*graphNode
	for _, n := range g.Nodes {
		switch isExact, isPartial := name.matches(n.Name); {
		case isExact:
			exact = append(exact, n)
		case isPartial:
			partial = append(partial, n)
		}
	}
	if len(exact) > 0 {
		return exact
	}
	return partial
}

// graphUpdateFlags select the update whose graph a command reads.
type graphUpdateFlags struct {
	updateId string
	describe bool
	lastRun  bool
}

func (f *graphUpdateFlags) register(cmd *cobra.Command) {
	cmd.Flags().StringVar(&f.updateId, "update-id", "", "Read the graph of this update.")
	// --describe is the default; the flag exists so a caller can say so explicitly.
	cmd.Flags().BoolVar(&f.describe, "describe", false, "Use the most recent update, including a dry run. This is the default.")
	cmd.Flags().BoolVar(&f.lastRun, "last-run", false, "Use the most recent update that is not a dry run or a test run.")
	cmd.MarkFlagsMutuallyExclusive("describe", "last-run", "update-id")
}

// validate rejects --describe=false, which would otherwise be read as the
// default it tries to turn off.
func (f *graphUpdateFlags) validate(cmd *cobra.Command) error {
	if cmd.Flags().Changed("describe") && !f.describe {
		return errors.New("--describe takes no value; omit it, or use --last-run")
	}
	// An empty --update-id would otherwise read as the default update.
	if cmd.Flags().Changed("update-id") && f.updateId == "" {
		return errors.New("--update-id must not be empty")
	}
	return nil
}

// graphUpdateHelp describes graphUpdateFlags in a command's long help.
const graphUpdateHelp = `The graph comes from the most recent update, including a dry run; if it has
none yet, the previous update is used.`

// fetchPipelineGraph returns the graph of the update the flags select.
func fetchPipelineGraph(ctx context.Context, w *databricks.WorkspaceClient, pipelineId string, flags graphUpdateFlags) (*pipelineGraph, error) {
	if flags.updateId != "" {
		elements, err := listGraphElements(ctx, w, pipelineId, flags.updateId)
		if noGraph, ok := errors.AsType[*noGraphError](err); ok && noGraph.err.ErrorCode == errorCodeResourceDoesNotExist {
			return nil, fmt.Errorf("update %s not found in pipeline %s: %s", flags.updateId, pipelineId, noGraph.err.Message)
		}
		if err != nil {
			return nil, err
		}
		return newPipelineGraph(ctx, pipelineId, flags.updateId, nil, elements), nil
	}

	var skipped []string
	onlyDryRunsSkipped := true
	scanned := 0
	// Whether the scan stopped at maxGraphUpdatesScanned with history left.
	capped := false
	req := pipelines.ListUpdatesRequest{PipelineId: pipelineId}
	for {
		resp, err := w.Pipelines.ListUpdates(ctx, req)
		if err != nil {
			return nil, fmt.Errorf("failed to list updates of pipeline %s: %w", pipelineId, err)
		}
		for _, u := range resp.Updates {
			if scanned == maxGraphUpdatesScanned {
				capped = true
				break
			}
			scanned++
			if flags.lastRun && (u.ValidateOnly || u.TestOnly) {
				continue
			}
			elements, err := listGraphElements(ctx, w, pipelineId, u.UpdateId)
			if noGraph, ok := errors.AsType[*noGraphError](err); ok {
				cmdio.LogString(ctx, fmt.Sprintf("Warning: skipping update %s: %s", u.UpdateId, noGraph.err.Message))
				skipped = append(skipped, u.UpdateId)
				onlyDryRunsSkipped = onlyDryRunsSkipped && u.ValidateOnly
				if len(skipped) == maxGraphUpdateCandidates {
					return nil, noGraphFoundError(pipelineId, flags, skipped, onlyDryRunsSkipped, false)
				}
				continue
			}
			if err != nil {
				return nil, err
			}
			return newPipelineGraph(ctx, pipelineId, u.UpdateId, skipped, elements), nil
		}
		if capped || resp.NextPageToken == "" {
			break
		}
		if scanned == maxGraphUpdatesScanned {
			capped = true
			break
		}
		req.PageToken = resp.NextPageToken
	}
	return nil, noGraphFoundError(pipelineId, flags, skipped, onlyDryRunsSkipped, capped)
}

// newPipelineGraph builds the graph and warns when it is incomplete.
func newPipelineGraph(ctx context.Context, pipelineId, updateId string, skipped []string, elements []pipelines.GraphElement) *pipelineGraph {
	g := buildPipelineGraph(pipelineId, updateId, elements)
	g.SkippedUpdates = skipped
	if g.UnresolvedReferences > 0 {
		cmdio.LogString(ctx, fmt.Sprintf("Warning: some flows read or write datasets that are not in the graph (%d unresolved), for example because a name was truncated; the lineage may be incomplete.", g.UnresolvedReferences))
	}
	return g
}

func noGraphFoundError(pipelineId string, flags graphUpdateFlags, skipped []string, onlyDryRunsSkipped, capped bool) error {
	if len(skipped) == 0 && capped {
		return fmt.Errorf("no eligible update in the %d most recent updates of pipeline %s; pass --update-id to pick an older one", maxGraphUpdatesScanned, pipelineId)
	}
	if len(skipped) == 0 && flags.lastRun {
		return fmt.Errorf("pipeline %s has no updates other than dry runs and test runs; run the pipeline first", pipelineId)
	}
	if len(skipped) == 0 {
		return fmt.Errorf("pipeline %s has no updates; run or dry-run the pipeline first", pipelineId)
	}
	updates := fmt.Sprintf("the %d most recent updates", len(skipped))
	if len(skipped) == 1 {
		updates = "the most recent update"
	}
	skipping := ""
	if flags.lastRun {
		skipping = ", skipping dry runs and test runs"
	}
	hint := "pass --update-id to pick an older update"
	if onlyDryRunsSkipped {
		hint = "dry runs have no graph yet, so run the pipeline or pass --update-id"
	}
	return fmt.Errorf("no graph found in %s of pipeline %s%s; %s", updates, pipelineId, skipping, hint)
}

// noGraphError is returned for an update the server has no graph for: it is
// still running, it failed before its graph was built, or it is not recorded
// yet.
type noGraphError struct {
	updateId string
	err      *apierr.APIError
}

func (e *noGraphError) Error() string {
	return fmt.Sprintf("update %s has no graph: %s", e.updateId, e.err.Message)
}

func (e *noGraphError) Unwrap() error {
	return e.err
}

func listGraphElements(ctx context.Context, w *databricks.WorkspaceClient, pipelineId, updateId string) ([]pipelines.GraphElement, error) {
	elements, err := w.Pipelines.ListGraphElementsAll(ctx, pipelines.ListGraphElementsRequest{
		PipelineId: pipelineId,
		UpdateId:   updateId,
	})
	if apiErr, ok := errors.AsType[*apierr.APIError](err); ok && apiErr.StatusCode == http.StatusNotFound {
		switch apiErr.ErrorCode {
		case errorCodeNotFound, errorCodeResourceDoesNotExist:
			return nil, &noGraphError{updateId: updateId, err: apiErr}
		case errorCodeEndpointNotFound:
			return nil, fmt.Errorf("the pipeline graph API is not enabled for this workspace (Private Preview): %w", err)
		}
	}
	if err != nil {
		return nil, fmt.Errorf("failed to list graph elements of update %s: %w", updateId, err)
	}
	return elements, nil
}
