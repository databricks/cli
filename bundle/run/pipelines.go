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

	// Log the pipeline update URL as soon as it is available.
	cmdio.Log(ctx, progress.NewPipelineUpdateUrlEvent(w.Config.Host, updateID, pipelineID))

	if opts.NoWait {
		return &output.PipelineOutput{
			UpdateId: updateID,
		}, nil
	}

	_, err = WaitForPipelineUpdate(ctx, w, pipelineID, updateID, WaitOptions{})
	if err != nil {
		return nil, err
	}
	return &output.PipelineOutput{
		UpdateId: updateID,
	}, nil
}

// ErrUpdateFailed and ErrUpdateCanceled are returned by [WaitForPipelineUpdate] when the update
// ends in that state.
var (
	ErrUpdateFailed   = errors.New("update failed")
	ErrUpdateCanceled = errors.New("update canceled")
)

// WaitOptions changes how [WaitForPipelineUpdate] handles errors.
type WaitOptions struct {
	// KeepWaitingOnEventsError makes a failed read of the progress or error events a warning, so
	// that the wait still ends with the state of the update. After a failed read of the progress
	// events, the wait polls only the update's state.
	KeepWaitingOnEventsError bool
}

// WaitForPipelineUpdate polls the update until it ends and logs its progress events.
// It returns the last state it read, or an empty state if polling the update fails, and an
// error if the update fails or is canceled, after logging the error events of a failed update.
func WaitForPipelineUpdate(ctx context.Context, w *databricks.WorkspaceClient, pipelineID, updateID string, opts WaitOptions) (pipelines.UpdateInfoState, error) {
	// setup progress logger and tracker to query events
	updateTracker := progress.NewUpdateTracker(pipelineID, updateID, w)

	// Poll update for completion and post status.
	// Note: there is no "StartUpdateAndWait" wrapper for this API.
	var prevState *pipelines.UpdateInfoState
	readEvents := true
	for {
		if readEvents {
			events, err := updateTracker.Events(ctx)
			if err != nil {
				if !opts.KeepWaitingOnEventsError || ctx.Err() != nil {
					return "", err
				}
				// The read already retried a transient error, so later reads would mostly add
				// retry pauses to each poll.
				log.Warnf(ctx, "Could not read the progress events of update %s, waiting for it to end without them: %s", updateID, err)
				readEvents = false
			}
			for _, event := range events {
				cmdio.Log(ctx, &event)
				log.Info(ctx, event.String())
			}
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
			return state, ErrUpdateCanceled
		}
		if state == pipelines.UpdateInfoStateFailed {
			log.Infof(ctx, "Update has failed!")
			err := logErrorEvent(ctx, w, pipelineID, updateID)
			if err != nil {
				if !opts.KeepWaitingOnEventsError || ctx.Err() != nil {
					return state, err
				}
				log.Warnf(ctx, "Could not read the error events of update %s: %s", updateID, err)
			}
			return state, ErrUpdateFailed
		}
		if state == pipelines.UpdateInfoStateCompleted {
			log.Infof(ctx, "Update has completed successfully!")
			return state, nil
		}

		if err := retry.Sleep(ctx, time.Second); err != nil {
			return state, err
		}
	}
}

func (r *pipelineRunner) Cancel(ctx context.Context, opts CancelOptions) error {
	w := r.bundle.WorkspaceClient(ctx)
	wait, err := w.Pipelines.Stop(ctx, pipelines.StopRequest{
		PipelineId: r.pipeline.ID,
	})
	if err != nil {
		return err
	}
	if opts.NoWait {
		return nil
	}

	// Waits for the Idle state of the pipeline
	_, err = wait.GetWithTimeout(opts.waitTimeout(jobRunTimeout))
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
	err := r.Cancel(ctx, CancelOptions{})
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
