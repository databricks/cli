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

	err := waitForStartedUpdate(ctx, m.WorkspaceClient, "p1", "u1", 10*time.Millisecond, "Check its state with: databricks pipelines get-update p1 u1")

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

	err = waitForStartedUpdate(ctx, w, "p1", "u1", 200*time.Millisecond, "Check its state with: databricks pipelines get-update p1 u1")

	assert.EqualError(t, err, "stopped waiting for update u1 after 200ms; the update was not canceled. Check its state with: databricks pipelines get-update p1 u1")
}

func TestCheckStateHint(t *testing.T) {
	tests := []struct {
		name  string
		goos  string
		flags map[string]string
		want  string
	}{
		{
			name:  "workspace flags quoted for a POSIX shell",
			goos:  "linux",
			flags: map[string]string{"target": "dev west", "profile": "CI West"},
			want:  "Check its state with: databricks pipelines get-update p1 u1 --target 'dev west' --profile 'CI West'",
		},
		{
			name:  "deprecated --environment kept as --target",
			goos:  "linux",
			flags: map[string]string{"environment": "prod", "profile": "ci"},
			want:  "Check its state with: databricks pipelines get-update p1 u1 --target prod --profile ci",
		},
		{
			name:  "workspace flags quoted for cmd.exe and PowerShell",
			goos:  "windows",
			flags: map[string]string{"target": "dev west", "profile": "CI West"},
			want:  `Check its state with: databricks pipelines get-update p1 u1 --target "dev west" --profile "CI West"`,
		},
		{
			name:  "no command for a value that Windows shells expand",
			goos:  "windows",
			flags: map[string]string{"profile": "%USERNAME%"},
			want:  "Check its state with databricks pipelines get-update, passing the pipeline ID, the update ID and the same --target and --profile as this command",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rootCmd := &cobra.Command{Use: "databricks"}
			rootCmd.PersistentFlags().StringP("profile", "p", "", "")
			rootCmd.PersistentFlags().StringP("target", "t", "", "")
			rootCmd.PersistentFlags().StringP("environment", "e", "", "")
			pipelinesCmd := &cobra.Command{Use: "pipelines"}
			cmd := &cobra.Command{Use: "start-update"}
			rootCmd.AddCommand(pipelinesCmd)
			pipelinesCmd.AddCommand(cmd)
			for name, value := range tc.flags {
				require.NoError(t, cmd.Flag(name).Value.Set(value))
			}

			got := checkStateHint(cmd, tc.goos, "p1", "u1")

			assert.Equal(t, tc.want, got)
		})
	}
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

	err := waitForStartedUpdate(ctx, m.WorkspaceClient, "p1", "u1", 10*time.Millisecond, "Check its state with: databricks pipelines get-update p1 u1")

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

	err := waitForStartedUpdate(ctx, m.WorkspaceClient, "p1", "u1", 10*time.Millisecond, "Check its state with: databricks pipelines get-update p1 u1")

	assert.EqualError(t, err, "update failed")
}
