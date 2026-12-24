package dresources

import (
	"testing"

	"github.com/databricks/cli/libs/testserver"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/service/postgres"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const testPendingOperation = testProjectName + "/operations/op"

// pendingOperationClient answers the reads of testPendingOperation with responses, in order: a
// postgres.Operation or a testserver.Response for an error. It returns the client and a pointer
// to the number of reads.
func pendingOperationClient(t *testing.T, responses ...any) (*databricks.WorkspaceClient, *int) {
	server := testserver.New(t)
	count := 0
	server.Handle("GET", "/api/2.0/postgres/projects/{project_id}/operations/{operation_id}", func(req testserver.Request) any {
		count++
		require.LessOrEqual(t, count, len(responses), "unexpected operation request")
		return responses[count-1]
	})
	testserver.AddDefaultHandlers(server)
	client, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "testtoken"})
	require.NoError(t, err)
	return client, &count
}

func TestWaitPendingOperationNoOperation(t *testing.T) {
	client, count := pendingOperationClient(t)

	require.NoError(t, waitPendingOperation(t.Context(), client, ""))
	assert.Equal(t, 0, *count)
}

func TestWaitPendingOperationDone(t *testing.T) {
	client, count := pendingOperationClient(t,
		postgres.Operation{Name: testPendingOperation, Done: false},
		postgres.Operation{Name: testPendingOperation, Done: true},
	)

	require.NoError(t, waitPendingOperation(t.Context(), client, testPendingOperation))
	assert.Equal(t, 2, *count)
}

func TestWaitPendingOperationFailed(t *testing.T) {
	client, count := pendingOperationClient(t,
		postgres.Operation{Name: testPendingOperation, Done: true, Error: &postgres.DatabricksServiceExceptionWithDetailsProto{Message: "quota exceeded"}},
	)

	err := waitPendingOperation(t.Context(), client, testPendingOperation)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "create operation "+testPendingOperation+" failed: quota exceeded")
	assert.Equal(t, 1, *count)
}

func TestWaitPendingOperationMissingIsDone(t *testing.T) {
	// The backend keeps finished operations only for a while.
	client, count := pendingOperationClient(t, branchError(404, "NOT_FOUND", "operation not found"))

	require.NoError(t, waitPendingOperation(t.Context(), client, testPendingOperation))
	assert.Equal(t, 1, *count)
}

func TestWaitPendingOperationRetriesTransientError(t *testing.T) {
	client, count := pendingOperationClient(t,
		branchTimeout,
		postgres.Operation{Name: testPendingOperation, Done: true},
	)

	require.NoError(t, waitPendingOperation(t.Context(), client, testPendingOperation))
	assert.Equal(t, 2, *count)
}

func TestWaitPendingOperationReturnsOtherError(t *testing.T) {
	client, count := pendingOperationClient(t, branchError(403, "PERMISSION_DENIED", "no access"))

	err := waitPendingOperation(t.Context(), client, testPendingOperation)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "no access")
	assert.Equal(t, 1, *count)
}
