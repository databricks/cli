package keys

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"

	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/service/iam"
	"github.com/databricks/databricks-sdk-go/service/workspace"
)

// keysScopeSuffix ends the name of every keys scope, after the user name.
const keysScopeSuffix = "-ssh-tunnel-keys"

// What each kind of keys scope holds, as scopeRefusedError words it.
const (
	userScopeHolds   = "the keys of all your SSH connections, so none of them can connect until it is deleted"
	legacyScopeHolds = "the keys of this session's SSH server, which an earlier CLI version started"
)

// CreateKeysSecretScope creates or retrieves the secret scope that holds the SSH keys of all
// of the current user's sessions, under the names SessionSecretNames returns.
func CreateKeysSecretScope(ctx context.Context, client *databricks.WorkspaceClient) (string, error) {
	me, err := client.CurrentUser.Me(ctx, iam.MeRequest{})
	if err != nil {
		return "", fmt.Errorf("failed to get current user: %w", err)
	}
	secretScopeName := me.UserName + keysScopeSuffix

	// Do not create the scope if it already exists.
	// We can instead filter out "resource already exists" errors from CreateScope,
	// but that API can also lead to "limit exceeded" errors, even if the scope does actually exist.
	scope, err := client.Secrets.ListSecretsByScope(ctx, secretScopeName)
	if err != nil && !errors.Is(err, databricks.ErrResourceDoesNotExist) {
		return "", fmt.Errorf("failed to check if secret scope %s exists: %w", secretScopeName, err)
	}

	if scope != nil && err == nil {
		if err := checkExistingScope(ctx, client, secretScopeName, me.UserName, userScopeHolds); err != nil {
			return "", err
		}
		return secretScopeName, nil
	}

	createErr := client.Secrets.CreateScope(ctx, workspace.CreateScope{
		Scope: secretScopeName,
	})
	if createErr == nil {
		return secretScopeName, nil
	}
	// A failed create does not show that the scope is missing. Another connection of this user
	// may have created it since the check above. And the service checks the workspace's scope
	// limit before the name, so a full workspace reports the limit for a scope that exists.
	if _, err := client.Secrets.ListSecretsByScope(ctx, secretScopeName); err != nil {
		return "", fmt.Errorf("failed to create secrets scope: %w", createErr)
	}
	if err := checkExistingScope(ctx, client, secretScopeName, me.UserName, userScopeHolds); err != nil {
		return "", err
	}
	return secretScopeName, nil
}

// LegacyKeysSecretScope returns the secret scope that CLI versions before the per-user keys
// scope created for sessionID, with the names of the secrets in it. The scope passes the
// checks CreateKeysSecretScope runs on an existing scope. If there is no such scope, the error
// wraps databricks.ErrResourceDoesNotExist. The CLI only reads this scope.
func LegacyKeysSecretScope(ctx context.Context, client *databricks.WorkspaceClient, sessionID string) (string, SecretNames, error) {
	me, err := client.CurrentUser.Me(ctx, iam.MeRequest{})
	if err != nil {
		return "", SecretNames{}, fmt.Errorf("failed to get current user: %w", err)
	}
	secretScopeName := me.UserName + "-" + sessionID + keysScopeSuffix
	if _, err := client.Secrets.ListSecretsByScope(ctx, secretScopeName); err != nil {
		return "", SecretNames{}, fmt.Errorf("failed to check if secret scope %s exists: %w", secretScopeName, err)
	}
	if err := checkExistingScope(ctx, client, secretScopeName, me.UserName, legacyScopeHolds); err != nil {
		return "", SecretNames{}, err
	}
	return secretScopeName, SecretNames{
		ClientPrivateKey: clientPrivateKeyName,
		ClientPublicKey:  clientPublicKeyName,
		ServerPrivateKey: serverPrivateKeyName,
		ServerPublicKey:  serverPublicKeyName,
	}, nil
}

// checkExistingScope returns an error unless the CLI may use the keys of the existing scope.
// holds says what the scope holds, for the error that refuses it.
func checkExistingScope(ctx context.Context, client *databricks.WorkspaceClient, scope, userName, holds string) error {
	if err := checkScopeBackend(ctx, client, scope, holds); err != nil {
		return err
	}
	return checkScopeOwnership(ctx, client, scope, userName, holds)
}

// checkScopeBackend returns an error unless the existing scope is Databricks-backed. The ACL
// of a scope backed by Azure Key Vault governs only access through Databricks: whoever
// controls the vault can read and replace the keys regardless of it.
func checkScopeBackend(ctx context.Context, client *databricks.WorkspaceClient, scope, holds string) error {
	// The Secrets API has no call that returns a single scope, so find it in the list.
	scopes, err := client.Secrets.ListScopesAll(ctx)
	if err != nil {
		return fmt.Errorf("failed to list secret scopes: %w", err)
	}
	for _, s := range scopes {
		if s.Name != scope {
			continue
		}
		if s.BackendType != workspace.ScopeBackendTypeDatabricks {
			return scopeRefusedError(scope, fmt.Sprintf("is backed by %s (the CLI keeps SSH keys only in a %s-backed scope)", s.BackendType, workspace.ScopeBackendTypeDatabricks), holds)
		}
		return nil
	}
	return fmt.Errorf("secret scope %s is missing from the list of secret scopes", scope)
}

// checkScopeOwnership returns an error unless userName is the only principal with access
// to an existing keys scope: its ACL must have exactly one entry, MANAGE for userName, as the
// service grants to the creator of a scope the CLI creates (CreateScope sets no
// initial_manage_principal). The principal is compared case-insensitively, so a difference in
// case between the stored principal and the user name does not refuse the user's own scope. This keeps other principals from reading or replacing keys while
// the scope is in use. It does not prove who created the scope or wrote its secrets: another
// principal can write keys, grant userName MANAGE and then remove its own entry, and the
// client and server still use the keys the scope holds.
func checkScopeOwnership(ctx context.Context, client *databricks.WorkspaceClient, scope, userName, holds string) error {
	acls, err := client.Secrets.ListAclsAll(ctx, workspace.ListAclsRequest{Scope: scope})
	// Listing ACLs requires MANAGE, so a denial means the user does not own the scope.
	if errors.Is(err, databricks.ErrPermissionDenied) {
		return scopeNotOwnedError(scope, userName, holds)
	}
	if err != nil {
		return fmt.Errorf("failed to list ACLs of secret scope %s: %w", scope, err)
	}
	if len(acls) != 1 || !strings.EqualFold(acls[0].Principal, userName) || acls[0].Permission != workspace.AclPermissionManage {
		return scopeNotOwnedError(scope, userName, holds)
	}
	return nil
}

// scopeNotOwnedError advises deleting the scope and connecting again once no server for the
// session is running. The CLI reuses a running server, which keeps authorizing the client key
// it read at startup, while the recreated scope gets a new client key pair and holds no host
// key to pin, so connecting before that server shuts down fails.
func scopeNotOwnedError(scope, userName, holds string) error {
	return scopeRefusedError(scope, fmt.Sprintf("is not exclusively owned by %s (the scope must grant MANAGE to %s and no access to other principals)", userName, userName), holds)
}

// scopeRefusedError reports that an existing keys scope cannot be reused because of problem,
// with the recovery advice described at scopeNotOwnedError. It has no way around the scope to
// offer: the per-user scope holds the keys of every session, whatever its cluster or name.
func scopeRefusedError(scope, problem, holds string) error {
	return fmt.Errorf("secret scope %s already exists and %s. The scope holds %s. "+
		"Delete the scope with `databricks secrets delete-scope %s` (this needs MANAGE permission on the scope; otherwise ask a workspace admin) "+
		"and connect again. Each connection works again once its SSH server is no longer running: a running server keeps the keys of the deleted scope "+
		"and shuts down --shutdown-delay after its last client disconnects", scope, problem, holds, scope)
}

func GetSecret(ctx context.Context, client *databricks.WorkspaceClient, scope, key string) ([]byte, error) {
	resp, err := client.Secrets.GetSecret(ctx, workspace.GetSecretRequest{
		Scope: scope,
		Key:   key,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to get secret %s from scope %s: %w", key, scope, err)
	}

	value, err := base64.StdEncoding.DecodeString(resp.Value)
	if err != nil {
		return nil, fmt.Errorf("failed to decode secret key from base64: %w", err)
	}
	return value, nil
}

func putSecret(ctx context.Context, client *databricks.WorkspaceClient, scope, key, value string) error {
	err := client.Secrets.PutSecret(ctx, workspace.PutSecret{
		Scope:       scope,
		Key:         key,
		StringValue: value,
	})
	if err != nil {
		return fmt.Errorf("failed to store secret %s in scope %s: %w", key, scope, err)
	}
	return nil
}
