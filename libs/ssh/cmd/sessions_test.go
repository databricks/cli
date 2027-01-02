package ssh

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/databricks/cli/internal/build"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/iamutil/iamutiltest"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/experimental/mocks"
	"github.com/databricks/databricks-sdk-go/service/workspace"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

// identityMeClient returns a mock workspace client whose config points at a server that answers
// identity/me with user, so the current-user reads of the session cleanup succeed.
func identityMeClient(t *testing.T, user string) *mocks.MockWorkspaceClient {
	t.Helper()
	iamutiltest.IsolateSCIMFallbackMemo(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/2.0/identity/me" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"user":{"user_id":"1","username":%q,"account_user_status":"ACTIVE"}}`, user)
	}))
	t.Cleanup(srv.Close)
	m := mocks.NewMockWorkspaceClient(t)
	w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: srv.URL, Token: "test-token"})
	require.NoError(t, err)
	m.WorkspaceClient.Config = w.Config
	return m
}

func writeSessionFiles(t *testing.T, home, session string) []string {
	var paths []string
	for _, rel := range []string{
		filepath.Join(".databricks", "ssh-tunnel-keys", session),
		filepath.Join(".databricks", "ssh-tunnel-keys", session+".pub"),
		filepath.Join(".databricks", "ssh-tunnel-known-hosts", session),
		filepath.Join(".databricks", "ssh-tunnel-configs", session),
	} {
		p := filepath.Join(home, rel)
		require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o700))
		require.NoError(t, os.WriteFile(p, []byte("x"), 0o600))
		paths = append(paths, p)
	}
	return paths
}

func TestCleanupEndedSessions(t *testing.T) {
	home := t.TempDir()
	ctx := env.Set(t.Context(), env.HomeEnvVar(), home)
	const user = "me@example.test"
	endedFiles := writeSessionFiles(t, home, "air-ssh-ended")
	liveFiles := writeSessionFiles(t, home, "air-ssh-live")
	startingFiles := writeSessionFiles(t, home, "air-ssh-starting")
	// Recorded no run and its keys are older than the startup timeout: its launch was cut short.
	abandonedFiles := writeSessionFiles(t, home, "air-ssh-abandoned")
	// No scope here: the session may be live in another workspace, so its files stay.
	elsewhereFiles := writeSessionFiles(t, home, "air-ssh-elsewhere")
	otherFiles := writeSessionFiles(t, home, "my-cluster")

	// Once for the scopes, once for the ended session's workspace folder.
	m := identityMeClient(t, user)
	secrets := m.GetMockSecretsAPI()
	secrets.EXPECT().ListScopesAll(mock.Anything).Return([]workspace.SecretScope{
		{Name: user + "-air-ssh-ended-ssh-tunnel-keys"},
		{Name: user + "-air-ssh-live-ssh-tunnel-keys"},
		{Name: user + "-air-ssh-starting-ssh-tunnel-keys"},
		{Name: user + "-air-ssh-abandoned-ssh-tunnel-keys"},
		{Name: "someone@example.test-air-ssh-ended-ssh-tunnel-keys"},
		{Name: user + "-my-cluster-ssh-tunnel-keys"},
	}, nil)
	runID := func(id string) *workspace.GetSecretResponse {
		return &workspace.GetSecretResponse{Value: base64.StdEncoding.EncodeToString([]byte(id))}
	}
	secrets.EXPECT().GetSecret(mock.Anything, workspace.GetSecretRequest{Scope: user + "-air-ssh-ended-ssh-tunnel-keys", Key: "run-id"}).Return(runID("1"), nil)
	secrets.EXPECT().GetSecret(mock.Anything, workspace.GetSecretRequest{Scope: user + "-air-ssh-live-ssh-tunnel-keys", Key: "run-id"}).Return(runID("2"), nil)
	recent := time.Now().Add(-time.Minute).UnixMilli()
	old := time.Now().Add(-2 * time.Hour).UnixMilli()
	listed := map[string][]workspace.SecretMetadata{
		"ended":     {{Key: "client-public-key", LastUpdatedTimestamp: old}, {Key: "run-id", LastUpdatedTimestamp: old}},
		"live":      {{Key: "client-public-key", LastUpdatedTimestamp: recent}, {Key: "run-id", LastUpdatedTimestamp: recent}},
		"starting":  {{Key: "client-public-key", LastUpdatedTimestamp: recent}},
		"abandoned": {{Key: "client-public-key", LastUpdatedTimestamp: old}},
	}
	for name, secretList := range listed {
		secrets.EXPECT().ListSecretsAll(mock.Anything, workspace.ListSecretsRequest{Scope: user + "-air-ssh-" + name + "-ssh-tunnel-keys"}).Return(secretList, nil)
	}
	secrets.EXPECT().GetSecret(mock.Anything, workspace.GetSecretRequest{Scope: user + "-air-ssh-ended-ssh-tunnel-keys", Key: "run-id"}).Return(runID("1"), nil)
	secrets.EXPECT().GetSecret(mock.Anything, workspace.GetSecretRequest{Scope: user + "-air-ssh-live-ssh-tunnel-keys", Key: "run-id"}).Return(runID("2"), nil)
	// The ended session recorded the CLI version whose workspace folder its server wrote; the
	// abandoned one recorded nothing.
	secrets.EXPECT().GetSecret(mock.Anything, workspace.GetSecretRequest{Scope: user + "-air-ssh-ended-ssh-tunnel-keys", Key: "cli-version"}).Return(&workspace.GetSecretResponse{Value: base64.StdEncoding.EncodeToString([]byte("0.300.0"))}, nil)
	secrets.EXPECT().GetSecret(mock.Anything, workspace.GetSecretRequest{Scope: user + "-air-ssh-abandoned-ssh-tunnel-keys", Key: "cli-version"}).Return(nil, databricks.ErrResourceDoesNotExist)
	m.GetMockWorkspaceAPI().EXPECT().Delete(mock.Anything, workspace.Delete{Path: "/Workspace/Users/" + user + "/.databricks/ssh-tunnel/0.300.0/air-ssh-ended", Recursive: true}).Return(nil)
	// Only the ended and the abandoned sessions' scopes are deleted.
	secrets.EXPECT().DeleteScope(mock.Anything, workspace.DeleteScope{Scope: user + "-air-ssh-ended-ssh-tunnel-keys"}).Return(nil)
	secrets.EXPECT().DeleteScope(mock.Anything, workspace.DeleteScope{Scope: user + "-air-ssh-abandoned-ssh-tunnel-keys"}).Return(nil)

	CleanupEndedSessions(ctx, m.WorkspaceClient, "air-ssh-", time.Hour, func(_ context.Context, runID int64) bool { return runID == 1 })

	for _, p := range append(endedFiles, abandonedFiles...) {
		assert.NoFileExists(t, p)
	}
	for _, p := range append(append(append(liveFiles, startingFiles...), otherFiles...), elsewhereFiles...) {
		assert.FileExists(t, p)
	}
}

func TestRecordSessionRun(t *testing.T) {
	m := mocks.NewMockWorkspaceClient(t)
	secrets := m.GetMockSecretsAPI()
	version := secrets.EXPECT().PutSecret(mock.Anything, workspace.PutSecret{Scope: "s", Key: "cli-version", StringValue: build.GetInfo().Version}).Return(nil).Call
	// The run ID goes last, so a scope the cleanup can delete has everything recorded.
	secrets.EXPECT().PutSecret(mock.Anything, workspace.PutSecret{Scope: "s", Key: "run-id", StringValue: "42"}).Return(nil).NotBefore(version)

	require.NoError(t, RecordSessionRun(t.Context(), m.WorkspaceClient, "s", 42))
}

// A scope that can't be deleted keeps its session's local files, which still match it.
func TestCleanupEndedSessionsKeepsFilesOfAScopeItCannotDelete(t *testing.T) {
	home := t.TempDir()
	ctx := env.Set(t.Context(), env.HomeEnvVar(), home)
	const user = "me@example.test"
	files := writeSessionFiles(t, home, "air-ssh-ended")
	m := identityMeClient(t, user)
	secrets := m.GetMockSecretsAPI()
	secrets.EXPECT().ListScopesAll(mock.Anything).Return([]workspace.SecretScope{{Name: user + "-air-ssh-ended-ssh-tunnel-keys"}}, nil)
	secrets.EXPECT().ListSecretsAll(mock.Anything, mock.Anything).Return([]workspace.SecretMetadata{{Key: "run-id", LastUpdatedTimestamp: 1}}, nil)
	secrets.EXPECT().GetSecret(mock.Anything, mock.Anything).Return(&workspace.GetSecretResponse{Value: base64.StdEncoding.EncodeToString([]byte("1"))}, nil)
	secrets.EXPECT().DeleteScope(mock.Anything, mock.Anything).Return(errors.New("permission denied"))

	CleanupEndedSessions(ctx, m.WorkspaceClient, "air-ssh-", time.Hour, func(context.Context, int64) bool { return true })

	for _, p := range files {
		assert.FileExists(t, p)
	}
}

// Without the scope list nothing tells a live session from an ended one, so nothing is deleted.
func TestCleanupEndedSessionsDeletesNothingWithoutTheScopeList(t *testing.T) {
	home := t.TempDir()
	ctx := env.Set(t.Context(), env.HomeEnvVar(), home)
	files := writeSessionFiles(t, home, "air-ssh-live")
	m := identityMeClient(t, "me@example.test")
	m.GetMockSecretsAPI().EXPECT().ListScopesAll(mock.Anything).Return(nil, errors.New("unavailable"))

	CleanupEndedSessions(ctx, m.WorkspaceClient, "air-ssh-", time.Hour, func(context.Context, int64) bool { return true })

	for _, p := range files {
		assert.FileExists(t, p)
	}
}

// The recorded version becomes a path element of a recursive delete, so anything that isn't a CLI
// version deletes nothing.
func TestDeleteSessionWorkspaceFolderRefusesAVersionThatIsNoVersion(t *testing.T) {
	for _, version := range []string{"", "..", "../..", "0.300.0/../..", "latest"} {
		t.Run(version, func(t *testing.T) {
			// No current-user read or Delete expectation: either call fails the test.
			m := mocks.NewMockWorkspaceClient(t)

			deleteSessionWorkspaceFolder(t.Context(), m.WorkspaceClient, version, "air-ssh-1")
		})
	}
}

// A multi-node session's per-node SSH config hosts go with it; another session's stay, including
// one whose name extends this session's.
func TestDeleteSessionLocalFilesRemovesNodeHosts(t *testing.T) {
	home := t.TempDir()
	ctx := env.Set(t.Context(), env.HomeEnvVar(), home)
	ctx = env.Set(ctx, "APPDATA", "")
	files := writeSessionFiles(t, home, "air-ssh-ended")
	configs := filepath.Join(home, ".databricks", "ssh-tunnel-configs")
	for _, host := range []string{"air-ssh-ended-node-1", "air-ssh-ended-node-3", "air-ssh-ended-node-x", "air-ssh-ended-node-01", "air-ssh-other-node-1"} {
		require.NoError(t, os.WriteFile(filepath.Join(configs, host), []byte("x"), 0o600))
	}

	DeleteSessionLocalFiles(ctx, "air-ssh-ended")

	for _, p := range files {
		assert.NoFileExists(t, p)
	}
	assert.NoFileExists(t, filepath.Join(configs, "air-ssh-ended-node-1"))
	assert.NoFileExists(t, filepath.Join(configs, "air-ssh-ended-node-3"))
	assert.FileExists(t, filepath.Join(configs, "air-ssh-ended-node-x"))
	assert.FileExists(t, filepath.Join(configs, "air-ssh-ended-node-01"))
	assert.FileExists(t, filepath.Join(configs, "air-ssh-other-node-1"))
}
