package ssh

import (
	"context"
	"errors"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/ssh/keys"
	"github.com/databricks/cli/libs/ssh/sshconfig"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/service/iam"
	"github.com/databricks/databricks-sdk-go/service/workspace"
)

// sessionRunIDKey is the secret, in a session's scope, that names the run serving the session.
const sessionRunIDKey = "run-id"

const sessionCleanupTimeout = 30 * time.Second

// RecordSessionRun stores the ID of the run that serves the session in the session's scope, so
// CleanupEndedSessions can tell, from any machine, when the session is over.
//
//deadcode:allow called by `air ssh` in cmd/air
func RecordSessionRun(ctx context.Context, w *databricks.WorkspaceClient, scope string, runID int64) error {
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
		if err := w.Secrets.DeleteScope(ctx, workspace.DeleteScope{Scope: scope.Name}); err != nil {
			log.Debugf(ctx, "Failed to delete secret scope %s of an ended session: %v", scope.Name, err)
			continue
		}
		DeleteSessionLocalFiles(ctx, session)
	}
}

// DeleteSessionLocalFiles deletes the key pair, known_hosts file and SSH config host this machine
// wrote for session. Best effort: a file that can't be removed is logged.
//
//deadcode:allow called by `air ssh` in cmd/air
func DeleteSessionLocalFiles(ctx context.Context, session string) {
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
