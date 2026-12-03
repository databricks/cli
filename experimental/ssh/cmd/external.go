package ssh

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/databricks/cli/experimental/ssh/internal/client"
	"github.com/databricks/cli/experimental/ssh/internal/keys"
	"github.com/databricks/cli/internal/build"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/telemetry/protos"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/service/workspace"
)

const scopeCleanupTimeout = 30 * time.Second

// ExternalServer is an SSH server that something other than `ssh connect` starts, such as the
// server inside an AIR interactive run. It runs this CLI's own `ssh server`, so it reads the
// client key from, and publishes its host key to, the same secret scope `ssh connect` uses.
type ExternalServer struct {
	// Connection name the server is started under (its --session-id). Must be new: the first
	// server found under the name is used, so reusing one could reach an earlier server.
	ConnectionName string
	// Returns an error once the server can no longer come up, for example when its run ended.
	Check func(ctx context.Context) error
	// How long to wait for the server, including time its run waits for compute.
	Timeout time.Duration
	// Remote IDE to open ("vscode" or "cursor"), or empty for a terminal session.
	IDE string
	// Arguments passed through to the ssh client.
	AdditionalArgs []string
	// Apply IDE settings updates and install the IDE's SSH extension without asking, as
	// `ssh connect --auto-approve`.
	AutoApprove bool
	// Don't check or update the IDE's settings, as `ssh connect --skip-settings-check`.
	SkipSettingsCheck bool
	// Local directory with the server binaries to upload, as `ssh connect --releases-dir`. Empty
	// means this version's published release.
	ReleasesDir string
}

// PrepareExternalServer checks s and readies everything the server needs to start, before the
// caller starts it: this CLI version's server binaries, which the server runs, and the
// connection's secret scope with the client key. It first runs the checks `ssh connect` makes
// before it starts any compute (options, serverless port forwarding, the IDE), so a session that
// can't work fails before anything is created or started. It returns the scope, which the
// caller deletes with DeleteExternalServerScope if it then fails to start the server.
//
//deadcode:allow called by `air ssh`, which comes in the next PR
func PrepareExternalServer(ctx context.Context, w *databricks.WorkspaceClient, s ExternalServer) (string, error) {
	if err := validateExternalServer(w.Config.Profile, s); err != nil {
		return "", err
	}
	opts := externalServerOptions(w.Config.Profile, s)
	return prepareExternalServer(ctx, prepareSteps{
		// Logs its own failure, with the category of the check that failed.
		check: func(ctx context.Context) error {
			return client.CheckExternalServerPreconditions(ctx, w, opts)
		},
		upload: func(ctx context.Context) error {
			return client.UploadTunnelReleasesWithProgress(ctx, w, build.GetInfo().Version, s.ReleasesDir)
		},
		createScope: func(ctx context.Context) (string, error) {
			return keys.CreateNewKeysSecretScope(ctx, w, s.ConnectionName)
		},
		createKey: func(ctx context.Context, scope string) error {
			_, _, err := keys.CheckAndGenerateSSHKeyPairFromSecrets(ctx, w, scope, clientPrivateKeyName, clientPublicKeyName)
			return err
		},
		deleteScope: func(ctx context.Context, scope string) { DeleteExternalServerScope(ctx, w, scope) },
		report: func(ctx context.Context, category protos.SshTunnelErrorCategory, err error) {
			client.LogExternalServerFailure(ctx, opts, category, err)
		},
	})
}

// prepareSteps are the workspace and local steps of PrepareExternalServer, apart so a test can
// check their order and cleanup.
type prepareSteps struct {
	check       func(ctx context.Context) error
	upload      func(ctx context.Context) error
	createScope func(ctx context.Context) (string, error)
	createKey   func(ctx context.Context, scope string) error
	deleteScope func(ctx context.Context, scope string)
	// Records a failed upload, scope or key in telemetry, under the category Run gives it.
	report func(ctx context.Context, category protos.SshTunnelErrorCategory, err error)
}

func prepareExternalServer(ctx context.Context, steps prepareSteps) (string, error) {
	if err := steps.check(ctx); err != nil {
		return "", err
	}
	// Uploaded before the scope exists, since it is the step most likely to fail.
	if err := steps.upload(ctx); err != nil {
		steps.report(ctx, protos.SshTunnelErrorCategoryBinaryUploadFailed, err)
		return "", err
	}
	// A new scope only: the session name must be new, and the scope is deleted on failure.
	scope, err := steps.createScope(ctx)
	if err != nil {
		err = fmt.Errorf("failed to create secret scope: %w", err)
		steps.report(ctx, protos.SshTunnelErrorCategorySecretScopeFailed, err)
		return "", err
	}
	if err := steps.createKey(ctx, scope); err != nil {
		steps.deleteScope(ctx, scope)
		err = fmt.Errorf("failed to create the SSH client key: %w", err)
		steps.report(ctx, protos.SshTunnelErrorCategoryKeyGenerationFailed, err)
		return "", err
	}
	return scope, nil
}

// DeleteExternalServerScope deletes a scope PrepareExternalServer created, for a server that was
// then never started. Best effort: the failure that led here is the one to report.
//
//deadcode:allow called by `air ssh`, which comes in the next PR
func DeleteExternalServerScope(ctx context.Context, w *databricks.WorkspaceClient, scope string) {
	// Often called because ctx was cancelled (Ctrl-C), so it gets its own bounded context.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), scopeCleanupTimeout)
	defer cancel()
	if err := w.Secrets.DeleteScope(ctx, workspace.DeleteScope{Scope: scope}); err != nil {
		log.Warnf(ctx, "Failed to delete secret scope %s: %v", scope, err)
	}
}

// IsNotConnected reports whether a ConnectToExternalServer error came before a session was
// established, so the caller can stop the server it started for nobody.
//
//deadcode:allow called by `air ssh`, which comes in the next PR
func IsNotConnected(err error) bool {
	return client.IsNotConnected(err)
}

// ConnectToExternalServer waits for the server prepared by PrepareExternalServer and connects.
//
//deadcode:allow called by `air ssh`, which comes in the next PR
func ConnectToExternalServer(ctx context.Context, w *databricks.WorkspaceClient, s ExternalServer) error {
	// Any failure before Run starts a session leaves the caller's server unused.
	if err := validateExternalServer(w.Config.Profile, s); err != nil {
		return client.NotConnected(err)
	}
	return client.Run(ctx, w, externalServerOptions(w.Config.Profile, s))
}

func validateExternalServer(profile string, s ExternalServer) error {
	// Without a check the client would submit a server job of its own instead of waiting.
	if s.Check == nil {
		return errors.New("an external SSH server needs a check")
	}
	// Only the terminal session passes AdditionalArgs to ssh; an IDE session would drop them.
	if s.IDE != "" && len(s.AdditionalArgs) > 0 {
		return errors.New("ssh arguments cannot be used with an IDE session: only a terminal session passes them to ssh")
	}
	opts := externalServerOptions(profile, s)
	return opts.Validate()
}

// externalServerOptions are the `ssh connect` defaults for a server this client does not start.
// The server's own flags decide its settings (max clients, shutdown delay, server timeout), and
// Validate doesn't check them here; they keep `ssh connect`'s defaults because the IDE's
// ProxyCommand passes some of them on to the `ssh connect` that reconnects through it.
func externalServerOptions(profile string, s ExternalServer) client.ClientOptions {
	return client.ClientOptions{
		Profile:               profile,
		ConnectionName:        s.ConnectionName,
		IDE:                   s.IDE,
		AdditionalArgs:        s.AdditionalArgs,
		AutoApprove:           s.AutoApprove,
		SkipSettingsCheck:     s.SkipSettingsCheck,
		ExternalServerCheck:   s.Check,
		ExternalServerTimeout: s.Timeout,
		ShutdownDelay:         defaultShutdownDelay,
		MaxClients:            defaultMaxClients,
		HandoverTimeout:       defaultHandoverTimeout,
		KeepaliveInterval:     defaultKeepaliveInterval,
		ServerTimeout:         defaultServerTimeout,
		ClientPublicKeyName:   clientPublicKeyName,
		ClientPrivateKeyName:  clientPrivateKeyName,
		ServerPublicKeyName:   serverPublicKeyName,
	}
}
