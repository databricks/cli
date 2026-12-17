package dms

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"syscall"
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

// acceptance/bundle/dms covers what the service ends up holding. These tests cover what a deploy
// can't reach: coalescing, batch composition and size, and a failed write's read-back, retry and resend.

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
		sequenceIDs: make(map[string]int64),
		failedKeys:  make(map[string]bool),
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
	// The batch has taken foo's v1 by the time v2 is written.
	first.entry, ok = s.take(first.key)
	require.True(t, ok)
	s.record("resources.jobs.foo", stateUpdate(t, "v2"), false, nil)
	s.record("resources.jobs.bar", stateUpdate(t, "v1"), false, nil)

	batch, carried := s.collect(t.Context(), first)

	require.Len(t, batch, 1)
	require.NotNil(t, carried)
	assert.Equal(t, "resources.jobs.foo", carried.key)
	assert.Len(t, s.queue, 1, "bar waits behind it")

	// v2 stays pending while the batch is in flight, so a v3 written meanwhile merges into it
	// instead of costing a request of its own.
	s.record("resources.jobs.foo", stateUpdate(t, "v3"), false, nil)
	assert.Len(t, s.queue, 1, "v3 is not queued again")
	next, carried := s.collect(t.Context(), *carried)
	assert.Nil(t, carried)
	require.Len(t, next, 2)
	assert.Equal(t, "resources.jobs.foo", next[0].key)
	assert.JSONEq(t, `{"state":{"name":"v3"}}`, string(next[0].entry.update.State))
}

const (
	batchFoo = "resources.jobs.foo"
	batchBar = "resources.jobs.bar"
	batchBaz = "resources.jobs.baz"
)

// writeHook answers the call-th (counting from 1) write request of its kind. apply hands the
// request to the stateful handler, which applies it.
type writeHook func(call int, req testserver.Request, apply func() testserver.Response) any

// statefulServer is a stateful DMS test server holding dep-1 version 1, with staged creates of
// batchFoo, batchBar and batchBaz.
type statefulServer struct {
	deployment *testserver.DmsDeployment

	mu sync.Mutex
	// batches holds the operation keys of each batch request, and patches the key of each
	// per-operation request.
	batches [][]string
	patches []string
}

// requests returns the keys of the batch and per-operation requests served so far.
func (s *statefulServer) requests() ([][]string, []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.batches, s.patches
}

// statefulBuffer returns a buffer for dep-1 version 1 on a stateful DMS test server, and that
// server. batch and patch, when not nil, answer the write requests in place of the stateful
// handlers.
func statefulBuffer(t *testing.T, batch, patch writeHook) (context.Context, *OperationBuffer, *statefulServer) {
	server := testserver.New(t)
	workspace := testserver.NewFakeWorkspace(server.URL, "token")
	s := &statefulServer{deployment: &testserver.DmsDeployment{
		Resources:  make(map[string]bundledeployments.Resource),
		Operations: make(map[string]*bundledeployments.Operation),
	}}
	for _, key := range []string{batchFoo, batchBar, batchBaz} {
		name := OperationName("dep-1", 1, key)
		s.deployment.Operations[name] = &bundledeployments.Operation{
			Name:        name,
			ResourceKey: strings.TrimPrefix(key, StatePrefix),
			ActionType:  bundledeployments.OperationActionTypeOperationActionTypeCreate,
			Status:      StatusPending,
		}
	}
	workspace.DmsDeployments["dep-1"] = s.deployment
	server.Handle("POST", "/api/2.0/bundle/deployments/dep-1/versions/1/operations:batchUpdate", func(req testserver.Request) any {
		var body struct {
			Requests []struct {
				Operation struct {
					Name string `json:"name"`
				} `json:"operation"`
			} `json:"requests"`
		}
		require.NoError(t, json.Unmarshal(req.Body, &body))
		var keys []string
		for _, r := range body.Requests {
			keys = append(keys, strings.TrimPrefix(r.Operation.Name, VersionName("dep-1", 1)+"/operations/"))
		}
		s.mu.Lock()
		s.batches = append(s.batches, keys)
		call := len(s.batches)
		s.mu.Unlock()
		apply := func() testserver.Response { return workspace.BatchUpdateOperations(req, "dep-1", "1") }
		if batch == nil {
			return apply()
		}
		return batch(call, req, apply)
	})
	server.Handle("PATCH", "/api/2.0/bundle/deployments/dep-1/versions/1/operations/{resource_key}", func(req testserver.Request) any {
		s.mu.Lock()
		s.patches = append(s.patches, req.Vars["resource_key"])
		call := len(s.patches)
		s.mu.Unlock()
		apply := func() testserver.Response {
			return workspace.UpdateOperation(req, "dep-1", "1", req.Vars["resource_key"])
		}
		if patch == nil {
			return apply()
		}
		return patch(call, req, apply)
	})
	server.Handle("GET", "/api/2.0/bundle/deployments/dep-1/versions/1/operations/{resource_key}", func(req testserver.Request) any {
		return workspace.GetOperation("dep-1", "1", req.Vars["resource_key"])
	})
	ctx := cmdctx.SetWorkspaceClient(t.Context(), enrollmentsClient(t, server))
	ctx = env.Set(ctx, retry.IntervalMsVariable, "0")
	b := queued()
	b.deploymentID = "dep-1"
	b.versionNum = 1
	b.heartbeat = startVersionHeartbeat(ctx, b.deploymentID, b.versionNum)
	t.Cleanup(b.heartbeat.Stop)
	return ctx, b, s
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
	ctx, b, s := statefulBuffer(t, nil, nil)

	for _, keys := range [][]string{{batchFoo}, {batchFoo, batchBar}, {batchBar, batchFoo}} {
		require.NoError(t, b.write(ctx, queuedBatch(t, ctx, b, keys...)))
	}
	assert.Equal(t, map[string]int64{batchFoo: 3, batchBar: 2}, b.sequenceIDs)
	// A fallback per update would earn the same ids, so check that the batches did the work.
	batches, patches := s.requests()
	assert.Len(t, batches, 3)
	assert.Empty(t, patches)
}

func TestRejectedBatchRecordsEachUpdateOnItsOwn(t *testing.T) {
	ctx, b, s := statefulBuffer(t, nil, nil)
	// foo's last write was applied but reported as failed, so the buffer still holds the
	// sequence id staging left and the service rejects any batch that carries foo.
	s.deployment.Operations[OperationName("dep-1", 1, batchFoo)].SequenceId = 1

	require.NoError(t, b.write(ctx, queuedBatch(t, ctx, b, batchFoo, batchBar)))

	err := b.Err()
	require.ErrorContains(t, err, "recording operation for "+batchFoo+": ")
	assert.NotContains(t, err.Error(), batchBar, "names only the resource that failed")
	assert.Equal(t, recordingFailed, b.operations[batchFoo].state)
	assert.Equal(t, recordingSucceeded, b.operations[batchBar].state)
	assert.Equal(t, int64(1), b.sequenceIDs[batchBar])
	assert.Equal(t, map[string]bool{batchFoo: true}, b.failedKeys)
	assert.Contains(t, s.deployment.Resources, strings.TrimPrefix(batchBar, StatePrefix))
}

func TestBatchRetriesATransientFailure(t *testing.T) {
	ctx, b, s := statefulBuffer(t, func(call int, _ testserver.Request, apply func() testserver.Response) any {
		if call == 1 {
			return apiErrorResponse(http.StatusInternalServerError, "INTERNAL_ERROR", "boom")
		}
		return apply()
	}, nil)

	require.NoError(t, b.write(ctx, queuedBatch(t, ctx, b, batchFoo, batchBar)))

	assert.Equal(t, map[string]int64{batchFoo: 1, batchBar: 1}, b.sequenceIDs)
	assert.Equal(t, recordingSucceeded, b.operations[batchFoo].state)
	assert.Equal(t, recordingSucceeded, b.operations[batchBar].state)
	batches, patches := s.requests()
	assert.Equal(t, [][]string{{"jobs.foo", "jobs.bar"}, {"jobs.foo", "jobs.bar"}}, batches)
	assert.Empty(t, patches)
}

// A batch the service applied but whose response was lost is read back and kept, so neither a
// resend at the sequence ids it consumed nor that resend's outdated rejection reaches the user.
func TestBatchRecoversAnAppliedBatchWhoseResponseWasLost(t *testing.T) {
	for _, tc := range []struct {
		name string
		lost testserver.Response
	}{
		{
			name: "5xx after the apply",
			lost: apiErrorResponse(http.StatusInternalServerError, "INTERNAL_ERROR", "boom"),
		},
		{
			// The SDK resent the batch after a reset connection, and the service had applied it.
			name: "outdated on the resend",
			lost: apiErrorResponse(http.StatusConflict, "ABORTED", "sequence_id is outdated"),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, b, s := statefulBuffer(t, func(call int, _ testserver.Request, apply func() testserver.Response) any {
				resp := apply()
				if call == 2 {
					// A zero status is a 200.
					assert.Zero(t, resp.StatusCode, "the batch must apply")
					return tc.lost
				}
				return resp
			}, nil)
			// Foo is written first, so the lost batch sends each resource at its own sequence id.
			require.NoError(t, b.write(ctx, queuedBatch(t, ctx, b, batchFoo)))

			require.NoError(t, b.write(ctx, queuedBatch(t, ctx, b, batchFoo, batchBar)))
			require.NoError(t, b.Err())
			assert.Equal(t, map[string]int64{batchFoo: 2, batchBar: 1}, b.sequenceIDs)
			assert.Empty(t, b.failedKeys)

			// The next write for foo echoes the recovered sequence id, so the service takes it.
			require.NoError(t, b.write(ctx, queuedBatch(t, ctx, b, batchFoo)))
			assert.Equal(t, int64(3), b.sequenceIDs[batchFoo])
			batches, patches := s.requests()
			assert.Len(t, batches, 3)
			assert.Empty(t, patches)
		})
	}
}

// A batch response that does not hold one operation per update sent is read back, since the
// service may have applied the batch.
func TestMismatchedBatchResponseIsReadBack(t *testing.T) {
	for name, response := range map[string]bundledeployments.BatchUpdateOperationsResponse{
		"short":     {},
		"reordered": {Operations: []bundledeployments.Operation{{Name: "deployments/1/versions/2/operations/jobs.bar", SequenceId: 7}}},
	} {
		t.Run(name, func(t *testing.T) {
			server := testserver.New(t)
			server.Handle("POST", fooBatchPath, func(testserver.Request) any { return response })
			server.Handle("GET", fooOperationPath, func(testserver.Request) any {
				return bundledeployments.Operation{SequenceId: 1, Status: bundledeployments.OperationStatusOperationStatusSucceeded}
			})
			ctx, b := writerFor(t, server)
			require.NoError(t, writePaths[0].writeFoo(t, ctx, b))
			assert.Equal(t, int64(1), b.sequenceIDs["resources.jobs.foo"])
		})
	}
}

// A batch the read-back finds not applied is retried whole. When the retry is rejected, the
// updates are resent one by one, and one that still fails is reported with its own error.
func TestUnappliedBatchIsRetriedWholeThenResentPerUpdate(t *testing.T) {
	invalid := apiErrorResponse(http.StatusBadRequest, "INVALID_PARAMETER_VALUE", "bad")
	ctx, b, s := statefulBuffer(t, func(call int, _ testserver.Request, apply func() testserver.Response) any {
		if call == 1 {
			return apiErrorResponse(http.StatusInternalServerError, "INTERNAL_ERROR", "boom")
		}
		// baz is invalid, so the retry is rejected whole.
		return invalid
	}, func(_ int, req testserver.Request, apply func() testserver.Response) any {
		if req.Vars["resource_key"] == "jobs.baz" {
			return invalid
		}
		return apply()
	})

	require.NoError(t, b.write(ctx, queuedBatch(t, ctx, b, batchFoo, batchBar, batchBaz)))

	batches, patches := s.requests()
	all := []string{"jobs.foo", "jobs.bar", "jobs.baz"}
	assert.Equal(t, [][]string{all, all}, batches)
	assert.Equal(t, all, patches)
	assert.Equal(t, recordingSucceeded, b.operations[batchFoo].state)
	assert.Equal(t, recordingFailed, b.operations[batchBaz].state)
	assert.Equal(t, map[string]int64{batchFoo: 1, batchBar: 1}, b.sequenceIDs)
	assert.Equal(t, map[string]bool{batchBaz: true}, b.failedKeys)
	require.ErrorContains(t, b.Err(), "recording operation for "+batchBaz+": bad")
	assert.NotContains(t, b.Err().Error(), "recording operation for "+batchBar)
}

// Where the batch endpoint is not served, the first batch falls back to one request per update,
// and later batches go straight there.
func TestBatchEndpointNotServedSendsEachUpdateOnItsOwn(t *testing.T) {
	ctx, b, s := statefulBuffer(t, func(int, testserver.Request, func() testserver.Response) any {
		return apiErrorResponse(http.StatusNotFound, "ENDPOINT_NOT_FOUND", "No API found for 'POST /2.0/bundle/deployments/dep-1/versions/1/operations:batchUpdate'")
	}, nil)

	require.NoError(t, b.write(ctx, queuedBatch(t, ctx, b, batchFoo, batchBar)))
	require.NoError(t, b.write(ctx, queuedBatch(t, ctx, b, batchFoo)))

	require.NoError(t, b.Err())
	assert.True(t, b.skipBatch)
	assert.Equal(t, map[string]int64{batchFoo: 2, batchBar: 1}, b.sequenceIDs)
	batches, patches := s.requests()
	assert.Len(t, batches, 1, "one batch request, not retried")
	assert.Equal(t, []string{"jobs.foo", "jobs.bar", "jobs.foo"}, patches)
}

// A rejected batch of one update is not resent: the resend would carry the same update at the same
// sequence id.
func TestRejectedSingleUpdateBatchIsNotResent(t *testing.T) {
	ctx, b, s := statefulBuffer(t, func(int, testserver.Request, func() testserver.Response) any {
		return apiErrorResponse(http.StatusBadRequest, "INVALID_PARAMETER_VALUE", "bad")
	}, nil)

	err := b.write(ctx, queuedBatch(t, ctx, b, batchFoo))

	assert.EqualError(t, err, "recording operation for "+batchFoo+": bad")
	assert.Equal(t, recordingFailed, b.operations[batchFoo].state)
	assert.Equal(t, map[string]bool{batchFoo: true}, b.failedKeys)
	_, patches := s.requests()
	assert.Empty(t, patches)
}

// A failed batch is resent per update unless every update would fail the same way.
func TestIsSharedLeavesOutErrorsSomeUpdatesMayNotShare(t *testing.T) {
	for status, want := range map[int]bool{400: false, 404: false, 408: false, 500: false, 401: true, 403: true, 429: true, 503: true} {
		assert.Equal(t, want, isShared(t.Context(), &apierr.APIError{StatusCode: status}), status)
	}
	assert.True(t, isShared(t.Context(), &apierr.APIError{StatusCode: 400, Message: "deadline exceeded"}), "the SDK retried it")
	assert.False(t, isShared(t.Context(), io.ErrUnexpectedEOF), "a cut response")
	transport := func(err error) error {
		return &url.Error{Op: "Post", URL: "https://dms.test", Err: &net.OpError{Op: "read", Net: "tcp", Err: err}}
	}
	// The SDK retries these for its whole RetryTimeout.
	assert.True(t, isShared(t.Context(), transport(os.NewSyscallError("read", syscall.ECONNRESET))), "reset")
	assert.True(t, isShared(t.Context(), transport(os.NewSyscallError("connect", syscall.ECONNREFUSED))), "refused")
	assert.True(t, isShared(t.Context(), transport(os.ErrDeadlineExceeded)), "timeout")
	// These reach the caller on the first attempt, and may hit one request only.
	windowsReset := transport(errors.New("wsarecv: An existing connection was forcibly closed by the remote host."))
	assert.False(t, isShared(t.Context(), windowsReset), "a reset in Windows' wording, which the SDK does not retry")
	goaway := &url.Error{Op: "Post", URL: "https://dms.test", Err: errors.New("http2: server sent GOAWAY and closed the connection")}
	assert.False(t, isShared(t.Context(), goaway), "GOAWAY")
	lost := &url.Error{Op: "Post", URL: "https://dms.test", Err: errors.New("http2: client connection lost")}
	assert.False(t, isShared(t.Context(), lost), "lost connection")
	cut := fmt.Errorf("response body: %w", &net.OpError{Op: "read", Net: "tcp", Err: os.NewSyscallError("read", syscall.ECONNRESET)})
	assert.False(t, isShared(t.Context(), cut), "a reset while reading the response body")
}

// A batch every update would fail the same way, such as a 403, fails whole without a resend.
func TestSharedBatchFailureFailsEveryUpdateWithoutAResend(t *testing.T) {
	ctx, b, s := statefulBuffer(t, func(int, testserver.Request, func() testserver.Response) any {
		return apiErrorResponse(http.StatusForbidden, "PERMISSION_DENIED", "denied")
	}, nil)

	err := b.write(ctx, queuedBatch(t, ctx, b, batchFoo, batchBar))

	assert.EqualError(t, err, "recording operations for "+batchFoo+", "+batchBar+": denied")
	assert.Equal(t, recordingFailed, b.operations[batchFoo].state)
	assert.Equal(t, recordingFailed, b.operations[batchBar].state)
	assert.Equal(t, map[string]bool{batchFoo: true, batchBar: true}, b.failedKeys)
	batches, patches := s.requests()
	assert.Len(t, batches, 1)
	assert.Empty(t, patches)
}

// A batch that ran out of attempts is resent per update. When every resend records, later updates
// skip the batch and keep their retries; a resend that fails transiently gives up for them.
func TestResentBatchGivesUpOnlyWhenAResendFails(t *testing.T) {
	boom := apiErrorResponse(http.StatusInternalServerError, "INTERNAL_ERROR", "boom")
	alwaysBoom := func(int, testserver.Request, func() testserver.Response) any { return boom }

	t.Run("every resend records", func(t *testing.T) {
		ctx, b, s := statefulBuffer(t, alwaysBoom, func(call int, _ testserver.Request, apply func() testserver.Response) any {
			if call == 3 {
				// The first attempt of the next write, which must be retried.
				return boom
			}
			return apply()
		})

		require.NoError(t, b.write(ctx, queuedBatch(t, ctx, b, batchFoo, batchBar)))
		require.NoError(t, b.write(ctx, queuedBatch(t, ctx, b, batchFoo)))

		require.NoError(t, b.Err())
		assert.False(t, b.gaveUp)
		assert.True(t, b.skipBatch)
		assert.Equal(t, map[string]int64{batchFoo: 2, batchBar: 1}, b.sequenceIDs)
		batches, patches := s.requests()
		assert.Len(t, batches, retry.MaxRetries+1, "only the first write sends a batch")
		assert.Equal(t, []string{"jobs.foo", "jobs.bar", "jobs.foo", "jobs.foo"}, patches)
	})

	t.Run("given up", func(t *testing.T) {
		// A buffer that gave up gets one attempt, so a single failure doesn't show the batch keeps failing.
		ctx, b, s := statefulBuffer(t, alwaysBoom, nil)
		b.gaveUp = true

		require.NoError(t, b.write(ctx, queuedBatch(t, ctx, b, batchFoo, batchBar)))

		require.NoError(t, b.Err())
		assert.False(t, b.skipBatch)
		batches, patches := s.requests()
		assert.Len(t, batches, 1)
		assert.Equal(t, []string{"jobs.foo", "jobs.bar"}, patches)
	})

	t.Run("best effort", func(t *testing.T) {
		// Best-effort writes retry with a short pause, so a batch that keeps failing turns batching off.
		ctx, b, s := statefulBuffer(t, alwaysBoom, nil)
		b.bestEffort = true

		require.NoError(t, b.write(ctx, queuedBatch(t, ctx, b, batchFoo, batchBar)))

		require.NoError(t, b.Err())
		assert.True(t, b.skipBatch)
		batches, patches := s.requests()
		assert.Len(t, batches, retry.MaxRetries+1)
		assert.Equal(t, []string{"jobs.foo", "jobs.bar"}, patches)
	})

	t.Run("a resend fails", func(t *testing.T) {
		ctx, b, _ := statefulBuffer(t, alwaysBoom, func(_ int, req testserver.Request, apply func() testserver.Response) any {
			if req.Vars["resource_key"] == "jobs.foo" {
				return boom
			}
			return apply()
		})

		require.NoError(t, b.write(ctx, queuedBatch(t, ctx, b, batchFoo, batchBar)))

		assert.ErrorContains(t, b.Err(), "recording operation for "+batchFoo+": boom")
		assert.True(t, b.gaveUp)
		assert.False(t, b.skipBatch)
		assert.Equal(t, recordingSucceeded, b.operations[batchBar].state)
	})
}

// A failed batch is read back through a resource with no failed write: that write may have
// applied, so the resource's operation can look like this batch's update when it is not.
func TestReadBackSkipsAResourceWhoseEarlierWriteFailed(t *testing.T) {
	ctx, b, s := statefulBuffer(t, nil, nil)
	// foo's earlier write was applied but reported as failed, so the buffer holds a stale sequence
	// id and the service rejects any batch that carries foo.
	op := s.deployment.Operations[OperationName("dep-1", 1, batchFoo)]
	op.SequenceId = 1
	op.Status = bundledeployments.OperationStatusOperationStatusSucceeded
	b.failedKeys[batchFoo] = true

	require.NoError(t, b.write(ctx, queuedBatch(t, ctx, b, batchFoo, batchBar)))

	assert.Equal(t, recordingFailed, b.operations[batchFoo].state)
	assert.Equal(t, recordingSucceeded, b.operations[batchBar].state)
	assert.Equal(t, int64(1), b.sequenceIDs[batchBar])
	_, patches := s.requests()
	assert.Equal(t, []string{"jobs.foo", "jobs.bar"}, patches, "the batch was resent, not taken as applied")
}

// Once one update of a resent batch failed for good, WaitErr reports it without waiting for the
// rest of the resend, so the apply stops before it changes another resource.
func TestWaitErrReportsAFailedResendWithoutWaitingForTheRest(t *testing.T) {
	barSent := make(chan struct{})
	release := make(chan struct{})
	invalid := apiErrorResponse(http.StatusBadRequest, "INVALID_PARAMETER_VALUE", "bad")
	ctx, b, _ := statefulBuffer(t, func(int, testserver.Request, func() testserver.Response) any {
		return invalid
	}, func(_ int, req testserver.Request, apply func() testserver.Response) any {
		if req.Vars["resource_key"] == "jobs.foo" {
			return invalid
		}
		close(barSent)
		<-release
		return apply()
	})
	batch := queuedBatch(t, ctx, b, batchFoo, batchBar)
	written := make(chan struct{})
	go func() {
		defer close(written)
		assert.NoError(t, b.write(ctx, batch))
	}()
	defer func() {
		close(release)
		<-written
	}()

	<-barSent
	assert.ErrorContains(t, b.WaitErr(), "recording operation for "+batchFoo+": bad")
}

// A failed batch is read back once per attempt, through its first update, since the service
// applies a batch all or none. Once a read-back ran out of attempts, the rest of the write's
// read-backs get one attempt each, so an outage doesn't hold the apply once per update.
func TestReadBackRetriesOnlyUntilAReadFails(t *testing.T) {
	require.Equal(t, 2, retry.MaxRetries, "the reads below assume two retries")
	boom := apiErrorResponse(http.StatusInternalServerError, "INTERNAL_ERROR", "boom")
	outdated := apiErrorResponse(http.StatusConflict, "ABORTED", "sequence_id is outdated")
	for _, tc := range []struct {
		name        string
		batch       testserver.Response
		wantPatches []string
		wantGets    []string
	}{
		{
			// The first attempt's read retries; each of the two retried batches reads once. Out of
			// attempts, each update is resent once though its PATCH fails with a 500 too, then read once.
			name:        "batch retried, then resent per update",
			batch:       boom,
			wantPatches: []string{"jobs.foo", "jobs.bar"},
			wantGets:    []string{"jobs.foo", "jobs.foo", "jobs.foo", "jobs.foo", "jobs.foo", "jobs.foo", "jobs.bar"},
		},
		{
			// The reads after each update's resend don't restart the retries either.
			name:        "batch resent per update",
			batch:       outdated,
			wantPatches: []string{"jobs.foo", "jobs.bar"},
			wantGets:    []string{"jobs.foo", "jobs.foo", "jobs.foo", "jobs.foo", "jobs.bar"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := testserver.New(t)
			var mu sync.Mutex
			var patches, gets []string
			server.Handle("POST", fooBatchPath, func(testserver.Request) any {
				return tc.batch
			})
			server.Handle("PATCH", "/api/2.0/bundle/deployments/1/versions/2/operations/{resource_key}", func(req testserver.Request) any {
				mu.Lock()
				defer mu.Unlock()
				patches = append(patches, req.Vars["resource_key"])
				return tc.batch
			})
			server.Handle("GET", "/api/2.0/bundle/deployments/1/versions/2/operations/{resource_key}", func(req testserver.Request) any {
				mu.Lock()
				defer mu.Unlock()
				gets = append(gets, req.Vars["resource_key"])
				return boom
			})
			ctx, b := writerFor(t, server)
			ctx = env.Set(ctx, retry.IntervalMsVariable, "0")
			var entries []batchEntry
			for _, key := range []string{"resources.jobs.foo", "resources.jobs.bar"} {
				e, err := b.newBatchEntry(queuedWrite{key: key, entry: &bufferedUpdate{update: stateUpdate(t, key)}})
				require.NoError(t, err)
				entries = append(entries, e)
			}

			assert.Error(t, errors.Join(b.write(ctx, entries), b.Err()))
			mu.Lock()
			defer mu.Unlock()
			assert.Equal(t, tc.wantPatches, patches)
			assert.Equal(t, tc.wantGets, gets)
		})
	}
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

// run sends the update a batch left past the size cap in the next batch.
func TestRunSendsTheUpdateCarriedPastTheSizeCap(t *testing.T) {
	ctx, b, s := statefulBuffer(t, nil, nil)
	state := json.RawMessage(`{"state":"` + strings.Repeat("x", maxStateSize-16) + `"}`)
	n := maxBatchBytes/maxStateSize + 1
	b.queue = make(chan string, n)
	var keys []string
	for i := range n {
		key := fmt.Sprintf("resources.jobs.job_%d", i)
		keys = append(keys, key)
		name := OperationName("dep-1", 1, key)
		s.deployment.Operations[name] = &bundledeployments.Operation{
			Name:        name,
			ResourceKey: strings.TrimPrefix(key, StatePrefix),
			ActionType:  bundledeployments.OperationActionTypeOperationActionTypeCreate,
			Status:      StatusPending,
		}
		b.RecordOperation(ctx, key, false, "id-1", state)
	}
	close(b.queue)
	b.done = make(chan struct{})
	ctx, b.cancel = context.WithCancel(ctx)

	b.run(ctx)

	require.NoError(t, b.Err())
	for _, key := range keys {
		assert.Equal(t, recordingSucceeded, b.operations[key].state, key)
	}
	batches, _ := s.requests()
	assert.Len(t, batches, 2)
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
	return ctx, b
}

const (
	fooOperationPath = "/api/2.0/bundle/deployments/1/versions/2/operations/jobs.foo"
	fooBatchPath     = "/api/2.0/bundle/deployments/1/versions/2/operations:batchUpdate"
	fooOperationName = "deployments/1/versions/2/operations/jobs.foo"
)

// writePath is one way a write for resources.jobs.foo reaches the service: a batch request, or
// the per-operation request a batch falls back to. Both retry and read back the same way.
type writePath struct {
	name   string
	batch  bool
	method string
	path   string
}

var writePaths = []writePath{
	{
		name:   "batch",
		batch:  true,
		method: "POST",
		path:   fooBatchPath,
	},
	{
		name:   "per operation",
		method: "PATCH",
		path:   fooOperationPath,
	},
}

// ok is the path's response to a write of foo the service applied as operation.
func (p writePath) ok(operation bundledeployments.Operation) any {
	if !p.batch {
		return operation
	}
	operation.Name = fooOperationName
	return bundledeployments.BatchUpdateOperationsResponse{Operations: []bundledeployments.Operation{operation}}
}

// writeFoo sends a write of foo through the path and returns the error it records.
func (p writePath) writeFoo(t *testing.T, ctx context.Context, b *OperationBuffer) error {
	t.Helper()
	e, err := b.newBatchEntry(queuedWrite{key: "resources.jobs.foo", entry: &bufferedUpdate{update: stateUpdate(t, "foo")}})
	require.NoError(t, err)
	if p.batch {
		return errors.Join(b.write(ctx, []batchEntry{e}), b.Err())
	}
	return b.writeOne(ctx, cmdctx.WorkspaceClient(ctx), e)
}

// A write rejected as outdated is taken as applied when the operation is one past the sequence
// id it sent and holds the status sent, unless an earlier write for the resource failed: that
// write may have been applied after all, and the operation would then hold it instead of this one.
func TestWriteRecoversAnAppliedUpdateUnlessAnEarlierWriteFailed(t *testing.T) {
	for _, p := range writePaths {
		for _, tc := range []struct {
			name          string
			earlierFailed bool
			held          bundledeployments.Operation
			wantErr       bool
		}{
			{
				name: "no earlier failure",
				held: bundledeployments.Operation{
					SequenceId: 1,
					Status:     bundledeployments.OperationStatusOperationStatusSucceeded,
				},
			},
			{
				name:          "earlier write failed",
				earlierFailed: true,
				held: bundledeployments.Operation{
					SequenceId: 1,
					Status:     bundledeployments.OperationStatusOperationStatusSucceeded,
				},
				wantErr: true,
			},
			{
				name: "sequence id not one past the one sent",
				held: bundledeployments.Operation{
					SequenceId: 2,
					Status:     bundledeployments.OperationStatusOperationStatusSucceeded,
				},
				wantErr: true,
			},
			{
				name: "status not the one sent",
				held: bundledeployments.Operation{
					SequenceId: 1,
					Status:     StatusPending,
				},
				wantErr: true,
			},
		} {
			t.Run(p.name+"/"+tc.name, func(t *testing.T) {
				server := testserver.New(t)
				server.Handle(p.method, p.path, func(testserver.Request) any {
					return apiErrorResponse(http.StatusConflict, "ABORTED", "sequence_id is outdated")
				})
				server.Handle("GET", fooOperationPath, func(testserver.Request) any {
					return tc.held
				})
				ctx, b := writerFor(t, server)
				b.failedKeys = map[string]bool{"resources.jobs.foo": tc.earlierFailed}

				err := p.writeFoo(t, ctx, b)
				if tc.wantErr {
					assert.ErrorIs(t, err, apierr.ErrAborted)
					assert.True(t, b.failedKeys["resources.jobs.foo"])
				} else {
					require.NoError(t, err)
					assert.Equal(t, int64(1), b.sequenceIDs["resources.jobs.foo"])
				}
			})
		}
	}
}

// The read-back runs only after an error that may hide an applied update, and retries a transient
// failure: after an outdated rejection, no further write attempt would read again.
func TestWriteReadsBackOnlyAfterAnErrorThatMayHideAnAppliedUpdate(t *testing.T) {
	for _, p := range writePaths {
		for _, tc := range []struct {
			name         string
			write        testserver.Response
			getFailsOnce bool
			wantGets     int
			wantErr      bool
		}{
			{
				name:         "outdated, read back after a 5xx",
				write:        apiErrorResponse(http.StatusConflict, "ABORTED", "sequence_id is outdated"),
				getFailsOnce: true,
				wantGets:     2,
			},
			{
				name:     "transient",
				write:    apiErrorResponse(http.StatusInternalServerError, "INTERNAL_ERROR", "boom"),
				wantGets: 1,
			},
			{
				name:    "invalid",
				write:   apiErrorResponse(http.StatusBadRequest, "INVALID_PARAMETER_VALUE", "bad"),
				wantErr: true,
			},
			{
				name:    "not found",
				write:   apiErrorResponse(http.StatusNotFound, "NOT_FOUND", "no such operation"),
				wantErr: true,
			},
		} {
			t.Run(p.name+"/"+tc.name, func(t *testing.T) {
				server := testserver.New(t)
				server.Handle(p.method, p.path, func(testserver.Request) any {
					return tc.write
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

				err := p.writeFoo(t, ctx, b)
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
}

// Once a write ran out of attempts on a transient error, later writes make one attempt, and
// their read-back makes one too, so an outage does not stall each queued write.
func TestWriteAfterGivingUpMakesOneAttemptAndOneReadBack(t *testing.T) {
	for _, p := range writePaths {
		t.Run(p.name, func(t *testing.T) {
			server := testserver.New(t)
			writes := 0
			server.Handle(p.method, p.path, func(testserver.Request) any {
				writes++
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

			err := p.writeFoo(t, ctx, b)
			assert.Error(t, err)
			assert.Equal(t, 1, writes)
			assert.Equal(t, 1, gets)
		})
	}
}

// In best-effort mode a failed write is retried with a short pause, so that the retries fit in
// Drain's budget per operation.
func TestBestEffortWriteRetriesWithAShortPause(t *testing.T) {
	for _, p := range writePaths {
		t.Run(p.name, func(t *testing.T) {
			server := testserver.New(t)
			writes := 0
			server.Handle(p.method, p.path, func(testserver.Request) any {
				writes++
				if writes == 1 {
					return apiErrorResponse(http.StatusInternalServerError, "INTERNAL_ERROR", "boom")
				}
				return p.ok(bundledeployments.Operation{Status: StatusPending, SequenceId: 1})
			})
			server.Handle("GET", fooOperationPath, func(testserver.Request) any {
				return bundledeployments.Operation{Status: StatusPending}
			})
			ctx, b := writerFor(t, server)
			b.bestEffort = true
			ctx, cancel := context.WithTimeout(ctx, historyDrainTimeoutPerOperation)
			defer cancel()

			start := time.Now()
			require.NoError(t, p.writeFoo(t, ctx, b))
			assert.Equal(t, 2, writes)
			assert.Equal(t, int64(1), b.sequenceIDs["resources.jobs.foo"])
			assert.Less(t, time.Since(start), 2*BestEffortRetryPause)
		})
	}
}

// A best-effort write that keeps failing reports the API error, not Drain's deadline: its retries
// end within the budget per operation. The read-back after each attempt fails too, and is not
// repeated, so that it does not eat into that budget.
func TestBestEffortWriteReportsTheAPIErrorWhenRetriesRunOut(t *testing.T) {
	for _, p := range writePaths {
		t.Run(p.name, func(t *testing.T) {
			server := testserver.New(t)
			writes := 0
			server.Handle(p.method, p.path, func(testserver.Request) any {
				writes++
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

			err := p.writeFoo(t, ctx, b)
			apiErr, ok := errors.AsType[*apierr.APIError](err)
			require.True(t, ok, "want an API error, got %v", err)
			assert.Equal(t, http.StatusInternalServerError, apiErr.StatusCode)
			assert.Equal(t, 1+retry.MaxRetries, writes)
			assert.Equal(t, writes, gets, "one read-back per attempt")
		})
	}
}

// While a failed batch waits for its retry, WaitErr waits too, so the apply does not change a
// resource whose record may be lost; it then reports how the write ended.
func TestWaitErrWaitsForTheReadBackOfAFailedWrite(t *testing.T) {
	server := testserver.New(t)
	readBack := make(chan struct{})
	release := make(chan struct{})
	gets := 0
	server.Handle("POST", fooBatchPath, func(testserver.Request) any {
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
	// The batch failed and its read-back is in flight: without the wait, WaitErr returns nil
	// at once and the apply goes on while the write may still be lost.
	time.AfterFunc(50*time.Millisecond, func() { close(release) })
	assert.Error(t, b.WaitErr())
}

func TestWaitErrWaitsForARetriedWrite(t *testing.T) {
	batch := writePaths[0]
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
			retry: batch.ok(bundledeployments.Operation{
				SequenceId: 1,
				Status:     bundledeployments.OperationStatusOperationStatusSucceeded,
			}),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := testserver.New(t)
			retried := make(chan struct{})
			release := make(chan struct{})
			batches := 0
			server.Handle(batch.method, batch.path, func(testserver.Request) any {
				batches++
				if batches == 1 {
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
