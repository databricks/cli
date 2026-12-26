package aircmd

import (
	"context"
	"errors"
	"net/http"
	"sync"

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

type rawTaskErrorStatus struct {
	RunId int64 `json:"run_id"`
	rawErrorStatus
}

type rawRunErrorStatus struct {
	rawErrorStatus
	Tasks        []rawTaskErrorStatus `json:"tasks"`
	Iterations   []rawTaskErrorStatus `json:"iterations"`
	Environments []struct {
		EnvironmentKey string `json:"environment_key"`
		Spec           struct {
			EnvironmentVersion string `json:"environment_version"`
			BaseEnvironment    string `json:"base_environment"`
		} `json:"spec"`
	} `json:"environments"`
	NextPageToken string `json:"next_page_token"`
}

type preemptionChecker struct {
	w      *databricks.WorkspaceClient
	client func() (*client.DatabricksClient, error)
}

func newPreemptionChecker(w *databricks.WorkspaceClient) *preemptionChecker {
	return &preemptionChecker{
		w: w,
		client: sync.OnceValues(func() (*client.DatabricksClient, error) {
			return newBoundedAirClient(w)
		}),
	}
}

// markPreempted returns false if a needed check failed, so callers can avoid
// caching an unchecked status.
func (c *preemptionChecker) markPreempted(ctx context.Context, run *jobs.Run, allAttempts bool) (bool, *rawRunErrorStatus) {
	needed := hasPreemptionCandidate(run) || (allAttempts && anyAttemptInternalError(run))
	if !needed {
		return true, nil
	}
	apiClient, err := c.client()
	if err == nil {
		var runPreempted bool
		var preemptedTasks map[int64]bool
		var details *rawRunErrorStatus
		runPreempted, preemptedTasks, details, err = fetchPreempted(ctx, apiClient, c.w, run.RunId)
		if err == nil {
			for i := range run.Tasks {
				if preemptedTasks[run.Tasks[i].RunId] {
					setPreempted(run.Tasks[i].State)
				}
			}
			for i := range run.Iterations {
				if preemptedTasks[run.Iterations[i].RunId] {
					setPreempted(run.Iterations[i].State)
				}
			}
			if (len(run.Tasks) == 0 && runPreempted) || endedOnPreemption(run) {
				setPreempted(run.State)
			}
			return true, details
		}
	}
	log.Debugf(ctx, "air: failed to check run %d for preempted attempts: %v", run.RunId, err)
	return false, nil
}

func anyAttemptInternalError(run *jobs.Run) bool {
	for i := range run.Tasks {
		if internalErrorCode(run.Tasks[i].Status) {
			return true
		}
	}
	return false
}

func latestTaskAttempts(run *jobs.Run) map[string]*jobs.RunTask {
	latest := make(map[string]*jobs.RunTask)
	for i := range run.Tasks {
		task := &run.Tasks[i]
		if previous := latest[task.TaskKey]; previous == nil || task.AttemptNumber >= previous.AttemptNumber {
			latest[task.TaskKey] = task
		}
	}
	return latest
}

// Iterations can finish before their parent run; tasks use the latest attempt.
func hasPreemptionCandidate(run *jobs.Run) bool {
	if len(run.Iterations) > 0 {
		for _, it := range run.Iterations {
			if it.State != nil && isTerminalState(it.State) && internalErrorCode(it.Status) {
				return true
			}
		}
		return false
	}
	if !isTerminal(run) {
		return false
	}
	if len(run.Tasks) == 0 {
		return internalErrorCode(run.Status)
	}
	for _, task := range latestTaskAttempts(run) {
		if internalErrorCode(task.Status) {
			return true
		}
	}
	return false
}

func internalErrorCode(s *jobs.RunStatus) bool {
	return s != nil && s.TerminationDetails != nil && s.TerminationDetails.Code == jobs.TerminationCodeCodeInternalError
}

// fetchPreempted reads the error_info of runID and its task runs, paging
// through tasks and iterations as the SDK's GetRun does.
func fetchPreempted(ctx context.Context, apiClient *client.DatabricksClient, w *databricks.WorkspaceClient, runID int64) (bool, map[int64]bool, *rawRunErrorStatus, error) {
	var runPreempted bool
	var firstPage *rawRunErrorStatus
	tasks := map[int64]bool{}
	seenTokens := map[string]bool{}
	var pageToken string
	for {
		query := map[string]any{"run_id": runID}
		if pageToken != "" {
			query["page_token"] = pageToken
		}
		var resp rawRunErrorStatus
		if err := apiClient.Do(ctx, http.MethodGet, jobsRunsGetPath, auth.WorkspaceIDHeaders(w.Config), nil, query, &resp); err != nil {
			return false, nil, nil, err
		}
		if firstPage == nil {
			firstPage = &resp
		}
		runPreempted = runPreempted || resp.preempted()
		for _, t := range append(resp.Tasks, resp.Iterations...) {
			if t.preempted() {
				tasks[t.RunId] = true
			}
		}
		if resp.NextPageToken == "" {
			return runPreempted, tasks, firstPage, nil
		}
		if seenTokens[resp.NextPageToken] {
			return false, nil, nil, errors.New("runs/get returned a repeated page token")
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
	preempted := false
	for _, task := range latestTaskAttempts(run) {
		switch s := task.State; {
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
