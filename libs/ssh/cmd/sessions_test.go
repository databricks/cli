package ssh

import (
	"context"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/databricks/cli/libs/env"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/experimental/mocks"
	"github.com/databricks/databricks-sdk-go/service/iam"
	"github.com/databricks/databricks-sdk-go/service/workspace"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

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
	// Its scope is already gone, for example deleted from another machine.
	orphanFiles := writeSessionFiles(t, home, "air-ssh-orphan")
	otherFiles := writeSessionFiles(t, home, "my-cluster")

	m := mocks.NewMockWorkspaceClient(t)
	m.GetMockCurrentUserAPI().EXPECT().Me(mock.Anything, iam.MeRequest{}).Return(&iam.User{UserName: user}, nil)
	secrets := m.GetMockSecretsAPI()
	secrets.EXPECT().ListScopesAll(mock.Anything).Return([]workspace.SecretScope{
		{Name: user + "-air-ssh-ended-ssh-tunnel-keys"},
		{Name: user + "-air-ssh-live-ssh-tunnel-keys"},
		{Name: user + "-air-ssh-starting-ssh-tunnel-keys"},
		{Name: "someone@example.test-air-ssh-ended-ssh-tunnel-keys"},
		{Name: user + "-my-cluster-ssh-tunnel-keys"},
	}, nil)
	runID := func(id string) *workspace.GetSecretResponse {
		return &workspace.GetSecretResponse{Value: base64.StdEncoding.EncodeToString([]byte(id))}
	}
	secrets.EXPECT().GetSecret(mock.Anything, workspace.GetSecretRequest{Scope: user + "-air-ssh-ended-ssh-tunnel-keys", Key: "run-id"}).Return(runID("1"), nil)
	secrets.EXPECT().GetSecret(mock.Anything, workspace.GetSecretRequest{Scope: user + "-air-ssh-live-ssh-tunnel-keys", Key: "run-id"}).Return(runID("2"), nil)
	secrets.EXPECT().GetSecret(mock.Anything, workspace.GetSecretRequest{Scope: user + "-air-ssh-starting-ssh-tunnel-keys", Key: "run-id"}).Return(nil, databricks.ErrResourceDoesNotExist)
	// Only the ended session's scope is deleted.
	secrets.EXPECT().DeleteScope(mock.Anything, workspace.DeleteScope{Scope: user + "-air-ssh-ended-ssh-tunnel-keys"}).Return(nil)

	CleanupEndedSessions(ctx, m.WorkspaceClient, "air-ssh-", func(_ context.Context, runID int64) bool { return runID == 1 })

	for _, p := range append(endedFiles, orphanFiles...) {
		assert.NoFileExists(t, p)
	}
	for _, p := range append(append(liveFiles, startingFiles...), otherFiles...) {
		assert.FileExists(t, p)
	}
}

func TestRecordSessionRun(t *testing.T) {
	m := mocks.NewMockWorkspaceClient(t)
	secrets := m.GetMockSecretsAPI()
	keep := secrets.EXPECT().PutSecret(mock.Anything, workspace.PutSecret{Scope: "s", Key: "keep-run", StringValue: "true"}).Return(nil).Call
	// The run ID goes last, so a scope the cleanup can delete has everything recorded.
	secrets.EXPECT().PutSecret(mock.Anything, workspace.PutSecret{Scope: "s", Key: "run-id", StringValue: "42"}).Return(nil).NotBefore(keep)

	require.NoError(t, RecordSessionRun(t.Context(), m.WorkspaceClient, "s", 42, true))
}

// A scope that can't be deleted keeps its session's local files, which still match it.
func TestCleanupEndedSessionsKeepsFilesOfAScopeItCannotDelete(t *testing.T) {
	home := t.TempDir()
	ctx := env.Set(t.Context(), env.HomeEnvVar(), home)
	const user = "me@example.test"
	files := writeSessionFiles(t, home, "air-ssh-ended")
	m := mocks.NewMockWorkspaceClient(t)
	m.GetMockCurrentUserAPI().EXPECT().Me(mock.Anything, iam.MeRequest{}).Return(&iam.User{UserName: user}, nil)
	secrets := m.GetMockSecretsAPI()
	secrets.EXPECT().ListScopesAll(mock.Anything).Return([]workspace.SecretScope{{Name: user + "-air-ssh-ended-ssh-tunnel-keys"}}, nil)
	secrets.EXPECT().GetSecret(mock.Anything, mock.Anything).Return(&workspace.GetSecretResponse{Value: base64.StdEncoding.EncodeToString([]byte("1"))}, nil)
	secrets.EXPECT().DeleteScope(mock.Anything, mock.Anything).Return(errors.New("permission denied"))

	CleanupEndedSessions(ctx, m.WorkspaceClient, "air-ssh-", func(context.Context, int64) bool { return true })

	for _, p := range files {
		assert.FileExists(t, p)
	}
}

// Without the scope list nothing tells a live session from an ended one, so nothing is deleted.
func TestCleanupEndedSessionsDeletesNothingWithoutTheScopeList(t *testing.T) {
	home := t.TempDir()
	ctx := env.Set(t.Context(), env.HomeEnvVar(), home)
	files := writeSessionFiles(t, home, "air-ssh-live")
	m := mocks.NewMockWorkspaceClient(t)
	m.GetMockCurrentUserAPI().EXPECT().Me(mock.Anything, iam.MeRequest{}).Return(&iam.User{UserName: "me@example.test"}, nil)
	m.GetMockSecretsAPI().EXPECT().ListScopesAll(mock.Anything).Return(nil, errors.New("unavailable"))

	CleanupEndedSessions(ctx, m.WorkspaceClient, "air-ssh-", func(context.Context, int64) bool { return true })

	for _, p := range files {
		assert.FileExists(t, p)
	}
}
