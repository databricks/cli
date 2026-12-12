package run

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"
	"uuid"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/bundle/run/output"
	"github.com/databricks/cli/bundle/run/progress"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/httptransport"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/retry"
	"github.com/databricks/cli/libs/textutil"
	"github.com/databricks/cli/libs/workspaceurls"
	"github.com/databricks/databricks-sdk-go/service/jobs"
	"github.com/spf13/cobra"
	"golang.org/x/sync/errgroup"
)

// Default timeout for waiting for a job run to complete.
var jobRunTimeout time.Duration = 24 * time.Hour

type jobRunner struct {
	key

	bundle *bundle.Bundle
	job    *resources.Job
}

func (r *jobRunner) Name() string {
	if r.job == nil {
		return ""
	}
	return r.job.Name
}

func isFailed(task jobs.RunTask) bool {
	return task.State.LifeCycleState == jobs.RunLifeCycleStateInternalError ||
		(task.State.LifeCycleState == jobs.RunLifeCycleStateTerminated &&
			task.State.ResultState == jobs.RunResultStateFailed)
}

func isSuccess(task jobs.RunTask) bool {
	return task.State.LifeCycleState == jobs.RunLifeCycleStateTerminated &&
		task.State.ResultState == jobs.RunResultStateSuccess
}

func (r *jobRunner) logFailedTasks(ctx context.Context, runId int64) {
	w := r.bundle.WorkspaceClient(ctx)
	run, err := w.Jobs.GetRun(ctx, jobs.GetRunRequest{
		RunId: runId,
	})
	if err != nil {
		log.Errorf(ctx, "failed to log job run. Error: %s", err)
		return
	}
	if run.State.ResultState == jobs.RunResultStateSuccess {
		return
	}
	for _, task := range run.Tasks {
		if isSuccess(task) {
			log.Infof(ctx, "task %s completed successfully", cmdio.Green(ctx, task.TaskKey))
		} else if isFailed(task) {
			taskInfo, err := w.Jobs.GetRunOutput(ctx, jobs.GetRunOutputRequest{
				RunId: task.RunId,
			})
			if err != nil {
				log.Errorf(ctx, "task %s failed. Unable to fetch error trace: %s", cmdio.Red(ctx, task.TaskKey), err)
				continue
			}
			// LogString would keep colors in the whole line. Here only the trace keeps
			// them (a notebook's trace is colored), and the task key and the error are
			// escaped strictly. The stderr writer removes the trace's colors when
			// stderr has no color.
			cmdio.LogRawString(ctx, progress.NewTaskErrorEvent(
				textutil.EscapeControlOneLine(task.TaskKey),
				textutil.EscapeControl(taskInfo.Error),
				textutil.EscapeControlKeepColors(taskInfo.ErrorTrace),
			).String())
			log.Errorf(ctx, "Task %s failed!\nError:\n%s\nTrace:\n%s",
				cmdio.Red(ctx, task.TaskKey), taskInfo.Error, taskInfo.ErrorTrace)
		} else {
			log.Infof(ctx, "task %s is in state %s",
				cmdio.Yellow(ctx, task.TaskKey), task.State.LifeCycleState)
		}
	}
}

// jobRunMonitor tracks state for a single job run and provides callbacks
// for monitoring progress.
type jobRunMonitor struct {
	ctx       context.Context
	prevState *jobs.RunState
}

// onProgress is the single callback that handles all state tracking and logging.
func (m *jobRunMonitor) onProgress(info *jobs.Run) {
	state := info.State
	if state == nil {
		return
	}

	// First time we see this run.
	if m.prevState == nil {
		runURL := workspaceurls.ModernizeJobRunPageURL(info.RunPageUrl)
		log.Infof(m.ctx, "Run available at %s", runURL)
		cmdio.Log(m.ctx, progress.NewJobRunUrlEvent(runURL))
	}

	// No state change: do not log.
	if m.prevState != nil &&
		m.prevState.LifeCycleState == state.LifeCycleState &&
		m.prevState.ResultState == state.ResultState {
		return
	}

	// Capture current state as previous state for next call.
	m.prevState = state

	// Log progress event both to the terminal (in place or append), and to the logger.
	event := &progress.JobProgressEvent{
		Timestamp: time.Now(),
		JobId:     info.JobId,
		RunId:     info.RunId,
		RunName:   info.RunName,
		State:     *info.State,
	}
	cmdio.Log(m.ctx, event)
	log.Info(m.ctx, event.String())
}

// runNowRequest builds the run-now request from the command line flags. It
// must be called once per run: convertPythonParams modifies opts.
func (r *jobRunner) runNowRequest(opts *Options) (*jobs.RunNow, error) {
	jobID, err := strconv.ParseInt(r.job.ID, 10, 64)
	if err != nil {
		return nil, fmt.Errorf("job ID is not an integer: %s", r.job.ID)
	}

	err = r.convertPythonParams(opts)
	if err != nil {
		return nil, err
	}

	return opts.Job.toPayload(r.job, jobID)
}

func (r *jobRunner) Run(ctx context.Context, opts *Options) (output.RunOutput, error) {
	req, err := r.runNowRequest(opts)
	if err != nil {
		return nil, err
	}
	return r.runNow(ctx, req, opts)
}

func (r *jobRunner) runNow(ctx context.Context, req *jobs.RunNow, opts *Options) (output.RunOutput, error) {
	// Include resource key in logger.
	ctx = log.NewContext(ctx, log.GetLogger(ctx).With("resource", r.Key()))

	w := r.bundle.WorkspaceClient(ctx)

	monitor := &jobRunMonitor{
		ctx: ctx,
	}

	// Repeat run-now with the same token when its response is lost: the backend answers a request
	// whose token it has seen with the run the first one started, so the repeat starts no second run.
	runNow := *req
	runNow.IdempotencyToken = uuid.New().String()
	waiter, err := httptransport.RepeatWithToken(ctx, func(ctx context.Context) (*jobs.WaitGetRunJobTerminatedOrSkipped[jobs.RunNowResponse], error) {
		return w.Jobs.RunNow(ctx, runNow)
	})
	if err != nil {
		return nil, fmt.Errorf("cannot start job: %w", err)
	}

	if opts.NoWait {
		// The run has started, so failing here would leave the user without its URL and a rerun
		// would start a second run.
		details, err := retry.With(ctx, retry.IsTransientRead, func(ctx context.Context) (*jobs.Run, error) {
			return w.Jobs.GetRun(ctx, jobs.GetRunRequest{
				RunId: waiter.RunId,
			})
		})
		if err != nil {
			return nil, err
		}
		cmdio.Log(ctx, progress.NewJobRunUrlEvent(workspaceurls.ModernizeJobRunPageURL(details.RunPageUrl)))
		return nil, nil
	}

	var poll runPoller
	if retry.OnFakeClock(ctx) {
		poll = pollRunTerminatedOrSkipped(w.Jobs, waiter.RunId)
	}
	run, err := waitForRun(ctx, waiter, poll, monitor.onProgress, jobRunTimeout)
	if err != nil {
		r.logFailedTasks(ctx, waiter.RunId)
	}
	if err != nil {
		return nil, err
	}
	if run.State.LifeCycleState == jobs.RunLifeCycleStateSkipped {
		log.Infof(ctx, "Run was skipped!")
		return nil, fmt.Errorf("run skipped: %s", run.State.StateMessage)
	}

	switch run.State.ResultState {
	// The run was canceled at user request.
	case jobs.RunResultStateCanceled:
		log.Infof(ctx, "Run was canceled!")
		return nil, fmt.Errorf("run canceled: %s", run.State.StateMessage)

	// The task completed with an error.
	case jobs.RunResultStateFailed:
		log.Infof(ctx, "Run has failed!")
		return nil, fmt.Errorf("run failed: %s", run.State.StateMessage)

	// The task completed successfully.
	case jobs.RunResultStateSuccess:
		log.Infof(ctx, "Run has completed successfully!")
		return output.GetJobOutput(ctx, r.bundle.WorkspaceClient(ctx), waiter.RunId)

	// The run was stopped after reaching the timeout.
	case jobs.RunResultStateTimedout:
		log.Infof(ctx, "Run has timed out!")
		return nil, fmt.Errorf("run timed out: %s", run.State.StateMessage)

	// TODO: handle other result states.
	default:
	}

	return nil, err
}

// waitForRun waits for the run to terminate or be skipped, calling onProgress (if set) on every
// poll. The SDK waiter gives up on the first failed GET jobs/runs/get, so a dropped connection
// (unexpected EOF, http2: client connection lost) would fail the command while the run goes on.
// Polling again only reads the run, so the wait is restarted on the errors IsTransientRead
// accepts; the SDK does not retry those itself. A run can take hours, so the retry budget counts
// consecutive failures: it starts over once a poll succeeds. Restarts share one deadline.
// A non-nil poll replaces the waiter's Poll.
func waitForRun[R any](ctx context.Context, waiter *jobs.WaitGetRunJobTerminatedOrSkipped[R], poll runPoller, onProgress func(*jobs.Run), timeout time.Duration) (*jobs.Run, error) {
	ctx, deadline := retry.StartDeadline(ctx, timeout)
	if poll == nil {
		poll = func(_ context.Context, left time.Duration, callback func(*jobs.Run)) (*jobs.Run, error) {
			return waiter.Poll(left, callback)
		}
	}
	failures := 0
	for {
		remaining := deadline.Remaining()
		if remaining <= 0 {
			// The SDK reads a timeout of 0 as its 20-minute default and a negative one as no timeout.
			return nil, fmt.Errorf("timed out after %s waiting for run %d", timeout, waiter.RunId)
		}
		polled := false
		run, err := poll(ctx, remaining, func(run *jobs.Run) {
			polled = true
			if onProgress != nil {
				onProgress(run)
			}
		})
		if err == nil || !retry.IsTransientRead(ctx, err) {
			return run, err
		}
		if polled {
			failures = 0
		}
		failures++
		if failures > retry.MaxRetries {
			return nil, err
		}
		if err := retry.Pause(ctx, err); err != nil {
			return nil, err
		}
	}
}

func (r *jobRunner) convertPythonParams(opts *Options) error {
	if r.bundle.Config.Experimental != nil && !config.IsExplicitlyEnabled(r.bundle.Config.Experimental.PythonWheelWrapper) {
		return nil
	}

	needConvert := false
	for _, task := range r.job.Tasks {
		if task.PythonWheelTask != nil {
			needConvert = true
			break
		}
	}

	if !needConvert {
		return nil
	}

	if len(opts.Job.pythonParams) == 0 {
		return nil
	}

	if opts.Job.notebookParams == nil {
		opts.Job.notebookParams = make(map[string]string)
	}

	if len(opts.Job.pythonParams) > 0 {
		if _, ok := opts.Job.notebookParams["__python_params"]; ok {
			return errors.New("can't use __python_params as notebook param, the name is reserved for internal use")
		}
		p, err := json.Marshal(opts.Job.pythonParams)
		if err != nil {
			return err
		}
		opts.Job.notebookParams["__python_params"] = string(p)
	}

	return nil
}

func (r *jobRunner) Cancel(ctx context.Context, opts CancelOptions) error {
	w := r.bundle.WorkspaceClient(ctx)
	jobID, err := strconv.ParseInt(r.job.ID, 10, 64)
	if err != nil {
		return fmt.Errorf("job ID is not an integer: %s", r.job.ID)
	}

	runs, err := w.Jobs.ListRunsAll(ctx, jobs.ListRunsRequest{
		ActiveOnly: true,
		JobId:      jobID,
	})
	if err != nil {
		return err
	}

	if len(runs) == 0 {
		return nil
	}

	errGroup, errCtx := errgroup.WithContext(ctx)
	for _, run := range runs {
		runId := run.RunId
		errGroup.Go(func() error {
			wait, err := w.Jobs.CancelRun(errCtx, jobs.CancelRun{
				RunId: runId,
			})
			if err != nil || opts.NoWait {
				return err
			}
			var poll runPoller
			if retry.OnFakeClock(errCtx) {
				poll = pollRunTerminatedOrSkipped(w.Jobs, runId)
			}
			// Waits for the Terminated or Skipped state
			_, err = waitForRun(errCtx, wait, poll, nil, opts.waitTimeout(jobRunTimeout))
			return err
		})
	}

	return errGroup.Wait()
}

func (r *jobRunner) Restart(ctx context.Context, opts *Options) (output.RunOutput, error) {
	// Reject invalid arguments before canceling anything, so a typo doesn't
	// leave the job with no run at all.
	req, err := r.runNowRequest(opts)
	if err != nil {
		return nil, err
	}

	// We don't need to cancel existing runs if the job is continuous and unpaused.
	// the /jobs/run-now API will automatically cancel any existing runs before starting a new one.
	//
	// /jobs/run-now will not cancel existing runs if the job is continuous and paused.
	// New job runs will be queued instead and will wait for existing runs to finish.
	// In this case, we need to cancel the existing runs before starting a new one.
	continuous := r.job.Continuous
	if continuous != nil && continuous.PauseStatus == jobs.PauseStatusUnpaused {
		return r.runNow(ctx, req, opts)
	}

	sp := cmdio.NewSpinner(ctx)
	sp.Update("Canceling all active job runs")
	err = r.Cancel(ctx, CancelOptions{})
	sp.Close()
	if err != nil {
		return nil, err
	}

	return r.runNow(ctx, req, opts)
}

func (r *jobRunner) ParseArgs(args []string, opts *Options) error {
	return r.posArgsHandler().ParseArgs(args, opts)
}

func (r *jobRunner) CompleteArgs(args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
	return r.posArgsHandler().CompleteArgs(args, toComplete)
}
