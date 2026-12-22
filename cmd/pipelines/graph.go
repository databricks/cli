package pipelines

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/logdiag"
	"github.com/databricks/cli/libs/shellquote"
	databricks "github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/service/pipelines"
	"github.com/spf13/cobra"
)

// The graph command is built on ListGraphElements, which is in Private Preview.
const graphPreviewNotice = "This command is in Private Preview and may change without notice."

// Without --update-id, updates are tried newest first. An update that failed
// before its graph was built can return 404 forever. Dry runs can also lack a
// graph, so bound the attempts instead of walking the whole history.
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
	// Whether UpdateId is a dry run.
	DryRun bool

	// Newer updates that were tried first and had no graph, newest first.
	SkippedUpdates []skippedUpdate

	// Datasets and sinks, sorted by name. The API only guarantees identifiers
	// are unique per kind, so a dataset and a sink can share a name.
	Nodes []*graphNode

	// Flow inputs and outputs that name no dataset or sink of the graph. The
	// server truncates long names and caps a flow's inputs, so such a
	// reference is lost rather than pointing outside the pipeline.
	UnresolvedReferences int
}

type skippedUpdate struct {
	UpdateId string `json:"update_id"`
	// Why the update has no graph, such as GRAPH_NOT_READY.
	Reason string `json:"reason"`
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
	if n.Kind == nodeKindSink {
		if n.Format != "" {
			return n.Format + " sink"
		}
		return "sink"
	}
	switch n.DatasetType {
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
		return strings.ToLower(strings.ReplaceAll(string(n.DatasetType), "_", " "))
	}
}

// inputNames returns the distinct names this node reads from, sorted.
func (n *graphNode) inputNames() []string {
	var names []string
	for _, in := range distinctNodes(n.Inputs) {
		names = append(names, in.Name)
	}
	return names
}

// distinctNodes drops repeated nodes: several flows can connect the same
// pair. Edges are sorted by node, so repeats are adjacent.
func distinctNodes(edges []graphEdge) []*graphNode {
	var nodes []*graphNode
	for i, e := range edges {
		if i == 0 || e.Node != edges[i-1].Node {
			nodes = append(nodes, e.Node)
		}
	}
	return nodes
}

// buildPipelineGraph links datasets and sinks through the flows that write
// them. Dataset.input_flows and Sink.input_flows are not used because the
// server leaves them empty; each flow's inputs and output carry the same edges.
func buildPipelineGraph(pipelineId, updateId string, elements []pipelines.GraphElement) *pipelineGraph {
	g := &pipelineGraph{PipelineId: pipelineId, UpdateId: updateId}
	datasets := map[string]*graphNode{}
	sinks := map[string]*graphNode{}

	// Kinds added to the API later are skipped.
	for _, e := range elements {
		switch {
		case e.Dataset != nil:
			// A repeated identifier would add a second node without edges.
			if datasets[e.Identifier] != nil {
				continue
			}
			n := &graphNode{
				Name:        e.Identifier,
				Kind:        nodeKindDataset,
				DatasetType: e.Dataset.DatasetType,
				IsPrivate:   e.Dataset.IsPrivate,
			}
			datasets[n.Name] = n
			g.Nodes = append(g.Nodes, n)
		case e.Sink != nil:
			if sinks[e.Identifier] != nil {
				continue
			}
			n := &graphNode{
				Name:   e.Identifier,
				Kind:   nodeKindSink,
				Format: e.Sink.Format,
			}
			sinks[n.Name] = n
			g.Nodes = append(g.Nodes, n)
		}
	}

	for _, f := range elements {
		if f.Flow == nil {
			continue
		}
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
func (g *pipelineGraph) findNode(sel graphSelector) (*graphNode, error) {
	matches := g.matchNodes(sel.name)
	switch len(matches) {
	case 0:
		err := fmt.Errorf("dataset %q not found in update %s; omit SELECTOR to list the datasets", sel.name.String(), g.UpdateId)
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
		return nil, fmt.Errorf("dataset %q is ambiguous, it matches: %s; omit SELECTOR to show the whole graph", sel.name.String(), strings.Join(names, ", "))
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

// graphUpdateFlags select the update whose graph the command reads.
type graphUpdateFlags struct {
	updateId string
	lastRun  bool
}

func (f *graphUpdateFlags) register(cmd *cobra.Command) {
	cmd.Flags().StringVar(&f.updateId, "update-id", "", "Read the graph of this update.")
	cmd.Flags().BoolVar(&f.lastRun, "last-run", false, "Use the most recent update that is not a dry run or a test run.")
	cmd.MarkFlagsMutuallyExclusive("last-run", "update-id")
}

// validate rejects an empty --update-id, which would otherwise read as the
// default update.
func (f *graphUpdateFlags) validate(cmd *cobra.Command) error {
	if cmd.Flags().Changed("update-id") && f.updateId == "" {
		return errors.New("--update-id must not be empty")
	}
	return nil
}

// graphUpdateHelp describes graphUpdateFlags in the command's long help.
const graphUpdateHelp = `The graph comes from the most recent update, including a dry run; if it has
no graph yet, fall back to older updates, trying at most 5 candidates. Up to 100 updates
are scanned; --last-run skips dry runs and test runs. Use --update-id to choose
an update explicitly.`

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
		// Whether it is a dry run is unknown; see updateIsDryRun.
		return newPipelineGraph(ctx, pipelineId, flags.updateId, false, nil, elements), nil
	}

	var skipped []skippedUpdate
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
				logdiag.LogDiag(ctx, diag.Warningf("skipping update %s: %s", u.UpdateId, noGraph.err.Message)[0])
				skipped = append(skipped, skippedUpdate{UpdateId: u.UpdateId, Reason: noGraphReason(noGraph.err)})
				onlyDryRunsSkipped = onlyDryRunsSkipped && u.ValidateOnly
				if len(skipped) == maxGraphUpdateCandidates {
					return nil, noGraphFoundError(pipelineId, flags, len(skipped), onlyDryRunsSkipped, false)
				}
				continue
			}
			if err != nil {
				return nil, err
			}
			return newPipelineGraph(ctx, pipelineId, u.UpdateId, u.ValidateOnly, skipped, elements), nil
		}
		// An empty page ends the scan too, so a token that never advances
		// can't loop forever.
		if capped || resp.NextPageToken == "" || len(resp.Updates) == 0 {
			break
		}
		if scanned == maxGraphUpdatesScanned {
			capped = true
			break
		}
		req.PageToken = resp.NextPageToken
	}
	return nil, noGraphFoundError(pipelineId, flags, len(skipped), onlyDryRunsSkipped, capped)
}

// noGraphReason is the reason token that starts the message, such as
// GRAPH_NOT_READY, or else the error code.
func noGraphReason(err *apierr.APIError) string {
	token, _, ok := strings.Cut(err.Message, ":")
	if ok && token != "" && strings.Trim(token, "ABCDEFGHIJKLMNOPQRSTUVWXYZ_") == "" {
		return token
	}
	return err.ErrorCode
}

// newPipelineGraph builds the graph and warns when it is incomplete.
func newPipelineGraph(ctx context.Context, pipelineId, updateId string, dryRun bool, skipped []skippedUpdate, elements []pipelines.GraphElement) *pipelineGraph {
	g := buildPipelineGraph(pipelineId, updateId, elements)
	g.DryRun = dryRun
	g.SkippedUpdates = skipped
	if g.UnresolvedReferences > 0 {
		logdiag.LogDiag(ctx, diag.Warningf("some flows read or write datasets that are not in the graph (%d unresolved), for example because a name was truncated; the graph may be incomplete", g.UnresolvedReferences)[0])
	}
	return g
}

// updateIsDryRun reads the update for the (dry run) mark of a graph chosen
// with --update-id. Without the update, the graph is still shown, unmarked.
func updateIsDryRun(ctx context.Context, w *databricks.WorkspaceClient, pipelineId, updateId string) bool {
	resp, err := w.Pipelines.GetUpdate(ctx, pipelines.GetUpdateRequest{PipelineId: pipelineId, UpdateId: updateId})
	if err != nil {
		logdiag.LogDiag(ctx, diag.Warningf("could not tell whether update %s is a dry run: %v", updateId, err)[0])
		return false
	}
	return resp.Update != nil && resp.Update.ValidateOnly
}

func noGraphFoundError(pipelineId string, flags graphUpdateFlags, skipped int, onlyDryRunsSkipped, capped bool) error {
	if skipped == 0 && capped {
		return fmt.Errorf("no eligible update in the %d most recent updates of pipeline %s; pass --update-id to pick an older one", maxGraphUpdatesScanned, pipelineId)
	}
	if skipped == 0 && flags.lastRun {
		return fmt.Errorf("pipeline %s has no updates other than dry runs and test runs; run the pipeline first", pipelineId)
	}
	if skipped == 0 {
		return fmt.Errorf("pipeline %s has no updates; run or dry-run the pipeline first", pipelineId)
	}
	updates := fmt.Sprintf("the %d most recent updates", skipped)
	if skipped == 1 {
		updates = "the most recent update"
	}
	skipping := ""
	if flags.lastRun {
		skipping = ", skipping dry runs and test runs"
	}
	hint := "pass --update-id to pick an older update"
	if capped {
		hint = fmt.Sprintf("the scan stopped at the %d most recent updates; pass --update-id to pick an older update", maxGraphUpdatesScanned)
	} else if onlyDryRunsSkipped {
		hint = "these dry runs have no graph; try --last-run to find a run, or pass --update-id"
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
