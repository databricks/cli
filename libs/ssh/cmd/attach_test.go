package ssh

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/config"
	"github.com/databricks/databricks-sdk-go/experimental/mocks"
	"github.com/databricks/databricks-sdk-go/service/iam"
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

const (
	attachUserName = "me@example.test"
	attachScope    = "me@example.test-ssh-tunnel-keys"
)

// newAttachScopeMock expects CreateSessionKeys to create the user's keys scope.
func newAttachScopeMock(t *testing.T) *mocks.MockWorkspaceClient {
	m := mocks.NewMockWorkspaceClient(t)
	m.WorkspaceClient.Config = &config.Config{}
	m.GetMockCurrentUserAPI().EXPECT().Me(mock.Anything, iam.MeRequest{}).Return(&iam.User{UserName: attachUserName}, nil)
	secrets := m.GetMockSecretsAPI()
	secrets.EXPECT().ListSecretsByScope(mock.Anything, attachScope).Return(nil, databricks.ErrResourceDoesNotExist)
	secrets.EXPECT().CreateScope(mock.Anything, workspace.CreateScope{Scope: attachScope}).Return(nil)
	return m
}

func TestCreateSessionKeysDeletesTheSessionSecretsWhenTheKeyFails(t *testing.T) {
	ctx := cmdio.MockDiscard(t.Context())
	m := newAttachScopeMock(t)
	secrets := m.GetMockSecretsAPI()
	secrets.EXPECT().GetSecret(mock.Anything, mock.Anything).Return(nil, databricks.ErrResourceDoesNotExist)
	secrets.EXPECT().PutSecret(mock.Anything, mock.Anything).Return(errors.New("quota exceeded"))
	// The scope holds the keys of the user's other sessions, so only this session's secrets go.
	// The mock is strict: a DeleteScope call fails the test.
	var deleted []string
	secrets.EXPECT().DeleteSecret(mock.Anything, mock.MatchedBy(func(d workspace.DeleteSecret) bool { return d.Scope == attachScope })).
		RunAndReturn(func(_ context.Context, d workspace.DeleteSecret) error {
			deleted = append(deleted, d.Key)
			return databricks.ErrResourceDoesNotExist
		})

	got, err := CreateSessionKeys(ctx, m.WorkspaceClient, AttachOptions{ConnectionName: "air-ssh-1"})

	require.ErrorContains(t, err, "failed to create the SSH client key")
	assert.Equal(t, SessionKeys{}, got)
	assert.Equal(t, []string{
		"client-private-key-conn-air-ssh-1",
		"client-public-key-conn-air-ssh-1",
		"server-private-key-conn-air-ssh-1",
		"server-public-key-conn-air-ssh-1",
		"cli-version-conn-air-ssh-1",
		"run-id-conn-air-ssh-1",
	}, deleted)
}

func TestCreateSessionKeys(t *testing.T) {
	ctx := cmdio.MockDiscard(t.Context())
	m := newAttachScopeMock(t)
	secrets := m.GetMockSecretsAPI()
	secrets.EXPECT().GetSecret(mock.Anything, mock.Anything).Return(nil, databricks.ErrResourceDoesNotExist)
	// The names Run reads for a serverless connection of this name, which the caller's server uses.
	var stored []string
	secrets.EXPECT().PutSecret(mock.Anything, mock.MatchedBy(func(p workspace.PutSecret) bool { return p.Scope == attachScope })).
		RunAndReturn(func(_ context.Context, p workspace.PutSecret) error {
			stored = append(stored, p.Key)
			return nil
		})

	got, err := CreateSessionKeys(ctx, m.WorkspaceClient, AttachOptions{ConnectionName: "air-ssh-1"})

	require.NoError(t, err)
	assert.Equal(t, SessionKeys{Scope: attachScope, AuthorizedKeySecretName: "client-public-key-conn-air-ssh-1"}, got)
	assert.ElementsMatch(t, []string{"client-private-key-conn-air-ssh-1", "client-public-key-conn-air-ssh-1"}, stored)
}
