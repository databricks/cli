package ssh

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path"
	"slices"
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
	"github.com/databricks/databricks-sdk-go/service/workspace"
	"golang.org/x/mod/semver"
)

// The bases of the secrets, among a session's secrets in the user's keys scope, that name the run
// serving the session and the CLI version its server runs, which names the session's workspace
// folder.
const (
	sessionRunIDKey      = "run-id"
	sessionCLIVersionKey = "cli-version"
)

const sessionCleanupTimeout = 30 * time.Second

// sessionSecretName returns the name of the attach session's secret base in the user's keys scope.
func sessionSecretName(base, session string) string {
	return keys.SessionSecretName(base, session, true)
}

// sessionSecretNames returns the names of all of the attach session's secrets in the user's keys
// scope. The run ID comes last: a deletion in this order leaves a session the cleanup finds again
// until it is gone, and the CLI version, which names its workspace folder, until the folder is.
func sessionSecretNames(session string) []string {
	return append(keys.SessionSecretNames(session, true).All(), sessionSecretName(sessionCLIVersionKey, session), sessionSecretName(sessionRunIDKey, session))
}

// RecordSessionRun stores, among the session's secrets in scope, the ID of the run that serves the
// session, so CleanupEndedSessions can tell, from any machine, when the session is over, and the
// CLI version its server runs, so the cleanup can find the session's workspace folder.
//
//deadcode:allow called by `air ssh` in cmd/air
func RecordSessionRun(ctx context.Context, w *databricks.WorkspaceClient, scope, session string, runID int64) error {
	if err := keys.PutSecret(ctx, w, scope, sessionSecretName(sessionCLIVersionKey, session), build.GetInfo().Version); err != nil {
		return err
	}
	// Last: a session with a run ID is one the cleanup may delete, so it holds everything recorded.
	return keys.PutSecret(ctx, w, scope, sessionSecretName(sessionRunIDKey, session), strconv.FormatInt(runID, 10))
}

// CleanupEndedSessions deletes what the caller's earlier sessions named prefix* left behind once
// their runs have ended: the session's secrets in the user's keys scope, never the scope itself,
// which holds the keys of all of the user's sessions, and the key pair, known_hosts file and SSH
// config host this machine wrote for it. ended reports whether a run has ended. A session with no
// recorded run is kept while it may still be starting, and counts as ended once its newest secret
// is older than unrecordedAfter: its launch was cut short before it recorded a run, since a launch
// that can't record its run stops it. Local files are deleted only with secrets found here: the
// local paths name no workspace or user, so a file with no secrets in this workspace may belong to
// a live session elsewhere. Best effort, and bounded in time; a file that can't be removed (on
// Windows, one a running ssh holds open) is logged.
//
//deadcode:allow called by `air ssh` in cmd/air
func CleanupEndedSessions(ctx context.Context, w *databricks.WorkspaceClient, prefix string, unrecordedAfter time.Duration, ended func(ctx context.Context, runID int64) bool) {
	ctx, cancel := context.WithTimeout(ctx, sessionCleanupTimeout)
	defer cancel()
	scope, err := keys.KeysSecretScopeName(ctx, w)
	if err != nil {
		log.Debugf(ctx, "Failed to read the current user, so no ended session is cleaned up: %v", err)
		return
	}
	secrets, err := w.Secrets.ListSecretsAll(ctx, workspace.ListSecretsRequest{Scope: scope})
	if errors.Is(err, databricks.ErrResourceDoesNotExist) {
		return
	}
	if err != nil {
		log.Debugf(ctx, "Failed to list the secrets of scope %s, so no ended session is cleaned up: %v", scope, err)
		return
	}
	for _, session := range sessionsOfSecrets(secrets, prefix) {
		if !sessionEnded(ctx, w, scope, session, unrecordedAfter, ended) {
			continue
		}
		// Read before the secrets go: the folder is named by the version the session records.
		version := recordedCLIVersion(ctx, w, scope, session.name)
		if err := deleteSessionSecrets(ctx, w, scope, session.name); err != nil {
			log.Debugf(ctx, "Failed to delete the secrets of ended session %s: %v", session.name, err)
			continue
		}
		deleteSessionWorkspaceFolder(ctx, w, version, session.name)
		DeleteSessionLocalFiles(ctx, session.name)
	}
}

// attachSession is what the user's keys scope holds for one attach session.
type attachSession struct {
	name string
	// Whether the session recorded its run.
	recorded bool
	// When the session's newest secret was written, in Unix milliseconds.
	newest int64
}

// sessionsOfSecrets returns the attach sessions named prefix* that secrets, the secrets of the
// user's keys scope, belong to, sorted by name.
func sessionsOfSecrets(secrets []workspace.SecretMetadata, prefix string) []attachSession {
	byName := map[string]*attachSession{}
	for _, s := range secrets {
		name, ok := keys.SessionOfSecretName(s.Key, true, sessionRunIDKey, sessionCLIVersionKey)
		if !ok || !strings.HasPrefix(name, prefix) {
			continue
		}
		session, ok := byName[name]
		if !ok {
			session = &attachSession{name: name}
			byName[name] = session
		}
		session.recorded = session.recorded || s.Key == sessionSecretName(sessionRunIDKey, name)
		session.newest = max(session.newest, s.LastUpdatedTimestamp)
	}
	var sessions []attachSession
	for _, name := range slices.Sorted(maps.Keys(byName)) {
		sessions = append(sessions, *byName[name])
	}
	return sessions
}

// deleteSessionSecrets deletes the session's secrets from scope, in the order sessionSecretNames
// gives, and stops at the first failure. A secret that is already gone is no failure: a session
// may lack some, such as the server's key when its server never started.
func deleteSessionSecrets(ctx context.Context, w *databricks.WorkspaceClient, scope, session string) error {
	for _, key := range sessionSecretNames(session) {
		err := w.Secrets.DeleteSecret(ctx, workspace.DeleteSecret{Scope: scope, Key: key})
		if err != nil && !errors.Is(err, databricks.ErrResourceDoesNotExist) {
			return fmt.Errorf("failed to delete secret %s from secret scope %s: %w", key, scope, err)
		}
	}
	return nil
}

// deleteSessionWorkspaceFolder deletes the folder the session's server writes its metadata to,
// under the CLI version the session recorded. Best effort.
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

// recordedCLIVersion returns the CLI version the session recorded in scope, or "" for a session
// that recorded none.
func recordedCLIVersion(ctx context.Context, w *databricks.WorkspaceClient, scope, session string) string {
	value, err := keys.GetSecret(ctx, w, scope, sessionSecretName(sessionCLIVersionKey, session))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(value))
}

// DeleteSessionLocalFiles deletes the key pair, known_hosts file and SSH config host this machine
// wrote for session, and its IDE settings. Best effort: a file that can't be removed is logged.
//
//deadcode:allow called by `air ssh` in cmd/air
func DeleteSessionLocalFiles(ctx context.Context, session string) {
	// The IDE settings first: they don't depend on the local paths below.
	vscode.RemoveConnectionSettings(ctx, session)
	paths, err := sessionLocalPaths(ctx, session)
	if err != nil {
		log.Debugf(ctx, "Failed to find the local files of session %s: %v", session, err)
		return
	}
	for _, p := range paths {
		if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
			log.Debugf(ctx, "Failed to remove %s of session %s: %v", p, session, err)
		}
	}
}

// sessionEnded reports whether the session is over: the run it recorded has ended, or it recorded
// none and its newest secret is older than unrecordedAfter. A run ID that can't be read counts as
// not over.
func sessionEnded(ctx context.Context, w *databricks.WorkspaceClient, scope string, session attachSession, unrecordedAfter time.Duration, ended func(ctx context.Context, runID int64) bool) bool {
	if !session.recorded {
		return session.newest > 0 && time.Since(time.UnixMilli(session.newest)) > unrecordedAfter
	}
	value, err := keys.GetSecret(ctx, w, scope, sessionSecretName(sessionRunIDKey, session.name))
	if err != nil {
		return false
	}
	runID, err := strconv.ParseInt(strings.TrimSpace(string(value)), 10, 64)
	if err != nil {
		return false
	}
	return ended(ctx, runID)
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
