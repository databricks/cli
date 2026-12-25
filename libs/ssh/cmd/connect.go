package ssh

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/exitcode"
	"github.com/databricks/cli/libs/ssh/internal/client"
	"github.com/databricks/databricks-sdk-go/config"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// resolveServerTimeout returns the lifetime to submit the SSH tunnel server job with.
//
// Before --server-timeout existed the lifetime was max(24h, --shutdown-delay), so
// `ssh setup --shutdown-delay=48h` produced a working 48h tunnel and persisted that delay into
// the generated ProxyCommand. Keep honoring it whenever --server-timeout is not set: OpenSSH
// runs a persisted ProxyCommand verbatim, so a user whose host config predates the flag cannot
// add it, and rejecting the pair would break `ssh <name>` with an error naming a flag they have
// no way to pass. An explicit --server-timeout always wins, and ClientOptions.Validate still
// rejects a shutdown delay that outlives a lifetime the user asked for explicitly.
func resolveServerTimeout(flags *pflag.FlagSet, serverTimeout, shutdownDelay time.Duration) time.Duration {
	if flags.Changed("server-timeout") {
		return serverTimeout
	}
	return max(serverTimeout, shutdownDelay)
}

// A var so tests can shorten it.
var proxyStartupRetryBudget = client.ProxyStartupRetryBudget

func newConnectCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "connect",
		Short: "Connect to your Databricks compute and workspace via SSH",
		Long: `Connect to your Databricks compute and workspace via SSH.

Connect to serverless:
  databricks ssh connect
  databricks ssh connect --accelerator=<GPU_type>   # AI Runtime
  databricks ssh connect --base-environment=<name>  # custom base environment
  databricks ssh connect --environment-version=6    # serverless environment version

Connect to a dedicated cluster:
  databricks ssh connect --cluster=<cluster-id>

Open a specific folder in the IDE and the shell:
  databricks ssh connect --ide=cursor --folder=/Workspace/Users/<user>/my-project`,
	}

	var clusterID string
	var connectionName string
	var accelerator string
	var acceleratorPoolID string
	var proxyMode bool
	var ide string
	var folder string
	var serverMetadata string
	var shutdownDelay time.Duration
	var maxClients int
	var serverTimeout time.Duration
	var handoverTimeout time.Duration
	var releasesDir string
	var autoStartCluster bool
	var knownHostsDir string
	var liteswap string
	var node int
	var skipSettingsCheck bool
	var environmentVersion int
	var baseEnvironment string
	var autoApprove bool
	var usagePolicyID string
	var keepDetachedProcesses bool
	// Zero outside proxy mode, where startup steps are not retried.
	var startupDeadline time.Time

	cmd.Flags().StringVar(&clusterID, "cluster", "", "Databricks dedicated cluster ID")
	cmd.Flags().DurationVar(&shutdownDelay, "shutdown-delay", defaultShutdownDelay, "Delay before shutting down the server after the last client disconnects")
	cmd.Flags().IntVar(&maxClients, "max-clients", defaultMaxClients, "Maximum number of SSH clients")
	cmd.Flags().DurationVar(&serverTimeout, "server-timeout", defaultServerTimeout, "Maximum lifetime of the SSH server; it is terminated after this duration even if clients are connected")
	cmd.Flags().BoolVar(&autoStartCluster, "auto-start-cluster", true, "Automatically start the cluster if it is not running")
	cmd.Flags().BoolVar(&keepDetachedProcesses, "keep-detached-processes", false, "Keep the SSH server and detached processes (tmux, setsid, nohup) running while detached work remains, bounded by --server-timeout")

	cmd.Flags().StringVar(&connectionName, "name", "", "Connection name to reuse across sessions (serverless only)")
	cmd.Flags().StringVar(&accelerator, "accelerator", "", "Serverless GPU accelerator type, for example GPU_1xA10 or GPU_8xH100; the workspace decides which types and environment versions are available (list them with 'databricks air run -h config.compute.accelerator_type')")
	// Private preview: not listed in help.
	cmd.Flags().StringVar(&acceleratorPoolID, "accelerator-pool-id", "", "GPU pool for serverless GPU compute, or ON_DEMAND")
	cmd.Flags().MarkHidden("accelerator-pool-id")
	cmd.Flags().StringVar(&ide, "ide", "", "Open remote IDE window (vscode or cursor)")
	cmd.Flags().StringVar(&folder, "folder", "", "Absolute path of the remote folder to open in the IDE and start the interactive shell in (default: your workspace home folder, /Workspace/Users/<user>/)")
	cmd.Flags().StringVar(&usagePolicyID, "usage-policy-id", "", "Usage policy ID for the serverless SSH server job (serverless only)")

	cmd.Flags().BoolVar(&proxyMode, "proxy", false, "ProxyCommand mode")
	cmd.Flags().MarkHidden("proxy")
	cmd.Flags().StringVar(&serverMetadata, "metadata", "", "Metadata of the running SSH server (format: <user_name>,<port>)")
	cmd.Flags().MarkHidden("metadata")
	cmd.Flags().DurationVar(&handoverTimeout, "handover-timeout", defaultHandoverTimeout, "How often the CLI should reconnect to the server with new auth")
	cmd.Flags().MarkHidden("handover-timeout")

	cmd.Flags().StringVar(&releasesDir, "releases-dir", "", "Directory for local SSH tunnel development releases")
	cmd.Flags().MarkHidden("releases-dir")

	cmd.Flags().StringVar(&knownHostsDir, "known-hosts-dir", "", "Directory for the known hosts files the CLI maintains for tunnel connections")
	cmd.Flags().MarkHidden("known-hosts-dir")

	cmd.Flags().StringVar(&liteswap, "liteswap", "", "Liteswap header value for traffic routing (dev/test only)")
	cmd.Flags().MarkHidden("liteswap")

	// Set by `air ssh --node` in the ProxyCommand of a multi-node AI Runtime session.
	cmd.Flags().IntVar(&node, "node", 0, "Node of a multi-node AI Runtime session to connect to")
	cmd.Flags().MarkHidden("node")

	cmd.Flags().BoolVar(&skipSettingsCheck, "skip-settings-check", false, "Skip checking and updating IDE settings")
	cmd.Flags().MarkHidden("skip-settings-check")

	// 0 means not set: the default then depends on --accelerator, Validate can detect a real
	// --environment-version + --base-environment conflict, and ToProxyCommand only persists an
	// explicit version.
	cmd.Flags().IntVar(&environmentVersion, "environment-version", 0, fmt.Sprintf(
		"Serverless environment version for the SSH server job (serverless only; defaults to %d for CPU and %d with --accelerator)",
		client.DefaultCPUEnvironmentVersion, client.DefaultGPUEnvironmentVersion))

	cmd.Flags().StringVar(&baseEnvironment, "base-environment", "", "Custom base environment for serverless compute: an env.yaml path, a workspace-base-environments resource ID, or a display name")

	cmd.Flags().BoolVar(&autoApprove, "auto-approve", false, "Skip confirmation prompts, installing IDE extensions and applying IDE settings without asking")

	cmd.PreRunE = func(cmd *cobra.Command, args []string) error {
		// CLI in the proxy mode is executed by the ssh client and can't prompt for input
		if proxyMode {
			cmd.SetContext(root.SkipPrompt(cmd.Context()))
		}
		// We want to avoid the situation where the connect command works because it pulls the auth config from a bundle,
		// but fails if it's executed outside of it (which will happen when using remote development IDE features).
		cmd.SetContext(root.SkipLoadBundle(cmd.Context()))
		if !proxyMode {
			return root.MustWorkspaceClient(cmd, args)
		}
		// The IDE starts a new ProxyCommand when it reconnects, possibly while the network is still
		// down. Wait for it, starting with the token refresh in MustWorkspaceClient, instead of
		// exiting on the first request that cannot leave the machine.
		startupDeadline = time.Now().Add(proxyStartupRetryBudget)
		base := cmd.Context()
		return client.RetryWhileOffline(base, startupDeadline, func(ctx context.Context) error {
			// The attempt's requests, those of U2M auth included, end when ctx does, which for a
			// retry is at the deadline. They are bound through the transport because U2M auth
			// sends them on a context of its own. A token refresh that has been sent is not
			// ended: the server may already have rotated the refresh token, and the refresh must
			// get to store the new one.
			var transport *client.StartupTransport
			// MustWorkspaceClient runs on base and not on ctx: the token cache would stop waiting
			// for a refresh when ctx ends, while the refresh may still store the token the server
			// rotated. On base, it returns once the refresh has ended. Every attempt starts from
			// base because MustWorkspaceClient initializes the diagnostics state of the command's
			// context and must not see one it initialized on an earlier attempt.
			cmd.SetContext(root.WithHTTPTransport(base, func(cfg *config.Config) http.RoundTripper {
				transport = client.NewStartupTransport(ctx, client.NewProxyModeTransport(cfg))
				return transport
			}))
			if err := root.MustWorkspaceClient(cmd, args); err != nil {
				// The token cache also stops waiting for a refresh after a timeout of its own.
				transport.Abort()
				return err
			}
			transport.Release()
			return nil
		})
	}

	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		ctx := cmd.Context()
		wsClient := cmdctx.WorkspaceClient(ctx)
		if connectionName == "" && clusterID == "" && !proxyMode {
			connectionName = client.GenerateDefaultConnectionName(wsClient.Config.Host, accelerator, baseEnvironment, environmentVersion, acceleratorPoolID)
		}
		// Serverless GPU compute can take much longer to provision than CPU compute,
		// so allow extra time for the SSH server job to start.
		startupTimeout := taskStartupTimeout
		if accelerator != "" {
			startupTimeout = gpuTaskStartupTimeout
		}
		opts := client.ClientOptions{
			Profile:               wsClient.Config.Profile,
			ClusterID:             clusterID,
			ConnectionName:        connectionName,
			Accelerator:           accelerator,
			AcceleratorPoolID:     acceleratorPoolID,
			ProxyMode:             proxyMode,
			IDE:                   ide,
			Folder:                folder,
			ServerMetadata:        serverMetadata,
			ShutdownDelay:         shutdownDelay,
			MaxClients:            maxClients,
			HandoverTimeout:       handoverTimeout,
			KeepaliveInterval:     defaultKeepaliveInterval,
			ReleasesDir:           releasesDir,
			ServerTimeout:         resolveServerTimeout(cmd.Flags(), serverTimeout, shutdownDelay),
			TaskStartupTimeout:    startupTimeout,
			AutoStartCluster:      autoStartCluster,
			ClientPublicKeyName:   clientPublicKeyName,
			ClientPrivateKeyName:  clientPrivateKeyName,
			ServerPublicKeyName:   serverPublicKeyName,
			KnownHostsDir:         knownHostsDir,
			Liteswap:              liteswap,
			Node:                  node,
			SkipSettingsCheck:     skipSettingsCheck,
			EnvironmentVersion:    environmentVersion,
			BaseEnvironment:       baseEnvironment,
			AdditionalArgs:        args,
			AutoApprove:           autoApprove,
			UsagePolicyID:         usagePolicyID,
			KeepDetachedProcesses: keepDetachedProcesses,
			StartupDeadline:       startupDeadline,
			MaxClientsSet:         cmd.Flags().Changed("max-clients"),
			ShutdownDelaySet:      cmd.Flags().Changed("shutdown-delay"),
			ServerTimeoutSet:      cmd.Flags().Changed("server-timeout"),
		}
		if err := opts.Validate(); err != nil {
			return exitcode.AsUsage(err)
		}
		return client.Run(ctx, wsClient, opts)
	}

	return cmd
}
