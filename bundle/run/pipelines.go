package run

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/bundle/run/output"
	"github.com/databricks/cli/bundle/run/progress"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/retry"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/service/pipelines"
	"github.com/spf13/cobra"
)

func filterEventsByUpdateId(events []pipelines.PipelineEvent, updateId string) []pipelines.PipelineEvent {
	var result []pipelines.PipelineEvent
	for i := range events {
		if events[i].Origin.UpdateId == updateId {
			result = append(result, events[i])
		}
	}
	return result
}

func logEvent(ctx context.Context, event pipelines.PipelineEvent) {
	var sb strings.Builder
	if event.Message != "" {
		fmt.Fprintf(&sb, " %s\n", event.Message)
	}
	if event.Error != nil && len(event.Error.Exceptions) > 0 {
		sb.WriteString("trace for most recent exception: \n")
		for _, exc := range event.Error.Exceptions {
			sb.WriteString(exc.Message)
			sb.WriteByte('\n')
		}
	}
	if sb.Len() > 0 {
		log.Errorf(ctx, "[%s] %s", event.EventType, sb.String())
	}
}

func logErrorEvent(ctx context.Context, w *databricks.WorkspaceClient, pipelineId, updateId string) error {
	// Note: For a 100 percent correct and complete solution we should use the
	// w.Pipelines.ListPipelineEventsAll method to find all relevant events. However the
	// probablity of the relevant last error event not being present in the most
	// recent 100 error events is very close to 0 and the first 100 error events
	// should give us a good picture of the error.
	//
	// Otherwise for long lived pipelines, there can be a lot of unnecessary
	// latency due to multiple pagination API calls needed underneath the hood for
	// ListPipelineEventsAll
	events, err := retry.With(ctx, retry.IsTransientRead, func(ctx context.Context) ([]pipelines.PipelineEvent, error) {
		return w.Pipelines.ListPipelineEventsAll(ctx, pipelines.ListPipelineEventsRequest{
			Filter:     `level='ERROR'`,
			MaxResults: 100,
			PipelineId: pipelineId,
		})
	})
	if err != nil {
		return err
	}
	updateEvents := filterEventsByUpdateId(events, updateId)
	// The events API returns most recent events first.
	for _, event := range slices.Backward(updateEvents) {
		logEvent(ctx, event)
	}
	return nil
}

type pipelineRunner struct {
	key

	bundle   *bundle.Bundle
	pipeline *resources.Pipeline
}

func (r *pipelineRunner) Name() string {
	if r.pipeline == nil {
		return ""
	}
	return r.pipeline.Name
}

func (r *pipelineRunner) Run(ctx context.Context, opts *Options) (output.RunOutput, error) {
	pipelineID := r.pipeline.ID

	// Include resource key in logger.
	ctx = log.NewContext(ctx, log.GetLogger(ctx).With("resource", r.Key()))
	w := r.bundle.WorkspaceClient(ctx)

	// The preset is defaulted to true by "mode: development" and honors an explicit opt-out.
	development := config.IsExplicitlyEnabled(r.bundle.Config.Presets.PipelinesDevelopment)

	req, err := opts.Pipeline.toPayload(r.pipeline, pipelineID, development)
	if err != nil {
		return nil, err
	}
	var hasQuotedTables bool
	for _, tables := range [][]string{req.RefreshSelection, req.FullRefreshSelection} {
		for _, table := range tables {
			hasQuotedTables = hasQuotedTables || strings.ContainsRune(table, '`')
		}
	}
	if hasQuotedTables {
		pipeline, err := w.Pipelines.GetByPipelineId(ctx, pipelineID)
		if err != nil {
			return nil, err
		}
		// Legacy mode takes raw names; default publishing mode parses SQL identifiers.
		// Unset modes follow the backend's schema-based legacy detection.
		if pipeline.EffectivePublishingMode == pipelines.PublishingModeLegacyPublishingMode ||
			(pipeline.EffectivePublishingMode == "" && pipeline.Spec.Schema == "") {
			req.RefreshSelection = unquoteRefreshTables(req.RefreshSelection)
			req.FullRefreshSelection = unquoteRefreshTables(req.FullRefreshSelection)
		}
	}

	res, err := w.Pipelines.StartUpdate(ctx, *req)
	if err != nil {
		return nil, err
	}

	updateID := res.UpdateId
	// An empty ID would point the update URL and the wait at the pipeline's update list.
	// The error says the request succeeded and how to find the update, since one may
	// be running.
	if updateID == "" {
		return nil, fmt.Errorf("the request to start the update succeeded, but its response has no update_id. Find the update with: databricks pipelines list-updates %s", pipelineID)
	}

	// Log the pipeline update URL as soon as it is available.
	cmdio.Log(ctx, progress.NewPipelineUpdateUrlEvent(w.Config.Host, updateID, pipelineID))

	if opts.NoWait {
		return &output.PipelineOutput{
			UpdateId: updateID,
		}, nil
	}

	_, err = WaitForPipelineUpdate(ctx, w, pipelineID, updateID)
	if err != nil {
		return nil, err
	}
	return &output.PipelineOutput{
		UpdateId: updateID,
	}, nil
}

// WaitForPipelineUpdate polls the update until it ends and logs its progress events.
// It returns the last state it read, or an empty state if polling the update fails, and an
// error if the update fails or is canceled, after logging the error events of a failed update.
func WaitForPipelineUpdate(ctx context.Context, w *databricks.WorkspaceClient, pipelineID, updateID string) (pipelines.UpdateInfoState, error) {
	// setup progress logger and tracker to query events
	updateTracker := progress.NewUpdateTracker(pipelineID, updateID, w)

	// Poll update for completion and post status.
	// Note: there is no "StartUpdateAndWait" wrapper for this API.
	var prevState *pipelines.UpdateInfoState
	for {
		events, err := updateTracker.Events(ctx)
		if err != nil {
			return "", err
		}
		for _, event := range events {
			cmdio.Log(ctx, &event)
			log.Info(ctx, event.String())
		}

		update, err := retry.With(ctx, retry.IsTransientRead, func(ctx context.Context) (*pipelines.GetUpdateResponse, error) {
			return w.Pipelines.GetUpdateByPipelineIdAndUpdateId(ctx, pipelineID, updateID)
		})
		if err != nil {
			return "", err
		}

		// Log only if the current state is different from the previous state.
		state := update.Update.State
		if prevState == nil || *prevState != state {
			log.Infof(ctx, "Update status: %s", state)
			prevState = &state
		}

		if state == pipelines.UpdateInfoStateCanceled {
			log.Infof(ctx, "Update was canceled!")
			return state, errors.New("update canceled")
		}
		if state == pipelines.UpdateInfoStateFailed {
			log.Infof(ctx, "Update has failed!")
			err := logErrorEvent(ctx, w, pipelineID, updateID)
			if err != nil {
				return state, err
			}
			return state, errors.New("update failed")
		}
		if state == pipelines.UpdateInfoStateCompleted {
			log.Infof(ctx, "Update has completed successfully!")
			return state, nil
		}

		select {
		case <-ctx.Done():
			return state, ctx.Err()
		case <-time.After(time.Second):
		}
	}
}

func (r *pipelineRunner) Cancel(ctx context.Context) error {
	w := r.bundle.WorkspaceClient(ctx)
	wait, err := w.Pipelines.Stop(ctx, pipelines.StopRequest{
		PipelineId: r.pipeline.ID,
	})
	if err != nil {
		return err
	}

	// Waits for the Idle state of the pipeline
	_, err = wait.GetWithTimeout(jobRunTimeout)
	return err
}

func (r *pipelineRunner) Restart(ctx context.Context, opts *Options) (output.RunOutput, error) {
	hasFiles := len(opts.Pipeline.RefreshByPath) > 0 || len(opts.Pipeline.FullRefreshByPath) > 0
	// Check before stopping the active update.
	if hasFiles {
		pipeline, err := r.bundle.WorkspaceClient(ctx).Pipelines.GetByPipelineId(ctx, r.pipeline.ID)
		if err != nil {
			return nil, err
		}
		if pipeline.Spec.Continuous { //nolint:staticcheck // Direct pipeline runs honor this setting.
			return nil, errors.New("file selectors with --restart require a triggered pipeline")
		}
	}

	sp := cmdio.NewSpinner(ctx)
	sp.Update("Canceling the active pipeline update")
	err := r.Cancel(ctx)
	sp.Close()
	if err != nil {
		return nil, err
	}

	return r.Run(ctx, opts)
}

func (r *pipelineRunner) ParseArgs(args []string, opts *Options) error {
	if len(args) == 0 {
		return nil
	}

	return fmt.Errorf("received %d unexpected positional arguments", len(args))
}

func (r *pipelineRunner) CompleteArgs(args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
	return nil, cobra.ShellCompDirectiveNoFileComp
}
