package dms

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/retry"
	"github.com/databricks/cli/libs/testserver"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/service/bundledeployments"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// What the service ends up holding - the version a deploy claims, the operations it stages, the
// completion it reports - is asserted end to end by acceptance/bundle/dms. What is left here is
// what a deploy cannot reach: the queue's coalescing and the size limit. No test here goes
// through the API except a failed write's read-back and retry, whose edge cases a deploy cannot
// reach - the queue is driven directly, so nothing waits on a request.

// queued builds a buffer whose queue nothing drains, so a test drives record and take itself.
func queued() *OperationBuffer {
	return &OperationBuffer{
		queue:       make(chan string, bufferedOperations),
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

// A write rejected as outdated is taken as applied when the operation is one past the sequence
// id it sent, unless an earlier write for the resource failed: that write may have been applied
// after all, and the operation would then hold it instead of this one.
func TestWriteRecoversAnAppliedUpdateUnlessAnEarlierWriteFailed(t *testing.T) {
	for _, tc := range []struct {
		name          string
		earlierFailed bool
		wantErr       bool
	}{
		{
			name: "no earlier failure",
		},
		{
			name:          "earlier write failed",
			earlierFailed: true,
			wantErr:       true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := testserver.New(t)
			path := "/api/2.0/bundle/deployments/1/versions/2/operations/jobs.foo"
			server.Handle("PATCH", path, func(testserver.Request) any {
				return testserver.Response{
					StatusCode: http.StatusConflict,
					Headers:    map[string][]string{"Content-Type": {"application/json"}},
					Body:       map[string]string{"error_code": "ABORTED", "message": "sequence_id is outdated"},
				}
			})
			server.Handle("GET", path, func(testserver.Request) any {
				return bundledeployments.Operation{
					SequenceId: 1,
					Status:     bundledeployments.OperationStatusOperationStatusSucceeded,
				}
			})
			w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "token"})
			require.NoError(t, err)
			ctx := cmdctx.SetWorkspaceClient(t.Context(), w)

			b := queued()
			b.deploymentID = "1"
			b.versionNum = 2
			b.heartbeat = startHeartbeat(ctx, func(context.Context) error { return nil })
			defer b.heartbeat.Stop()
			b.sequenceIDs = map[string]int64{}
			b.failedKeys = map[string]bool{"resources.jobs.foo": tc.earlierFailed}

			err = b.write(ctx, "resources.jobs.foo", &bufferedUpdate{update: stateUpdate(t, "foo")})
			if tc.wantErr {
				assert.ErrorIs(t, err, apierr.ErrAborted)
			} else {
				require.NoError(t, err)
				assert.Equal(t, int64(1), b.sequenceIDs["resources.jobs.foo"])
			}
		})
	}
}

func apiErrorResponse(status int, code, message string) testserver.Response {
	return testserver.Response{
		StatusCode: status,
		Headers:    map[string][]string{"Content-Type": {"application/json"}},
		Body:       map[string]string{"error_code": code, "message": message},
	}
}

// writerFor builds a buffer whose writes for resources.jobs.foo go to server, and the context
// they run in.
func writerFor(t *testing.T, server *testserver.Server) (context.Context, *OperationBuffer) {
	w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "token"})
	require.NoError(t, err)
	ctx := cmdctx.SetWorkspaceClient(t.Context(), w)

	b := queued()
	b.deploymentID = "1"
	b.versionNum = 2
	b.heartbeat = startHeartbeat(ctx, func(context.Context) error { return nil })
	t.Cleanup(b.heartbeat.Stop)
	b.sequenceIDs = map[string]int64{}
	b.failedKeys = map[string]bool{}
	return ctx, b
}

const fooOperationPath = "/api/2.0/bundle/deployments/1/versions/2/operations/jobs.foo"

// The read-back runs only after an error that may hide an applied update, and retries a transient
// failure: after an outdated rejection, no further write attempt would read again.
func TestWriteReadsBackOnlyAfterAnErrorThatMayHideAnAppliedUpdate(t *testing.T) {
	for _, tc := range []struct {
		name         string
		patch        testserver.Response
		getFailsOnce bool
		wantGets     int
		wantErr      bool
	}{
		{
			name:         "outdated, read back after a 5xx",
			patch:        apiErrorResponse(http.StatusConflict, "ABORTED", "sequence_id is outdated"),
			getFailsOnce: true,
			wantGets:     2,
		},
		{
			name:     "transient",
			patch:    apiErrorResponse(http.StatusInternalServerError, "INTERNAL_ERROR", "boom"),
			wantGets: 1,
		},
		{
			name:    "invalid",
			patch:   apiErrorResponse(http.StatusBadRequest, "INVALID_PARAMETER_VALUE", "bad"),
			wantErr: true,
		},
		{
			name:    "not found",
			patch:   apiErrorResponse(http.StatusNotFound, "NOT_FOUND", "no such operation"),
			wantErr: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := testserver.New(t)
			server.Handle("PATCH", fooOperationPath, func(testserver.Request) any {
				return tc.patch
			})
			gets := 0
			server.Handle("GET", fooOperationPath, func(testserver.Request) any {
				gets++
				if tc.getFailsOnce && gets == 1 {
					return apiErrorResponse(http.StatusInternalServerError, "INTERNAL_ERROR", "boom")
				}
				return bundledeployments.Operation{
					SequenceId: 1,
					Status:     bundledeployments.OperationStatusOperationStatusSucceeded,
				}
			})
			ctx, b := writerFor(t, server)
			ctx = env.Set(ctx, retry.IntervalMsVariable, "0")

			err := b.write(ctx, "resources.jobs.foo", &bufferedUpdate{update: stateUpdate(t, "foo")})
			assert.Equal(t, tc.wantGets, gets)
			if tc.wantErr {
				assert.Error(t, err)
			} else {
				require.NoError(t, err)
				assert.Equal(t, int64(1), b.sequenceIDs["resources.jobs.foo"])
			}
		})
	}
}

// Once a write ran out of attempts on a transient error, later writes make one attempt, and
// their read-back makes one too, so an outage does not stall each queued write.
func TestWriteAfterGivingUpMakesOneAttemptAndOneReadBack(t *testing.T) {
	server := testserver.New(t)
	patches := 0
	server.Handle("PATCH", fooOperationPath, func(testserver.Request) any {
		patches++
		return apiErrorResponse(http.StatusInternalServerError, "INTERNAL_ERROR", "boom")
	})
	gets := 0
	server.Handle("GET", fooOperationPath, func(testserver.Request) any {
		gets++
		return apiErrorResponse(http.StatusInternalServerError, "INTERNAL_ERROR", "boom")
	})
	ctx, b := writerFor(t, server)
	ctx = env.Set(ctx, retry.IntervalMsVariable, "0")
	b.gaveUp = true

	err := b.write(ctx, "resources.jobs.foo", &bufferedUpdate{update: stateUpdate(t, "foo")})
	assert.Error(t, err)
	assert.Equal(t, 1, patches)
	assert.Equal(t, 1, gets)
}

// In best-effort mode a failed write is retried with a short pause, so that the retries fit in
// Drain's budget per operation.
func TestBestEffortWriteRetriesWithAShortPause(t *testing.T) {
	server := testserver.New(t)
	patches := 0
	server.Handle("PATCH", fooOperationPath, func(testserver.Request) any {
		patches++
		if patches == 1 {
			return apiErrorResponse(http.StatusInternalServerError, "INTERNAL_ERROR", "boom")
		}
		return bundledeployments.Operation{Status: StatusPending, SequenceId: 1}
	})
	server.Handle("GET", fooOperationPath, func(testserver.Request) any {
		return bundledeployments.Operation{Status: StatusPending}
	})
	ctx, b := writerFor(t, server)
	b.bestEffort = true
	ctx, cancel := context.WithTimeout(ctx, historyDrainTimeoutPerOperation)
	defer cancel()

	start := time.Now()
	err := b.write(ctx, "resources.jobs.foo", &bufferedUpdate{update: stateUpdate(t, "foo")})
	require.NoError(t, err)
	assert.Equal(t, 2, patches)
	assert.Less(t, time.Since(start), 2*BestEffortRetryPause)
}

// A best-effort write that keeps failing reports the API error, not Drain's deadline: its retries
// end within the budget per operation. The read-back after each attempt fails too, and is not
// repeated, so that it does not eat into that budget.
func TestBestEffortWriteReportsTheAPIErrorWhenRetriesRunOut(t *testing.T) {
	server := testserver.New(t)
	patches := 0
	server.Handle("PATCH", fooOperationPath, func(testserver.Request) any {
		patches++
		return apiErrorResponse(http.StatusInternalServerError, "INTERNAL_ERROR", "boom")
	})
	gets := 0
	server.Handle("GET", fooOperationPath, func(testserver.Request) any {
		gets++
		return apiErrorResponse(http.StatusInternalServerError, "INTERNAL_ERROR", "boom")
	})
	ctx, b := writerFor(t, server)
	b.bestEffort = true
	ctx, cancel := context.WithTimeout(ctx, historyDrainTimeoutPerOperation)
	defer cancel()

	err := b.write(ctx, "resources.jobs.foo", &bufferedUpdate{update: stateUpdate(t, "foo")})
	apiErr, ok := errors.AsType[*apierr.APIError](err)
	require.True(t, ok, "want an API error, got %v", err)
	assert.Equal(t, http.StatusInternalServerError, apiErr.StatusCode)
	assert.Equal(t, 1+retry.MaxRetries, patches)
	assert.Equal(t, patches, gets, "one read-back per attempt")
}

// While a failed write waits for its retry, WaitErr waits too, so the apply does not change a
// resource whose record may be lost; it then reports how the write ended.
func TestWaitErrWaitsForTheReadBackOfAFailedWrite(t *testing.T) {
	server := testserver.New(t)
	readBack := make(chan struct{})
	release := make(chan struct{})
	gets := 0
	server.Handle("PATCH", fooOperationPath, func(testserver.Request) any {
		return apiErrorResponse(http.StatusInternalServerError, "INTERNAL_ERROR", "boom")
	})
	server.Handle("GET", fooOperationPath, func(testserver.Request) any {
		gets++
		if gets == 1 {
			close(readBack)
			<-release
		}
		return bundledeployments.Operation{Status: StatusPending}
	})
	ctx, b := writerFor(t, server)
	ctx = env.Set(ctx, retry.IntervalMsVariable, "0")
	ctx, cancel := context.WithCancel(ctx)
	b.cancel = cancel
	b.done = make(chan struct{})
	go b.run(ctx)
	defer func() {
		close(b.queue)
		<-b.done
	}()

	b.record("resources.jobs.foo", stateUpdate(t, "foo"), false, nil)
	<-readBack
	// The PATCH failed and its read-back is in flight: without the wait, WaitErr returns nil
	// at once and the apply goes on while the write may still be lost.
	time.AfterFunc(50*time.Millisecond, func() { close(release) })
	assert.Error(t, b.WaitErr())
}

func TestWaitErrWaitsForARetriedWrite(t *testing.T) {
	for _, tc := range []struct {
		name    string
		retry   any
		wantErr bool
	}{
		{
			name:    "retry fails",
			retry:   apiErrorResponse(http.StatusBadRequest, "INVALID_PARAMETER_VALUE", "bad"),
			wantErr: true,
		},
		{
			name: "retry succeeds",
			retry: bundledeployments.Operation{
				SequenceId: 1,
				Status:     bundledeployments.OperationStatusOperationStatusSucceeded,
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := testserver.New(t)
			retried := make(chan struct{})
			release := make(chan struct{})
			patches := 0
			server.Handle("PATCH", fooOperationPath, func(testserver.Request) any {
				patches++
				if patches == 1 {
					return apiErrorResponse(http.StatusInternalServerError, "INTERNAL_ERROR", "boom")
				}
				close(retried)
				<-release
				return tc.retry
			})
			server.Handle("GET", fooOperationPath, func(testserver.Request) any {
				return bundledeployments.Operation{Status: StatusPending}
			})
			ctx, b := writerFor(t, server)
			ctx = env.Set(ctx, retry.IntervalMsVariable, "0")
			ctx, cancel := context.WithCancel(ctx)
			b.cancel = cancel
			b.done = make(chan struct{})
			go b.run(ctx)
			defer func() {
				close(b.queue)
				<-b.done
			}()

			b.record("resources.jobs.foo", stateUpdate(t, "foo"), false, nil)
			<-retried
			// Without the wait, WaitErr would return nil at once, before the retry is answered.
			time.AfterFunc(50*time.Millisecond, func() { close(release) })
			err := b.WaitErr()
			if tc.wantErr {
				assert.Error(t, err)
			} else {
				assert.NoError(t, err)
			}
		})
	}
}
