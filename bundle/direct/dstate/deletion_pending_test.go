package dstate

import (
	"encoding/json"
	"testing"

	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/retry"
	"github.com/databricks/cli/libs/testserver"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/service/bundledeployments"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The marked entry is recorded as in progress: its delete is not done until the wait ends, so an
// interrupted deploy must not leave history saying it succeeded.
func TestMarkDeletionPendingIsRecordedInProgress(t *testing.T) {
	const key = "resources.vector_search_indexes.foo"
	server := testserver.New(t)
	var recorded bundledeployments.Operation
	server.Handle("PATCH", "/api/2.0/bundle/deployments/1/versions/2/operations/vector_search_indexes.foo", func(req testserver.Request) any {
		require.NoError(t, json.Unmarshal(req.Body, &recorded))
		return bundledeployments.Operation{SequenceId: 1, Status: recorded.Status}
	})
	server.Handle("POST", "/api/2.0/bundle/deployments/1/versions/2/heartbeat", func(testserver.Request) any {
		return bundledeployments.HeartbeatResponse{}
	})
	w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "token"})
	require.NoError(t, err)
	ctx := cmdctx.SetWorkspaceClient(t.Context(), w)
	ctx = env.Set(ctx, retry.IntervalMsVariable, "0")

	db := &DeploymentState{
		Path:     "unused",
		mode:     WritingDeploymentHistoryOnly,
		stateIDs: map[string]string{key: "old-id"},
	}
	db.Data.State = map[string]ResourceEntry{key: {ID: "old-id", State: json.RawMessage(`{"name":"foo"}`)}}
	db.InitializeOperationBuffer(ctx, "1", 2, 1)
	buf := db.getOperationBuffer()
	defer buf.Stop()

	require.NoError(t, db.MarkDeletionPending(ctx, key, "old-id"))
	require.NoError(t, buf.Drain(ctx))

	assert.Equal(t, bundledeployments.OperationStatus("OPERATION_STATUS_PENDING"), recorded.Status)
	var state RecordedState
	require.NoError(t, json.Unmarshal([]byte(recorded.State), &state))
	assert.True(t, state.DeletionPending)
}
