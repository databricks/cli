package ssh

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/databricks/cli/experimental/ssh/internal/client"
	"github.com/databricks/cli/experimental/ssh/internal/keys"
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

// PrepareExternalServerKeys creates the connection's secret scope and client key pair. Call it
// before starting the server, so the server finds the client key as soon as it starts.
//
//deadcode:allow called by `air ssh`, which comes in the next PR
func PrepareExternalServerKeys(ctx context.Context, w *databricks.WorkspaceClient, connectionName string) error {
	scope, err := keys.CreateKeysSecretScope(ctx, w, connectionName, true)
	if err != nil {
		return fmt.Errorf("failed to create secret scope: %w", err)
	}
	_, _, err = keys.CheckAndGenerateSSHKeyPairFromSecrets(ctx, w, scope, clientPrivateKeyName, clientPublicKeyName)
	if err != nil {
		return fmt.Errorf("failed to create the SSH client key: %w", err)
	}
	return nil
}

// ConnectToExternalServer waits for the server and connects to it.
//
//deadcode:allow called by `air ssh`, which comes in the next PR
func ConnectToExternalServer(ctx context.Context, w *databricks.WorkspaceClient, s ExternalServer) error {
	// Without a check the client would submit a server job of its own instead of waiting.
	if s.Check == nil {
		return errors.New("an external SSH server needs a check")
	}
	opts := externalServerOptions(w.Config.Profile, s)
	if err := opts.Validate(); err != nil {
		return err
	}
	return client.Run(ctx, w, opts)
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
