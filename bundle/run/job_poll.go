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

// runPoller is a waiter's Poll that takes the context to pause on.
type runPoller func(ctx context.Context, timeout time.Duration, callback func(*jobs.Run)) (*jobs.Run, error)

// pollRunTerminatedOrSkipped is the SDK's WaitGetRunJobTerminatedOrSkipped with its pauses on
// retry.Sleep, for waitForRun on the fake clock: the SDK's waiter sleeps on a timer of its own.
func pollRunTerminatedOrSkipped(api jobs.JobsInterface, runID int64) runPoller {
	return func(ctx context.Context, timeout time.Duration, callback func(*jobs.Run)) (*jobs.Run, error) {
		ctx = useragent.InContext(ctx, "sdk-feature", "long-running")
		return retry.Poll(ctx, timeout, func(ctx context.Context) (*jobs.Run, *retries.Err) {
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
