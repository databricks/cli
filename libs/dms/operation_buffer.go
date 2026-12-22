package dms

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/retry"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/service/bundledeployments"
)

// bufferedOperations caps how far ahead of the service a deploy may get; DMS is what the next
// plan reads.
const bufferedOperations = 10

const historyDrainTimeoutPerOperation = 5 * time.Second

// BestEffortRetryPause is the pause between attempts of a shadow history write, and of a
// deployment create outside authoritative history (createDeployment in bundle/phases). Two retries and
// their pauses fit in historyDrainTimeoutPerOperation when the attempts are quick, as they are
// when the service answers with an error.
const BestEffortRetryPause = time.Second

type recordingState uint8

const (
	recordingPending recordingState = iota
	recordingSucceeded
	recordingFailed
)

type bufferedUpdate struct {
	update OperationUpdate
	state  recordingState
}

// BufferOptions selects optional deployment history shadow recording behavior.
type BufferOptions struct {
	BestEffort bool
	// StagedOperationCount counts staged resource keys. All recorded keys must be staged.
	// File history uses it for queue capacity and the drain timeout.
	StagedOperationCount int
}

// OperationBufferStats describes one deployment version's history uploads.
type OperationBufferStats struct {
	StagedOperationCount         int
	PeakPendingUpdateCount       int
	QueuedUpdateCountAtTimeout   int
	RecordingAttemptFailureCount int
	// Successful history uploads. Intermediate and repeated updates count separately.
	RecordingAttemptSuccessCount int
	// Resource operations whose latest final history update uploaded successfully.
	OperationRecordingSuccessCount int
	// Resource operations whose latest final history update failed to build or upload.
	OperationRecordingFailureCount int
	// Staged resource operations whose latest final history update has not completed,
	// including queued, in-flight, and never-queued updates.
	OperationRecordingPendingCount int
}

// OperationBuffer records each state write with DMS for one deployment version, off the apply
// path: writes are queued and sent on one background goroutine. It exists only while a bundle
// records deployment history; callers hold a nil buffer otherwise and must not call it.
type OperationBuffer struct {
	deploymentID string
	versionNum   int

	// heartbeat keeps the version's update_time fresh until Stop, past Drain. Each write renews
	// it as it starts, since the service counts a write as a heartbeat.
	heartbeat *Heartbeat

	// The buffer. queue holds bundle state keys, and pending the newest update per key, so a
	// second write for a resource replaces the first.
	queue     chan string
	done      chan struct{}
	stopQueue func()

	// cancel stops in-flight history uploads when the drain deadline expires.
	cancel       context.CancelFunc
	bestEffort   bool
	drainTimeout time.Duration

	// sequenceIDs holds the token the last update for a resource returned. A missing key reads as
	// 0, which is what staging leaves. Unguarded: run is the only goroutine that writes, one update at a time.
	//
	// TODO: revisit and possibly deprecate. Sequence ids guard against an earlier update
	// overwriting a later one, which cannot happen here - updates for a resource are sent one at a
	// time from a single goroutine. UpdateOperation requires them today, so the client cannot
	// simply stop sending them.
	sequenceIDs map[string]int64

	// failedKeys holds the resources one of whose writes failed. Such a write may still have
	// been applied, so the sequence id held for the resource may be stale, and an operation one
	// past it can be that earlier write rather than the current one. Unguarded, like sequenceIDs.
	failedKeys map[string]bool

	// gaveUp is set once a write ran out of attempts on transient errors. Later writes get one
	// attempt each, so a service outage fails the deploy instead of stalling it on every staged
	// resource. Unguarded, like sequenceIDs.
	gaveUp bool

	// mu guards the fields below.
	mu sync.Mutex

	// pending holds the newest update per resource key, absent once the writer takes it.
	pending map[string]*bufferedUpdate
	stats   OperationBufferStats
	// Tracks the recording outcome of each resource's latest update.
	operations map[string]*bufferedUpdate

	// latestState is the newest state-bearing update per resource key, kept for the buffer's
	// whole life - unlike pending, which the writer removes on take. RecordFailure merges its
	// status and message onto this so a failure keeps the state the last write recorded (which
	// the service may already hold), not the pre-deploy state, which would overwrite it.
	latestState map[string]OperationUpdate

	// retrying is open while a write that failed has not resolved: it is between attempts, or
	// its error is not recorded yet. WaitErr waits on it.
	retrying chan struct{}

	err error
}

// StartOperationBuffer opens the buffer for the version the caller just created. The version
// must already exist: operations record under it, and nothing here creates it.
func StartOperationBuffer(ctx context.Context, deploymentID string, versionNum int, options BufferOptions) *OperationBuffer {
	// Started on ctx, not the writer's context below, so it keeps running after Drain.
	heartbeat := startVersionHeartbeat(ctx, deploymentID, versionNum)
	// History can stop independently without canceling the deployment.
	ctx, cancel := context.WithCancel(ctx)
	capacity := bufferedOperations
	if options.BestEffort {
		// Updates coalesce, so each staged key occupies at most one queue slot.
		// The worker frees that slot before the key can be queued again.
		// One slot per staged key therefore avoids deployment backpressure.
		capacity = options.StagedOperationCount
	}
	b := &OperationBuffer{
		deploymentID: deploymentID,
		versionNum:   versionNum,
		heartbeat:    heartbeat,
		queue:        make(chan string, capacity),
		done:         make(chan struct{}),
		cancel:       cancel,
		bestEffort:   options.BestEffort,
		drainTimeout: time.Duration(options.StagedOperationCount) * historyDrainTimeoutPerOperation,
		pending:      make(map[string]*bufferedUpdate),
		latestState:  make(map[string]OperationUpdate),
		sequenceIDs:  make(map[string]int64),
		failedKeys:   make(map[string]bool),
		stats:        OperationBufferStats{StagedOperationCount: options.StagedOperationCount},
		operations:   make(map[string]*bufferedUpdate, options.StagedOperationCount),
	}
	b.stopQueue = sync.OnceFunc(func() { close(b.queue) })
	go b.run(ctx)
	return b
}

// RecordOperation records a state write. state is the serialized envelope, nil for a delete.
// An earlier failure does not stop it: keep recording, best effort.
func (b *OperationBuffer) RecordOperation(ctx context.Context, resourceKey string, inProgress bool, resourceID string, state json.RawMessage) {
	update, err := NewStateUpdate(resourceID, state, inProgress)
	if err != nil {
		b.mu.Lock()
		b.stats.RecordingAttemptFailureCount++
		if !inProgress {
			b.operations[resourceKey] = &bufferedUpdate{state: recordingFailed}
		}
		b.mu.Unlock()
		b.setErr(fmt.Errorf("recording operation for %s: %w", resourceKey, err))
		return
	}

	b.record(resourceKey, update, false, nil)
}

// RecordFailure records that a resource did not apply, so the history says why. state is a
// fallback used only when no write recorded state yet; otherwise record keeps the last state.
// It reports whether the fallback is what gets recorded.
func (b *OperationBuffer) RecordFailure(resourceKey, resourceID string, state json.RawMessage, cause error) bool {
	// The passed update is the fallback used only when no write recorded state yet; record
	// otherwise merges the failure onto the state the last write recorded (see below).
	return b.record(resourceKey, NewFailureUpdate(resourceID, state, cause), true, cause)
}

// record queues update for resourceKey. keepExistingUpdateIfAny (a failure) merges onto the
// resource's last recorded state if one exists; otherwise (a state write) update is saved as
// that latest state. It reports whether update's own state is recorded.
func (b *OperationBuffer) record(resourceKey string, update OperationUpdate, keepExistingUpdateIfAny bool, cause error) bool {
	ownState := true
	b.mu.Lock()
	if keepExistingUpdateIfAny {
		if latest, recorded := b.latestState[resourceKey]; recorded {
			update = latest.Merge(failureUpdate(cause))
			ownState = false
		}
	} else {
		b.latestState[resourceKey] = update
	}
	waiting, queued := b.pending[resourceKey]
	if queued {
		update = waiting.update.Merge(update)
	}
	entry := &bufferedUpdate{update: update, state: recordingPending}
	b.pending[resourceKey] = entry
	b.operations[resourceKey] = entry
	b.stats.PeakPendingUpdateCount = max(b.stats.PeakPendingUpdateCount, len(b.pending))
	b.mu.Unlock()

	// when already queued: the writer reads the map when it gets to the key,
	// so it picks up what was just stored.
	//
	// Only when the resource is not already queued, enqueue it.
	if !queued {
		b.queue <- resourceKey
	}
	return ownState
}

// take claims the update waiting for resourceKey.
func (b *OperationBuffer) take(resourceKey string) (*bufferedUpdate, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()

	entry, ok := b.pending[resourceKey]
	delete(b.pending, resourceKey)
	return entry, ok
}

func (b *OperationBuffer) run(ctx context.Context) {
	defer close(b.done)
	defer b.cancel()

	for {
		var resourceKey string
		var ok bool
		if b.bestEffort {
			select {
			case resourceKey, ok = <-b.queue:
			case <-ctx.Done():
				// Drain calls cancel on timeout. Parent cancellation can also stop history.
				b.setErr(ctx.Err())
				return
			}
		} else {
			resourceKey, ok = <-b.queue
		}
		if !ok {
			return
		}
		entry, ok := b.take(resourceKey)
		if !ok {
			// Unreachable: a key is queued only when nothing was waiting for it. Guard so
			// a stray key could never write a zero-valued update.
			continue
		}

		// Keep going after a failure, so one bad write does not drop everything behind it.
		if err := b.write(ctx, resourceKey, entry); err != nil {
			b.setErr(fmt.Errorf("recording operation for %s: %w", resourceKey, err))
		}
		// After setErr, so WaitErr sees the error of a write that ran out of attempts.
		b.settleRetry()
	}
}

// write sends one update, at the sequence id the resource is at.
func (b *OperationBuffer) write(ctx context.Context, key string, entry *bufferedUpdate) error {
	// Renewed when the write starts, not when it succeeds, so a heartbeat only overlaps a write
	// that has been in flight for a full interval. Both update the version row.
	b.heartbeat.renew()

	w := cmdctx.WorkspaceClient(ctx)
	name := OperationName(b.deploymentID, b.versionNum, key)
	sequenceID := b.sequenceIDs[key]
	check, readCheck := retry.IsTransient, retry.IsTransientRead
	pause := retry.DefaultInterval
	if b.gaveUp {
		// The service is down: a read-back that retries would stall each queued write as long.
		check, readCheck = neverRetry, neverRetry
	}
	if b.bestEffort {
		// The default pause between attempts outlasts Drain's budget per operation, so a retry
		// would never be sent: Drain would cancel it and report its deadline instead of the API
		// error. A short pause leaves room for the retries inside that budget, and a single
		// read-back per attempt keeps them there.
		pause = BestEffortRetryPause
		readCheck = neverRetry
	}
	result, err := retry.WithPause(ctx, pause, check, func(context.Context) (*bundledeployments.Operation, error) {
		operation, err := w.BundleDeployments.UpdateOperation(ctx, bundledeployments.UpdateOperationRequest{
			Name:       name,
			Operation:  entry.update.operation(sequenceID),
			UpdateMask: entry.update.Fields.Mask(),
		})
		if err == nil {
			return operation, nil
		}
		// Before the read-back, which retries on its own: the apply must not change resources
		// until this write resolves.
		b.markRetrying()
		// Read back before the pause between attempts: an update that was applied needs no retry.
		if !b.failedKeys[key] && mayHaveApplied(ctx, err) {
			if recovered := recoverAppliedUpdate(ctx, w, readCheck, pause, name, sequenceID, entry.update); recovered != nil {
				return recovered, nil
			}
		}
		return operation, err
	})
	if err != nil {
		b.failedKeys[key] = true
		if retry.IsTransient(ctx, err) {
			b.gaveUp = true
		}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	state := recordingSucceeded
	if err != nil {
		b.stats.RecordingAttemptFailureCount++
		state = recordingFailed
	} else {
		b.stats.RecordingAttemptSuccessCount++
	}
	entry.state = state
	if err != nil {
		return err
	}

	// The next write for this resource echoes the sequence id this one earned.
	b.sequenceIDs[key] = result.SequenceId
	return nil
}

func neverRetry(context.Context, error) bool {
	return false
}

// mayHaveApplied reports whether a failed update may still have been applied: its response was
// lost (a transient error), or the SDK resent it without saying so after a reset connection and
// the resend was rejected as outdated (ABORTED). Other rejections such as 400, 403 and 404 mean
// the update was not applied.
func mayHaveApplied(ctx context.Context, err error) bool {
	return retry.IsTransientRead(ctx, err) || errors.Is(err, apierr.ErrAborted)
}

// recoverAppliedUpdate returns the operation if the failed update sent at sequenceID was applied
// anyway, or nil. The server can apply an update and lose the response; the retry then carries a
// sequence id the server already moved past and is rejected as outdated. This buffer is the only
// writer of the version's operations, so while no earlier write for the resource failed, an
// operation one past sequenceID with the status sent holds this update. The read retries while
// check allows: after an outdated rejection the caller's loop makes no further attempt.
func recoverAppliedUpdate(ctx context.Context, w *databricks.WorkspaceClient, check func(context.Context, error) bool, pause time.Duration, name string, sequenceID int64, update OperationUpdate) *bundledeployments.Operation {
	operation, err := retry.WithPause(ctx, pause, check, func(ctx context.Context) (*bundledeployments.Operation, error) {
		return w.BundleDeployments.GetOperation(ctx, bundledeployments.GetOperationRequest{Name: name})
	})
	if err != nil {
		log.Debugf(ctx, "Could not look up %s after a failed update: %s", name, err)
		return nil
	}
	if operation.SequenceId != sequenceID+1 || (update.Fields.Has(FieldStatus) && operation.Status != update.Status) {
		return nil
	}
	log.Debugf(ctx, "Update of %s failed, but the service holds it at sequence id %d; using it", name, operation.SequenceId)
	return operation
}

// Drain waits for buffered uploads before version completion.
//   - WritingDeploymentHistoryOnly: close the channel and wait for queued writes.
//   - WritingDeploymentHistoryShadow: wait up to five seconds per staged operation.
//
// Shadow history cancels outstanding uploads when the timeout or ctx expires.
// It returns the first recording error and is safe to call more than once.
func (b *OperationBuffer) Drain(ctx context.Context) error {
	b.stopQueue()
	if !b.bestEffort {
		// DMS is authoritative: wait for all queued writes and return any recording error.
		<-b.done
		return b.Err()
	}

	// File state is already saved. Budget five seconds per staged operation,
	// including operations already uploaded; caller cancellation can shorten the wait.
	ctx, cancel := context.WithTimeout(ctx, b.drainTimeout)
	defer cancel()
	select {
	case <-b.done:
		// Report the first upload error even if later uploads succeeded.
		return b.Err()
	case <-ctx.Done():
		// Deadline or cancellation: stop the upload so deployment can finish promptly.
		b.mu.Lock()
		defer b.mu.Unlock()
		b.stats.QueuedUpdateCountAtTimeout = len(b.queue)
		if b.err == nil {
			b.err = ctx.Err()
		}
		b.cancel()
		return b.err
	}
}

// Stop ends the heartbeat, the buffer's only background work left after Drain.
func (b *OperationBuffer) Stop() {
	b.heartbeat.Stop()
}

// Stats returns a snapshot of the history measurements.
func (b *OperationBuffer) Stats() OperationBufferStats {
	b.mu.Lock()
	defer b.mu.Unlock()
	stats := b.stats
	for _, entry := range b.operations {
		// A recreation's delete update is not the operation's final result.
		if entry.update.Status == StatusPending {
			continue
		}
		switch entry.state {
		case recordingPending:
			continue
		case recordingSucceeded:
			stats.OperationRecordingSuccessCount++
		case recordingFailed:
			stats.OperationRecordingFailureCount++
		}
	}
	stats.OperationRecordingPendingCount = stats.StagedOperationCount - stats.OperationRecordingSuccessCount - stats.OperationRecordingFailureCount
	return stats
}

// setErr keeps the first recording error for Drain to report.
func (b *OperationBuffer) setErr(err error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if b.err == nil {
		b.err = err
	}
}

// markRetrying records that a write failed and has not resolved yet.
func (b *OperationBuffer) markRetrying() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.retrying == nil {
		b.retrying = make(chan struct{})
	}
}

// settleRetry releases WaitErr once the failed write succeeded on a retry or its error is recorded.
func (b *OperationBuffer) settleRetry() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.retrying != nil {
		close(b.retrying)
		b.retrying = nil
	}
}

// WaitErr is Err, but first waits for a failed write that is being retried to resolve. A caller
// about to change a resource uses it: if the retries run out, a change made meanwhile would be
// recorded nowhere.
func (b *OperationBuffer) WaitErr() error {
	b.mu.Lock()
	retrying := b.retrying
	b.mu.Unlock()
	if retrying != nil {
		<-retrying
	}
	return b.Err()
}

// Err returns the first recording error, or nil.
func (b *OperationBuffer) Err() error {
	b.mu.Lock()
	defer b.mu.Unlock()

	return b.err
}
