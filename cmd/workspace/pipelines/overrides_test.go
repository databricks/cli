package pipelines

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/testserver"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/experimental/mocks"
	"github.com/databricks/databricks-sdk-go/service/pipelines"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

func TestLooksLikeUUID(t *testing.T) {
	assert.True(t, looksLikeUUID("a12cd3e4-0ab1-1abc-1a2b-1a2bcd3e4f05"))
}

func TestLooksLikeUUID_resourceName(t *testing.T) {
	assert.False(t, looksLikeUUID("my-pipeline-key"))
}

func TestWaitForStartedUpdate_failedUpdateWhoseErrorEventsTimeOut(t *testing.T) {
	m := mocks.NewMockWorkspaceClient(t)
	api := m.GetMockPipelinesAPI()
	api.EXPECT().ListPipelineEventsAll(mock.Anything, pipelines.ListPipelineEventsRequest{
		Filter:     `update_id = 'u1'`,
		MaxResults: 100,
		PipelineId: "p1",
	}).Return(nil, nil)
	api.EXPECT().GetUpdateByPipelineIdAndUpdateId(mock.Anything, "p1", "u1").Return(&pipelines.GetUpdateResponse{
		Update: &pipelines.UpdateInfo{State: pipelines.UpdateInfoStateFailed},
	}, nil)
	api.EXPECT().ListPipelineEventsAll(mock.Anything, pipelines.ListPipelineEventsRequest{
		Filter:     `level='ERROR'`,
		MaxResults: 100,
		PipelineId: "p1",
	}).RunAndReturn(func(ctx context.Context, _ pipelines.ListPipelineEventsRequest) ([]pipelines.PipelineEvent, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	})
	ctx := cmdio.MockDiscard(t.Context())

	err := waitForStartedUpdate(ctx, m.WorkspaceClient, "p1", "u1", 10*time.Millisecond, "databricks pipelines get-update p1 u1")

	assert.EqualError(t, err, "update u1 failed; its error details could not be retrieved within the 10ms timeout")
}

// The SDK reports a context that ends during its retry backoff with the last API error, not the context error.
func TestWaitForStartedUpdate_timeoutDuringRetryBackoff(t *testing.T) {
	server := testserver.New(t)
	server.Handle("GET", "/api/2.0/pipelines/{pipeline_id}/events", func(req testserver.Request) any {
		return map[string]any{"events": []any{}}
	})
	server.Handle("GET", "/api/2.0/pipelines/{pipeline_id}/updates/{update_id}", func(req testserver.Request) any {
		return testserver.Response{
			StatusCode: http.StatusTooManyRequests,
			Headers:    http.Header{"Retry-After": []string{"1"}},
			Body:       map[string]any{"error_code": "REQUEST_LIMIT_EXCEEDED", "message": "slow down"},
		}
	})
	w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "token"})
	require.NoError(t, err)
	ctx := cmdio.MockDiscard(t.Context())

	err = waitForStartedUpdate(ctx, w, "p1", "u1", 200*time.Millisecond, "databricks pipelines get-update p1 u1")

	assert.EqualError(t, err, "stopped waiting for update u1 after 200ms; the update was not canceled. Check its state with: databricks pipelines get-update p1 u1")
}

func TestGetUpdateCommand_keepsTheWorkspaceFlags(t *testing.T) {
	rootCmd := &cobra.Command{Use: "databricks"}
	rootCmd.PersistentFlags().StringP("profile", "p", "", "")
	rootCmd.PersistentFlags().StringP("target", "t", "", "")
	pipelinesCmd := &cobra.Command{Use: "pipelines"}
	cmd := &cobra.Command{Use: "start-update"}
	rootCmd.AddCommand(pipelinesCmd)
	pipelinesCmd.AddCommand(cmd)
	require.NoError(t, cmd.Flag("target").Value.Set("dev west"))
	require.NoError(t, cmd.Flag("profile").Value.Set("CI West"))

	got := getUpdateCommand(cmd, "p1", "u1")

	assert.Equal(t, "databricks pipelines get-update p1 u1 --target 'dev west' --profile 'CI West'", got)
}

// The GET answers only once the timeout has passed, so the timer fires after the wait saw the end.
func TestWaitForStartedUpdate_canceledJustBeforeTheTimeout(t *testing.T) {
	m := mocks.NewMockWorkspaceClient(t)
	api := m.GetMockPipelinesAPI()
	api.EXPECT().ListPipelineEventsAll(mock.Anything, mock.Anything).Return(nil, nil)
	api.EXPECT().GetUpdateByPipelineIdAndUpdateId(mock.Anything, "p1", "u1").RunAndReturn(func(ctx context.Context, _, _ string) (*pipelines.GetUpdateResponse, error) {
		<-ctx.Done()
		return &pipelines.GetUpdateResponse{Update: &pipelines.UpdateInfo{State: pipelines.UpdateInfoStateCanceled}}, nil
	})
	ctx := cmdio.MockDiscard(t.Context())

	err := waitForStartedUpdate(ctx, m.WorkspaceClient, "p1", "u1", 10*time.Millisecond, "databricks pipelines get-update p1 u1")

	assert.EqualError(t, err, "update canceled")
}

// The error events are listed only once the timeout has passed, after the wait saw the failure.
func TestWaitForStartedUpdate_failureDetailsListedJustBeforeTheTimeout(t *testing.T) {
	m := mocks.NewMockWorkspaceClient(t)
	api := m.GetMockPipelinesAPI()
	api.EXPECT().ListPipelineEventsAll(mock.Anything, pipelines.ListPipelineEventsRequest{
		Filter:     `update_id = 'u1'`,
		MaxResults: 100,
		PipelineId: "p1",
	}).Return(nil, nil)
	api.EXPECT().GetUpdateByPipelineIdAndUpdateId(mock.Anything, "p1", "u1").Return(&pipelines.GetUpdateResponse{
		Update: &pipelines.UpdateInfo{State: pipelines.UpdateInfoStateFailed},
	}, nil)
	api.EXPECT().ListPipelineEventsAll(mock.Anything, pipelines.ListPipelineEventsRequest{
		Filter:     `level='ERROR'`,
		MaxResults: 100,
		PipelineId: "p1",
	}).RunAndReturn(func(ctx context.Context, _ pipelines.ListPipelineEventsRequest) ([]pipelines.PipelineEvent, error) {
		<-ctx.Done()
		return nil, nil
	})
	ctx := cmdio.MockDiscard(t.Context())

	err := waitForStartedUpdate(ctx, m.WorkspaceClient, "p1", "u1", 10*time.Millisecond, "databricks pipelines get-update p1 u1")

	assert.EqualError(t, err, "update failed")
}
