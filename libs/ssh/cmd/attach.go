package ssh

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/databricks/cli/internal/build"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/ssh/internal/client"
	"github.com/databricks/cli/libs/ssh/keys"
	"github.com/databricks/cli/libs/telemetry/protos"
	"github.com/databricks/databricks-sdk-go"
)

// The server a caller starts here runs this CLI's own `ssh server` with --session-id set to the
// connection name and --serverless, so it uses the secrets `ssh connect` uses for a serverless
// connection of that name, in the user's keys scope. The caller decides the order of the steps
// and what to clean up.
// Each session leaves its secrets in that scope, and a key pair, known_hosts file and SSH config
// host under its name, which a reconnect reuses. A later launch in the same workspace removes
// them, through CleanupEndedSessions, once the run the session recorded has ended.

const secretsCleanupTimeout = 30 * time.Second

// ErrArgsWithIDE refuses ssh arguments for an IDE session.
var ErrArgsWithIDE = errors.New("ssh arguments cannot be used with an IDE session: only a terminal session passes them to ssh")

// DefaultShutdownDelay is how long `ssh connect`'s server waits after its last client disconnects
// before it shuts down. An `air ssh` session with no time limit of its own asks for the same.
const DefaultShutdownDelay = defaultShutdownDelay

// AttachOptions is a connection to an SSH server the caller starts.
type AttachOptions struct {
	// The first server found under the name is used, so a name is reused only for a name read back
	// from a run that is still up and was started by the caller.
	ConnectionName string
	// Returns an error once the server can no longer come up, for example when its run ended, and
	// what the wait is for, shown instead of "Waiting for the SSH server to start..." when not empty,
	// for example while the run waits for compute.
	Check func(ctx context.Context) (status string, err error)
	// Includes the time the run waits for compute.
	Timeout time.Duration
	// "vscode" or "cursor"; empty for a terminal session.
	IDE string
	// Terminal sessions only.
	AdditionalArgs []string
	// As `ssh connect --auto-approve` and `--skip-settings-check`.
	AutoApprove       bool
	SkipSettingsCheck bool
	// The CLI version a server already running under ConnectionName runs. Empty means this CLI's
	// version. See client.ClientOptions.
	ServerVersion string
	// The server was started by an earlier session: see client.ClientOptions.Reconnect.
	Reconnect bool
}

// CheckAttach runs `ssh connect`'s pre-compute checks, so a session that can't work fails early.
//
//deadcode:allow called by `air ssh` in cmd/air
func CheckAttach(ctx context.Context, w *databricks.WorkspaceClient, a AttachOptions) error {
	opts, err := attachOptions(w.Config.Profile, a)
	if err != nil {
		return err
	}
	return client.CheckExternalServerPreconditions(ctx, w, opts)
}

// UploadServerBinaries uploads the binaries the caller's server runs, from releasesDir if set.
//
//deadcode:allow called by `air ssh` in cmd/air
func UploadServerBinaries(ctx context.Context, w *databricks.WorkspaceClient, a AttachOptions, releasesDir string) error {
	err := client.UploadTunnelReleasesWithProgress(ctx, w, build.GetInfo().Version, releasesDir, time.Time{})
	if err != nil {
		logAttachFailure(ctx, w, a, protos.SshTunnelErrorCategoryBinaryUploadFailed, err)
	}
	return err
}

// SessionKeys are where a caller's server finds the session's client key: pass them to its
// `ssh server` as --secret-scope-name and --authorized-key-secret-name.
type SessionKeys struct {
	Scope                   string
	AuthorizedKeySecretName string
}

// CreateSessionKeys stores the session's client key in the user's keys scope, creating the
// scope if needed, and returns where it is. If the key fails, it deletes the session's secrets.
//
//deadcode:allow called by `air ssh` in cmd/air
func CreateSessionKeys(ctx context.Context, w *databricks.WorkspaceClient, a AttachOptions) (SessionKeys, error) {
	scope, err := keys.CreateKeysSecretScope(ctx, w)
	if err != nil {
		logAttachFailure(ctx, w, a, protos.SshTunnelErrorCategorySecretScopeFailed, err)
		return SessionKeys{}, err
	}
	names := keys.SessionSecretNames(a.ConnectionName, true)
	if _, _, err := keys.CheckAndGenerateSSHKeyPairFromSecrets(ctx, w, scope, names.ClientPrivateKey, names.ClientPublicKey); err != nil {
		DeleteSessionSecrets(ctx, w, scope, a.ConnectionName)
		err = fmt.Errorf("failed to create the SSH client key: %w", err)
		logAttachFailure(ctx, w, a, protos.SshTunnelErrorCategoryKeyGenerationFailed, err)
		return SessionKeys{}, err
	}
	return SessionKeys{Scope: scope, AuthorizedKeySecretName: names.ClientPublicKey}, nil
}

// DeleteSessionSecrets deletes the secrets of the session named connectionName from scope, never
// the scope itself: it holds the keys of all of the user's sessions. It is best effort, on its own
// context: it often follows a Ctrl-C.
//
//deadcode:allow called by `air ssh` in cmd/air
func DeleteSessionSecrets(ctx context.Context, w *databricks.WorkspaceClient, scope, connectionName string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), secretsCleanupTimeout)
	defer cancel()
	if err := deleteSessionSecrets(ctx, w, scope, connectionName); err != nil {
		log.Warnf(ctx, "Failed to delete the secrets of session %s: %v", connectionName, err)
	}
}

// Attach waits for the caller's server and connects; see IsNotConnected for its errors.
//
//deadcode:allow called by `air ssh` in cmd/air
func Attach(ctx context.Context, w *databricks.WorkspaceClient, a AttachOptions) error {
	opts, err := attachOptions(w.Config.Profile, a)
	if err != nil {
		// The caller already started the server, which nobody will use.
		return client.NotConnected(err)
	}
	return client.Run(ctx, w, opts)
}

// IsCannotReconnect reports whether an Attach error is a reconnect that can't reach its session
// with the stored key pair, so the session has to be stopped and a new one started.
//
//deadcode:allow called by `air ssh` in cmd/air
func IsCannotReconnect(err error) bool {
	return errors.Is(err, keys.ErrCannotReconnect)
}

// IsNotConnected reports whether an Attach error came before a session started.
//
//deadcode:allow called by `air ssh` in cmd/air
func IsNotConnected(err error) bool {
	return client.IsNotConnected(err)
}

func logAttachFailure(ctx context.Context, w *databricks.WorkspaceClient, a AttachOptions, category protos.SshTunnelErrorCategory, err error) {
	opts, _ := attachOptions(w.Config.Profile, a)
	client.LogExternalServerFailure(ctx, opts, category, err)
}

// The server's own flags decide its settings; these defaults reach only the IDE's ProxyCommand,
// which reconnects through `ssh connect`.
func attachOptions(profile string, a AttachOptions) (client.ClientOptions, error) {
	// Without a check the client would submit a server job of its own instead of waiting.
	if a.Check == nil {
		return client.ClientOptions{}, errors.New("attaching to an SSH server needs a Check")
	}
	if a.IDE != "" && len(a.AdditionalArgs) > 0 {
		return client.ClientOptions{}, ErrArgsWithIDE
	}
	opts := client.ClientOptions{
		Profile:               profile,
		ConnectionName:        a.ConnectionName,
		IDE:                   a.IDE,
		AdditionalArgs:        a.AdditionalArgs,
		AutoApprove:           a.AutoApprove,
		SkipSettingsCheck:     a.SkipSettingsCheck,
		ExternalServerCheck:   a.Check,
		ExternalServerTimeout: a.Timeout,
		ServerVersion:         a.ServerVersion,
		Reconnect:             a.Reconnect,
		ShutdownDelay:         defaultShutdownDelay,
		MaxClients:            defaultMaxClients,
		HandoverTimeout:       defaultHandoverTimeout,
		KeepaliveInterval:     defaultKeepaliveInterval,
		ServerTimeout:         defaultServerTimeout,
	}
	return opts, opts.Validate()
}
