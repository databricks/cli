package dms

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/testserver"
	"github.com/databricks/databricks-sdk-go/service/bundledeployments"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// acceptance/bundle/dms covers deployment history end to end. Unit tests control queue timing
// and batch composition, which depend on scheduling during a deployment.

// queued builds a buffer whose queue nothing drains, so a test drives record and take itself.
func queued() *OperationBuffer {
	return queuedWithCapacity(bufferedOperations)
}

func queuedWithCapacity(capacity int) *OperationBuffer {
	return &OperationBuffer{
		queue:       make(chan string, capacity),
		pending:     make(map[string]*bufferedUpdate),
		latestState: make(map[string]OperationUpdate),
		operations:  make(map[string]*bufferedUpdate),
	}
}

func stateUpdate(t *testing.T, name string) OperationUpdate {
	t.Helper()
	update, err := NewStateUpdate("id-1", json.RawMessage(`{"state":{"name":"`+name+`"}}`), false)
	require.NoError(t, err)
	return update
}

func TestBufferCoalescesWhileAKeyIsPending(t *testing.T) {
	s := queued()

	// Two writes for one resource with nothing draining. They carry the resource's full
	// state, so only the newest needs to go: one slot in the queue, not two.
	s.record("resources.jobs.foo", stateUpdate(t, "v1"), false, nil)
	s.record("resources.jobs.foo", stateUpdate(t, "v2"), false, nil)

	assert.Len(t, s.queue, 1)
	entry, ok := s.take("resources.jobs.foo")
	require.True(t, ok)
	assert.JSONEq(t, `{"state":{"name":"v2"}}`, string(entry.update.State))
	first := entry

	// Taken means a request has it, and an in-flight request cannot be recalled, so the next
	// write gets its own slot rather than joining it.
	s.record("resources.jobs.foo", stateUpdate(t, "v3"), false, nil)
	assert.Len(t, s.queue, 2)
	entry, ok = s.take("resources.jobs.foo")
	require.True(t, ok)
	assert.JSONEq(t, `{"state":{"name":"v3"}}`, string(entry.update.State))
	assert.NotSame(t, first, entry)
	assert.JSONEq(t, `{"state":{"name":"v2"}}`, string(first.update.State))
}

func TestBatchTakesQueuedUpdatesUpToTheCap(t *testing.T) {
	s := queuedWithCapacity(maxBatchOperations + 5)
	for i := range maxBatchOperations + 5 {
		s.record(fmt.Sprintf("resources.jobs.job_%d", i), stateUpdate(t, "v1"), false, nil)
	}

	first, ok := s.next(t.Context(), false)
	require.True(t, ok)
	batch, carried := s.collect(t.Context(), first)

	assert.Len(t, batch, maxBatchOperations)
	assert.Nil(t, carried)
	assert.Equal(t, "resources.jobs.job_0", batch[0].key)
	assert.Len(t, s.queue, 5, "the rest wait for the next batch")
}

func TestBatchLeavesARepeatedResourceForTheNextBatch(t *testing.T) {
	// The second write must echo the sequence id the first one earns, so it cannot share its batch.
	s := queued()
	s.record("resources.jobs.foo", stateUpdate(t, "v1"), false, nil)
	first, ok := s.next(t.Context(), false)
	require.True(t, ok)
	s.record("resources.jobs.foo", stateUpdate(t, "v2"), false, nil)
	s.record("resources.jobs.bar", stateUpdate(t, "v1"), false, nil)

	batch, carried := s.collect(t.Context(), first)

	require.Len(t, batch, 1)
	require.NotNil(t, carried)
	assert.Equal(t, "resources.jobs.foo", carried.key)
	assert.JSONEq(t, `{"state":{"name":"v2"}}`, string(carried.entry.update.State))
	assert.Len(t, s.queue, 1, "bar waits behind it")
}

const (
	batchFoo = "resources.jobs.foo"
	batchBar = "resources.jobs.bar"
)

// statefulBuffer returns a buffer for dep-1 version 1, whose staged creates of batchFoo and
// batchBar live on a stateful DMS test server, and the deployment that server holds.
func statefulBuffer(t *testing.T) (context.Context, *OperationBuffer, *testserver.DmsDeployment) {
	server := testserver.New(t)
	workspace := testserver.NewFakeWorkspace(server.URL, "token")
	deployment := &testserver.DmsDeployment{
		Resources:  make(map[string]bundledeployments.Resource),
		Operations: make(map[string]*bundledeployments.Operation),
	}
	for _, key := range []string{batchFoo, batchBar} {
		name := OperationName("dep-1", 1, key)
		deployment.Operations[name] = &bundledeployments.Operation{
			Name:        name,
			ResourceKey: strings.TrimPrefix(key, StatePrefix),
			ActionType:  bundledeployments.OperationActionTypeOperationActionTypeCreate,
			Status:      StatusPending,
		}
	}
	workspace.DmsDeployments["dep-1"] = deployment
	server.Handle("POST", "/api/2.0/bundle/deployments/dep-1/versions/1/operations:batchUpdate", func(req testserver.Request) any {
		return workspace.BatchUpdateOperations(req, "dep-1", "1")
	})
	server.Handle("PATCH", "/api/2.0/bundle/deployments/dep-1/versions/1/operations/{resource_key}", func(req testserver.Request) any {
		return workspace.UpdateOperation(req, "dep-1", "1", req.Vars["resource_key"])
	})
	ctx := cmdctx.SetWorkspaceClient(t.Context(), enrollmentsClient(t, server))
	b := queued()
	b.deploymentID = "dep-1"
	b.versionNum = 1
	b.sequenceIDs = make(map[string]int64)
	b.heartbeat = startVersionHeartbeat(ctx, b.deploymentID, b.versionNum)
	t.Cleanup(b.heartbeat.Stop)
	return ctx, b, deployment
}

// queuedBatch records a write for each key and collects them into one batch.
func queuedBatch(t *testing.T, ctx context.Context, b *OperationBuffer, keys ...string) []batchEntry {
	for _, key := range keys {
		b.record(key, stateUpdate(t, "v1"), false, nil)
	}
	first, ok := b.next(ctx, false)
	require.True(t, ok)
	batch, carried := b.collect(ctx, first)
	require.Len(t, batch, len(keys))
	require.Nil(t, carried)
	return batch
}

func TestBatchTracksSequenceIDsPerResource(t *testing.T) {
	ctx, b, _ := statefulBuffer(t)

	for _, keys := range [][]string{{batchFoo}, {batchFoo, batchBar}, {batchBar, batchFoo}} {
		require.NoError(t, b.write(ctx, queuedBatch(t, ctx, b, keys...)))
	}
	assert.Equal(t, map[string]int64{batchFoo: 3, batchBar: 2}, b.sequenceIDs)
}

func TestRejectedBatchRecordsEachUpdateOnItsOwn(t *testing.T) {
	ctx, b, deployment := statefulBuffer(t)
	// foo's last write was applied but reported as failed, so the buffer still holds the
	// sequence id staging left and the service rejects any batch that carries foo.
	deployment.Operations[OperationName("dep-1", 1, batchFoo)].SequenceId = 1

	err := b.write(ctx, queuedBatch(t, ctx, b, batchFoo, batchBar))

	assert.ErrorContains(t, err, "recording operation for "+batchFoo)
	assert.NotContains(t, err.Error(), batchBar)
	assert.Equal(t, recordingFailed, b.operations[batchFoo].state)
	assert.Equal(t, recordingSucceeded, b.operations[batchBar].state)
	assert.Equal(t, int64(1), b.sequenceIDs[batchBar])
	assert.Contains(t, deployment.Resources, strings.TrimPrefix(batchBar, StatePrefix))
}

func TestBatchStaysUnderTheSizeCap(t *testing.T) {
	s := queuedWithCapacity(maxBatchOperations)
	state := json.RawMessage(`{"state":"` + strings.Repeat("x", maxStateSize-16) + `"}`)
	for i := range maxBatchOperations {
		s.RecordOperation(t.Context(), fmt.Sprintf("resources.jobs.job_%d", i), false, "id-1", state)
	}

	first, ok := s.next(t.Context(), false)
	require.True(t, ok)
	batch, carried := s.collect(t.Context(), first)

	request := bundledeployments.BatchUpdateOperationsRequest{}
	for _, e := range batch {
		request.Requests = append(request.Requests, e.request)
	}
	body, err := json.Marshal(request)
	require.NoError(t, err)
	assert.LessOrEqual(t, len(body), maxBatchBytes)
	assert.Less(t, len(batch), maxBatchOperations)
	assert.NotNil(t, carried, "the update past the cap starts the next batch")
}

func TestBufferFailsOnOversizedState(t *testing.T) {
	// The service will not take a state this large, so the resource cannot be recorded.
	// Failing here says so, where reporting nothing would leave DMS without the resource
	// and the next plan would create it again.
	s := queued()
	s.stats.StagedOperationCount = 1

	s.RecordOperation(t.Context(), "resources.jobs.foo", false, "id-1", json.RawMessage(strings.Repeat("x", maxStateSize+1)))

	assert.ErrorContains(t, s.Err(), "exceeds the 65536 byte limit")
	assert.Empty(t, s.queue)
	assert.Empty(t, s.pending)
	assert.Equal(t, 1, s.Stats().OperationRecordingFailureCount)
	assert.Zero(t, s.Stats().OperationRecordingPendingCount)
}

func TestDrainIsIdempotent(t *testing.T) {
	// An idle writer must finish when draining begins.
	b := StartOperationBuffer(t.Context(), "dep-1", 1, BufferOptions{})
	require.NoError(t, b.Drain(t.Context()))
	require.NoError(t, b.Drain(t.Context()))
}

func TestRecordFailureKeepsTheStateTheLastWriteRecorded(t *testing.T) {
	s := queued()

	// A write records the resource's post-apply state - a rename, so a new id and new state - and
	// the writer sends it (take), leaving nothing pending.
	s.RecordOperation(t.Context(), "resources.jobs.foo", false, "id-new", json.RawMessage(`{"state":{"name":"v2"}}`))
	_, ok := s.take("resources.jobs.foo")
	require.True(t, ok)
	require.Empty(t, s.pending)

	// The post-update wait then fails. The failure carries the pre-deploy state (old id, old
	// state), which it must not use: the write already recorded v2, which the service may hold.
	s.RecordFailure("resources.jobs.foo", "id-old", json.RawMessage(`{"state":{"name":"v1"}}`), errors.New("wait timed out"))

	entry, ok := s.take("resources.jobs.foo")
	require.True(t, ok)
	assert.JSONEq(t, `{"state":{"name":"v2"}}`, string(entry.update.State), "keeps the state the write recorded")
	assert.Equal(t, "id-new", entry.update.ResourceID, "keeps the id the write recorded, not the pre-deploy id")
	assert.Equal(t, bundledeployments.OperationStatusOperationStatusFailed, entry.update.Status)
	assert.Contains(t, entry.update.ErrorMessage, "wait timed out")
}

func TestRecordFailureUsesTheGivenStateWhenNoWriteRecorded(t *testing.T) {
	// No write recorded anything - the operation failed before it saved state, e.g. a create that
	// never landed - so the failure falls back to the state passed in, what the resource still has.
	s := queued()

	s.RecordFailure("resources.jobs.foo", "id-1", json.RawMessage(`{"state":{"name":"v1"}}`), errors.New("create failed"))

	entry, ok := s.take("resources.jobs.foo")
	require.True(t, ok)
	assert.JSONEq(t, `{"state":{"name":"v1"}}`, string(entry.update.State))
	assert.Equal(t, bundledeployments.OperationStatusOperationStatusFailed, entry.update.Status)
}

func TestHistoryQueueDoesNotBlockWhenWriterStops(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const operationCount = 1000
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		b := StartOperationBuffer(ctx, "dep-1", 1, BufferOptions{BestEffort: true, StagedOperationCount: operationCount})
		synctest.Wait()
		cancel()
		<-b.done
		assert.ErrorIs(t, b.Err(), context.Canceled)

		// Even with no consumer, every staged key fits. Repeated writes coalesce.
		for range 2 {
			for i := range operationCount {
				key := fmt.Sprintf("resources.jobs.job_%d", i)
				b.RecordOperation(ctx, key, false, "id-1", json.RawMessage(`{"state":{}}`))
			}
		}
		assert.Len(t, b.queue, operationCount)
		assert.Len(t, b.pending, operationCount)
	})
}

func TestHistoryDrainCancelsStalledWriter(t *testing.T) {
	// A stalled upload must time out and cancel its worker.
	// synctest runs this function with a fake clock. When the test blocks waiting
	// for Drain, it advances time to the next timer: the one-second drain deadline.
	// No real second passes, and time.Since(start) reports exactly one second.
	synctest.Test(t, func(t *testing.T) {
		// Track the writer's cancellation separately from Drain's deadline.
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		b := queued()
		b.bestEffort = true
		b.cancel = cancel
		b.drainTimeout = time.Second
		// No worker runs or closes done. Drain must eventually time out.
		b.done = make(chan struct{})
		b.stopQueue = sync.OnceFunc(func() { close(b.queue) })

		// Drain reports its timeout after exactly one fake second.
		start := time.Now()
		assert.ErrorIs(t, b.Drain(t.Context()), context.DeadlineExceeded)
		assert.Equal(t, time.Second, time.Since(start))
		// Drain must also call cancel(), stopping any upload the writer would be doing.
		assert.ErrorIs(t, ctx.Err(), context.Canceled)
	})
}

func TestBestEffortBufferKeepsRecordingAfterError(t *testing.T) {
	b := queued()
	b.bestEffort = true
	b.RecordOperation(t.Context(), "resources.jobs.foo", false, "id-1", json.RawMessage(strings.Repeat("x", maxStateSize+1)))
	b.RecordOperation(t.Context(), "resources.jobs.bar", false, "id-2", json.RawMessage(`{}`))
	b.RecordFailure("resources.jobs.bar", "id-2", nil, errors.New("apply failed"))
	assert.ErrorContains(t, b.Err(), "exceeds")
	assert.Len(t, b.queue, 1)
	assert.Contains(t, b.pending, "resources.jobs.bar")
}
