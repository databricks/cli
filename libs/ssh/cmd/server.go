package ssh

import (
	"time"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/ssh/internal/server"
	"github.com/spf13/cobra"
)

func newServerCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "server",
		Short: "Run SSH tunnel server",
		Long: `Run SSH tunnel server.

This command starts an SSH tunnel server that accepts WebSocket connections
and proxies them to local SSH daemon processes.`,
		// This is an internal command spawned by the SSH client running the "ssh-server-bootstrap.py" job
		Hidden: true,
	}

	var maxClients int
	var shutdownDelay time.Duration
	var serverTimeout time.Duration
	var clusterID string
	var sessionID string
	var version string
	var secretScopeName string
	var authorizedKeySecretName string
	var serverless bool
	var usagePolicyID string
	var keepDetachedProcesses bool
	var baseEnvironment string
	var environmentVersion int
	var accelerator string
	var acceleratorPoolID string
	var jobRunID string

	cmd.Flags().StringVar(&clusterID, "cluster", "", "Databricks cluster ID")
	cmd.MarkFlagRequired("cluster")
	cmd.Flags().StringVar(&sessionID, "session-id", "", "Session identifier (cluster ID or serverless connection name)")
	cmd.MarkFlagRequired("session-id")
	cmd.Flags().StringVar(&secretScopeName, "secret-scope-name", "", "Databricks secret scope name to store SSH keys")
	cmd.MarkFlagRequired("secret-scope-name")
	cmd.Flags().StringVar(&authorizedKeySecretName, "authorized-key-secret-name", "", "Name of the secret containing the client public key")
	cmd.MarkFlagRequired("authorized-key-secret-name")

	cmd.Flags().IntVar(&maxClients, "max-clients", defaultMaxClients, "Maximum number of SSH clients")
	cmd.Flags().DurationVar(&shutdownDelay, "shutdown-delay", defaultShutdownDelay, "Delay before shutting down the server when there are no active connections")
	cmd.Flags().DurationVar(&serverTimeout, "server-timeout", 0, "Maximum lifetime the job was submitted with")
	cmd.Flags().StringVar(&version, "version", "", "Client version of the Databricks CLI")
	cmd.Flags().BoolVar(&serverless, "serverless", false, "Whether the server runs on serverless compute")
	cmd.Flags().StringVar(&usagePolicyID, "usage-policy-id", "", "Usage policy ID the job was submitted with")
	cmd.Flags().BoolVar(&keepDetachedProcesses, "keep-detached-processes", false, "Keep the SSH server running while detached processes are alive")
	cmd.Flags().StringVar(&baseEnvironment, "base-environment", "", "Serverless base environment the job was submitted with")
	cmd.Flags().IntVar(&environmentVersion, "environment-version", 0, "Serverless environment version the job was submitted with")
	cmd.Flags().StringVar(&accelerator, "accelerator", "", "Hardware accelerator the job was submitted with")
	cmd.Flags().StringVar(&acceleratorPoolID, "accelerator-pool-id", "", "GPU pool the job was submitted with")
	cmd.Flags().StringVar(&jobRunID, "job-run-id", "", "ID of the job run that started the server")

	cmd.PreRunE = func(cmd *cobra.Command, args []string) error {
		// The server can be executed under a directory with an invalid bundle configuration.
		// We do not want to error out in this case.
		// The auth is setup by the job logic that executes this command.
		cmd.SetContext(root.SkipLoadBundle(cmd.Context()))
		// The command should be executed in a non-interactive environment, but let's be explicit about no prompts.
		cmd.SetContext(root.SkipPrompt(cmd.Context()))
		return root.MustWorkspaceClient(cmd, args)
	}

	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		ctx := cmd.Context()
		wsc := cmdctx.WorkspaceClient(ctx)
		// Set by the AI Runtime launcher on every node of a multi-node `air ssh` session.
		nodes, err := server.NodesFromEnv(func(key string) string { return env.Get(ctx, key) })
		if err != nil {
			return err
		}
		opts := server.ServerOptions{
			ClusterID:               clusterID,
			SessionID:               sessionID,
			MaxClients:              maxClients,
			ShutdownDelay:           shutdownDelay,
			ServerTimeout:           serverTimeout,
			Version:                 version,
			ConfigDir:               serverConfigDir,
			SecretScopeName:         secretScopeName,
			ServerPrivateKeyName:    serverPrivateKeyName,
			ServerPublicKeyName:     serverPublicKeyName,
			AuthorizedKeySecretName: authorizedKeySecretName,
			DefaultPort:             defaultServerPort,
			PortRange:               serverPortRange,
			Serverless:              serverless,
			UsagePolicyID:           usagePolicyID,
			KeepDetachedProcesses:   keepDetachedProcesses,
			BaseEnvironment:         baseEnvironment,
			EnvironmentVersion:      environmentVersion,
			Accelerator:             accelerator,
			Nodes:                   nodes,
			AcceleratorPoolID:       acceleratorPoolID,
			JobRunID:                jobRunID,
		}
		return server.Run(ctx, wsc, opts)
	}

	return cmd
}
