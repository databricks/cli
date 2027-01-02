package ssh

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/iamutil/iamutiltest"
	"github.com/databricks/cli/libs/testserver"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/config"
	"github.com/databricks/databricks-sdk-go/experimental/mocks"
	"github.com/databricks/databricks-sdk-go/service/workspace"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

func runAlive(context.Context) (string, error) { return "", nil }

func TestAttachOptions(t *testing.T) {
	opts, err := attachOptions("dogfood", AttachOptions{ConnectionName: "air-ssh-1a2b", Check: runAlive, Timeout: time.Hour, IDE: "vscode"})

	require.NoError(t, err)
	assert.Equal(t, "air-ssh-1a2b", opts.SessionIdentifier())
	assert.True(t, opts.IsServerlessMode())
	assert.Equal(t, "dogfood", opts.Profile)
	// The key names must be the ones the server reads and writes.
	assert.Equal(t, "client-public-key", opts.ClientPublicKeyName)
	assert.Equal(t, "server-public-key", opts.ServerPublicKeyName)
}

func TestAttachOptionsReconnect(t *testing.T) {
	opts, err := attachOptions("dogfood", AttachOptions{ConnectionName: "air-ssh-1a2b", Check: runAlive, Timeout: time.Hour, ServerVersion: "0.290.0"})

	require.NoError(t, err)
	// The server runs the version that submitted it.
	assert.Equal(t, "0.290.0", opts.ServerVersion)
}

func TestAttachOptionsRejects(t *testing.T) {
	valid := AttachOptions{ConnectionName: "air-ssh-1", Check: runAlive, Timeout: time.Hour}
	for _, tc := range []struct {
		name    string
		modify  func(*AttachOptions)
		wantErr string
	}{
		{
			name:    "no check",
			modify:  func(a *AttachOptions) { a.Check = nil },
			wantErr: "needs a Check",
		},
		{
			// Only a terminal session passes them to ssh, so an IDE session would drop them.
			name: "IDE with ssh arguments",
			modify: func(a *AttachOptions) {
				a.IDE = "vscode"
				a.AdditionalArgs = []string{"-L", "8080:localhost:8080"}
			},
			wantErr: "ssh arguments cannot be used with an IDE session",
		},
		{
			name:    "no timeout",
			modify:  func(a *AttachOptions) { a.Timeout = 0 },
			wantErr: "positive ExternalServerTimeout",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := valid
			tc.modify(&a)
			_, err := attachOptions("", a)
			assert.ErrorContains(t, err, tc.wantErr)
		})
	}
}

func TestAttachInvalidIsNotConnected(t *testing.T) {
	// The caller already started the server, so a rejected option must still count as not connected.
	w := &databricks.WorkspaceClient{Config: &config.Config{}}

	err := Attach(t.Context(), w, AttachOptions{ConnectionName: "air-ssh-1", Check: runAlive})

	require.ErrorContains(t, err, "positive ExternalServerTimeout")
	assert.True(t, IsNotConnected(err))
	assert.False(t, IsNotConnected(errors.New("ssh exited with status 1")))
}

func newSessionKeysMock(t *testing.T) *mocks.MockWorkspaceClient {
	iamutiltest.IsolateSCIMFallbackMemo(t)
	m := mocks.NewMockWorkspaceClient(t)
	server := testserver.New(t)
	t.Cleanup(server.Close)
	server.Handle("GET", "/api/2.0/identity/me", func(testserver.Request) any {
		return map[string]any{"user": map[string]any{"user_id": "1", "username": "me@example.test", "account_user_status": "ACTIVE"}}
	})
	m.WorkspaceClient.Config = &config.Config{Host: server.URL, Token: "token"}
	return m
}

func TestCreateSessionKeysDeletesTheScopeWhenTheKeyFails(t *testing.T) {
	ctx := cmdio.MockDiscard(t.Context())
	m := newSessionKeysMock(t)
	const scope = "me@example.test-air-ssh-1-ssh-tunnel-keys"
	secrets := m.GetMockSecretsAPI()
	secrets.EXPECT().CreateScope(mock.Anything, workspace.CreateScope{Scope: scope}).Return(nil)
	secrets.EXPECT().GetSecret(mock.Anything, mock.Anything).Return(nil, databricks.ErrResourceDoesNotExist)
	secrets.EXPECT().PutSecret(mock.Anything, mock.Anything).Return(errors.New("quota exceeded"))
	// The scope is new and holds no usable key, so nothing may be left behind.
	secrets.EXPECT().DeleteScope(mock.Anything, workspace.DeleteScope{Scope: scope}).Return(nil)

	got, err := CreateSessionKeys(ctx, m.WorkspaceClient, AttachOptions{ConnectionName: "air-ssh-1"})

	require.ErrorContains(t, err, "failed to create the SSH client key")
	assert.Empty(t, got)
}

func TestCreateSessionKeys(t *testing.T) {
	ctx := cmdio.MockDiscard(t.Context())
	m := newSessionKeysMock(t)
	const scope = "me@example.test-air-ssh-1-ssh-tunnel-keys"
	secrets := m.GetMockSecretsAPI()
	secrets.EXPECT().CreateScope(mock.Anything, workspace.CreateScope{Scope: scope}).Return(nil)
	secrets.EXPECT().GetSecret(mock.Anything, mock.Anything).Return(nil, databricks.ErrResourceDoesNotExist)
	secrets.EXPECT().PutSecret(mock.Anything, mock.MatchedBy(func(p workspace.PutSecret) bool { return p.Scope == scope })).Return(nil).Twice()

	got, err := CreateSessionKeys(ctx, m.WorkspaceClient, AttachOptions{ConnectionName: "air-ssh-1"})

	require.NoError(t, err)
	assert.Equal(t, scope, got)
}
