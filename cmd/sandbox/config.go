package sandbox

import (
	"errors"
	"fmt"
	"time"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/spf13/cobra"
)

// minIdleTimeoutSecs / maxIdleTimeoutSecs mirror the server-side bounds
// on `idle_timeout`. Pre-flighting client-side gives a clearer error
// than waiting for the server's INVALID_ARGUMENT.
const (
	minIdleTimeoutSecs = 60
	maxIdleTimeoutSecs = 86_400
)

func newConfigCommand() *cobra.Command {
	var idleTimeoutFlag string
	var noAutostopFlag bool
	var nameFlag string

	cmd := &cobra.Command{
		Use:   "config <sandbox-id>",
		Short: "Configure a Sandbox's name and auto-stop policy",
		Long: `Configure a Sandbox's name and auto-stop policy.

Pass any combination:

  --name <label>              Display label for the sandbox (max 256 bytes).
                              Pass an empty string to clear.

  --idle-timeout <duration>   Per-sandbox idle timeout. The watchdog reaps
                              the sandbox after this much idle time. Pass
                              0 (or 0s) to disable idle auto-stop.
                              Valid range when set:
                              1m to 24h.

  --no-autostop[=true|false]  When true, the sandbox is exempt from
                              idle-driven auto-stop entirely. This
                              replaces the configured idle timeout with
                              zero. Pass --no-autostop=false to re-enable
                              at 10m, or supply an explicit idle timeout.
                              Setting --idle-timeout to a
                              non-zero value in a later call clears
                              --no-autostop automatically. Sandbox still
                              stops on explicit 'databricks sandbox delete'.

Examples:
  databricks sandbox config happy-panda-1234 --name my-project
  databricks sandbox config happy-panda-1234 --idle-timeout 15m
  databricks sandbox config happy-panda-1234 --idle-timeout 1h30m
  databricks sandbox config happy-panda-1234 --idle-timeout 0           # disable idle auto-stop
  databricks sandbox config happy-panda-1234 --no-autostop                  # never auto-stop
  databricks sandbox config happy-panda-1234 --no-autostop=false            # back to timeout path
  databricks sandbox config happy-panda-1234 --idle-timeout 30m --no-autostop=false`,
		Args:              cobra.ExactArgs(1),
		PreRunE:           root.MustWorkspaceClient,
		ValidArgsFunction: completeSandboxIDs,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			w := cmdctx.WorkspaceClient(ctx)
			api, err := newSandboxAPI(ctx, w)
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()

			profile := w.Config.Profile
			if profile == "" {
				profile = w.Config.Host
			}

			id, err := resolveLocalID(ctx, profile, args[0])
			if err != nil {
				return err
			}

			var idleSecs *int64
			if cmd.Flags().Changed("idle-timeout") {
				secs, err := parseIdleTimeoutFlag(idleTimeoutFlag)
				if err != nil {
					return err
				}
				idleSecs = &secs
			}

			var noAutostop *bool
			if cmd.Flags().Changed("no-autostop") {
				p := noAutostopFlag
				noAutostop = &p
			}

			var name *string
			if cmd.Flags().Changed("name") {
				if err := validateName(nameFlag); err != nil {
					return err
				}
				n := nameFlag
				name = &n
			}

			if idleSecs == nil && noAutostop == nil && name == nil {
				return errors.New("nothing to update — pass --name, --idle-timeout, and/or --no-autostop")
			}

			updated, err := api.update(ctx, id, name, idleSecs, noAutostop)
			if err != nil {
				return fmt.Errorf("failed to update sandbox %s: %w", id, err)
			}
			_ = upsertSandbox(ctx, profile, sandboxResourceID(updated), sandboxLabel(updated))

			blank(out)
			field(ctx, out, "id", cmdio.Bold(ctx, sandboxResourceID(updated)))
			if sandboxLabel(updated) != "" {
				field(ctx, out, "name", sandboxLabel(updated))
			}
			field(ctx, out, "autostop", cmdio.Faint(ctx, autoStopLabel(updated)))
			blank(out)
			return nil
		},
	}

	cmd.Flags().StringVar(&nameFlag, "name", "",
		"Display label for the sandbox (max 256 bytes). Pass --name= to clear.")
	cmd.Flags().StringVar(&idleTimeoutFlag, "idle-timeout", "",
		"Idle timeout (e.g. 15m, 1h30m, 90s). Pass 0 to disable idle auto-stop.")
	cmd.Flags().BoolVar(&noAutostopFlag, "no-autostop", false,
		"When true, this sandbox never auto-stops on idle. Pass --no-autostop=false to revert.")

	return cmd
}

// parseIdleTimeoutFlag accepts the same syntax as time.ParseDuration plus
// the special-case "0" / "0s" → disable idle auto-stop. Anything else outside the
// [60s, 86400s] window is rejected client-side.
func parseIdleTimeoutFlag(raw string) (int64, error) {
	d, err := time.ParseDuration(raw)
	if err != nil {
		// Allow bare integer seconds as a convenience (`--idle-timeout 900`).
		var secs int64
		if _, e2 := fmt.Sscanf(raw, "%d", &secs); e2 == nil {
			return checkIdleSecs(secs)
		}
		return 0, fmt.Errorf("invalid --idle-timeout %q: %w (use Go duration syntax, e.g. 15m, 1h30m)", raw, err)
	}
	return checkIdleSecs(int64(d.Seconds()))
}

func checkIdleSecs(secs int64) (int64, error) {
	if secs == 0 {
		return 0, nil // disable idle auto-stop
	}
	if secs < minIdleTimeoutSecs || secs > maxIdleTimeoutSecs {
		// Echo bounds in Go duration form so they match the input the
		// user typed (raw seconds like `86400s` reads as a different
		// unit).
		return 0, fmt.Errorf(
			"idle-timeout must be 0 (disable auto-stop) or between %s and %s, got %s",
			formatDurationSecs(minIdleTimeoutSecs),
			formatDurationSecs(maxIdleTimeoutSecs),
			formatDurationSecs(secs),
		)
	}
	return secs, nil
}
