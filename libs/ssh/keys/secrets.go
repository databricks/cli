package keys

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/databricks/cli/libs/log"

	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/service/iam"
	"github.com/databricks/databricks-sdk-go/service/workspace"
)

// keysScopeSuffix ends the name of every keys scope, after the user name.
const keysScopeSuffix = "-ssh-tunnel-keys"

// CreateKeysSecretScope creates or retrieves the secret scope that holds the SSH keys of all
// of the current user's sessions, under the names SessionSecretNames returns.
func CreateKeysSecretScope(ctx context.Context, client *databricks.WorkspaceClient) (string, error) {
	secretScopeName, userName, err := userKeysScope(ctx, client)
	if err != nil {
		return "", err
	}

	// Do not create the scope if it already exists.
	// We can instead filter out "resource already exists" errors from CreateScope,
	// but that API can also lead to "limit exceeded" errors, even if the scope does actually exist.
	scope, err := client.Secrets.ListSecretsByScope(ctx, secretScopeName)
	if err != nil && !errors.Is(err, databricks.ErrResourceDoesNotExist) {
		return "", fmt.Errorf("failed to check if secret scope %s exists: %w", secretScopeName, err)
	}

	if scope != nil && err == nil {
		if err := checkKeysScope(ctx, client, secretScopeName, userName, scopeUseConnect); err != nil {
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
	// may have created it since the check above. And in a workspace that is at its scope limit,
	// the create reports the limit even for a scope that exists.
	if _, err := client.Secrets.ListSecretsByScope(ctx, secretScopeName); err != nil {
		return "", scopeCreateError(ctx, client, userName, createErr)
	}
	if err := checkKeysScope(ctx, client, secretScopeName, userName, scopeUseConnect); err != nil {
		return "", err
	}
	return secretScopeName, nil
}

// ExistingKeysSecretScope returns the user's keys scope, which must already exist and pass the
// checks CreateKeysSecretScope applies to a scope it adopts. It never creates one: the server
// authorized the key pair the session started with, and a scope made now would hold no pair.
// Its refusals never suggest deleting the scope: a deleted scope loses the keys the server authorized.
func ExistingKeysSecretScope(ctx context.Context, client *databricks.WorkspaceClient) (string, error) {
	secretScopeName, userName, err := userKeysScope(ctx, client)
	if err != nil {
		return "", err
	}
	err = checkKeysScope(ctx, client, secretScopeName, userName, scopeUseReconnect)
	if errors.Is(err, errScopeNotFound) {
		return "", fmt.Errorf("%w: %w", err, errStoredKeyPairGone)
	}
	return secretScopeName, err
}

// KeysSecretScopeName returns the name of the current user's keys scope, which may not exist.
func KeysSecretScopeName(ctx context.Context, client *databricks.WorkspaceClient) (string, error) {
	name, _, err := userKeysScope(ctx, client)
	return name, err
}

// userKeysScope returns the current user's keys scope name and the user's name, which the scope
// is named after. All keys-scope functions get the name here, so they can't drift apart.
func userKeysScope(ctx context.Context, client *databricks.WorkspaceClient) (string, string, error) {
	me, err := client.CurrentUser.Me(ctx, iam.MeRequest{})
	if err != nil {
		return "", "", fmt.Errorf("failed to get current user: %w", err)
	}
	return me.UserName + keysScopeSuffix, me.UserName, nil
}

// scopeCreateError wraps the error of a failed scope create. If the user has scopes that CLI
// versions before the per-user keys scope created, one per session, it names them: in a workspace
// at its scope limit, the create fails until a scope is deleted, and the user's own old scopes are
// the ones this version no longer uses.
func scopeCreateError(ctx context.Context, client *databricks.WorkspaceClient, userName string, createErr error) error {
	err := fmt.Errorf("failed to create secrets scope: %w", createErr)
	scopes, listErr := client.Secrets.ListScopesAll(ctx)
	if listErr != nil {
		log.Debugf(ctx, "Failed to list secret scopes to find old SSH keys scopes: %v", listErr)
		return err
	}
	var old []string
	for _, s := range scopes {
		// The per-user scope matches the pattern too, if another connection created it meanwhile.
		if s.Name != userName+keysScopeSuffix && strings.HasPrefix(s.Name, userName+"-") && strings.HasSuffix(s.Name, keysScopeSuffix) {
			old = append(old, s.Name)
		}
	}
	if len(old) == 0 {
		return err
	}
	slices.Sort(old)
	return fmt.Errorf("%w. Earlier CLI versions kept the SSH keys of each connection in a scope of its own, which this version no longer uses: %s. "+
		"If the workspace is at its limit of secret scopes, delete those you no longer need with `databricks secrets delete-scope <scope>` and connect again",
		err, strings.Join(old, ", "))
}

// checkKeysScope returns an error unless the existing keys scope is Databricks-backed and owned by
// userName alone.
func checkKeysScope(ctx context.Context, client *databricks.WorkspaceClient, scope, userName string, use scopeUse) error {
	if err := checkScopeBackend(ctx, client, scope, use); err != nil {
		return err
	}
	return checkScopeOwnership(ctx, client, scope, userName, use)
}

// errScopeNotFound marks a scope missing from the workspace's list of scopes.
var errScopeNotFound = errors.New("is missing from the list of secret scopes")

// checkScopeBackend returns an error unless the existing scope is Databricks-backed. The ACL
// of a scope backed by Azure Key Vault governs only access through Databricks: whoever
// controls the vault can read and replace the keys regardless of it.
func checkScopeBackend(ctx context.Context, client *databricks.WorkspaceClient, scope string, use scopeUse) error {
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
			return scopeRefusedError(scope, fmt.Sprintf("is backed by %s (the CLI keeps SSH keys only in a %s-backed scope)", s.BackendType, workspace.ScopeBackendTypeDatabricks), use)
		}
		return nil
	}
	return fmt.Errorf("secret scope %s %w", scope, errScopeNotFound)
}

// checkScopeOwnership returns an error unless userName is the only principal with access
// to an existing keys scope: its ACL must have exactly one entry, MANAGE for userName, as the
// service grants to the creator of a scope the CLI creates (CreateScope sets no
// initial_manage_principal). The principal is compared case-insensitively, so a difference in
// case between the stored principal and the user name does not refuse the user's own scope. This keeps other principals from reading or replacing keys while
// the scope is in use. It does not prove who created the scope or wrote its secrets: another
// principal can write keys, grant userName MANAGE and then remove its own entry, and the
// client and server still use the keys the scope holds.
func checkScopeOwnership(ctx context.Context, client *databricks.WorkspaceClient, scope, userName string, use scopeUse) error {
	acls, err := client.Secrets.ListAclsAll(ctx, workspace.ListAclsRequest{Scope: scope})
	// Listing ACLs requires MANAGE, so a denial means the user does not own the scope.
	if errors.Is(err, databricks.ErrPermissionDenied) {
		return scopeNotOwnedError(scope, userName, use)
	}
	if err != nil {
		return fmt.Errorf("failed to list ACLs of secret scope %s: %w", scope, err)
	}
	if len(acls) != 1 || !strings.EqualFold(acls[0].Principal, userName) || acls[0].Permission != workspace.AclPermissionManage {
		return scopeNotOwnedError(scope, userName, use)
	}
	return nil
}

// scopeNotOwnedError advises deleting the scope and connecting again once no server for the
// session is running, except for a reconnect: see scopeRefusedError. The CLI reuses a running
// server, which keeps authorizing the client key it read at startup, while the recreated scope
// gets a new client key pair and holds no host key to pin, so connecting before that server shuts
// down fails.
func scopeNotOwnedError(scope, userName string, use scopeUse) error {
	return scopeRefusedError(scope, fmt.Sprintf("is not exclusively owned by %s (the scope must grant MANAGE to %s and no access to other principals)", userName, userName), use)
}

// scopeUse is what an existing keys scope is needed for, which sets the advice a refusal gives.
type scopeUse int

const (
	// scopeUseConnect is a connect that may create the session's keys.
	scopeUseConnect scopeUse = iota
	// scopeUseReconnect is `air ssh --run`, whose server still authorizes the keys the scope holds.
	scopeUseReconnect
)

// ErrCannotReconnect marks a reconnect that can't reach its session with the stored key pair: the
// pair is gone, or its scope failed the checks. The session has to be stopped and a new one
// started; the caller, which knows how its sessions are stopped, adds the commands.
var ErrCannotReconnect = errors.New("this session cannot reconnect")

// errStoredKeyPairGone is a reconnect whose session no longer holds the pair its server authorized.
var errStoredKeyPairGone = fmt.Errorf("the session's stored key pair is gone, so this client can't authenticate to its server: %w", ErrCannotReconnect)

// scopeRefusedError reports that an existing keys scope cannot be reused because of problem. For
// a connect it gives the recovery advice described at scopeNotOwnedError, with no way around the
// scope to offer: the per-user scope holds the keys of every session, whatever its cluster or
// name. A reconnect's scope must not be deleted while its server runs, so a reconnect is advised
// to stop the session and start a new one instead.
func scopeRefusedError(scope, problem string, use scopeUse) error {
	if use == scopeUseReconnect {
		// Not "fix the scope": the running server keeps authorizing the pair the scope held at
		// startup, which another principal may already have read, so only a new session is safe.
		return fmt.Errorf("secret scope %s %s, so its stored key pair may have been read by someone else: %w", scope, problem, ErrCannotReconnect)
	}
	return fmt.Errorf("secret scope %s already exists and %s. The scope holds the keys of all your SSH connections, so none of them can connect until it is deleted. "+
		"Delete the scope with `databricks secrets delete-scope %s` (this needs MANAGE permission on the scope; otherwise ask a workspace admin) "+
		"and connect again. Each connection works again once its SSH server is no longer running: a running server keeps the keys of the deleted scope "+
		"and shuts down --shutdown-delay after its last client disconnects", scope, problem, scope)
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

// PutSecret stores value under key in scope.
func PutSecret(ctx context.Context, client *databricks.WorkspaceClient, scope, key, value string) error {
	return putSecret(ctx, client, scope, key, value)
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
