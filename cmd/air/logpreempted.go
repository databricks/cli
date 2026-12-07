package aircmd

import (
	"context"
	"time"

	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/service/jobs"
)

type logAttemptKey struct {
	runID   int64
	taskKey string
	attempt int
}

// waitingRecheckInterval spaces out marker reads for an attempt still waiting to
// retry: each read pages every task of the run, and a polling follow would
// otherwise repeat it every second.
const waitingRecheckInterval = 30 * time.Second

type logPreemptionTracker struct {
	checker   *preemptionChecker
	checked   map[logAttemptKey]bool
	nextCheck map[logAttemptKey]time.Time
	now       func() time.Time
}

func newLogPreemptionTracker(w *databricks.WorkspaceClient) *logPreemptionTracker {
	return &logPreemptionTracker{
		checker:   newPreemptionChecker(w),
		checked:   make(map[logAttemptKey]bool),
		nextCheck: make(map[logAttemptKey]time.Time),
		now:       time.Now,
	}
}

func logTaskKey(task *jobs.RunTask) logAttemptKey {
	return logAttemptKey{runID: task.RunId, taskKey: task.TaskKey, attempt: task.AttemptNumber}
}

// A waiting attempt can gain its preemption marker after the first check.
func (p *logPreemptionTracker) inspect(ctx context.Context, run *jobs.Run) {
	type pendingAttempt struct {
		key     logAttemptKey
		waiting bool
	}
	var pending []pendingAttempt
	if len(run.Tasks) == 0 {
		key := logAttemptKey{runID: run.RunId}
		if _, checked := p.checked[key]; !checked && isTerminal(run) && internalErrorCode(run.Status) {
			pending = append(pending, pendingAttempt{key: key})
		}
	}
	for i := range run.Tasks {
		task := &run.Tasks[i]
		key := logTaskKey(task)
		if _, checked := p.checked[key]; checked || task.State == nil || !internalErrorCode(task.Status) {
			continue
		}
		waiting := task.State.LifeCycleState == jobs.RunLifeCycleStateWaitingForRetry
		if waiting && p.now().Before(p.nextCheck[key]) {
			continue
		}
		if waiting || isTerminalState(task.State) {
			pending = append(pending, pendingAttempt{key: key, waiting: waiting})
		}
	}
	if len(pending) > 0 {
		apiClient, err := p.checker.client()
		var runPreempted bool
		var tasks map[int64]bool
		if err == nil {
			runPreempted, tasks, _, err = fetchPreempted(ctx, apiClient, p.checker.w, run.RunId)
		}
		for _, candidate := range pending {
			preempted := tasks[candidate.key.runID]
			if len(run.Tasks) == 0 {
				preempted = runPreempted
			}
			if preempted || err != nil || !candidate.waiting {
				p.checked[candidate.key] = preempted
			} else {
				p.nextCheck[candidate.key] = p.now().Add(waitingRecheckInterval)
			}
		}
	}
	p.apply(run)
}

func (p *logPreemptionTracker) project(ctx context.Context, run *jobs.Run) logRunStatus {
	p.inspect(ctx, run)
	run = logStatusTaskRun(run)
	status := projectRunStatus(run)
	last := make(map[int]*jobs.RunTask)
	for i := range run.Tasks {
		last[run.Tasks[i].AttemptNumber] = &run.Tasks[i]
	}
	for attempt, task := range last {
		if task.State != nil && attempt == status.latestAttempt && task.State.LifeCycleState == jobs.RunLifeCycleStateWaitingForRetry && internalErrorCode(task.Status) {
			_, checked := p.checked[logTaskKey(task)]
			status.preemptionPending = !checked
		}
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
