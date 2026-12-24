package ssh

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/ssh/internal/workspace"
	"github.com/databricks/databricks-sdk-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The server records the lifecycle settings the bootstrap notebook passes it in metadata.json,
// which a reconnect compares with the ones it asks for.
func TestServerRecordsLifecycleSettings(t *testing.T) {
	var metadataPath string
	var metadata []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/2.0/preview/scim/v2/Me":
			_, _ = w.Write([]byte(`{"userName":"me@example.test"}`))
		case strings.HasPrefix(r.URL.Path, "/api/2.0/workspace-files/import-file/"):
			metadataPath = r.URL.Path
			metadata, _ = io.ReadAll(r.Body)
			_, _ = w.Write([]byte(`{}`))
		default:
			// The server stops at the first request after the metadata write: reading the
			// client's key.
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error_code":"RESOURCE_DOES_NOT_EXIST","message":"not found"}`))
		}
	}))
	t.Cleanup(srv.Close)
	w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: srv.URL, Token: "token"})
	require.NoError(t, err)

	cmd := newServerCommand()
	cmd.SetContext(cmdctx.SetWorkspaceClient(t.Context(), w))
	// The arguments ssh-server-bootstrap.py passes. Serverless skips the filesystem
	// registration, which needs the compute's daemons.
	require.NoError(t, cmd.ParseFlags([]string{
		"--cluster=cluster-1",
		"--session-id=conn",
		"--serverless=true",
		"--secret-scope-name=scope",
		"--authorized-key-secret-name=client-public-key",
		"--max-clients=3",
		"--shutdown-delay=5m0s",
		"--version=1.0.0",
		"--server-timeout=2h0m0s",
	}))
	err = cmd.RunE(cmd, nil)
	require.ErrorContains(t, err, "failed to setup SSH configuration")

	assert.Equal(t, "/api/2.0/workspace-files/import-file/Workspace/Users/me@example.test/.databricks/ssh-tunnel/1.0.0/conn/metadata.json", metadataPath)
	var got workspace.WorkspaceMetadata
	require.NoError(t, json.Unmarshal(metadata, &got))
	assert.Equal(t, 3, got.MaxClients)
	assert.Equal(t, 5*time.Minute, got.ShutdownDelay)
	assert.Equal(t, 2*time.Hour, got.ServerTimeout)
	assert.True(t, got.LifecycleRecorded)
}
