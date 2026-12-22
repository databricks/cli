package server

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/databricks/cli/libs/ssh/internal/workspace"

	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/shellquote"
	"github.com/databricks/cli/libs/ssh/internal/agentlauncher"
	"github.com/databricks/databricks-sdk-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSeedEnvActivation(t *testing.T) {
	t.Run("creates bashrc when absent", func(t *testing.T) {
		home := t.TempDir()
		t.Setenv(env.HomeEnvVar(), home)

		require.NoError(t, seedEnvActivation(t.Context()))

		content, err := os.ReadFile(filepath.Join(home, ".bashrc"))
		require.NoError(t, err)
		assert.Contains(t, string(content), envActivationMarker)
		assert.Contains(t, string(content), `export PATH="$(dirname "$DATABRICKS_VIRTUAL_ENV"):$PATH"`)
	})

	t.Run("seeds the runtime guard so the snippet is a no-op when the var is unset", func(t *testing.T) {
		home := t.TempDir()
		t.Setenv(env.HomeEnvVar(), home)

		require.NoError(t, seedEnvActivation(t.Context()))

		content, err := os.ReadFile(filepath.Join(home, ".bashrc"))
		require.NoError(t, err)
		assert.Contains(t, string(content), `if [ -n "$DATABRICKS_VIRTUAL_ENV" ]; then`)
	})

	t.Run("appends after existing content with separating newline", func(t *testing.T) {
		home := t.TempDir()
		t.Setenv(env.HomeEnvVar(), home)
		bashrc := filepath.Join(home, ".bashrc")
		// No trailing newline, to exercise the separator.
		require.NoError(t, os.WriteFile(bashrc, []byte("export FOO=bar"), 0o644))

		require.NoError(t, seedEnvActivation(t.Context()))

		content, err := os.ReadFile(bashrc)
		require.NoError(t, err)
		assert.Contains(t, string(content), "export FOO=bar\n"+envActivationMarker)
	})

	t.Run("does not insert a blank line when content already ends in a newline", func(t *testing.T) {
		home := t.TempDir()
		t.Setenv(env.HomeEnvVar(), home)
		bashrc := filepath.Join(home, ".bashrc")
		require.NoError(t, os.WriteFile(bashrc, []byte("export FOO=bar\n"), 0o644))

		require.NoError(t, seedEnvActivation(t.Context()))

		content, err := os.ReadFile(bashrc)
		require.NoError(t, err)
		assert.Contains(t, string(content), "export FOO=bar\n"+envActivationMarker)
		assert.NotContains(t, string(content), "export FOO=bar\n\n"+envActivationMarker)
	})

	t.Run("idempotent across restarts and preserves existing content", func(t *testing.T) {
		home := t.TempDir()
		t.Setenv(env.HomeEnvVar(), home)
		bashrc := filepath.Join(home, ".bashrc")
		require.NoError(t, os.WriteFile(bashrc, []byte("export FOO=bar\n"), 0o644))

		require.NoError(t, seedEnvActivation(t.Context()))
		after, err := os.ReadFile(bashrc)
		require.NoError(t, err)

		// The second call must find the marker and leave the file byte-for-byte unchanged.
		require.NoError(t, seedEnvActivation(t.Context()))
		again, err := os.ReadFile(bashrc)
		require.NoError(t, err)

		assert.Equal(t, string(after), string(again))
		assert.Equal(t, 1, strings.Count(string(again), envActivationMarker))
		assert.Contains(t, string(again), "export FOO=bar")
	})
}

func TestInstallAgentLaunchers(t *testing.T) {
	home := t.TempDir()
	t.Setenv(env.HomeEnvVar(), home)
	require.NoError(t, installAgentLaunchers(t.Context(), "/Workspace/Users/me@example.com"))

	// The launcher runs the shim from this binary and forwards the user's workspace home.
	self, err := os.Executable()
	require.NoError(t, err)
	launcher, err := os.ReadFile(filepath.Join(home, agentlauncher.BinDir, "claude"))
	require.NoError(t, err)
	assert.Contains(t, string(launcher), "export DATABRICKS_WORKSPACE_HOME='/Workspace/Users/me@example.com'\n")
	assert.Contains(t, string(launcher), "exec "+shellquote.BashArg(self)+" ssh agent-shim claude")
}

func TestReportedAcceleratorPool(t *testing.T) {
	// Failed reads are retried; don't sleep between them here.
	delay := workspace.AcceleratorPoolReadDelay
	workspace.AcceleratorPoolReadDelay = 0
	t.Cleanup(func() { workspace.AcceleratorPoolReadDelay = delay })

	tests := []struct {
		name         string
		jobRunID     string
		status       int
		body         string
		wantPool     string
		wantRecorded bool
		wantRunID    int64
	}{
		{
			name:         "reported pool is recorded",
			jobRunID:     "42",
			status:       http.StatusOK,
			body:         `{"tasks":[{"task_key":"start_ssh_server","compute":{"accelerator_pool_id":"pool-1"}}]}`,
			wantPool:     "pool-1",
			wantRecorded: true,
			wantRunID:    42,
		},
		{
			name:      "pool the run does not report is recorded as unverified",
			jobRunID:  "42",
			status:    http.StatusOK,
			body:      `{"tasks":[{"task_key":"start_ssh_server","compute":{"hardware_accelerator":"GPU_1xA10"}}]}`,
			wantRunID: 42,
		},
		{
			name:      "read error is recorded as unverified",
			jobRunID:  "42",
			status:    http.StatusForbidden,
			body:      `{"error_code":"PERMISSION_DENIED","message":"denied"}`,
			wantRunID: 42,
		},
		{
			name:     "missing run ID is recorded as unverified",
			jobRunID: "",
			status:   http.StatusOK,
			body:     `{}`,
		},
		{
			name:     "unparseable run ID is recorded as unverified",
			jobRunID: "{{job.run_id}}",
			status:   http.StatusOK,
			body:     `{}`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/api/2.2/jobs/runs/get" {
					w.WriteHeader(http.StatusNotFound)
					return
				}
				assert.Equal(t, tt.jobRunID, r.URL.Query().Get("run_id"))
				w.WriteHeader(tt.status)
				_, _ = w.Write([]byte(tt.body))
			}))
			t.Cleanup(srv.Close)
			w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: srv.URL, Token: "token"})
			require.NoError(t, err)

			pool, recorded, runID := reportedAcceleratorPool(t.Context(), w, tt.jobRunID)
			assert.Equal(t, tt.wantPool, pool)
			assert.Equal(t, tt.wantRecorded, recorded)
			assert.Equal(t, tt.wantRunID, runID)
		})
	}
}
