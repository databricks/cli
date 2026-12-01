package ssh

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/databricks/cli/experimental/ssh/internal/client"
	"github.com/databricks/cli/experimental/ssh/internal/keys"
	"github.com/databricks/cli/internal/build"
	"github.com/databricks/databricks-sdk-go"
)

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
}

// PrepareExternalServer checks s and readies everything the server needs to start, before the
// caller starts it: the connection's secret scope with the client key, and this CLI version's
// server binaries, which the server runs. Checking first means bad options fail before anything
// is created or started. It returns the scope, which the caller deletes if it then fails to
// start the server.
//
//deadcode:allow called by `air ssh`, which comes in the next PR
func PrepareExternalServer(ctx context.Context, w *databricks.WorkspaceClient, s ExternalServer) (string, error) {
	if err := validateExternalServer(w.Config.Profile, s); err != nil {
		return "", err
	}
	scope, err := keys.CreateKeysSecretScope(ctx, w, s.ConnectionName, true)
	if err != nil {
		return "", fmt.Errorf("failed to create secret scope: %w", err)
	}
	_, _, err = keys.CheckAndGenerateSSHKeyPairFromSecrets(ctx, w, scope, clientPrivateKeyName, clientPublicKeyName)
	if err != nil {
		return "", fmt.Errorf("failed to create the SSH client key: %w", err)
	}
	if err := client.UploadTunnelReleases(ctx, w, build.GetInfo().Version, ""); err != nil {
		return "", fmt.Errorf("failed to upload ssh-tunnel binaries: %w", err)
	}
	return scope, nil
}

// ConnectToExternalServer waits for the server prepared by PrepareExternalServer and connects.
//
//deadcode:allow called by `air ssh`, which comes in the next PR
func ConnectToExternalServer(ctx context.Context, w *databricks.WorkspaceClient, s ExternalServer) error {
	if err := validateExternalServer(w.Config.Profile, s); err != nil {
		return err
	}
	return client.Run(ctx, w, externalServerOptions(w.Config.Profile, s))
}

func validateExternalServer(profile string, s ExternalServer) error {
	// Without a check the client would submit a server job of its own instead of waiting.
	if s.Check == nil {
		return errors.New("an external SSH server needs a check")
	}
	opts := externalServerOptions(profile, s)
	return opts.Validate()
}

// externalServerOptions are the `ssh connect` defaults for a server this client does not start.
// The server-side settings (max clients, shutdown delay, server timeout) only satisfy Validate:
// the server's own flags decide them.
func externalServerOptions(profile string, s ExternalServer) client.ClientOptions {
	return client.ClientOptions{
		Profile:               profile,
		ConnectionName:        s.ConnectionName,
		IDE:                   s.IDE,
		AdditionalArgs:        s.AdditionalArgs,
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
