package sandbox

import (
	"context"
	"fmt"
	"strings"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/cmdio"
	sdk "github.com/databricks/databricks-sdk-go/service/sandbox"
	"github.com/spf13/cobra"
)

func newStartCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "start <sandbox-id>",
		Short: "Start a stopped Sandbox environment",
		Long: `Start a stopped Sandbox environment.

Boots the backing microVM and blocks until the sandbox reaches
Running (or up to 10 minutes). 'databricks sandbox ssh' already
auto-starts a stopped sandbox on connection, so this command is
mostly useful for pre-warming an environment without immediately
connecting, or when a script needs to be sure the sandbox is up
before continuing.

Starting an already-running sandbox is a no-op.

Example:
  databricks sandbox start happy-panda-1234`,
		Args:              cobra.ExactArgs(1),
		PreRunE:           root.MustWorkspaceClient,
		ValidArgsFunction: completeSandboxIDs,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			w := cmdctx.WorkspaceClient(ctx)
			api, err := newSandboxAPI(w)
			if err != nil {
				return err
			}

			profile := w.Config.Profile
			if profile == "" {
				profile = w.Config.Host
			}

			sandboxID, err := resolveLocalID(ctx, profile, args[0])
			if err != nil {
				return err
			}

			s := spin(ctx, "Starting "+sandboxID+"…")
			defer s.Close()

			current, err := api.get(ctx, sandboxID)
			if err != nil {
				return fmt.Errorf("failed to start sandbox %s: %w", sandboxID, err)
			}
			updated, err := api.waitForRunning(ctx, sandboxID, current, true, func(_ *sdk.Sandbox) { s.Update("Starting " + sandboxID + "…") })
			if err != nil {
				s.fail("Failed to start " + sandboxID)
				return fmt.Errorf("failed to start sandbox %s: %w", sandboxID, err)
			}
			_ = upsertSandbox(ctx, profile, sandboxResourceID(updated), sandboxLabel(updated))
			if sandboxStatus(current) == "Running" {
				s.ok("Already running " + cmdio.Bold(ctx, sandboxResourceID(updated)))
				return nil
			}

			s.ok("Started " + cmdio.Bold(ctx, sandboxResourceID(updated)))
			return nil
		},
	}

	return cmd
}

// ensureRunning starts the sandbox before port forwarding opens a connection.
// The caller must not have a spinner open.
func ensureRunning(ctx context.Context, api *sandboxAPI, id, currentStatus string) (*sdk.Sandbox, error) {
	if strings.EqualFold(currentStatus, "running") {
		return &sdk.Sandbox{Name: "sandboxes/" + id, Status: &sdk.SandboxStatus{State: sdk.SandboxStateSandboxStateRunning}}, nil
	}
	s := spin(ctx, "Starting "+cmdio.Bold(ctx, id)+"…")
	defer s.Close()
	sb, err := api.waitForRunning(ctx, id, nil, true, func(_ *sdk.Sandbox) { s.Update("Starting " + id + "…") })
	if err != nil {
		s.fail("Failed to start " + id)
		return nil, err
	}
	s.ok("Started " + cmdio.Bold(ctx, id))
	return sb, nil
}
