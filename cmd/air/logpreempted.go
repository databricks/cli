package aircmd

import (
	"context"

	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/service/jobs"
)

type logAttemptKey struct {
	runID   int64
	taskKey string
	attempt int
}

type logPreemptionTracker struct {
	checker *preemptionChecker
	checked map[logAttemptKey]bool
}

func newLogPreemptionTracker(w *databricks.WorkspaceClient) *logPreemptionTracker {
	return &logPreemptionTracker{checker: newPreemptionChecker(w), checked: make(map[logAttemptKey]bool)}
}

func logTaskKey(task *jobs.RunTask) logAttemptKey {
	return logAttemptKey{runID: task.RunId, taskKey: task.TaskKey, attempt: task.AttemptNumber}
}

// inspect records each finished attempt once, including failed checks, across polls.
func (p *logPreemptionTracker) inspect(ctx context.Context, run *jobs.Run, req logRequest) {
	p.apply(run)
	if len(run.Tasks) == 0 {
		key := logAttemptKey{runID: run.RunId}
		if _, ok := p.checked[key]; ok || run.State == nil || run.State.ResultState != jobs.RunResultStateFailed || !internalErrorCode(run.Status) {
			return
		}
		ok, _ := p.checker.markPreempted(ctx, run, true)
		p.checked[key] = ok && run.State.ResultState == resultStatePreempted
		return
	}

	attempt := req.attempt
	if attempt < 0 {
		attempt = latestAttemptNumber(run)
		if req.retryTracker != nil && attempt > req.retryTracker.lastObservedAttempt {
			latest := &run.Tasks[len(run.Tasks)-1]
			if !isTerminal(run) || !internalErrorCode(latest.Status) {
				attempt = req.retryTracker.lastObservedAttempt
			}
		}
	}
	var selected *jobs.RunTask
	for i := len(run.Tasks) - 1; i >= 0; i-- {
		if run.Tasks[i].AttemptNumber == attempt {
			selected = &run.Tasks[i]
			break
		}
	}
	if selected == nil || selected.State == nil || !internalErrorCode(selected.Status) {
		return
	}
	key := logTaskKey(selected)
	if _, ok := p.checked[key]; ok {
		return
	}
	if selected.State.ResultState == "" && selected.State.LifeCycleState == jobs.RunLifeCycleStateWaitingForRetry {
		apiClient, err := p.checker.client()
		if err == nil {
			var tasks map[int64]bool
			_, tasks, _, err = fetchPreempted(ctx, apiClient, p.checker.w, run.RunId)
			p.checked[key] = err == nil && tasks[selected.RunId]
		} else {
			p.checked[key] = false
		}
		return
	}
	if selected.State.ResultState != jobs.RunResultStateFailed {
		return
	}
	ok, _ := p.checker.markPreempted(ctx, run, true)
	if !ok {
		p.checked[key] = false
		return
	}
	for i := range run.Tasks {
		task := &run.Tasks[i]
		if task.State != nil && internalErrorCode(task.Status) && (task.State.ResultState == jobs.RunResultStateFailed || task.State.ResultState == resultStatePreempted) {
			p.checked[logTaskKey(task)] = task.State.ResultState == resultStatePreempted
		}
	}
}

func (p *logPreemptionTracker) project(ctx context.Context, run *jobs.Run, req logRequest) logRunStatus {
	p.inspect(ctx, run, req)
	status := projectRunStatus(run)
	last := make(map[int]*jobs.RunTask)
	for i := range run.Tasks {
		last[run.Tasks[i].AttemptNumber] = &run.Tasks[i]
	}
	for attempt, task := range last {
		if !p.checked[logTaskKey(task)] || task.State == nil || task.State.ResultState != "" {
			continue
		}
		if status.attemptOutcomes == nil {
			status.attemptOutcomes = make(map[int]attemptOutcome)
		}
		message := task.State.StateMessage
		if task.Status != nil && task.Status.TerminationDetails != nil && task.Status.TerminationDetails.Message != "" {
			message = task.Status.TerminationDetails.Message
		}
		status.attemptOutcomes[attempt] = attemptOutcome{resultState: string(resultStatePreempted), message: message}
	}
	return status
}

func (p *logPreemptionTracker) apply(run *jobs.Run) {
	if len(run.Tasks) == 0 {
		if p.checked[logAttemptKey{runID: run.RunId}] {
			setPreempted(run.State)
		}
		return
	}
	for i := range run.Tasks {
		if p.checked[logTaskKey(&run.Tasks[i])] {
			setPreempted(run.Tasks[i].State)
		}
	}
	if endedOnPreemption(run) {
		setPreempted(run.State)
	}
}
