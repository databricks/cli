package phases

import (
	"net/http"
	"testing"
	"time"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/libs/dms"
	"github.com/databricks/cli/libs/retry"
	"github.com/databricks/cli/libs/testserver"
	"github.com/databricks/databricks-sdk-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestCreateDeploymentRetriesShortlyWhenHistoryIsNotAuthoritative checks that a deployment create
// that keeps failing is repeated with the short pause when history only shadows the state file:
// the deploy then continues without history, so the 15s schedule would hold the lock for nothing.
func TestCreateDeploymentRetriesShortlyWhenHistoryIsNotAuthoritative(t *testing.T) {
	server := testserver.New(t)
	creates := 0
	server.Handle("POST", "/api/2.0/bundle/deployments", func(testserver.Request) any {
		creates++
		return testserver.Response{StatusCode: http.StatusBadGateway, Body: "upstream connect error"}
	})
	// The lookup after each failed create fails too, so its retries also take the short pause.
	lookups := 0
	server.Handle("GET", "/api/2.0/workspace/get-status", func(testserver.Request) any {
		lookups++
		return testserver.Response{StatusCode: http.StatusInternalServerError, Body: map[string]string{"error_code": "INTERNAL_ERROR"}}
	})
	w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "token"})
	require.NoError(t, err)
	b := &bundle.Bundle{Config: config.Root{Workspace: config.Workspace{StatePath: "/Workspace/x/state"}}}
	b.SetWorkpaceClient(w)

	start := time.Now()
	_, err = createDeployment(t.Context(), b, dms.Metadata{})
	require.Error(t, err)
	assert.Equal(t, 1+retry.MaxRetries, creates)
	assert.Positive(t, lookups)
	assert.Less(t, time.Since(start), retry.DefaultInterval)
}
