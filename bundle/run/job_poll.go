package run

import (
	"context"
	"fmt"
	"time"

	"github.com/databricks/cli/libs/retry"
	"github.com/databricks/databricks-sdk-go/retries"
	"github.com/databricks/databricks-sdk-go/service/jobs"
	"github.com/databricks/databricks-sdk-go/useragent"
)

// pollRunTerminatedOrSkipped is the SDK's WaitGetRunJobTerminatedOrSkipped with its pauses on
// retry.Sleep, for a waiter's Poll field: the SDK's waiter sleeps on a timer that tests against
// the fake server can't skip.
func pollRunTerminatedOrSkipped(ctx context.Context, api jobs.JobsInterface, runID int64) func(time.Duration, func(*jobs.Run)) (*jobs.Run, error) {
	return func(timeout time.Duration, callback func(*jobs.Run)) (*jobs.Run, error) {
		ctx := useragent.InContext(ctx, "sdk-feature", "long-running")
		return retry.Poll(ctx, timeout, func() (*jobs.Run, *retries.Err) {
			run, err := api.GetRun(ctx, jobs.GetRunRequest{
				RunId: runID,
			})
			if err != nil {
				return nil, retries.Halt(err)
			}
			if callback != nil {
				callback(run)
			}
			status := run.State.LifeCycleState
			statusMessage := run.State.StateMessage
			switch status {
			case jobs.RunLifeCycleStateTerminated, jobs.RunLifeCycleStateSkipped:
				return run, nil
			case jobs.RunLifeCycleStateInternalError:
				err := fmt.Errorf("failed to reach %s or %s, got %s: %s",
					jobs.RunLifeCycleStateTerminated, jobs.RunLifeCycleStateSkipped, status, statusMessage)
				return nil, retries.Halt(err)
			default:
				return nil, retries.Continues(statusMessage)
			}
		})
	}
}
