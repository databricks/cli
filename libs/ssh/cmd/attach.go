package ssh

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/databricks/cli/libs/ssh/internal/client"
	"github.com/databricks/cli/libs/ssh/keys"
	"github.com/databricks/cli/internal/build"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/telemetry/protos"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/service/workspace"
)

// The hook below lets a caller outside libs/ssh (cmd/air) connect to
// an SSH server it starts itself, such as the server inside an AIR interactive run. That server
// runs this CLI's own `ssh server`, so it reads the client key from, and publishes its host key
// to, the secret scope `ssh connect` uses. The caller decides the order of the steps and what to
// clean up; each step here logs its own failure under the category `ssh connect` would use.

const scopeCleanupTimeout = 30 * time.Second

// AttachOptions is a connection to an SSH server the caller starts.
type AttachOptions struct {
	// Connection name the server is started under. Must be new: the first server found under
	// the name is used, so reusing one could reach an earlier server.
	ConnectionName string
	// Returns an error once the server can no longer come up, for example when its run ended.
	Check func(ctx context.Context) error
	// How long to wait for the server, including time its run waits for compute.
	Timeout time.Duration
	// Remote IDE to open ("vscode" or "cursor"), or empty for a terminal session.
	IDE string
	// Arguments passed to the ssh client. Terminal sessions only.
	AdditionalArgs []string
	// As `ssh connect --auto-approve` and `--skip-settings-check`.
	AutoApprove       bool
	SkipSettingsCheck bool
}

// CheckAttach checks a and runs the checks `ssh connect` makes before it starts any compute
// (serverless port forwarding, the IDE, its extension and settings, or ssh on PATH), so the
// caller can refuse a session that can't work before it starts the server.
//
//deadcode:allow called through cmd/cmd.go by `air ssh`, which comes in the next PR
func CheckAttach(ctx context.Context, w *databricks.WorkspaceClient, a AttachOptions) error {
	opts, err := attachOptions(w.Config.Profile, a)
	if err != nil {
		return err
	}
	return client.CheckExternalServerPreconditions(ctx, w, opts)
}

// UploadServerBinaries uploads this CLI version's server binaries, which the caller's server
// runs. releasesDir is a local directory of binaries, as `ssh connect --releases-dir`.
//
//deadcode:allow called through cmd/cmd.go by `air ssh`, which comes in the next PR
func UploadServerBinaries(ctx context.Context, w *databricks.WorkspaceClient, a AttachOptions, releasesDir string) error {
	err := client.UploadTunnelReleasesWithProgress(ctx, w, build.GetInfo().Version, releasesDir)
	if err != nil {
		logAttachFailure(ctx, w, a, protos.SshTunnelErrorCategoryBinaryUploadFailed, err)
	}
	return err
}

// CreateSessionKeys creates the connection's secret scope, always a new one, and its client key,
// and returns the scope. If the key fails, the scope is deleted again.
//
//deadcode:allow called through cmd/cmd.go by `air ssh`, which comes in the next PR
func CreateSessionKeys(ctx context.Context, w *databricks.WorkspaceClient, a AttachOptions) (string, error) {
	scope, err := keys.CreateNewKeysSecretScope(ctx, w, a.ConnectionName)
	if err != nil {
		logAttachFailure(ctx, w, a, protos.SshTunnelErrorCategorySecretScopeFailed, err)
		return "", err
	}
	if _, _, err := keys.CheckAndGenerateSSHKeyPairFromSecrets(ctx, w, scope, clientPrivateKeyName, clientPublicKeyName); err != nil {
		DeleteSessionScope(ctx, w, scope)
		err = fmt.Errorf("failed to create the SSH client key: %w", err)
		logAttachFailure(ctx, w, a, protos.SshTunnelErrorCategoryKeyGenerationFailed, err)
		return "", err
	}
	return scope, nil
}

// DeleteSessionScope deletes a scope CreateSessionKeys created. Best effort, on its own bounded
// context, since it often follows a Ctrl-C.
//
//deadcode:allow called through cmd/cmd.go by `air ssh`, which comes in the next PR
func DeleteSessionScope(ctx context.Context, w *databricks.WorkspaceClient, scope string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), scopeCleanupTimeout)
	defer cancel()
	if err := w.Secrets.DeleteScope(ctx, workspace.DeleteScope{Scope: scope}); err != nil {
		log.Warnf(ctx, "Failed to delete secret scope %s: %v", scope, err)
	}
}

// Attach waits for the caller's server and connects to it. IsNotConnected tells an error before
// a session started (the IDE launched or ssh started) from the end of one that ran.
//
//deadcode:allow called through cmd/cmd.go by `air ssh`, which comes in the next PR
func Attach(ctx context.Context, w *databricks.WorkspaceClient, a AttachOptions) error {
	opts, err := attachOptions(w.Config.Profile, a)
	if err != nil {
		// The caller already started the server, which nobody will use.
		return notConnected{err}
	}
	return client.Run(ctx, w, opts)
}

// IsNotConnected reports whether an Attach error came before a session started.
//
//deadcode:allow called through cmd/cmd.go by `air ssh`, which comes in the next PR
func IsNotConnected(err error) bool {
	_, ok := errors.AsType[notConnected](err)
	return ok || client.IsNotConnected(err)
}

type notConnected struct{ error }

func (e notConnected) Unwrap() error { return e.error }

func logAttachFailure(ctx context.Context, w *databricks.WorkspaceClient, a AttachOptions, category protos.SshTunnelErrorCategory, err error) {
	opts, _ := attachOptions(w.Config.Profile, a)
	client.LogExternalServerFailure(ctx, opts, category, err)
}

// attachOptions are the `ssh connect` options for a server this client does not start. The
// server's own flags decide its settings; the defaults here reach only the IDE's ProxyCommand,
// which reconnects through `ssh connect`.
func attachOptions(profile string, a AttachOptions) (client.ClientOptions, error) {
	// Without a check the client would submit a server job of its own instead of waiting.
	if a.Check == nil {
		return client.ClientOptions{}, errors.New("attaching to an SSH server needs a Check")
	}
	if a.IDE != "" && len(a.AdditionalArgs) > 0 {
		return client.ClientOptions{}, errors.New("ssh arguments cannot be used with an IDE session: only a terminal session passes them to ssh")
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
		ShutdownDelay:         defaultShutdownDelay,
		MaxClients:            defaultMaxClients,
		HandoverTimeout:       defaultHandoverTimeout,
		KeepaliveInterval:     defaultKeepaliveInterval,
		ServerTimeout:         defaultServerTimeout,
		ClientPublicKeyName:   clientPublicKeyName,
		ClientPrivateKeyName:  clientPrivateKeyName,
		ServerPublicKeyName:   serverPublicKeyName,
	}
	return opts, opts.Validate()
}
