package jobs

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/sdkgo"
	"github.com/databricks/cli/libs/workspaceurls"
	"github.com/databricks/databricks-sdk-go/retries"
	"github.com/databricks/databricks-sdk-go/service/jobs"
	jobsv2 "github.com/databricks/sdk-go/jobs/v2"
	"github.com/spf13/cobra"
)

func listOverride(listCmd *cobra.Command, listReq *jobs.ListJobsRequest) {
	listCmd.Annotations["template"] = cmdio.Heredoc(`
	{{range .}}{{green "%d" .JobId}}	{{.Settings.Name}}
	{{end}}`)
}

func listModularOverride(listCmd *cobra.Command, req *jobsv2.ListJobsRequest) {
	listCmd.Annotations["template"] = cmdio.Heredoc(`
	{{range .}}{{green "%d" (value .JobId)}}	{{value .Settings.Name}}
	{{end}}`)

	// ListJobsIter pages through jobs, but only the classic SDK also pages
	// through each expanded job's settings.
	run := listCmd.RunE
	listCmd.RunE = func(cmd *cobra.Command, args []string) error {
		if req.ExpandTasks == nil || !*req.ExpandTasks {
			return run(cmd, args)
		}
		limit, err := cmd.Flags().GetInt("limit")
		if err != nil {
			return err
		}
		if limit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", limit)
		}
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		client, err := sdkgo.NewClient(ctx, w.Config, jobsv2.NewClient)
		if err != nil {
			return err
		}

		items := client.ListJobsIter(sdkgo.WithPaginationUserAgent(ctx), *req)
		expanded := func(yield func(*jobsv2.BaseJob, error) bool) {
			count := 0
			for job, err := range items {
				// RenderSeq looks ahead one item. Avoid fetching its settings.
				if limit > 0 && count == limit {
					return
				}
				if err == nil && job.HasMore != nil && *job.HasMore {
					err = expandJob(ctx, client, job)
				}
				if !yield(job, err) || err != nil {
					return
				}
				count++
			}
		}
		return cmdio.RenderSeq(cmdio.WithSortedKeys(ctx), expanded)
	}
}

// Like the classic Jobs.List, keep the list metadata but replace the four
// paged arrays with the complete ones from jobs/get, starting at page one.
func expandJob(ctx context.Context, client *jobsv2.Client, job *jobsv2.BaseJob) error {
	if job.JobId == nil || job.Settings == nil {
		return errors.New("cannot expand a job without job_id and settings")
	}
	req := jobsv2.GetJobRequest{JobId: job.JobId}
	var all jobsv2.JobSettings
	for {
		page, err := client.GetJob(ctx, req)
		if err != nil {
			return err
		}
		settings := page.Settings
		if settings == nil {
			return fmt.Errorf("cannot expand job %d without settings", *job.JobId)
		}
		all.Tasks = append(all.Tasks, settings.Tasks...)
		all.JobClusters = append(all.JobClusters, settings.JobClusters...)
		all.Parameters = append(all.Parameters, settings.Parameters...)
		all.Environments = append(all.Environments, settings.Environments...)
		req.PageToken = page.NextPageToken
		if req.PageToken == nil || *req.PageToken == "" {
			break
		}
	}
	job.Settings.Tasks = all.Tasks
	job.Settings.JobClusters = all.JobClusters
	job.Settings.Parameters = all.Parameters
	job.Settings.Environments = all.Environments
	job.HasMore = new(false)
	return nil
}

func listRunsOverride(listRunsCmd *cobra.Command, listRunsReq *jobs.ListRunsRequest) {
	listRunsCmd.Annotations["headerTemplate"] = cmdio.Heredoc(`
	{{header "Job ID"}}	{{header "Run ID"}}	{{header "Result State"}}	URL`)
	listRunsCmd.Annotations["template"] = cmdio.Heredoc(`
	{{range .}}{{green "%d" .JobId}}	{{cyan "%d" .RunId}}	{{if eq .State.ResultState "SUCCESS"}}{{"SUCCESS"|green}}{{else}}{{red "%s" .State.ResultState}}{{end}}	{{.RunPageUrl}}
	{{end}}`)
}

func submitOverride(submitCmd *cobra.Command, submitReq *jobs.SubmitRun) {
	logRunBeforeWait(submitCmd)
}

func runNowOverride(runNowCmd *cobra.Command, runNowReq *jobs.RunNow) {
	logRunBeforeWait(runNowCmd)
}

func init() {
	listOverrides = append(listOverrides, listOverride)
	listModularOverrides = append(listModularOverrides, listModularOverride)
	listRunsOverrides = append(listRunsOverrides, listRunsOverride)
	submitOverrides = append(submitOverrides, submitOverride)
	runNowOverrides = append(runNowOverrides, runNowOverride)
}

// logRunBeforeWait makes a command that waits for the run it starts log the run's ID and URL to
// stderr before the wait, and name the run if the wait fails. Its output on stdout is unchanged.
func logRunBeforeWait(cmd *cobra.Command) {
	originalRunE := cmd.RunE
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		noWait, err := cmd.Flags().GetBool("no-wait")
		if err != nil {
			return err
		}
		if noWait {
			return originalRunE(cmd, args)
		}
		w := cmdctx.WorkspaceClient(cmd.Context())
		w.Jobs = &runLogger{JobsInterface: w.Jobs}
		return originalRunE(cmd, args)
	}
}

// runLogger logs the runs that the generated commands start, before they wait for them.
type runLogger struct {
	jobs.JobsInterface
}

func (l *runLogger) Submit(ctx context.Context, req jobs.SubmitRun) (*jobs.WaitGetRunJobTerminatedOrSkipped[jobs.SubmitRunResponse], error) {
	wait, err := l.JobsInterface.Submit(ctx, req)
	if err == nil {
		logStartedRun(ctx, l.JobsInterface, wait)
	}
	return wait, err
}

func (l *runLogger) RunNow(ctx context.Context, req jobs.RunNow) (*jobs.WaitGetRunJobTerminatedOrSkipped[jobs.RunNowResponse], error) {
	wait, err := l.JobsInterface.RunNow(ctx, req)
	if err == nil {
		logStartedRun(ctx, l.JobsInterface, wait)
	}
	return wait, err
}

// runURLLookupTimeout bounds the read of the run's URL, so that retries of that read cannot hold
// back the run ID.
const runURLLookupTimeout = 5 * time.Second

// waitTimeoutDefault is what the SDK's poller waits when it is given a zero timeout.
const waitTimeoutDefault = 20 * time.Minute

// logStartedRun logs the run's ID and URL, and makes the wait's errors name the run. It runs
// before the generated command starts its spinner, so the line is not drawn over.
func logStartedRun[R any](ctx context.Context, api jobs.JobsInterface, wait *jobs.WaitGetRunJobTerminatedOrSkipped[R]) {
	runID := wait.RunId
	lookupCtx, cancel := context.WithTimeout(ctx, runURLLookupTimeout)
	run, err := api.GetRun(lookupCtx, jobs.GetRunRequest{RunId: runID})
	cancel()
	if err != nil || run.RunPageUrl == "" {
		log.Debugf(ctx, "cannot get the URL of run %d: %v", runID, err)
		cmdio.LogString(ctx, fmt.Sprintf("Run %d submitted", runID))
	} else {
		cmdio.LogString(ctx, fmt.Sprintf("Run %d submitted: %s", runID, workspaceurls.ModernizeJobRunPageURL(run.RunPageUrl)))
	}

	poll := wait.Poll
	wait.Poll = func(timeout time.Duration, callback func(*jobs.Run)) (*jobs.Run, error) {
		last := run
		res, err := poll(timeout, func(r *jobs.Run) {
			last = r
			if callback != nil {
				callback(r)
			}
		})
		if err != nil {
			return res, runWaitError(runID, last, timeout, err)
		}
		return res, nil
	}
}

// runWaitError names the run in an error of the wait for it. A timeout reports the run's last
// known state, since the run keeps going.
func runWaitError(runID int64, last *jobs.Run, timeout time.Duration, err error) error {
	if _, ok := errors.AsType[*retries.ErrTimedOut](err); !ok {
		return fmt.Errorf("run %d: %w", runID, err)
	}
	if timeout == 0 {
		timeout = waitTimeoutDefault
	}
	msg := fmt.Sprintf("stopped waiting for run %d after %s; the run was not canceled", runID, timeout)
	if last != nil && last.State != nil {
		msg += fmt.Sprintf(". Its last state was %s", last.State.LifeCycleState)
		if last.State.StateMessage != "" {
			msg += ": " + last.State.StateMessage
		}
	}
	msg += fmt.Sprintf(". Check its state with: databricks jobs get-run %d", runID)
	return errors.New(msg)
}
