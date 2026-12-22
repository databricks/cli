package cluster_policies

import (
	"context"
	"testing"

	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/cmdio/cmdiotest"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/sdkgo"
	"github.com/databricks/cli/libs/testserver"
	"github.com/databricks/databricks-sdk-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestListShowsSpinnerDuringRequest(t *testing.T) {
	// Keep the system environment intact so Winsock can start on Windows.
	t.Setenv("DATABRICKS_CONFIG_PROFILE", "")
	t.Setenv("DATABRICKS_CACHE_DIR", t.TempDir())

	legacy := listScreen(t, "legacy")
	modular := listScreen(t, "modular")
	assert.Contains(t, legacy, "Test policy")
	assert.NotContains(t, modular, "loading...")
	assert.Equal(t, legacy, modular)
}

// Run the generated command so the test catches a request made before RenderSeq.
func listScreen(t *testing.T, sdk string) string {
	t.Helper()
	pending, release := context.WithCancel(t.Context())
	defer release()
	server := testserver.New(t)
	server.Handle("GET", "/api/2.0/policies/clusters/list", func(testserver.Request) any {
		<-pending.Done()
		return `{"policies":[{"policy_id":"policy-123","name":"Test policy"}]}`
	})
	w, err := databricks.NewWorkspaceClient(&databricks.Config{
		Host:     server.URL,
		Token:    "test-token",
		AuthType: "pat",
	})
	require.NoError(t, err)

	list := newList(env.Set(t.Context(), sdkgo.EnvVar, sdk))
	tm := cmdiotest.StartOnPipetermWith(t, cmdiotest.Options{
		CaptureStdout: true,
		Template:      list.Annotations["template"],
	}, func(ctx context.Context) (struct{}, error) {
		list.SetContext(cmdctx.SetWorkspaceClient(ctx, w))
		return struct{}{}, list.RunE(list, nil)
	})
	tm.WaitForScreen("loading...")
	release()
	_, err = tm.Result()
	require.NoError(t, err)
	return tm.Snapshot().Text()
}
