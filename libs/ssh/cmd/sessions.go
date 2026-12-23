package ssh

import (
	"context"
	"errors"
	"os"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/databricks/cli/internal/build"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/ssh/internal/vscode"
	sshWorkspace "github.com/databricks/cli/libs/ssh/internal/workspace"
	"github.com/databricks/cli/libs/ssh/keys"
	"github.com/databricks/cli/libs/ssh/sshconfig"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/service/iam"
	"github.com/databricks/databricks-sdk-go/service/workspace"
	"golang.org/x/mod/semver"
)

// The secrets, in a session's scope, that name the run serving the session and the CLI version its
// server runs, which names the session's workspace folder.
const (
	sessionRunIDKey      = "run-id"
	sessionCLIVersionKey = "cli-version"
)

const sessionCleanupTimeout = 30 * time.Second

// RecordSessionRun stores the ID of the run that serves the session in the session's scope, so
// CleanupEndedSessions can tell, from any machine, when the session is over, and the CLI version
// its server runs, so the cleanup can find the session's workspace folder.
//
//deadcode:allow called by `air ssh` in cmd/air
func RecordSessionRun(ctx context.Context, w *databricks.WorkspaceClient, scope string, runID int64) error {
	if err := keys.PutSecret(ctx, w, scope, sessionCLIVersionKey, build.GetInfo().Version); err != nil {
		return err
	}
	// Last: a scope with a run ID is one the cleanup may delete, so it holds everything recorded.
	return keys.PutSecret(ctx, w, scope, sessionRunIDKey, strconv.FormatInt(runID, 10))
}

// CleanupEndedSessions deletes what the caller's earlier sessions named prefix* left behind once
// their runs have ended: the secret scope, and the key pair, known_hosts file and SSH config host
// this machine wrote for it. ended reports whether a run has ended. A scope with no recorded run
// is kept while its session may still be starting, and counts as ended once its keys are older
// than unrecordedAfter: its launch was cut short before it recorded a run, since a launch that
// can't record its run stops it. Local files are deleted only with a scope
// found here: the local paths name no workspace or user, so a file with no scope in this
// workspace may belong to a live session elsewhere. Best effort, and bounded in time; a file that
// can't be removed (on Windows, one a running ssh holds open) is logged.
//
//deadcode:allow called by `air ssh` in cmd/air
func CleanupEndedSessions(ctx context.Context, w *databricks.WorkspaceClient, prefix string, unrecordedAfter time.Duration, ended func(ctx context.Context, runID int64) bool) {
	ctx, cancel := context.WithTimeout(ctx, sessionCleanupTimeout)
	defer cancel()
	me, err := w.CurrentUser.Me(ctx, iam.MeRequest{})
	if err != nil {
		log.Debugf(ctx, "Failed to read the current user, so no ended session is cleaned up: %v", err)
		return
	}
	scopes, err := w.Secrets.ListScopesAll(ctx)
	if err != nil {
		log.Debugf(ctx, "Failed to list secret scopes, so no ended session is cleaned up: %v", err)
		return
	}
	for _, scope := range scopes {
		session, ok := sessionOfScope(scope.Name, me.UserName, prefix)
		if !ok || !sessionEnded(ctx, w, scope.Name, unrecordedAfter, ended) {
			continue
		}
		// Read before the scope goes: the folder is named by the version the scope records.
		version := recordedCLIVersion(ctx, w, scope.Name)
		if err := w.Secrets.DeleteScope(ctx, workspace.DeleteScope{Scope: scope.Name}); err != nil {
			log.Debugf(ctx, "Failed to delete secret scope %s of an ended session: %v", scope.Name, err)
			continue
		}
		deleteSessionWorkspaceFolder(ctx, w, version, session)
		DeleteSessionLocalFiles(ctx, session)
	}
}

// deleteSessionWorkspaceFolder deletes the folder the session's server writes its metadata to,
// under the CLI version recorded in scope. Read before the scope is deleted. Best effort.
func deleteSessionWorkspaceFolder(ctx context.Context, w *databricks.WorkspaceClient, version, session string) {
	// The version becomes a path element of a recursive delete, so only a version string is
	// accepted: anything else, such as "..", could reach outside the session's folder.
	if !semver.IsValid("v"+version) || path.Base(version) != version {
		if version != "" {
			log.Debugf(ctx, "Not deleting the workspace folder of session %s: %q is not a CLI version", session, version)
		}
		return
	}
	dir, err := sshWorkspace.GetWorkspaceContentDir(ctx, w, version, session)
	if err != nil {
		log.Debugf(ctx, "Failed to find the workspace folder of session %s: %v", session, err)
		return
	}
	err = w.Workspace.Delete(ctx, workspace.Delete{Path: dir, Recursive: true})
	if err != nil && !errors.Is(err, databricks.ErrResourceDoesNotExist) {
		log.Debugf(ctx, "Failed to delete the workspace folder %s of session %s: %v", dir, session, err)
	}
}

// recordedCLIVersion returns the CLI version recorded in scope, or "" for a session that recorded
// none.
func recordedCLIVersion(ctx context.Context, w *databricks.WorkspaceClient, scope string) string {
	value, err := keys.GetSecret(ctx, w, scope, sessionCLIVersionKey)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(value))
}

// DeleteSessionLocalFiles deletes the key pair, known_hosts file and SSH config hosts this machine
// wrote for session, and their IDE settings. A multi-node session has an SSH config host per node
// opened in an IDE. Best effort: a file that can't be removed is logged.
//
//deadcode:allow called by `air ssh` in cmd/air
func DeleteSessionLocalFiles(ctx context.Context, session string) {
	hosts := append([]string{session}, sessionNodeHosts(ctx, session)...)
	// The IDE settings first: they don't depend on the local paths below.
	for _, host := range hosts {
		vscode.RemoveConnectionSettings(ctx, host)
	}
	paths, err := sessionLocalPaths(ctx, session)
	if err != nil {
		log.Debugf(ctx, "Failed to find the local files of session %s: %v", session, err)
		return
	}
	for _, host := range hosts[1:] {
		if configPath, err := sshconfig.GetHostConfigPath(ctx, host); err == nil {
			paths = append(paths, configPath)
		}
	}
	for _, p := range paths {
		if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
			log.Debugf(ctx, "Failed to remove %s of session %s: %v", p, session, err)
		}
	}
}

// sessionEnded reports whether the session of scope is over: the run it recorded has ended, or it
// recorded none and its newest secret is older than unrecordedAfter. A scope that can't be read
// counts as not over.
func sessionEnded(ctx context.Context, w *databricks.WorkspaceClient, scope string, unrecordedAfter time.Duration, ended func(ctx context.Context, runID int64) bool) bool {
	secrets, err := w.Secrets.ListSecretsAll(ctx, workspace.ListSecretsRequest{Scope: scope})
	if err != nil {
		return false
	}
	recorded := false
	var newest int64
	for _, s := range secrets {
		recorded = recorded || s.Key == sessionRunIDKey
		newest = max(newest, s.LastUpdatedTimestamp)
	}
	if !recorded {
		return newest > 0 && time.Since(time.UnixMilli(newest)) > unrecordedAfter
	}
	value, err := keys.GetSecret(ctx, w, scope, sessionRunIDKey)
	if err != nil {
		return false
	}
	runID, err := strconv.ParseInt(strings.TrimSpace(string(value)), 10, 64)
	if err != nil {
		return false
	}
	return ended(ctx, runID)
}

// sessionOfScope returns the session whose scope is name, if it is userName's and named prefix*.
func sessionOfScope(name, userName, prefix string) (string, bool) {
	session, ok := keys.SessionOfScopeName(name, userName)
	if !ok || !strings.HasPrefix(session, prefix) {
		return "", false
	}
	return session, true
}

// sessionNodeHosts returns the SSH config hosts this machine wrote for the nodes of session other
// than node 0, named <session>-node-<k>.
func sessionNodeHosts(ctx context.Context, session string) []string {
	configDir, err := sshconfig.GetConfigDir(ctx)
	if err != nil {
		return nil
	}
	entries, err := os.ReadDir(configDir)
	if err != nil {
		return nil
	}
	var hosts []string
	for _, entry := range entries {
		// Exactly the names the client writes: <session>-node-<k> for k > 0, in plain decimal.
		node, ok := strings.CutPrefix(entry.Name(), session+"-node-")
		if k, err := strconv.Atoi(node); ok && err == nil && k > 0 && strconv.Itoa(k) == node {
			hosts = append(hosts, entry.Name())
		}
	}
	return hosts
}

// sessionLocalPaths returns the files the client writes for session on this machine.
func sessionLocalPaths(ctx context.Context, session string) ([]string, error) {
	keyPath, err := keys.GetLocalSSHKeyPath(ctx, session, "")
	if err != nil {
		return nil, err
	}
	knownHostsPath, err := sshconfig.GetKnownHostsPath(ctx, session, "")
	if err != nil {
		return nil, err
	}
	configPath, err := sshconfig.GetHostConfigPath(ctx, session)
	if err != nil {
		return nil, err
	}
	return []string{keyPath, keyPath + ".pub", knownHostsPath, configPath}, nil
}
