package ssh

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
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

// The secrets, in a session's scope, that name the run serving the session and say whether the
// run stays up after its user leaves.
const (
	sessionRunIDKey   = "run-id"
	sessionKeepRunKey = "keep-run"
)

const sessionCleanupTimeout = 30 * time.Second

// RecordSessionRun stores the ID of the run that serves the session in the session's scope, so
// CleanupEndedSessions can tell, from any machine, when the session is over, and whether the run
// stays up after its user leaves, so a later session follows the same rule.
//
//deadcode:allow called by `air ssh` in cmd/air
func RecordSessionRun(ctx context.Context, w *databricks.WorkspaceClient, scope string, runID int64, keepRun bool) error {
	if err := keys.PutSecret(ctx, w, scope, sessionKeepRunKey, strconv.FormatBool(keepRun)); err != nil {
		return err
	}
	// Last: CleanupEndedSessions keeps a scope with no run ID, so a scope it can delete is complete.
	return keys.PutSecret(ctx, w, scope, sessionRunIDKey, strconv.FormatInt(runID, 10))
}

// CleanupEndedSessions deletes what the caller's earlier sessions named prefix* left behind once
// their runs have ended: the secret scope, and on this machine the key pair, the known_hosts file
// and the SSH config host. ended reports whether a run has ended. A scope with no recorded run
// is kept, since its session may still be starting. Best effort, and bounded in time; a file that
// can't be removed yet (on Windows, one a running ssh holds open) is tried again next time.
//
//deadcode:allow called by `air ssh` in cmd/air
func CleanupEndedSessions(ctx context.Context, w *databricks.WorkspaceClient, prefix string, ended func(ctx context.Context, runID int64) bool) {
	ctx, cancel := context.WithTimeout(ctx, sessionCleanupTimeout)
	defer cancel()
	// Listed before the scopes: a session's scope exists before its local files, so any file
	// listed here whose session has no scope in the later list belongs to a session that is over.
	local, err := localSessionFiles(ctx, prefix)
	if err != nil {
		log.Debugf(ctx, "Failed to list local SSH session files: %v", err)
	}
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
	kept := map[string]bool{}
	for _, scope := range scopes {
		session, ok := sessionOfScope(scope.Name, me.UserName, prefix)
		if !ok {
			continue
		}
		if !sessionEnded(ctx, w, scope.Name, ended) {
			kept[session] = true
			continue
		}
		if err := w.Secrets.DeleteScope(ctx, workspace.DeleteScope{Scope: scope.Name}); err != nil {
			log.Debugf(ctx, "Failed to delete secret scope %s of an ended session: %v", scope.Name, err)
			kept[session] = true
		}
	}
	for session, paths := range local {
		if kept[session] {
			continue
		}
		for _, p := range paths {
			if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
				log.Debugf(ctx, "Failed to remove %s of an ended session: %v", p, err)
			}
		}
	}
}

// sessionEnded reports whether the run recorded in scope has ended. Without a readable run ID
// the session counts as not ended.
func sessionEnded(ctx context.Context, w *databricks.WorkspaceClient, scope string, ended func(ctx context.Context, runID int64) bool) bool {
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
	session, ok := strings.CutPrefix(name, userName+"-")
	if !ok {
		return "", false
	}
	session, ok = strings.CutSuffix(session, "-ssh-tunnel-keys")
	if !ok || !strings.HasPrefix(session, prefix) || keys.SessionScopeName(userName, session) != name {
		return "", false
	}
	return session, true
}

// localSessionFiles returns, per session named prefix*, the files the client wrote for it on this
// machine.
func localSessionFiles(ctx context.Context, prefix string) (map[string][]string, error) {
	keyPath, err := keys.GetLocalSSHKeyPath(ctx, prefix, "")
	if err != nil {
		return nil, err
	}
	knownHostsPath, err := sshconfig.GetKnownHostsPath(ctx, prefix, "")
	if err != nil {
		return nil, err
	}
	configPath, err := sshconfig.GetHostConfigPath(ctx, prefix)
	if err != nil {
		return nil, err
	}
	files := map[string][]string{}
	for _, dir := range []string{filepath.Dir(keyPath), filepath.Dir(knownHostsPath), filepath.Dir(configPath)} {
		entries, err := os.ReadDir(dir)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return files, fmt.Errorf("failed to read %s: %w", dir, err)
		}
		for _, entry := range entries {
			if entry.IsDir() || !strings.HasPrefix(entry.Name(), prefix) {
				continue
			}
			session := strings.TrimSuffix(entry.Name(), ".pub")
			files[session] = append(files[session], filepath.Join(dir, entry.Name()))
		}
	}
	return files, nil
}
