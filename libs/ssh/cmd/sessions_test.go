package ssh

import (
	"context"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/databricks/cli/internal/build"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/experimental/mocks"
	workspacemocks "github.com/databricks/databricks-sdk-go/experimental/mocks/service/workspace"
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

const (
	testUser      = "me@example.test"
	testKeysScope = testUser + "-ssh-tunnel-keys"
)

// secretOf returns the name of the attach session's secret base.
func secretOf(base, session string) string {
	return base + "-conn-" + session
}

func secretValue(value string) *workspace.GetSecretResponse {
	return &workspace.GetSecretResponse{Value: base64.StdEncoding.EncodeToString([]byte(value))}
}

// expectSessionSecretsDeleted expects the deletes of all of the session's secrets, the run ID last.
func expectSessionSecretsDeleted(secrets *workspacemocks.MockSecretsInterface, session string) {
	var last *mock.Call
	for _, base := range []string{"client-private-key", "client-public-key", "server-private-key", "server-public-key", "cli-version", "run-id"} {
		call := secrets.EXPECT().DeleteSecret(mock.Anything, workspace.DeleteSecret{Scope: testKeysScope, Key: secretOf(base, session)}).Return(nil).Call
		if last != nil {
			call.NotBefore(last)
		}
		last = call
	}
}

func TestCleanupEndedSessions(t *testing.T) {
	home := t.TempDir()
	ctx := env.Set(t.Context(), env.HomeEnvVar(), home)
	endedFiles := writeSessionFiles(t, home, "air-ssh-ended")
	liveFiles := writeSessionFiles(t, home, "air-ssh-live")
	startingFiles := writeSessionFiles(t, home, "air-ssh-starting")
	// Recorded no run and its keys are older than the startup timeout: its launch was cut short.
	abandonedFiles := writeSessionFiles(t, home, "air-ssh-abandoned")
	// No secrets here: the session may be live in another workspace, so its files stay.
	elsewhereFiles := writeSessionFiles(t, home, "air-ssh-elsewhere")
	otherFiles := writeSessionFiles(t, home, "my-cluster")

	m := mocks.NewMockWorkspaceClient(t)
	// Once for the scope, once for the ended session's workspace folder.
	m.GetMockCurrentUserAPI().EXPECT().Me(mock.Anything, iam.MeRequest{}).Return(&iam.User{UserName: testUser}, nil).Twice()
	secrets := m.GetMockSecretsAPI()
	recent := time.Now().Add(-time.Minute).UnixMilli()
	old := time.Now().Add(-2 * time.Hour).UnixMilli()
	secrets.EXPECT().ListSecretsAll(mock.Anything, workspace.ListSecretsRequest{Scope: testKeysScope}).Return([]workspace.SecretMetadata{
		{Key: secretOf("client-public-key", "air-ssh-ended"), LastUpdatedTimestamp: old},
		{Key: secretOf("run-id", "air-ssh-ended"), LastUpdatedTimestamp: old},
		{Key: secretOf("client-public-key", "air-ssh-live"), LastUpdatedTimestamp: old},
		// The age rule reads the session's newest secret.
		{Key: secretOf("server-public-key", "air-ssh-starting"), LastUpdatedTimestamp: recent},
		{Key: secretOf("client-public-key", "air-ssh-starting"), LastUpdatedTimestamp: old},
		{Key: secretOf("run-id", "air-ssh-live"), LastUpdatedTimestamp: recent},
		{Key: secretOf("client-public-key", "air-ssh-abandoned"), LastUpdatedTimestamp: old},
		// The secrets of `ssh connect` sessions, which this cleanup never touches.
		{Key: secretOf("client-public-key", "my-conn"), LastUpdatedTimestamp: old},
		{Key: "client-public-key-cluster-air-ssh-cluster", LastUpdatedTimestamp: old},
	}, nil)
	secrets.EXPECT().GetSecret(mock.Anything, workspace.GetSecretRequest{Scope: testKeysScope, Key: secretOf("run-id", "air-ssh-ended")}).Return(secretValue("1"), nil)
	secrets.EXPECT().GetSecret(mock.Anything, workspace.GetSecretRequest{Scope: testKeysScope, Key: secretOf("run-id", "air-ssh-live")}).Return(secretValue("2"), nil)
	// The ended session recorded the CLI version whose workspace folder its server wrote; the
	// abandoned one recorded nothing.
	secrets.EXPECT().GetSecret(mock.Anything, workspace.GetSecretRequest{Scope: testKeysScope, Key: secretOf("cli-version", "air-ssh-ended")}).Return(secretValue("0.300.0"), nil)
	secrets.EXPECT().GetSecret(mock.Anything, workspace.GetSecretRequest{Scope: testKeysScope, Key: secretOf("cli-version", "air-ssh-abandoned")}).Return(nil, databricks.ErrResourceDoesNotExist)
	m.GetMockWorkspaceAPI().EXPECT().Delete(mock.Anything, workspace.Delete{Path: "/Workspace/Users/" + testUser + "/.databricks/ssh-tunnel/0.300.0/air-ssh-ended", Recursive: true}).Return(nil)
	// Only the ended and the abandoned sessions' secrets are deleted, never the scope.
	expectSessionSecretsDeleted(secrets, "air-ssh-ended")
	expectSessionSecretsDeleted(secrets, "air-ssh-abandoned")

	CleanupEndedSessions(ctx, m.WorkspaceClient, "air-ssh-", time.Hour, func(_ context.Context, runID int64) bool { return runID == 1 })

	for _, p := range append(endedFiles, abandonedFiles...) {
		assert.NoFileExists(t, p)
	}
	for _, p := range append(append(append(liveFiles, startingFiles...), otherFiles...), elsewhereFiles...) {
		assert.FileExists(t, p)
	}
}

// Two sessions record their runs in the one scope without overwriting each other's.
func TestRecordSessionRun(t *testing.T) {
	m := mocks.NewMockWorkspaceClient(t)
	secrets := m.GetMockSecretsAPI()
	for session, runID := range map[string]string{"air-ssh-1": "42", "air-ssh-2": "43"} {
		version := secrets.EXPECT().PutSecret(mock.Anything, workspace.PutSecret{Scope: testKeysScope, Key: secretOf("cli-version", session), StringValue: build.GetInfo().Version}).Return(nil).Call
		// The run ID goes last, so a session the cleanup can delete has everything recorded.
		secrets.EXPECT().PutSecret(mock.Anything, workspace.PutSecret{Scope: testKeysScope, Key: secretOf("run-id", session), StringValue: runID}).Return(nil).NotBefore(version)
	}

	require.NoError(t, RecordSessionRun(t.Context(), m.WorkspaceClient, testKeysScope, "air-ssh-1", 42))
	require.NoError(t, RecordSessionRun(t.Context(), m.WorkspaceClient, testKeysScope, "air-ssh-2", 43))
}

// A session whose secrets can't be deleted keeps its local files, which still match them.
func TestCleanupEndedSessionsKeepsFilesOfSecretsItCannotDelete(t *testing.T) {
	home := t.TempDir()
	ctx := env.Set(t.Context(), env.HomeEnvVar(), home)
	files := writeSessionFiles(t, home, "air-ssh-ended")
	m := mocks.NewMockWorkspaceClient(t)
	m.GetMockCurrentUserAPI().EXPECT().Me(mock.Anything, iam.MeRequest{}).Return(&iam.User{UserName: testUser}, nil)
	secrets := m.GetMockSecretsAPI()
	secrets.EXPECT().ListSecretsAll(mock.Anything, mock.Anything).Return([]workspace.SecretMetadata{{Key: secretOf("run-id", "air-ssh-ended"), LastUpdatedTimestamp: 1}}, nil)
	secrets.EXPECT().GetSecret(mock.Anything, mock.Anything).Return(secretValue("1"), nil)
	// The first failure stops the deletes, so the run ID stays and a later cleanup finds the session.
	secrets.EXPECT().DeleteSecret(mock.Anything, mock.Anything).Return(errors.New("permission denied")).Once()

	CleanupEndedSessions(ctx, m.WorkspaceClient, "air-ssh-", time.Hour, func(context.Context, int64) bool { return true })

	for _, p := range files {
		assert.FileExists(t, p)
	}
}

// Without the scope's secrets nothing tells a live session from an ended one, so nothing is deleted.
func TestCleanupEndedSessionsDeletesNothingWithoutTheSecretList(t *testing.T) {
	for name, listErr := range map[string]error{
		"unavailable": errors.New("unavailable"),
		// A user who never connected has no keys scope.
		"no scope": databricks.ErrResourceDoesNotExist,
	} {
		t.Run(name, func(t *testing.T) {
			home := t.TempDir()
			ctx := env.Set(t.Context(), env.HomeEnvVar(), home)
			files := writeSessionFiles(t, home, "air-ssh-live")
			m := mocks.NewMockWorkspaceClient(t)
			m.GetMockCurrentUserAPI().EXPECT().Me(mock.Anything, iam.MeRequest{}).Return(&iam.User{UserName: testUser}, nil)
			m.GetMockSecretsAPI().EXPECT().ListSecretsAll(mock.Anything, workspace.ListSecretsRequest{Scope: testKeysScope}).Return(nil, listErr)

			CleanupEndedSessions(ctx, m.WorkspaceClient, "air-ssh-", time.Hour, func(context.Context, int64) bool { return true })

			for _, p := range files {
				assert.FileExists(t, p)
			}
		})
	}
}

// The recorded version becomes a path element of a recursive delete, so anything that isn't a CLI
// version deletes nothing.
func TestDeleteSessionWorkspaceFolderRefusesAVersionThatIsNoVersion(t *testing.T) {
	for _, version := range []string{"", "..", "../..", "0.300.0/../..", "latest"} {
		t.Run(version, func(t *testing.T) {
			// No Me or Delete expectation: either call fails the test.
			m := mocks.NewMockWorkspaceClient(t)

			deleteSessionWorkspaceFolder(t.Context(), m.WorkspaceClient, version, "air-ssh-1")
		})
	}
}
