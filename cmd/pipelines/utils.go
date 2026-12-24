package pipelines

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"time"
	"uuid"

	"github.com/databricks/cli/bundle"
	configresources "github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/bundle/resources"
	"github.com/databricks/cli/bundle/run"
	"github.com/databricks/cli/cmd/bundle/utils"
	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/auth"
	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/exitcode"
	"github.com/databricks/cli/libs/logdiag"
	databricks "github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/client"
	"github.com/databricks/databricks-sdk-go/service/pipelines"
	"github.com/spf13/cobra"
)

// promptResource prompts the user to select a pipeline.
// If filter is provided, only resources that pass the filter will be included.
func promptResource(ctx context.Context, b *bundle.Bundle, filters ...resources.Filter) (string, error) {
	return utils.PromptResource(ctx, b, "Select a pipeline", nil, filters...)
}

// autoSelectSinglePipeline checks if there's exactly one pipeline resource in the bundle and returns its key.
// Returns empty string if there's not exactly one pipeline.
func autoSelectSinglePipeline(b *bundle.Bundle) string {
	completions := resources.Completions(b, isPipeline)
	if len(completions) == 1 {
		for key := range completions {
			return key
		}
	}
	return ""
}

// Copied from cmd/bundle/run.go
// resolveRunArgument resolves the resource key to run
// Returns the remaining arguments to pass to the runner, if applicable.
// When no arguments are specified, auto-selects a pipeline if there's exactly one,
// otherwise prompts the user to select a pipeline.
func resolveRunArgument(ctx context.Context, b *bundle.Bundle, args []string) (string, []string, error) {
	if len(args) == 0 {
		if key := autoSelectSinglePipeline(b); key != "" {
			return key, args, nil
		}

		if cmdio.IsPromptSupported(ctx) {
			key, err := promptResource(ctx, b, run.IsRunnable)
			if err != nil {
				return "", nil, err
			}
			return key, args, nil
		}
	}

	if len(args) < 1 {
		return "", nil, exitcode.AsUsage(errors.New("expected a KEY of the resource to run"))
	}

	return args[0], args[1:], nil
}

// resolvePipelineArgument auto-selects a pipeline if there's exactly one and no arguments are specified,
// otherwise prompts the user to select a pipeline.
func resolvePipelineArgument(ctx context.Context, b *bundle.Bundle, args []string) (string, error) {
	if len(args) == 1 {
		return args[0], nil
	}

	if key := autoSelectSinglePipeline(b); key != "" {
		return key, nil
	}

	if cmdio.IsPromptSupported(ctx) {
		return promptResource(ctx, b, run.IsRunnable, func(ref resources.Reference) bool {
			_, ok := ref.Resource.(*configresources.Pipeline)
			return ok
		})
	}
	return "", exitcode.AsUsage(errors.New("expected a KEY of the pipeline"))
}

// resolvePipelineIdFromKey resolves a pipeline KEY to its actual pipeline ID.
// This function handles the bundle initialization, resource lookup, and pipeline ID extraction.
func resolvePipelineIdFromKey(ctx context.Context, b *bundle.Bundle, key string) (string, error) {
	pipeline, err := lookupDeployedPipeline(b, key)
	if err != nil {
		return "", err
	}
	return pipeline.ID, nil
}

// lookupDeployedPipeline is lookupPipeline for a pipeline that must have an ID.
func lookupDeployedPipeline(b *bundle.Bundle, key string) (*configresources.Pipeline, error) {
	ref, pipeline, err := lookupPipeline(b, key)
	if err != nil {
		return nil, err
	}
	if pipeline.ID == "" {
		return nil, fmt.Errorf("pipeline ID for pipeline %s is not found", ref.Key)
	}
	return pipeline, nil
}

// pipelineTarget is the pipeline that the KEY or PIPELINE_ID argument names.
type pipelineTarget struct {
	// Key is the KEY, or the PIPELINE_ID when the argument is one.
	Key string
	ID  string
	// URL is the pipeline's link from the bundle; empty for a PIPELINE_ID.
	URL    string
	Client *databricks.WorkspaceClient
}

// resolvePipelineTarget resolves the optional KEY or PIPELINE_ID argument. A
// PIPELINE_ID needs no bundle unless --target is set.
func resolvePipelineTarget(cmd *cobra.Command, args []string) (pipelineTarget, error) {
	if len(args) == 1 {
		if id, err := uuid.Parse(args[0]); err == nil {
			if cmd.Flag("target").Value.String() == "" {
				cmd.SetContext(root.SkipLoadBundle(cmd.Context()))
			}
			if err := root.MustWorkspaceClient(cmd, args); err != nil {
				return pipelineTarget{}, err
			}
			return pipelineTarget{Key: id.String(), ID: id.String(), Client: cmdctx.WorkspaceClient(cmd.Context())}, nil
		}
	}

	b, err := utils.ProcessBundle(cmd, utils.ProcessOptions{InitIDs: true})
	if err != nil {
		return pipelineTarget{}, err
	}
	ctx := cmd.Context()
	key, err := resolvePipelineArgument(ctx, b, args)
	if err != nil {
		return pipelineTarget{}, err
	}
	pipeline, err := lookupDeployedPipeline(b, key)
	if err != nil {
		return pipelineTarget{}, err
	}
	return pipelineTarget{Key: key, ID: pipeline.ID, URL: pipeline.URL, Client: b.WorkspaceClient(ctx)}, nil
}

// lookupPipeline finds the pipeline with the given KEY in the bundle config.
func lookupPipeline(b *bundle.Bundle, key string) (resources.Reference, *configresources.Pipeline, error) {
	ref, err := resources.Lookup(b, key)
	if err != nil {
		return resources.Reference{}, nil, err
	}

	pipeline, ok := ref.Resource.(*configresources.Pipeline)
	if !ok {
		return resources.Reference{}, nil, exitcode.AsUsage(fmt.Errorf("resource %s is not a pipeline", key))
	}

	return ref, pipeline, nil
}

// Copied from cmd/bundle/run.go
// keyToRunner converts a resource key to a runner.
func keyToRunner(b *bundle.Bundle, arg string) (run.Runner, error) {
	// Locate the resource to run.
	ref, err := resources.Lookup(b, arg, run.IsRunnable)
	if err != nil {
		return nil, err
	}

	// Convert the resource to a runnable resource.
	runner, err := run.ToRunner(b, ref)
	if err != nil {
		return nil, err
	}

	return runner, nil
}

type PipelineEventsResponse struct {
	Events        []pipelines.PipelineEvent `json:"events"`
	NextPageToken string                    `json:"next_page_token,omitempty"`
}

type PipelineEventsQueryParams struct {
	Filter     string `json:"filter,omitempty"`
	MaxResults int    `json:"max_results,omitempty"`
	PageToken  string `json:"page_token,omitempty"`
	OrderBy    string `json:"order_by,omitempty"`
}

// fetchAllPipelineEvents retrieves pipeline events with optional SQL filtering and ordering.
// Necessary as current Go SDK endpoints don't support OrderBy parameter.
// Retrieves only one page of results, so the number of results is bound by the API's limit of results per page.
func fetchAllPipelineEvents(ctx context.Context, w *databricks.WorkspaceClient, pipelineID string, params *PipelineEventsQueryParams) ([]pipelines.PipelineEvent, error) {
	maxResultsPerPage := 250
	if params.MaxResults > maxResultsPerPage {
		return nil, exitcode.AsUsage(fmt.Errorf("number of results must be %d or less", maxResultsPerPage))
	}

	apiClient, err := client.New(w.Config)
	if err != nil {
		return nil, fmt.Errorf("failed to create API client: %w", err)
	}

	path := fmt.Sprintf("/api/2.0/pipelines/%s/events", pipelineID)

	queryParams := map[string]string{}
	if params.Filter != "" {
		queryParams["filter"] = params.Filter
	}

	if params.MaxResults > 0 {
		queryParams["max_results"] = strconv.Itoa(params.MaxResults)
	}

	if params.OrderBy != "" {
		queryParams["order_by"] = params.OrderBy
	}

	var response PipelineEventsResponse
	err = apiClient.Do(
		ctx,
		"GET",
		path,
		auth.WorkspaceIDHeaders(w.Config),
		nil,
		queryParams,
		&response,
	)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch pipeline events: %w", err)
	}

	return response.Events, nil
}

// getMostRecentUpdateId fetches one page of updates for a given pipeline and returns the first update ID.
// Expects to receive updates in decreasing timestamp order, so the first update is the most recent.
func getMostRecentUpdateId(ctx context.Context, w *databricks.WorkspaceClient, pipelineID string) (string, error) {
	request := pipelines.ListUpdatesRequest{
		PipelineId: pipelineID,
	}

	response, err := w.Pipelines.ListUpdates(ctx, request)
	if err != nil {
		return "", err
	}

	updates := response.Updates
	if len(updates) == 0 {
		return "", errors.New("no updates")
	}

	return updates[0].UpdateId, nil
}

// parseAndFormatTimestamp parses a timestamp string and formats it to the pipeline events API format.
func parseAndFormatTimestamp(timestamp string) (string, error) {
	if timestamp == "" {
		return "", nil
	}

	t, err := time.Parse(time.RFC3339Nano, timestamp)
	if err != nil {
		return "", err
	}

	// The format's literal Z claims UTC, so convert first or the offset is dropped.
	return t.UTC().Format("2006-01-02T15:04:05.000Z"), nil
}

// parseTimeToUnixMillis parses a time string and returns the number of milliseconds since epoch in UTC.
func parseTimeToUnixMillis(timeStr string) (*int64, error) {
	if timeStr == "" {
		return nil, nil
	}

	t, err := time.Parse(time.RFC3339Nano, timeStr)
	if err != nil {
		return nil, exitcode.AsUsage(fmt.Errorf("invalid time format. Expected format: 2025-01-15T10:30:00Z (YYYY-MM-DDTHH:MM:SSZ), got: %s", timeStr))
	}
	unixMillis := t.UnixMilli()
	return &unixMillis, nil
}

// updatesBefore returns all updates with CreationTime <= ts
// Assumes updates are sorted in descending order, largest CreationTime first.
func updatesBefore(updates []pipelines.UpdateInfo, ts int64) []pipelines.UpdateInfo {
	// Binary search for index with CreationTime <= ts
	idx, _ := slices.BinarySearchFunc(updates, ts, func(u pipelines.UpdateInfo, target int64) int {
		if u.CreationTime <= target {
			return 1
		}
		return -1
	})

	return updates[idx:]
}

// updatesAfter returns all updates with CreationTime >= ts
// Assumes updates are sorted in descending order, largest CreationTime first.
func updatesAfter(updates []pipelines.UpdateInfo, ts int64) []pipelines.UpdateInfo {
	// Binary search for index with CreationTime < ts
	idx, _ := slices.BinarySearchFunc(updates, ts, func(u pipelines.UpdateInfo, target int64) int {
		if u.CreationTime < target {
			return 1
		}
		return -1
	})

	return updates[:idx]
}

// filterUpdates filters for updates within the startTime and endTime,
// assuming updates are in descending order, largest CreationTime first.
// Time is in milliseconds since epoch. If time is nil, it is ignored.
func filterUpdates(updates []pipelines.UpdateInfo, startTime, endTime *int64) ([]pipelines.UpdateInfo, error) {
	if len(updates) == 0 {
		return updates, nil
	}

	if (endTime == nil || updates[0].CreationTime <= *endTime) && (startTime == nil || updates[len(updates)-1].CreationTime >= *startTime) {
		return updates, nil
	}

	if startTime != nil && updates[0].CreationTime < *startTime {
		return nil, nil
	}

	if endTime != nil && updates[len(updates)-1].CreationTime > *endTime {
		return nil, nil
	}

	if startTime != nil {
		updates = updatesAfter(updates, *startTime)
	}

	if endTime != nil {
		updates = updatesBefore(updates, *endTime)
	}

	return updates, nil
}

// fetchPipelineUpdates fetches pipeline updates with optional filtering by time.
// Time is in milliseconds since epoch. If time is nil, it is ignored.
func fetchPipelineUpdates(ctx context.Context, w *databricks.WorkspaceClient, startTime, endTime *int64, pipelineId string) ([]pipelines.UpdateInfo, error) {
	var updates []pipelines.UpdateInfo
	var pageToken string

	for {
		request := pipelines.ListUpdatesRequest{
			PipelineId: pipelineId,
		}

		if pageToken != "" {
			request.PageToken = pageToken
		}

		response, err := w.Pipelines.ListUpdates(ctx, request)
		if err != nil {
			return nil, err
		}

		filteredUpdates, err := filterUpdates(response.Updates, startTime, endTime)
		if err != nil {
			return nil, err
		}
		updates = append(updates, filteredUpdates...)

		if response.NextPageToken == "" {
			break
		}
		pageToken = response.NextPageToken
	}

	return updates, nil
}

func isPipeline(ref resources.Reference) bool {
	switch ref.Resource.(type) {
	case *configresources.Pipeline:
		return true
	default:
		return false
	}
}

func suggestPipelineDeploy(ctx context.Context, cmd *cobra.Command) {
	deployCmd := cmd.Parent().CommandPath() + " deploy"
	diags := diag.Recommendationf(
		`This command runs the last deployed version of the code

If you've made local changes, run '%s' first to ensure they are included.`,
		deployCmd,
	)

	for _, el := range diags {
		logdiag.LogDiag(ctx, el)
	}
}
