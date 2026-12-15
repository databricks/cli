package dms

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/retry"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/service/bundledeployments"
)

// bufferedOperations caps queued resource keys in authoritative mode. The writer can also
// hold a batch of up to maxBatchOperations updates and one carried update.
const bufferedOperations = 10

const historyDrainTimeoutPerOperation = 5 * time.Second

// maxBatchOperations and maxBatchBytes cap one BatchUpdateOperations request: the service takes
// 1-20 updates and asks callers to stay under 1 MiB in all.
const (
	maxBatchOperations = 20
	maxBatchBytes      = 1 << 20
)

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
	StagedOperationCount   int
	PeakPendingUpdateCount int
	// Updates still queued when the drain timed out, not counting those the writer already took
	// off the queue: the batch being sent and one carried over to the next batch.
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
	// 0, which is what staging leaves. Unguarded: only run accesses it, and batches are sent serially.
	//
	// Sequence ids guard against an earlier update overwriting a later one. Updates for a resource
	// are sent in order from a single goroutine, but a batch whose response was lost can still land
	// after the updates resent in its place and the writes behind them; only the sequence id stops it.
	sequenceIDs map[string]int64

	// failedKeys holds the resources one of whose writes failed. Such a write may still have
	// been applied, so the sequence id held for the resource may be stale, and an operation one
	// past it can be that earlier write rather than the current one. Unguarded, like sequenceIDs.
	failedKeys map[string]bool

	// gaveUp is set once a write ran out of attempts on transient errors. Later writes get one
	// attempt each, so a service outage fails the deploy instead of stalling it on every staged
	// resource. Unguarded, like sequenceIDs.
	gaveUp bool

	// readsFailed is set once a read-back of the batch being written failed. Later
	// read-backs of that batch, and of its updates resent one by one, get one attempt each.
	// Unguarded, like sequenceIDs.
	readsFailed bool

	// batchNotServed is set once BatchUpdateOperations came back as not served, so the rest of
	// the version's updates go out one per request without a batch that is known to fail.
	// Unguarded, like sequenceIDs.
	batchNotServed bool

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
func (b *OperationBuffer) RecordFailure(resourceKey, resourceID string, state json.RawMessage, cause error) {
	// The passed update is the fallback used only when no write recorded state yet; record
	// otherwise merges the failure onto the state the last write recorded (see below).
	b.record(resourceKey, NewFailureUpdate(resourceID, state, cause), true, cause)
}

// record queues update for resourceKey. keepExistingUpdateIfAny (a failure) merges onto the
// resource's last recorded state if one exists; otherwise (a state write) update is saved as
// that latest state.
func (b *OperationBuffer) record(resourceKey string, update OperationUpdate, keepExistingUpdateIfAny bool, cause error) {
	b.mu.Lock()
	if keepExistingUpdateIfAny {
		if latest, recorded := b.latestState[resourceKey]; recorded {
			update = latest.Merge(failureUpdate(cause))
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
}

// take claims the update waiting for resourceKey.
func (b *OperationBuffer) take(resourceKey string) (*bufferedUpdate, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()

	entry, ok := b.pending[resourceKey]
	delete(b.pending, resourceKey)
	return entry, ok
}

// queuedWrite is a resource key the writer took off the queue. entry is nil until collect takes
// the key's update from pending; until then a later write for the resource still merges into it.
type queuedWrite struct {
	key   string
	entry *bufferedUpdate
}

// batchEntry is a queued write with its request entry, built once at the sequence id its
// resource is at. size is the entry's encoded length, which the batch size cap counts.
type batchEntry struct {
	queuedWrite
	request bundledeployments.UpdateOperationRequest
	size    int
}

// batchRequestOverhead is the size of a request with no entries.
const batchRequestOverhead = len(`{"requests":[]}`)

// run sends the queued updates in batches, each holding what was already waiting when it was
// built. One batch is in flight at a time.
func (b *OperationBuffer) run(ctx context.Context) {
	defer close(b.done)
	defer b.cancel()

	// carried was taken off the queue but could not join the previous batch.
	var carried *queuedWrite
	for {
		if carried == nil {
			w, ok := b.next(ctx, true)
			if !ok {
				return
			}
			carried = &w
		}
		var batch []batchEntry
		batch, carried = b.collect(ctx, *carried)

		// Keep going after a failure, so one bad write does not drop everything behind it.
		if err := b.write(ctx, batch); err != nil {
			b.setErr(err)
		}
		// After setErr, so WaitErr sees the error of a write that ran out of attempts.
		b.settleRetry()
	}
}

// next takes the next queued key, leaving its update pending. With wait it blocks for one;
// without, it reports false when none is queued. It also reports false once the queue is closed
// and drained, and, for best-effort history, once ctx is done.
func (b *OperationBuffer) next(ctx context.Context, wait bool) (queuedWrite, bool) {
	var resourceKey string
	var ok bool
	switch {
	case !wait:
		select {
		case resourceKey, ok = <-b.queue:
		default:
			return queuedWrite{}, false
		}
	case b.bestEffort:
		select {
		case resourceKey, ok = <-b.queue:
		case <-ctx.Done():
			// Drain calls cancel on timeout. Parent cancellation can also stop history.
			b.setErr(ctx.Err())
			return queuedWrite{}, false
		}
	default:
		resourceKey, ok = <-b.queue
	}
	return queuedWrite{key: resourceKey}, ok
}

// collect builds a batch from first and the updates already queued behind it, up to what one
// request may carry. It returns the update that ended the batch early: one past the size cap, or
// a resource written again after the batch took it, whose write needs the sequence id this batch
// earns. The latter stays pending, so writes for it during this batch merge into one update.
func (b *OperationBuffer) collect(ctx context.Context, first queuedWrite) ([]batchEntry, *queuedWrite) {
	var batch []batchEntry
	size := batchRequestOverhead
	for w, ok := first, true; ok; w, ok = b.next(ctx, false) {
		if slices.ContainsFunc(batch, func(e batchEntry) bool { return e.key == w.key }) {
			return batch, &w
		}
		if w.entry == nil {
			if w.entry, ok = b.take(w.key); !ok {
				// Unreachable: a key is queued only when nothing was waiting for it. Guard so
				// a stray key could never write a zero-valued update.
				continue
			}
		}
		e, err := b.entry(w)
		switch {
		case err != nil:
			b.finish([]batchEntry{e}, err)
			b.setErr(fmt.Errorf("recording operation for %s: %w", w.key, err))
		case len(batch) > 0 && size+e.size+1 > maxBatchBytes:
			return batch, &w
		default:
			batch = append(batch, e)
			size += e.size + 1
		}
		if len(batch) == maxBatchOperations {
			return batch, nil
		}
	}
	return batch, nil
}

// entry builds w's request entry, at the sequence id its resource is at, and measures it.
func (b *OperationBuffer) entry(w queuedWrite) (batchEntry, error) {
	name := OperationName(b.deploymentID, b.versionNum, w.key)
	request := bundledeployments.UpdateOperationRequest{
		Name:       name,
		Operation:  w.entry.update.operation(name, b.sequenceIDs[w.key]),
		UpdateMask: w.entry.update.Fields.Mask(),
	}
	body, err := json.Marshal(request)
	return batchEntry{queuedWrite: w, request: request, size: len(body)}, err
}

// errBatchResponse is a batch response that does not hold one operation per update sent, in
// request order. The service may still have applied the batch.
var errBatchResponse = errors.New("the batch response does not match the updates sent")

// write records one batch and returns the error of updates that failed together. Updates resent
// one per request record their own errors, and write returns nil. A batch that
// fails with a transient error is retried. After a failure that may have been applied, one update
// is read back to tell whether the batch was. The service applies a batch all or none, so a batch
// it rejected is resent one update per request: one bad update then costs only its own resource.
func (b *OperationBuffer) write(ctx context.Context, batch []batchEntry) error {
	if len(batch) == 0 {
		return nil
	}
	// Renewed when the write starts, not when it succeeds, so a heartbeat only overlaps a write
	// that has been in flight for a full interval. Both update the version row.
	b.heartbeat.renew()
	b.readsFailed = false

	w := cmdctx.WorkspaceClient(ctx)
	if b.batchNotServed {
		b.writeEach(ctx, w, batch, nil)
		return nil
	}

	check, _ := b.retryChecks()
	// rest holds the updates not recorded yet. A read-back after a failed attempt empties it when
	// the service holds the batch; otherwise the retry or resend carries the whole batch.
	rest := batch
	_, err := retry.With(ctx, func(ctx context.Context, err error) bool {
		// A 501 is transient by status, but resending to an endpoint that is not served cannot help.
		return !isBatchNotServed(err) && check(ctx, err)
	}, func(context.Context) (struct{}, error) {
		err := b.send(ctx, w, rest)
		if err == nil {
			rest = nil
			return struct{}{}, nil
		}
		if isBatchNotServed(err) {
			return struct{}{}, err
		}
		// Before the read-back, which retries on its own: the apply must not change resources
		// until this write resolves.
		b.markRetrying()
		// Read back before the pause between attempts: an update that was applied needs no retry.
		if mayHaveApplied(ctx, err) || errors.Is(err, errBatchResponse) {
			rest = b.recoverApplied(ctx, w, rest)
			if len(rest) == 0 {
				return struct{}{}, nil
			}
		}
		return struct{}{}, err
	})
	switch {
	case err == nil:
		return nil
	case isBatchNotServed(err):
		b.batchNotServed = true
		log.Infof(ctx, "Deployment history does not serve batch updates here, recording each update on its own: %v", err)
		b.writeEach(ctx, w, rest, nil)
		return nil
	case len(rest) > 1 && isRejected(ctx, err):
		// Names no resources: most of them may record fine on their own.
		batchErr := fmt.Errorf("recording the batch: %w", err)
		log.Debugf(ctx, "Recording %s as one batch failed, recording each on its own: %v", batchKeys(rest), err)
		b.writeEach(ctx, w, rest, batchErr)
		return nil
	}
	// A resend can't help: the batch failed for a reason its updates share, or, for a single
	// update, it would carry the same update at the same sequence id.
	b.fail(ctx, rest, err)
	return recordingError(rest, err)
}

// writeEach sends each update in its own UpdateOperation request. Each failure is recorded as it
// happens, joined with batchErr, the batch's own failure if one led here: the apply reads the
// error before it changes the next resource, so it must not wait for the rest of the resend.
func (b *OperationBuffer) writeEach(ctx context.Context, w *databricks.WorkspaceClient, entries []batchEntry, batchErr error) {
	for _, e := range entries {
		if err := b.writeOne(ctx, w, e); err != nil {
			b.setErr(errors.Join(batchErr, err))
			// The error is final, so WaitErr need not wait for the rest of the resend.
			b.settleRetry()
		}
	}
}

// writeOne sends one update, at the sequence id its entry was built with.
func (b *OperationBuffer) writeOne(ctx context.Context, w *databricks.WorkspaceClient, e batchEntry) error {
	// Each update is a write the service counts as a heartbeat, as in write.
	b.heartbeat.renew()
	check, _ := b.retryChecks()
	result, err := retry.With(ctx, check, func(context.Context) (*bundledeployments.Operation, error) {
		operation, err := w.BundleDeployments.UpdateOperation(ctx, e.request)
		if err == nil {
			return operation, nil
		}
		// Before the read-back, which retries on its own: the apply must not change resources
		// until this write resolves.
		b.markRetrying()
		// Read back before the pause between attempts: an update that was applied needs no retry.
		if !b.failedKeys[e.key] && mayHaveApplied(ctx, err) {
			_, readCheck := b.retryChecks()
			recovered, readErr := recoverAppliedUpdate(ctx, w, readCheck, e.request.Name, e.request.Operation.SequenceId, e.entry.update)
			if readErr != nil {
				b.readsFailed = true
			}
			if recovered != nil {
				return recovered, nil
			}
		}
		return operation, err
	})
	if err != nil {
		entries := []batchEntry{e}
		b.fail(ctx, entries, err)
		return recordingError(entries, err)
	}
	b.succeed(e, result.SequenceId)
	return nil
}

// send posts entries as one BatchUpdateOperations request and records them if it succeeds.
func (b *OperationBuffer) send(ctx context.Context, w *databricks.WorkspaceClient, entries []batchEntry) error {
	request := bundledeployments.BatchUpdateOperationsRequest{
		Parent:   VersionName(b.deploymentID, b.versionNum),
		Requests: make([]bundledeployments.UpdateOperationRequest, len(entries)),
	}
	for i, e := range entries {
		request.Requests[i] = e.request
	}
	result, err := w.BundleDeployments.BatchUpdateOperations(ctx, request)
	if err != nil {
		return err
	}
	if len(result.Operations) != len(entries) {
		return fmt.Errorf("%w: %d operations for %d updates", errBatchResponse, len(result.Operations), len(entries))
	}
	// Results come back in request order; a reordered response would pair sequence ids with the
	// wrong resources.
	for i, e := range entries {
		if result.Operations[i].Name != e.request.Name {
			return fmt.Errorf("%w: operation %d is %s, sent %s", errBatchResponse, i, result.Operations[i].Name, e.request.Name)
		}
	}
	for i, e := range entries {
		b.succeed(e, result.Operations[i].SequenceId)
	}
	return nil
}

// recoverApplied reads back the first update of a failed batch whose key has no earlier failed
// write (see writeOne), and returns the updates still to send. The service applies a batch all or
// none, so that one read settles the batch: when the service holds the update, every update is
// recorded at one past the sequence id it was sent at.
func (b *OperationBuffer) recoverApplied(ctx context.Context, w *databricks.WorkspaceClient, entries []batchEntry) []batchEntry {
	i := slices.IndexFunc(entries, func(e batchEntry) bool { return !b.failedKeys[e.key] })
	if i < 0 {
		return entries
	}
	_, readCheck := b.retryChecks()
	e := entries[i]
	recovered, err := recoverAppliedUpdate(ctx, w, readCheck, e.request.Name, e.request.Operation.SequenceId, e.entry.update)
	if err != nil {
		b.readsFailed = true
	}
	if recovered == nil {
		return entries
	}
	for _, e := range entries {
		b.succeed(e, e.request.Operation.SequenceId+1)
	}
	return nil
}

// retryChecks returns the checks that decide whether a failed write, and a read-back after it, is
// tried again.
func (b *OperationBuffer) retryChecks() (check, readCheck func(context.Context, error) bool) {
	if b.gaveUp {
		// The service is down: a read-back that retries would stall each queued write as long.
		return neverRetry, neverRetry
	}
	if b.bestEffort {
		// The pause between attempts outlasts Drain's budget per operation, so a retry would
		// never be sent: Drain would cancel it and report its deadline instead of the API error.
		return neverRetry, neverRetry
	}
	if b.readsFailed {
		// Another read-back of this write already failed: each further one gets a
		// single attempt, so an outage of reads doesn't hold the apply once per update.
		return retry.IsTransient, neverRetry
	}
	return retry.IsTransient, retry.IsTransientRead
}

// succeed records e and keeps the sequence id it earned, which the resource's next write echoes.
func (b *OperationBuffer) succeed(e batchEntry, sequenceID int64) {
	b.finish([]batchEntry{e}, nil)
	b.sequenceIDs[e.key] = sequenceID
}

// fail records that entries could not be recorded.
func (b *OperationBuffer) fail(ctx context.Context, entries []batchEntry, err error) {
	for _, e := range entries {
		b.failedKeys[e.key] = true
	}
	if retry.IsTransient(ctx, err) {
		b.gaveUp = true
	}
	b.finish(entries, err)
}

// recordingError names the resources whose updates failed with err.
func recordingError(entries []batchEntry, err error) error {
	if len(entries) == 1 {
		return fmt.Errorf("recording operation for %s: %w", entries[0].key, err)
	}
	return fmt.Errorf("recording operations for %s: %w", batchKeys(entries), err)
}

// isBatchNotServed reports whether the service does not serve BatchUpdateOperations at all, as in
// a region it has not reached yet, unlike a rejection of this batch's updates.
func isBatchNotServed(err error) bool {
	apiErr, ok := errors.AsType[*apierr.APIError](err)
	return ok && (apiErr.ErrorCode == "ENDPOINT_NOT_FOUND" || apiErr.StatusCode == http.StatusNotImplemented)
}

// isRejected reports whether the service refused a batch without applying it, so its updates can
// be resent one by one: a 4xx other than one every update would share, so that a resend per update
// would only multiply it, such as credentials, permissions, or one the SDK already retried, as it
// does throttling and transient messages on any status.
func isRejected(ctx context.Context, err error) bool {
	apiErr, ok := errors.AsType[*apierr.APIError](err)
	return ok && apiErr.StatusCode >= 400 && apiErr.StatusCode < 500 &&
		apiErr.StatusCode != http.StatusUnauthorized && apiErr.StatusCode != http.StatusForbidden &&
		!apiErr.IsRetriable(ctx) && !retry.IsTransient(ctx, err)
}

// finish records the outcome of the upload for each update in batch.
func (b *OperationBuffer) finish(batch []batchEntry, err error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, e := range batch {
		if err != nil {
			b.stats.RecordingAttemptFailureCount++
			e.entry.state = recordingFailed
		} else {
			b.stats.RecordingAttemptSuccessCount++
			e.entry.state = recordingSucceeded
		}
	}
}

func batchKeys(batch []batchEntry) string {
	keys := make([]string, len(batch))
	for i, e := range batch {
		keys[i] = e.key
	}
	return strings.Join(keys, ", ")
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
// check allows: after an outdated rejection the caller's loop makes no further attempt. The error
// is the read's own, when the operation could not be looked up.
func recoverAppliedUpdate(ctx context.Context, w *databricks.WorkspaceClient, check func(context.Context, error) bool, name string, sequenceID int64, update OperationUpdate) (*bundledeployments.Operation, error) {
	operation, err := retry.With(ctx, check, func(ctx context.Context) (*bundledeployments.Operation, error) {
		return w.BundleDeployments.GetOperation(ctx, bundledeployments.GetOperationRequest{Name: name})
	})
	if err != nil {
		log.Debugf(ctx, "Could not look up %s after a failed update: %s", name, err)
		return nil, err
	}
	if operation.SequenceId != sequenceID+1 || (update.Fields.Has(FieldStatus) && operation.Status != update.Status) {
		return nil, nil
	}
	log.Debugf(ctx, "Update of %s failed, but the service holds it at sequence id %d; using it", name, operation.SequenceId)
	return operation, nil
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
	err := b.err
	b.mu.Unlock()
	// A recorded error is final: a later write being retried can't change what this returns.
	if err != nil {
		return err
	}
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
