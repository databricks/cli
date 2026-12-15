package dstate

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/retry"
	"github.com/databricks/cli/libs/testserver"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/service/bundledeployments"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// With DMS as the state source, RecordingError waits for a failed write that is being retried,
// so the apply does not change another resource whose record may be lost, and then reports how
// the write ended.
func TestRecordingErrorWaitsForARetriedWrite(t *testing.T) {
	for _, tc := range []struct {
		name    string
		retry   any
		wantErr bool
	}{
		{
			name: "retry fails",
			retry: testserver.Response{
				StatusCode: http.StatusBadRequest,
				Headers:    map[string][]string{"Content-Type": {"application/json"}},
				Body:       map[string]string{"error_code": "INVALID_PARAMETER_VALUE", "message": "bad"},
			},
			wantErr: true,
		},
		{
			name: "retry succeeds",
			retry: bundledeployments.BatchUpdateOperationsResponse{
				Operations: []bundledeployments.Operation{{
					Name:       "deployments/1/versions/2/operations/jobs.foo",
					SequenceId: 1,
					Status:     bundledeployments.OperationStatusOperationStatusSucceeded,
				}},
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const path = "/api/2.0/bundle/deployments/1/versions/2/operations/jobs.foo"
			server := testserver.New(t)
			retried := make(chan struct{})
			release := make(chan struct{})
			batches := 0
			server.Handle("POST", "/api/2.0/bundle/deployments/1/versions/2/operations:batchUpdate", func(testserver.Request) any {
				batches++
				if batches == 1 {
					return testserver.Response{
						StatusCode: http.StatusInternalServerError,
						Headers:    map[string][]string{"Content-Type": {"application/json"}},
						Body:       map[string]string{"error_code": "INTERNAL_ERROR", "message": "boom"},
					}
				}
				close(retried)
				<-release
				return tc.retry
			})
			server.Handle("GET", path, func(testserver.Request) any {
				return bundledeployments.Operation{Status: bundledeployments.OperationStatus("OPERATION_STATUS_PENDING")}
			})
			server.Handle("POST", "/api/2.0/bundle/deployments/1/versions/2/heartbeat", func(testserver.Request) any {
				return bundledeployments.HeartbeatResponse{}
			})
			w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "token"})
			require.NoError(t, err)
			ctx := cmdctx.SetWorkspaceClient(t.Context(), w)
			ctx = env.Set(ctx, retry.IntervalMsVariable, "0")

			db := &DeploymentState{mode: WritingDeploymentHistoryOnly}
			db.InitializeOperationBuffer(ctx, "1", 2, 1)
			buf := db.getOperationBuffer()
			defer buf.Stop()
			defer func() { _ = buf.Drain(ctx) }()

			buf.RecordOperation(ctx, "resources.jobs.foo", false, "id-1", json.RawMessage(`{"state":{"name":"foo"}}`))
			<-retried
			// Without the wait, RecordingError would return nil at once, before the retry is answered.
			time.AfterFunc(50*time.Millisecond, func() { close(release) })
			err = db.RecordingError()
			if tc.wantErr {
				assert.Error(t, err)
			} else {
				assert.NoError(t, err)
			}
		})
	}
}
