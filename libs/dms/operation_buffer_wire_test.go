package dms

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/testserver"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/service/bundledeployments"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFailureWithoutSnapshotSendsOnlyStatusAndCauseAtObservedSequence(t *testing.T) {
	server := testserver.New(t)
	requests := make(chan testserver.Request, 2)
	server.Handle(http.MethodPatch, "/api/2.0/bundle/"+OperationName("dep-1", 1, "resources.jobs.job.permissions"), func(request testserver.Request) any {
		var operation bundledeployments.Operation
		assert.NoError(t, json.Unmarshal(request.Body, &operation))
		requests <- request
		return map[string]int64{"sequence_id": operation.SequenceId + 1}
	})
	client, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "token"})
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(cmdctx.SetWorkspaceClient(t.Context(), client), 10*time.Second)
	defer cancel()
	buffer := StartOperationBuffer(ctx, "dep-1", 1, BufferOptions{StagedOperationCount: 1})
	t.Cleanup(func() {
		assert.NoError(t, buffer.Drain(ctx))
		buffer.Stop()
	})
	cause := errors.New("original read (403 PERMISSION_DENIED)")
	buffer.RecordFailure("resources.jobs.job.permissions", "resolved-but-unread-id", nil, cause)

	var first testserver.Request
	select {
	case first = <-requests:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	buffer.RecordFailure("resources.jobs.job.permissions", "resolved-but-unread-id", nil, cause)
	require.NoError(t, buffer.Drain(ctx))
	second := <-requests
	for sequence, request := range []testserver.Request{first, second} {
		expected, err := json.Marshal(map[string]any{
			"sequence_id":   sequence,
			"status":        bundledeployments.OperationStatusOperationStatusFailed,
			"error_message": cause.Error(),
		})
		require.NoError(t, err)
		assert.JSONEq(t, string(expected), string(request.Body))
		assert.Equal(t, "error_message,status", request.URL.Query().Get("update_mask"))
	}
}
