package aircmd

import (
	"context"
	"fmt"
	"net/http"

	"github.com/databricks/cli/libs/auth"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/client"
	"github.com/databricks/databricks-sdk-go/service/jobs"
)

// resultStatePreempted is the status shown for an attempt that ended because
// its GPUs were reclaimed for a higher-priority workload. Jobs reports such an
// attempt as FAILED with code INTERNAL_ERROR and marks it only in
// termination_details.error_details.error_info, which the SDK does not model,
// so markPreempted reads that with a raw runs/get.
const resultStatePreempted jobs.RunResultState = "PREEMPTED"

const (
	runsGetPath          = "/api/2.2/jobs/runs/get"
	preemptedErrorReason = "TASK_PREEMPTED"
	jobsErrorDomain      = "jobs.databricks.com"
)

type rawErrorStatus struct {
	Status struct {
		TerminationDetails struct {
			ErrorDetails struct {
				ErrorInfo struct {
					Reason string `json:"reason"`
					Domain string `json:"domain"`
				} `json:"error_info"`
			} `json:"error_details"`
		} `json:"termination_details"`
	} `json:"status"`
}

func (s rawErrorStatus) preempted() bool {
	info := s.Status.TerminationDetails.ErrorDetails.ErrorInfo
	return info.Reason == preemptedErrorReason && info.Domain == jobsErrorDomain
}

type rawRunErrorStatus struct {
	rawErrorStatus
	Tasks []struct {
		RunId int64 `json:"run_id"`
		rawErrorStatus
	} `json:"tasks"`
	NextPageToken string `json:"next_page_token"`
}

// markPreempted sets the result state of run's preempted attempts, and of the
// run itself when it ended on them, to resultStatePreempted. Their lifecycle
// state stays INTERNAL_ERROR, so they still read as finished and retryable. It
// is best-effort: a run it can't check keeps the FAILED that Jobs reports.
func markPreempted(ctx context.Context, w *databricks.WorkspaceClient, run *jobs.Run) {
	if run == nil || !hasPreemptionCandidate(run) {
		return
	}
	runPreempted, preemptedTasks, err := fetchPreempted(ctx, w, run.RunId)
	if err != nil {
		log.Debugf(ctx, "air: failed to check run %d for preempted attempts: %v", run.RunId, err)
		return
	}
	for i := range run.Tasks {
		if preemptedTasks[run.Tasks[i].RunId] {
			setPreempted(run.Tasks[i].State)
		}
	}
	if runPreempted || endedOnPreemption(run) {
		setPreempted(run.State)
	}
}

// hasPreemptionCandidate reports whether run or any of its attempts ended with
// code INTERNAL_ERROR, the code Jobs reports for a preempted attempt, so runs
// that can't hold a preemption skip the extra request.
func hasPreemptionCandidate(run *jobs.Run) bool {
	if internalErrorCode(run.Status) {
		return true
	}
	for i := range run.Tasks {
		if internalErrorCode(run.Tasks[i].Status) {
			return true
		}
	}
	return false
}

func internalErrorCode(s *jobs.RunStatus) bool {
	return s != nil && s.TerminationDetails != nil && s.TerminationDetails.Code == jobs.TerminationCodeCodeInternalError
}

// fetchPreempted reads the error_info of runID and of its task runs, paging
// through tasks as the SDK's GetRun does.
func fetchPreempted(ctx context.Context, w *databricks.WorkspaceClient, runID int64) (bool, map[int64]bool, error) {
	apiClient, err := client.New(w.Config)
	if err != nil {
		return false, nil, fmt.Errorf("failed to create API client: %w", err)
	}
	var runPreempted bool
	tasks := map[int64]bool{}
	seenTokens := map[string]bool{}
	var pageToken string
	for {
		query := map[string]any{"run_id": runID}
		if pageToken != "" {
			query["page_token"] = pageToken
		}
		var resp rawRunErrorStatus
		if err := apiClient.Do(ctx, http.MethodGet, runsGetPath, auth.WorkspaceIDHeaders(w.Config), nil, query, &resp); err != nil {
			return false, nil, err
		}
		runPreempted = runPreempted || resp.preempted()
		for _, t := range resp.Tasks {
			if t.preempted() {
				tasks[t.RunId] = true
			}
		}
		if resp.NextPageToken == "" || seenTokens[resp.NextPageToken] {
			return runPreempted, tasks, nil
		}
		seenTokens[resp.NextPageToken] = true
		pageToken = resp.NextPageToken
	}
}

// endedOnPreemption reports whether a finished, failed run failed only because
// of preemption: every task whose latest attempt failed has that attempt
// preempted. markPreempted must have marked the attempts first.
func endedOnPreemption(run *jobs.Run) bool {
	if !isTerminal(run) || run.State.ResultState != jobs.RunResultStateFailed {
		return false
	}
	latest := map[string]*jobs.RunState{}
	for i := range run.Tasks {
		latest[run.Tasks[i].TaskKey] = run.Tasks[i].State
	}
	preempted := false
	for _, s := range latest {
		switch {
		case s == nil:
		case s.ResultState == resultStatePreempted:
			preempted = true
		case mayRetry(s):
			return false
		}
	}
	return preempted
}

func setPreempted(s *jobs.RunState) {
	if s != nil && s.ResultState == jobs.RunResultStateFailed {
		s.ResultState = resultStatePreempted
	}
}
