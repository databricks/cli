package progress

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/databricks/cli/libs/pipelineevents"
	"github.com/databricks/cli/libs/retry"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/service/pipelines"
)

// The dlt backend computes events for pipeline runs which are accessible through
// the 2.0/pipelines/{pipeline_id}/events API
//
// There are 4 levels for these events: ("ERROR", "WARN", "INFO", "METRICS")
//
// Here's short introduction to a few important events we display on the console:
//
// 1. `update_progress`: A state transition occurred for the entire pipeline update
// 2. `flow_progress`: A state transition occurred for a single flow in the pipeine
type ProgressEvent pipelines.PipelineEvent

func (event *ProgressEvent) String() string {
	result := strings.Builder{}
	result.WriteString(event.Timestamp + " ")

	// Print event type with some padding to make output more pretty
	result.WriteString(fmt.Sprintf("%-15s", event.EventType) + " ")

	result.WriteString(event.Level.String() + " ")
	fmt.Fprintf(&result, `"%s"`, event.Message)

	// construct error string if level=`Error`
	if event.Level == pipelines.EventLevelError && event.Error != nil {
		for _, exception := range event.Error.Exceptions {
			result.WriteString("\n" + exception.Message)
		}
	}
	return result.String()
}

type UpdateTracker struct {
	UpdateId             string
	PipelineId           string
	LatestEventTimestamp string
	w                    *databricks.WorkspaceClient
}

func NewUpdateTracker(pipelineId, updateId string, w *databricks.WorkspaceClient) *UpdateTracker {
	return &UpdateTracker{
		w:                    w,
		PipelineId:           pipelineId,
		UpdateId:             updateId,
		LatestEventTimestamp: "",
	}
}

// Events returns the update's progress events whose timestamp is after the latest one
// that the previous call returned, oldest first, reading every page of them.
func (l *UpdateTracker) Events(ctx context.Context) ([]ProgressEvent, error) {
	// create filter to fetch only new events
	filter := fmt.Sprintf(`update_id = '%s'`, l.UpdateId)
	if l.LatestEventTimestamp != "" {
		filter = filter + fmt.Sprintf(" AND timestamp > '%s'", l.LatestEventTimestamp)
	}

	// The events API intermittently fails with a 500 ("An unexpected error happened."). Listing is a
	// read, so retry it instead of aborting the whole run.
	events, err := retry.With(ctx, retry.IsTransientRead, func(ctx context.Context) ([]pipelines.PipelineEvent, error) {
		return pipelineevents.List[pipelines.PipelineEvent](ctx, l.w.Config, pipelines.ListPipelineEventsRequest{
			PipelineId: l.PipelineId,
			MaxResults: 100,
			Filter:     filter,
		})
	})
	if err != nil {
		return nil, err
	}

	var result []ProgressEvent
	// Return events in chronological order.
	for _, event := range slices.Backward(events) {
		// filter to only include update_progress and flow_progress events
		if event.EventType == "flow_progress" || event.EventType == "update_progress" {
			result = append(result, ProgressEvent(event))
		}
	}

	// update latest event timestamp for next time
	if len(result) > 0 {
		l.LatestEventTimestamp = result[len(result)-1].Timestamp
	}

	return result, nil
}
