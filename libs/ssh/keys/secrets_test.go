package keys_test

import (
	"context"
	"encoding/base64"
	"errors"
	"net"
	"testing"
	"time"

	"github.com/databricks/cli/libs/iamutil/iamutiltest"
	"github.com/databricks/cli/libs/ssh/keys"
	"github.com/databricks/cli/libs/testserver"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/config"
	"github.com/databricks/databricks-sdk-go/experimental/mocks"
	"github.com/databricks/databricks-sdk-go/service/workspace"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

const (
	testUserName  = "me@example.test"
	testSessionID = "session-1"
	testScopeName = testUserName + "-" + testSessionID + "-ssh-tunnel-keys"
)

// newScopeMock returns a workspace client whose current user is testUserName. The user is read
// through identity/me, which the keys lookup goes through, so a fake server answers it.
func newScopeMock(t *testing.T) *mocks.MockWorkspaceClient {
	iamutiltest.IsolateSCIMFallbackMemo(t)
	m := mocks.NewMockWorkspaceClient(t)
	server := testserver.New(t)
	t.Cleanup(server.Close)
	server.Handle("GET", "/api/2.0/identity/me", func(testserver.Request) any {
		return map[string]any{"user": map[string]any{"user_id": "1", "username": testUserName, "account_user_status": "ACTIVE"}}
	})
	m.WorkspaceClient.Config = &config.Config{Host: server.URL, Token: "token"}
	return m
}

func expectExistingScope(t *testing.T, m *mocks.MockWorkspaceClient, acls []workspace.AclItem, aclErr error) {
	m.GetMockSecretsAPI().EXPECT().ListSecretsByScope(t.Context(), testScopeName).Return(&workspace.ListSecretsResponse{}, nil)
	expectScopeChecks(t, m, acls, aclErr)
}

// expectScopeChecks mocks the calls that check an existing scope, without the existence lookup
// CreateKeysSecretScope makes first.
func expectScopeChecks(t *testing.T, m *mocks.MockWorkspaceClient, acls []workspace.AclItem, aclErr error) {
	secrets := m.GetMockSecretsAPI()
	secrets.EXPECT().ListScopesAll(t.Context()).Return([]workspace.SecretScope{
		{Name: "other-scope", BackendType: workspace.ScopeBackendTypeAzureKeyvault},
		{Name: testScopeName, BackendType: workspace.ScopeBackendTypeDatabricks},
	}, nil)
	secrets.EXPECT().ListAclsAll(t.Context(), workspace.ListAclsRequest{Scope: testScopeName}).Return(acls, aclErr)
}

func TestCreateKeysSecretScopeCreatesMissingScope(t *testing.T) {
	m := newScopeMock(t)
	secrets := m.GetMockSecretsAPI()
	secrets.EXPECT().ListSecretsByScope(t.Context(), testScopeName).Return(nil, &apierr.APIError{
		StatusCode: 404,
		ErrorCode:  "RESOURCE_DOES_NOT_EXIST",
	})
	secrets.EXPECT().CreateScope(mock.Anything, workspace.CreateScope{Scope: testScopeName}).Return(nil)

	scope, err := keys.CreateKeysSecretScope(t.Context(), m.WorkspaceClient, testSessionID, false)
	require.NoError(t, err)
	assert.Equal(t, testScopeName, scope)
}

func TestCreateKeysSecretScopeReusesOwnScope(t *testing.T) {
	tests := []struct {
		name      string
		principal string
	}{
		{
			name:      "principal equals the user name",
			principal: testUserName,
		},
		{
			name:      "principal differs from the user name only by case",
			principal: "Me@Example.TEST",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m := newScopeMock(t)
			expectExistingScope(t, m, []workspace.AclItem{
				{Principal: tc.principal, Permission: workspace.AclPermissionManage},
			}, nil)

			scope, err := keys.CreateKeysSecretScope(t.Context(), m.WorkspaceClient, testSessionID, false)
			require.NoError(t, err)
			assert.Equal(t, testScopeName, scope)
		})
	}
}

func TestCreateKeysSecretScopeRejectsScopeNotExclusivelyOwned(t *testing.T) {
	tests := []struct {
		name string
		acls []workspace.AclItem
	}{
		{
			name: "another principal also has access",
			acls: []workspace.AclItem{
				{Principal: testUserName, Permission: workspace.AclPermissionManage},
				{Principal: "other@example.test", Permission: workspace.AclPermissionRead},
			},
		},
		{
			name: "a group has access",
			acls: []workspace.AclItem{
				{Principal: testUserName, Permission: workspace.AclPermissionManage},
				{Principal: "users", Permission: workspace.AclPermissionWrite},
			},
		},
		{
			name: "user has only READ",
			acls: []workspace.AclItem{
				{Principal: testUserName, Permission: workspace.AclPermissionRead},
			},
		},
		{
			name: "user has only WRITE",
			acls: []workspace.AclItem{
				{Principal: testUserName, Permission: workspace.AclPermissionWrite},
			},
		},
		{
			name: "only another principal has MANAGE",
			acls: []workspace.AclItem{
				{Principal: "other@example.test", Permission: workspace.AclPermissionManage},
			},
		},
		{
			name: "no ACLs",
			acls: []workspace.AclItem{},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m := newScopeMock(t)
			expectExistingScope(t, m, tc.acls, nil)

			_, err := keys.CreateKeysSecretScope(t.Context(), m.WorkspaceClient, testSessionID, false)
			assertScopeNotOwnedError(t, err)
		})
	}
}

// Listing ACLs requires MANAGE, so a user with only READ or WRITE gets PERMISSION_DENIED.
func TestCreateKeysSecretScopeRejectsScopeWhenACLListIsDenied(t *testing.T) {
	m := newScopeMock(t)
	expectExistingScope(t, m, nil, &apierr.APIError{
		StatusCode: 403,
		ErrorCode:  "PERMISSION_DENIED",
	})

	_, err := keys.CreateKeysSecretScope(t.Context(), m.WorkspaceClient, testSessionID, false)
	assertScopeNotOwnedError(t, err)
}

// A different --name gives a serverless connection a different session and so a different
// scope. On a dedicated cluster the session is the cluster ID, so the hint does not apply.
func TestCreateKeysSecretScopeSuggestsOtherNameOnlyOnServerless(t *testing.T) {
	notOwned := []workspace.AclItem{{Principal: "other@example.test", Permission: workspace.AclPermissionManage}}

	m := newScopeMock(t)
	expectExistingScope(t, m, notOwned, nil)
	_, err := keys.CreateKeysSecretScope(t.Context(), m.WorkspaceClient, testSessionID, true)
	require.Error(t, err)
	assert.Equal(t, scopeNotOwnedMessage+". You can instead connect with a different --name", err.Error())

	m = newScopeMock(t)
	expectExistingScope(t, m, notOwned, nil)
	_, err = keys.CreateKeysSecretScope(t.Context(), m.WorkspaceClient, testSessionID, false)
	assertScopeNotOwnedError(t, err)
}

func TestCreateKeysSecretScopeReturnsOtherACLListErrors(t *testing.T) {
	m := newScopeMock(t)
	expectExistingScope(t, m, nil, &apierr.APIError{
		StatusCode: 500,
		ErrorCode:  "INTERNAL_ERROR",
		Message:    "boom",
	})

	_, err := keys.CreateKeysSecretScope(t.Context(), m.WorkspaceClient, testSessionID, false)
	require.Error(t, err)
	assert.Equal(t, "failed to list ACLs of secret scope "+testScopeName+": boom", err.Error())
}

// scopeNotOwnedMessage is the error for a refused scope outside serverless mode. Deleting the
// scope alone is not enough while a server for the session runs: the CLI reuses that server,
// which still authorizes the old client key, and the new scope has no host key to pin.
const scopeNotOwnedMessage = "secret scope " + testScopeName + " already exists and is not exclusively owned by " + testUserName +
	" (the scope must grant MANAGE to " + testUserName + " and no access to other principals). " +
	"Delete the scope with `databricks secrets delete-scope " + testScopeName + "` (this needs MANAGE permission on the scope; otherwise ask a workspace admin) " +
	"and connect again once no SSH server for this session is running: a running server keeps the keys of the deleted scope " +
	"and shuts down --shutdown-delay after its last client disconnects"

func assertScopeNotOwnedError(t *testing.T, err error) {
	t.Helper()
	require.Error(t, err)
	assert.Equal(t, scopeNotOwnedMessage, err.Error())
}

// The ACL of a scope backed by Azure Key Vault does not govern access through the vault, so
// such a scope is refused before its ACL is read. The mock is strict: an ACL list call fails
// the test.
func TestCreateKeysSecretScopeRejectsScopeNotBackedByDatabricks(t *testing.T) {
	m := newScopeMock(t)
	secrets := m.GetMockSecretsAPI()
	secrets.EXPECT().ListSecretsByScope(t.Context(), testScopeName).Return(&workspace.ListSecretsResponse{}, nil)
	secrets.EXPECT().ListScopesAll(t.Context()).Return([]workspace.SecretScope{
		{Name: testScopeName, BackendType: workspace.ScopeBackendTypeAzureKeyvault},
	}, nil)

	_, err := keys.CreateKeysSecretScope(t.Context(), m.WorkspaceClient, testSessionID, false)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "secret scope "+testScopeName+" already exists and is backed by AZURE_KEYVAULT (the CLI keeps SSH keys only in a DATABRICKS-backed scope). Delete the scope with")
}

func TestCreateKeysSecretScopeFailsWhenScopeIsNotListed(t *testing.T) {
	m := newScopeMock(t)
	secrets := m.GetMockSecretsAPI()
	secrets.EXPECT().ListSecretsByScope(t.Context(), testScopeName).Return(&workspace.ListSecretsResponse{}, nil)
	secrets.EXPECT().ListScopesAll(t.Context()).Return([]workspace.SecretScope{
		{Name: "other-scope", BackendType: workspace.ScopeBackendTypeDatabricks},
	}, nil)

	_, err := keys.CreateKeysSecretScope(t.Context(), m.WorkspaceClient, testSessionID, false)
	require.Error(t, err)
	assert.Equal(t, "secret scope "+testScopeName+" is missing from the list of secret scopes", err.Error())
}

func TestCreateNewKeysSecretScopeCreatesScope(t *testing.T) {
	m := newScopeMock(t)
	m.GetMockSecretsAPI().EXPECT().CreateScope(mock.Anything, workspace.CreateScope{Scope: testScopeName}).Return(nil)

	scope, err := keys.CreateNewKeysSecretScope(t.Context(), m.WorkspaceClient, testSessionID)

	require.NoError(t, err)
	assert.Equal(t, testScopeName, scope)
}

func TestCreateNewKeysSecretScopeFinishesAfterCtrlC(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	m := newScopeMock(t)
	// A Ctrl-C mid-create still lets it finish, so the caller learns the name to delete.
	m.GetMockSecretsAPI().EXPECT().CreateScope(mock.Anything, workspace.CreateScope{Scope: testScopeName}).RunAndReturn(func(ctx context.Context, _ workspace.CreateScope) error {
		cancel()
		return ctx.Err()
	})

	scope, err := keys.CreateNewKeysSecretScope(ctx, m.WorkspaceClient, testSessionID)

	require.NoError(t, err)
	assert.Equal(t, testScopeName, scope)
}

func TestCreateNewKeysSecretScopeRefusesExistingScope(t *testing.T) {
	m := newScopeMock(t)
	// Never adopts an existing scope: it could be another session's, and the caller deletes it on failure.
	m.GetMockSecretsAPI().EXPECT().CreateScope(mock.Anything, workspace.CreateScope{Scope: testScopeName}).Return(&apierr.APIError{
		StatusCode: 400,
		ErrorCode:  "RESOURCE_ALREADY_EXISTS",
	})

	_, err := keys.CreateNewKeysSecretScope(t.Context(), m.WorkspaceClient, testSessionID)

	assert.ErrorContains(t, err, "failed to create secret scope "+testScopeName)
}

func TestCheckAndGenerateSSHKeyPairFromSecretsGeneratesMissingPair(t *testing.T) {
	m := mocks.NewMockWorkspaceClient(t)
	secrets := m.GetMockSecretsAPI()
	secrets.EXPECT().GetSecret(t.Context(), workspace.GetSecretRequest{Scope: testScopeName, Key: "client-private-key"}).
		Return(nil, apierr.ErrResourceDoesNotExist)
	var stored []string
	secrets.EXPECT().PutSecret(t.Context(), mock.Anything).RunAndReturn(func(_ context.Context, req workspace.PutSecret) error {
		stored = append(stored, req.Key)
		return nil
	}).Times(2)

	privateKey, publicKey, err := keys.CheckAndGenerateSSHKeyPairFromSecrets(t.Context(), m.WorkspaceClient, testScopeName, "client-private-key", "client-public-key")
	require.NoError(t, err)
	assert.NotEmpty(t, privateKey)
	assert.NotEmpty(t, publicKey)
	assert.Equal(t, []string{"client-private-key", "client-public-key"}, stored)
}

// A failure to read the private key other than its absence, e.g. a read that never reached the
// workspace, must not replace the stored pair.
func TestCheckAndGenerateSSHKeyPairFromSecretsKeepsPairOnReadFailure(t *testing.T) {
	m := mocks.NewMockWorkspaceClient(t)
	readErr := &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connect: network is unreachable")}
	m.GetMockSecretsAPI().EXPECT().GetSecret(t.Context(), workspace.GetSecretRequest{Scope: testScopeName, Key: "client-private-key"}).
		Return(nil, readErr)

	_, _, err := keys.CheckAndGenerateSSHKeyPairFromSecrets(t.Context(), m.WorkspaceClient, testScopeName, "client-private-key", "client-public-key")
	assert.ErrorIs(t, err, readErr)
}

// A reconnect adopts the session's scope: the scope checks run, and nothing is created.
func TestExistingKeysSecretScopeAdoptsOwnScope(t *testing.T) {
	m := newScopeMock(t)
	expectScopeChecks(t, m, []workspace.AclItem{
		{Principal: testUserName, Permission: workspace.AclPermissionManage},
	}, nil)

	scope, err := keys.ExistingKeysSecretScope(t.Context(), m.WorkspaceClient, testSessionID)
	require.NoError(t, err)
	assert.Equal(t, testScopeName, scope)
}

// A reconnect never creates a scope: the server authorized the pair the missing scope held.
func TestExistingKeysSecretScopeFailsWhenScopeIsMissing(t *testing.T) {
	m := newScopeMock(t)
	m.GetMockSecretsAPI().EXPECT().ListScopesAll(t.Context()).Return([]workspace.SecretScope{
		{Name: "other-scope", BackendType: workspace.ScopeBackendTypeDatabricks},
	}, nil)

	_, err := keys.ExistingKeysSecretScope(t.Context(), m.WorkspaceClient, testSessionID)
	assert.ErrorContains(t, err, "secret scope "+testScopeName+" is missing from the list of secret scopes: the session's stored key pair is gone")
	// The caller then tells the user how to stop the session and start a new one.
	assert.ErrorIs(t, err, keys.ErrCannotReconnect)
}

// The scope checks CreateKeysSecretScope applies to an adopted scope apply to a reconnect too.
func TestExistingKeysSecretScopeRejectsScopeNotExclusivelyOwned(t *testing.T) {
	m := newScopeMock(t)
	expectScopeChecks(t, m, []workspace.AclItem{
		{Principal: testUserName, Permission: workspace.AclPermissionManage},
		{Principal: "other@example.test", Permission: workspace.AclPermissionRead},
	}, nil)

	_, err := keys.ExistingKeysSecretScope(t.Context(), m.WorkspaceClient, testSessionID)
	require.Error(t, err)
	// No "fix the ACL" advice: the server keeps authorizing the pair another principal may have read.
	assert.Equal(t, "secret scope "+testScopeName+" is not exclusively owned by "+testUserName+
		" (the scope must grant MANAGE to "+testUserName+" and no access to other principals), so its stored key pair may have been read by someone else: "+
		"this session cannot reconnect", err.Error())
	assert.ErrorIs(t, err, keys.ErrCannotReconnect)
}

// A reconnect reads the pair the session stored, and generates and writes nothing.
func TestExistingSSHKeyPairFromSecretsReadsStoredPair(t *testing.T) {
	m := mocks.NewMockWorkspaceClient(t)
	secrets := m.GetMockSecretsAPI()
	secrets.EXPECT().GetSecret(t.Context(), workspace.GetSecretRequest{Scope: testScopeName, Key: "client-private-key"}).
		Return(&workspace.GetSecretResponse{Value: base64.StdEncoding.EncodeToString([]byte("stored-private"))}, nil)
	secrets.EXPECT().GetSecret(t.Context(), workspace.GetSecretRequest{Scope: testScopeName, Key: "client-public-key"}).
		Return(&workspace.GetSecretResponse{Value: base64.StdEncoding.EncodeToString([]byte("stored-public"))}, nil)

	privateKey, publicKey, err := keys.ExistingSSHKeyPairFromSecrets(t.Context(), m.WorkspaceClient, testScopeName, "client-private-key", "client-public-key")
	require.NoError(t, err)
	assert.Equal(t, []byte("stored-private"), privateKey)
	assert.Equal(t, []byte("stored-public"), publicKey)
}

// A reconnect fails when the stored pair is missing, and never generates one.
func TestExistingSSHKeyPairFromSecretsFailsWithoutGenerating(t *testing.T) {
	m := mocks.NewMockWorkspaceClient(t)
	m.GetMockSecretsAPI().EXPECT().GetSecret(t.Context(), workspace.GetSecretRequest{Scope: testScopeName, Key: "client-private-key"}).
		Return(nil, apierr.ErrResourceDoesNotExist)

	_, _, err := keys.ExistingSSHKeyPairFromSecrets(t.Context(), m.WorkspaceClient, testScopeName, "client-private-key", "client-public-key")
	assert.ErrorContains(t, err, "holds no SSH key pair: the session's stored key pair is gone")
	assert.ErrorIs(t, err, keys.ErrCannotReconnect)
}

func secretValue(s string) *workspace.GetSecretResponse {
	return &workspace.GetSecretResponse{Value: base64.StdEncoding.EncodeToString([]byte(s))}
}

// Another node creates the pair: the private key shows up first, then the public one.
func TestWaitForSSHKeyPairFromSecretsWaitsForBothHalves(t *testing.T) {
	m := mocks.NewMockWorkspaceClient(t)
	secrets := m.GetMockSecretsAPI()
	private := workspace.GetSecretRequest{Scope: testScopeName, Key: "server-private-key"}
	public := workspace.GetSecretRequest{Scope: testScopeName, Key: "server-public-key"}
	secrets.EXPECT().GetSecret(t.Context(), private).Return(nil, apierr.ErrResourceDoesNotExist).Once()
	secrets.EXPECT().GetSecret(t.Context(), private).Return(secretValue("priv"), nil).Twice()
	secrets.EXPECT().GetSecret(t.Context(), public).Return(nil, apierr.ErrResourceDoesNotExist).Once()
	secrets.EXPECT().GetSecret(t.Context(), public).Return(secretValue("pub"), nil).Once()

	privateKey, publicKey, err := keys.WaitForSSHKeyPairFromSecrets(t.Context(), m.WorkspaceClient, testScopeName, "server-private-key", "server-public-key", time.Millisecond)
	require.NoError(t, err)
	assert.Equal(t, "priv", string(privateKey))
	assert.Equal(t, "pub", string(publicKey))
}

func TestWaitForSSHKeyPairFromSecretsReturnsOtherReadFailures(t *testing.T) {
	m := mocks.NewMockWorkspaceClient(t)
	readErr := errors.New("permission denied")
	m.GetMockSecretsAPI().EXPECT().GetSecret(t.Context(), workspace.GetSecretRequest{Scope: testScopeName, Key: "server-private-key"}).
		Return(nil, readErr)

	_, _, err := keys.WaitForSSHKeyPairFromSecrets(t.Context(), m.WorkspaceClient, testScopeName, "server-private-key", "server-public-key", time.Millisecond)
	assert.ErrorIs(t, err, readErr)
}

func TestWaitForSSHKeyPairFromSecretsStopsWithItsContext(t *testing.T) {
	m := mocks.NewMockWorkspaceClient(t)
	ctx, cancel := context.WithCancel(t.Context())
	m.GetMockSecretsAPI().EXPECT().GetSecret(ctx, workspace.GetSecretRequest{Scope: testScopeName, Key: "server-private-key"}).
		RunAndReturn(func(context.Context, workspace.GetSecretRequest) (*workspace.GetSecretResponse, error) {
			cancel()
			return nil, apierr.ErrResourceDoesNotExist
		})

	_, _, err := keys.WaitForSSHKeyPairFromSecrets(ctx, m.WorkspaceClient, testScopeName, "server-private-key", "server-public-key", time.Hour)
	assert.ErrorIs(t, err, context.Canceled)
}
