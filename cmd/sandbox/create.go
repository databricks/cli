package sandbox

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/databricks-sdk-go/apierr"
	sdk "github.com/databricks/databricks-sdk-go/service/sandbox"
	"github.com/spf13/cobra"
)

func newCreateCommand() *cobra.Command {
	var name string
	var outputJSON bool
	var compute sdk.ComputeSpec
	var persistenceEnabled bool

	cmd := &cobra.Command{
		Use:   "create",
		Short: "Create a new Sandbox environment",
		Long: `Create a new Sandbox environment.

Creates a new personal development environment backed by a microVM.
Blocks until the sandbox is running and prints the sandbox ID.

Use --cpu and --memory-mib to request a custom size. These flags require the
sandbox sizing preview.

Use --persistence-enabled to keep files in the sandbox home directory across
stop and start, or --persistence-enabled=false to disable persistence. If you
omit the flag, the service defaults to no persistence where the new default
has rolled out.

Examples:
  databricks sandbox create
  databricks sandbox create --name my-project
  databricks sandbox create --cpu 8
  databricks sandbox create --memory-mib 32768
  databricks sandbox create --persistence-enabled
  databricks sandbox create --persistence-enabled=false
  databricks sandbox create --json`,
		PreRunE: root.MustWorkspaceClient,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateName(name); err != nil {
				return err
			}
			if cmd.Flags().Changed("cpu") && (compute.Cpu <= 0 || math.IsNaN(compute.Cpu) || math.IsInf(compute.Cpu, 0)) {
				return errors.New("--cpu must be a positive finite number")
			}
			if cmd.Flags().Changed("memory-mib") && compute.MemoryMib <= 0 {
				return errors.New("--memory-mib must be a positive integer")
			}

			ctx := cmd.Context()
			w := cmdctx.WorkspaceClient(ctx)
			api, err := newSandboxAPI(w)
			if err != nil {
				return err
			}

			wantJSON := jsonOutput(cmd, outputJSON)
			var persistence *bool
			if cmd.Flags().Changed("persistence-enabled") {
				persistence = &persistenceEnabled
			}

			// In JSON mode, suppress the spinner+ok lines so the only thing
			// on stdout/stderr that a scripted caller has to parse is the
			// JSON body itself.
			var result *sdk.Sandbox
			if wantJSON {
				result, err = createAndWait(ctx, api, name, compute, persistence, nil)
				if err != nil {
					return fmt.Errorf("failed to create sandbox: %w", err)
				}
			} else {
				s := spin(ctx, "Provisioning your sandbox…")
				defer s.Close()
				result, err = createAndWait(ctx, api, name, compute, persistence, s)
				if err != nil {
					s.fail("Failed to create sandbox")
					return fmt.Errorf("failed to create sandbox: %w", err)
				}
				s.ok("Sandbox " + cmdio.Bold(ctx, sandboxResourceID(result)) + " is " + status(ctx, sandboxStatus(result)))
			}

			profile := w.Config.Profile
			if profile == "" {
				profile = w.Config.Host
			}

			// Only clobber an existing default if it's actually gone
			// (404). Transient errors (5xx, network blip, rate limit)
			// must not silently overwrite the user's chosen default.
			currentDefault := getDefault(ctx, profile)
			shouldSetDefault := currentDefault == ""
			if !shouldSetDefault {
				if _, err := api.get(ctx, currentDefault); errors.Is(err, apierr.ErrNotFound) {
					shouldSetDefault = true
				}
			}
			if shouldSetDefault {
				if err := setDefault(ctx, profile, sandboxResourceID(result)); err != nil {
					warn(ctx, fmt.Sprintf("Could not save default: %v", err))
				} else if !wantJSON {
					field(ctx, cmd.ErrOrStderr(), "default", sandboxResourceID(result))
				}
			}

			if wantJSON {
				enc := json.NewEncoder(cmd.OutOrStdout())
				enc.SetIndent("", "  ")
				return enc.Encode(result)
			}

			blank(cmd.ErrOrStderr())
			fmt.Fprintln(cmd.OutOrStdout(), sandboxResourceID(result))
			return nil
		},
	}

	cmd.Flags().StringVar(&name, "name", "", "Display label for the sandbox (max 256 bytes)")
	cmd.Flags().BoolVar(&outputJSON, "json", false, "Output as JSON")
	cmd.Flags().Float64Var(&compute.Cpu, "cpu", 0, "Requested vCPUs (requires sizing preview)")
	cmd.Flags().IntVar(&compute.MemoryMib, "memory-mib", 0, "Requested memory in MiB (requires sizing preview)")

	cmd.Flags().BoolVar(&persistenceEnabled, "persistence-enabled", false, "Persist sandbox files across stop/start")

	return cmd
}

func createAndWait(ctx context.Context, api *sandboxAPI, name string, compute sdk.ComputeSpec, persistenceEnabled *bool, s *spinner) (*sdk.Sandbox, error) {
	result, err := api.create(ctx, name, compute, persistenceEnabled)
	// A retry can hide an accepted create. Preserve its ID, but keep failures
	// out of the default and do not adopt a potentially unrelated collision.
	if result != nil {
		profile := api.w.Config.Profile
		if profile == "" {
			profile = api.w.Config.Host
		}
		label := name
		if err != nil {
			label = ""
		}
		_ = upsertSandbox(ctx, profile, sandboxResourceID(result), label)
	}
	if err != nil {
		return nil, err
	}

	if sandboxStatus(result) != "Running" {
		final, err := api.waitForRunning(ctx, sandboxResourceID(result), result, false, func(_ *sdk.Sandbox) {
			if s != nil {
				s.Update("Provisioning " + sandboxResourceID(result) + "…")
			}
		})
		if err != nil {
			return nil, fmt.Errorf("sandbox %s was created but is not ready: %w", sandboxResourceID(result), err)
		}
		result = final
	}
	return result, nil
}
