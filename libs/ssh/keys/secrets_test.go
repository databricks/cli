package keys_test

import (
	"context"
	"errors"
	"net"
	"testing"

	"github.com/databricks/cli/libs/ssh/keys"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/experimental/mocks"
	"github.com/databricks/databricks-sdk-go/service/iam"
	"github.com/databricks/databricks-sdk-go/service/workspace"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

const (
	testUserName  = "me@example.test"
	testSessionID = "session-1"
	// The scope holds the keys of every session of the user, so its name has no session in it.
	testScopeName = testUserName + "-ssh-tunnel-keys"
	// The scope CLI versions before the per-user scope created for testSessionID.
	testLegacyScopeName = testUserName + "-" + testSessionID + "-ssh-tunnel-keys"
)

func newScopeMock(t *testing.T) *mocks.MockWorkspaceClient {
	m := mocks.NewMockWorkspaceClient(t)
	m.GetMockCurrentUserAPI().EXPECT().Me(t.Context(), iam.MeRequest{}).Return(&iam.User{UserName: testUserName}, nil)
	return m
}

func expectExistingScope(t *testing.T, m *mocks.MockWorkspaceClient, acls []workspace.AclItem, aclErr error) {
	m.GetMockSecretsAPI().EXPECT().ListSecretsByScope(t.Context(), testScopeName).Return(&workspace.ListSecretsResponse{}, nil)
	expectScopeChecks(t, m, testScopeName, acls, aclErr)
}

// expectScopeChecks sets up the calls that check the backend and the ACL of an existing scope.
func expectScopeChecks(t *testing.T, m *mocks.MockWorkspaceClient, scope string, acls []workspace.AclItem, aclErr error) {
	secrets := m.GetMockSecretsAPI()
	secrets.EXPECT().ListScopesAll(t.Context()).Return([]workspace.SecretScope{
		{Name: "other-scope", BackendType: workspace.ScopeBackendTypeAzureKeyvault},
		{Name: scope, BackendType: workspace.ScopeBackendTypeDatabricks},
	}, nil)
	secrets.EXPECT().ListAclsAll(t.Context(), workspace.ListAclsRequest{Scope: scope}).Return(acls, aclErr)
}

var (
	errScopeMissing = &apierr.APIError{StatusCode: 404, ErrorCode: "RESOURCE_DOES_NOT_EXIST"}
	ownACL          = []workspace.AclItem{{Principal: testUserName, Permission: workspace.AclPermissionManage}}
	notOwnedACL     = []workspace.AclItem{{Principal: "other@example.test", Permission: workspace.AclPermissionManage}}
)

func TestCreateKeysSecretScopeCreatesMissingScope(t *testing.T) {
	m := newScopeMock(t)
	secrets := m.GetMockSecretsAPI()
	secrets.EXPECT().ListSecretsByScope(t.Context(), testScopeName).Return(nil, errScopeMissing)
	secrets.EXPECT().CreateScope(t.Context(), workspace.CreateScope{Scope: testScopeName}).Return(nil)

	scope, err := keys.CreateKeysSecretScope(t.Context(), m.WorkspaceClient)
	require.NoError(t, err)
	assert.Equal(t, testScopeName, scope)
}

// A failed create does not show that the scope is missing, so the scope is looked up again
// and, if it is there now, checked and used like any existing scope.
func TestCreateKeysSecretScopeUsesScopeThatExistsAfterFailedCreate(t *testing.T) {
	tests := []struct {
		name      string
		createErr error
	}{
		{
			// Another connection of the same user created the scope between the lookup and the create.
			name:      "created concurrently",
			createErr: &apierr.APIError{StatusCode: 400, ErrorCode: "RESOURCE_ALREADY_EXISTS"},
		},
		{
			// In a workspace at its scope limit the create reports the limit even for a scope
			// that exists, which is the answer here if that concurrent create filled the workspace.
			name:      "limit reported for an existing scope",
			createErr: &apierr.APIError{StatusCode: 400, ErrorCode: "RESOURCE_LIMIT_EXCEEDED"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m := newScopeMock(t)
			secrets := m.GetMockSecretsAPI()
			secrets.EXPECT().ListSecretsByScope(t.Context(), testScopeName).Return(nil, errScopeMissing).Once()
			secrets.EXPECT().CreateScope(t.Context(), workspace.CreateScope{Scope: testScopeName}).Return(tc.createErr)
			secrets.EXPECT().ListSecretsByScope(t.Context(), testScopeName).Return(&workspace.ListSecretsResponse{}, nil).Once()
			expectScopeChecks(t, m, testScopeName, ownACL, nil)

			scope, err := keys.CreateKeysSecretScope(t.Context(), m.WorkspaceClient)
			require.NoError(t, err)
			assert.Equal(t, testScopeName, scope)
		})
	}
}

// The scope that turned up after a failed create gets the same checks as one found up front.
func TestCreateKeysSecretScopeChecksScopeThatExistsAfterFailedCreate(t *testing.T) {
	m := newScopeMock(t)
	secrets := m.GetMockSecretsAPI()
	secrets.EXPECT().ListSecretsByScope(t.Context(), testScopeName).Return(nil, errScopeMissing).Once()
	secrets.EXPECT().CreateScope(t.Context(), workspace.CreateScope{Scope: testScopeName}).
		Return(&apierr.APIError{StatusCode: 400, ErrorCode: "RESOURCE_ALREADY_EXISTS"})
	secrets.EXPECT().ListSecretsByScope(t.Context(), testScopeName).Return(&workspace.ListSecretsResponse{}, nil).Once()
	expectScopeChecks(t, m, testScopeName, notOwnedACL, nil)

	_, err := keys.CreateKeysSecretScope(t.Context(), m.WorkspaceClient)
	assertScopeNotOwnedError(t, err)
}

func TestCreateKeysSecretScopeReturnsCreateErrorWhenScopeIsStillMissing(t *testing.T) {
	createErr := &apierr.APIError{StatusCode: 400, ErrorCode: "RESOURCE_LIMIT_EXCEEDED", Message: "scope limit reached"}
	m := newScopeMock(t)
	secrets := m.GetMockSecretsAPI()
	secrets.EXPECT().ListSecretsByScope(t.Context(), testScopeName).Return(nil, errScopeMissing).Twice()
	secrets.EXPECT().CreateScope(t.Context(), workspace.CreateScope{Scope: testScopeName}).Return(createErr)

	_, err := keys.CreateKeysSecretScope(t.Context(), m.WorkspaceClient)
	require.ErrorIs(t, err, createErr)
	assert.Equal(t, "failed to create secrets scope: scope limit reached", err.Error())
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

			scope, err := keys.CreateKeysSecretScope(t.Context(), m.WorkspaceClient)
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

			_, err := keys.CreateKeysSecretScope(t.Context(), m.WorkspaceClient)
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

	_, err := keys.CreateKeysSecretScope(t.Context(), m.WorkspaceClient)
	assertScopeNotOwnedError(t, err)
}

func TestCreateKeysSecretScopeReturnsOtherACLListErrors(t *testing.T) {
	m := newScopeMock(t)
	expectExistingScope(t, m, nil, &apierr.APIError{
		StatusCode: 500,
		ErrorCode:  "INTERNAL_ERROR",
		Message:    "boom",
	})

	_, err := keys.CreateKeysSecretScope(t.Context(), m.WorkspaceClient)
	require.Error(t, err)
	assert.Equal(t, "failed to list ACLs of secret scope "+testScopeName+": boom", err.Error())
}

// scopeNotOwnedMessage is the error for a refused per-user scope. It offers no other connection
// name to try: the scope holds the keys of every session. Deleting the scope alone is not
// enough while a server for a session runs: the CLI reuses that server, which still authorizes
// the old client key, and the new scope has no host key to pin.
const scopeNotOwnedMessage = "secret scope " + testScopeName + " already exists and is not exclusively owned by " + testUserName +
	" (the scope must grant MANAGE to " + testUserName + " and no access to other principals). " +
	"The scope holds the keys of all your SSH connections, so none of them can connect until it is deleted. " +
	scopeDeleteAdvicePrefix + testScopeName + scopeDeleteAdviceSuffix

// The recovery advice of every refusal, around the name of the scope to delete.
const (
	scopeDeleteAdvicePrefix = "Delete the scope with `databricks secrets delete-scope "
	scopeDeleteAdviceSuffix = "` (this needs MANAGE permission on the scope; otherwise ask a workspace admin) " +
		"and connect again. Each connection works again once its SSH server is no longer running: a running server keeps the keys of the deleted scope " +
		"and shuts down --shutdown-delay after its last client disconnects"
)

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

	_, err := keys.CreateKeysSecretScope(t.Context(), m.WorkspaceClient)
	require.Error(t, err)
	assert.Equal(t, "secret scope "+testScopeName+" already exists and is backed by AZURE_KEYVAULT (the CLI keeps SSH keys only in a DATABRICKS-backed scope). "+
		"The scope holds the keys of all your SSH connections, so none of them can connect until it is deleted. "+
		scopeDeleteAdvicePrefix+testScopeName+scopeDeleteAdviceSuffix, err.Error())
}

func TestCreateKeysSecretScopeFailsWhenScopeIsNotListed(t *testing.T) {
	m := newScopeMock(t)
	secrets := m.GetMockSecretsAPI()
	secrets.EXPECT().ListSecretsByScope(t.Context(), testScopeName).Return(&workspace.ListSecretsResponse{}, nil)
	secrets.EXPECT().ListScopesAll(t.Context()).Return([]workspace.SecretScope{
		{Name: "other-scope", BackendType: workspace.ScopeBackendTypeDatabricks},
	}, nil)

	_, err := keys.CreateKeysSecretScope(t.Context(), m.WorkspaceClient)
	require.Error(t, err)
	assert.Equal(t, "secret scope "+testScopeName+" is missing from the list of secret scopes", err.Error())
}

// A scope of a CLI version before the per-user scope holds the keys of one session under
// names without a session in them.
func TestLegacyKeysSecretScope(t *testing.T) {
	m := newScopeMock(t)
	m.GetMockSecretsAPI().EXPECT().ListSecretsByScope(t.Context(), testLegacyScopeName).Return(&workspace.ListSecretsResponse{}, nil)
	expectScopeChecks(t, m, testLegacyScopeName, ownACL, nil)

	scope, names, err := keys.LegacyKeysSecretScope(t.Context(), m.WorkspaceClient, testSessionID)
	require.NoError(t, err)
	assert.Equal(t, testLegacyScopeName, scope)
	assert.Equal(t, keys.SecretNames{
		ClientPrivateKey: "client-private-key",
		ClientPublicKey:  "client-public-key",
		ServerPrivateKey: "server-private-key",
		ServerPublicKey:  "server-public-key",
	}, names)
}

// The mock is strict: creating the missing scope fails the test.
func TestLegacyKeysSecretScopeReportsMissingScope(t *testing.T) {
	m := newScopeMock(t)
	m.GetMockSecretsAPI().EXPECT().ListSecretsByScope(t.Context(), testLegacyScopeName).Return(nil, errScopeMissing)

	_, _, err := keys.LegacyKeysSecretScope(t.Context(), m.WorkspaceClient, testSessionID)
	assert.ErrorIs(t, err, databricks.ErrResourceDoesNotExist)
}

// The keys of a legacy scope are used only if it passes the checks of the per-user scope.
func TestLegacyKeysSecretScopeRejectsScopeNotExclusivelyOwned(t *testing.T) {
	m := newScopeMock(t)
	m.GetMockSecretsAPI().EXPECT().ListSecretsByScope(t.Context(), testLegacyScopeName).Return(&workspace.ListSecretsResponse{}, nil)
	expectScopeChecks(t, m, testLegacyScopeName, notOwnedACL, nil)

	_, _, err := keys.LegacyKeysSecretScope(t.Context(), m.WorkspaceClient, testSessionID)
	require.Error(t, err)
	assert.Equal(t, "secret scope "+testLegacyScopeName+" already exists and is not exclusively owned by "+testUserName+
		" (the scope must grant MANAGE to "+testUserName+" and no access to other principals). "+
		"The scope holds the keys of this session's SSH server, which an earlier CLI version started. "+
		scopeDeleteAdvicePrefix+testLegacyScopeName+scopeDeleteAdviceSuffix, err.Error())
}

// The mock is strict: a write to the scope fails the test.
func TestGetSSHKeyPairFromSecretsReportsMissingKey(t *testing.T) {
	m := mocks.NewMockWorkspaceClient(t)
	m.GetMockSecretsAPI().EXPECT().GetSecret(t.Context(), workspace.GetSecretRequest{Scope: testScopeName, Key: "client-private-key"}).
		Return(nil, apierr.ErrResourceDoesNotExist)

	_, _, err := keys.GetSSHKeyPairFromSecrets(t.Context(), m.WorkspaceClient, testScopeName, "client-private-key", "client-public-key")
	assert.ErrorIs(t, err, databricks.ErrResourceDoesNotExist)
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
