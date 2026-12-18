package aircmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/cli/libs/gpupools"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/spf13/cobra"
)

// resourceNamePrefix is the AIP resource-name prefix on ProvisionedCapacity.name
// ("provisioned-capacities/{id}"). The CLI shows and accepts the bare id.
const resourceNamePrefix = "provisioned-capacities/"

// poolListData is the `air pools list` payload. Usage counts are intentionally
// absent: the list endpoint does not populate them (they come from `air pools get`).
type poolListData struct {
	Rows []poolRow `json:"pools"`
}

type poolRow struct {
	ID                   string `json:"pool_id"`
	AcceleratorType      string `json:"accelerator_type"`
	ReservedAccelerators int64  `json:"reserved_accelerators"`
}

// poolDetailData is the `air pools get` payload. Usage is a pointer because it is
// populated only when the pool reports it.
type poolDetailData struct {
	ID                   string `json:"pool_id"`
	AcceleratorType      string `json:"accelerator_type"`
	ReservedAccelerators int64  `json:"reserved_accelerators"`
	UsedAccelerators     *int64 `json:"used_accelerators"`
	IdleAccelerators     *int64 `json:"idle_accelerators"`
}

// poolID strips the AIP resource-name prefix, returning the bare id. Input may
// already be the bare id (from a user argument) or the full resource name (from
// a response's name field).
func poolID(name string) string {
	return strings.TrimPrefix(name, resourceNamePrefix)
}

// poolAPIError classifies a pools call failure into the CLI's error envelope,
// matching how `air get` classifies run lookups.
func poolAPIError(ctx context.Context, cmd *cobra.Command, action string, err error) error {
	// The handler gates the API behind a SAFE flag and reports FEATURE_DISABLED
	// where it is not yet rolled out. That is a permanent state for the
	// workspace, not a retryable failure — and its explicit error code is more
	// specific than the generic 403 it may arrive as, so check it first.
	if apiErr, ok := errors.AsType[*apierr.APIError](err); ok && apiErr.ErrorCode == "FEATURE_DISABLED" {
		return renderError(ctx, cmd, "FEATURE_DISABLED", "PERMANENT", false,
			errors.New("the GPU Pools API is not enabled for this workspace"))
	}
	if errors.Is(err, apierr.ErrUnauthenticated) || errors.Is(err, apierr.ErrPermissionDenied) {
		return authError(ctx, cmd, err)
	}
	return renderError(ctx, cmd, "INTERNAL_ERROR", "TRANSIENT", true,
		fmt.Errorf("failed to %s: %w", action, err))
}

func newPoolsCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "pools",
		Short: "View provisioned GPU Pools, if any (not required to run)",
		Long: `View GPU Pools provisioned for your workspace.

A GPU Pool is dedicated accelerator capacity that your Databricks account team
provisions. Pools are optional. When the workspace has a pool for a run's
accelerator type, a run that omits compute.accelerator_pool_id may be placed
on it. To choose, set compute.accelerator_pool_id to a pool ID, or to
ON_DEMAND for on-demand capacity.`,
		RunE: root.ReportUnknownSubcommand,
	}

	cmd.AddCommand(newGetPoolCommand())
	cmd.AddCommand(newListPoolsCommand())

	return cmd
}

func newListPoolsCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "list",
		Args:  root.NoArgs,
		Short: "List the GPU Pools available to the current workspace",
	}

	cmd.PreRunE = func(cmd *cobra.Command, args []string) error {
		err := root.MustWorkspaceClient(cmd, args)
		if err == nil || errors.Is(err, root.ErrAlreadyPrinted) {
			return err
		}
		return authError(cmd.Context(), cmd, err)
	}

	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		pools, err := gpupools.List(ctx, w)
		if err != nil {
			return poolAPIError(ctx, cmd, "list GPU Pools", err)
		}

		data := poolListData{Rows: make([]poolRow, 0, len(pools))}
		for _, p := range pools {
			data.Rows = append(data.Rows, poolRowFrom(p))
		}

		if root.OutputType(cmd) != flags.OutputText {
			return renderEnvelope(ctx, data)
		}
		renderPoolTable(cmd.OutOrStdout(), data.Rows)
		return nil
	}

	return cmd
}

func newGetPoolCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "get [POOL_ID]",
		Args:  root.MaximumNArgs(1),
		Short: "Show a GPU Pool and its accelerator usage",
		Long: `Show a GPU Pool and its accelerator usage.

POOL_ID may be omitted when the workspace has exactly one pool.`,
	}

	cmd.PreRunE = func(cmd *cobra.Command, args []string) error {
		err := root.MustWorkspaceClient(cmd, args)
		if err == nil || errors.Is(err, root.ErrAlreadyPrinted) {
			return err
		}
		return authError(cmd.Context(), cmd, err)
	}

	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		var id string
		if len(args) == 1 {
			// Accept either the bare id or the full resource name.
			id = poolID(strings.TrimSpace(args[0]))
			if id == "" {
				return renderError(ctx, cmd, "INVALID_ARGS", "PERMANENT", false,
					errors.New("pool_id cannot be empty"))
			}
		} else {
			// No id given: resolve it only when the workspace has exactly one pool.
			resolved, err := resolveSolePoolID(ctx, cmd, w)
			if err != nil {
				return err
			}
			id = resolved
		}

		pool, err := gpupools.Get(ctx, w, id)
		if err != nil {
			// ErrNotFound covers a plain 404 as well as RESOURCE_DOES_NOT_EXIST.
			if errors.Is(err, apierr.ErrNotFound) {
				return renderError(ctx, cmd, "NOT_FOUND", "NOT_FOUND", false,
					fmt.Errorf("GPU Pool %q not found: check the id with `air pools list`", id))
			}
			return poolAPIError(ctx, cmd, fmt.Sprintf("get GPU Pool %q", id), err)
		}

		data := poolDetailFrom(*pool)
		if root.OutputType(cmd) != flags.OutputText {
			return renderEnvelope(ctx, data)
		}
		renderPoolDetail(cmd.OutOrStdout(), data)
		return nil
	}

	return cmd
}

// resolveSolePoolID returns the id of the workspace's only pool, for `air pools
// get` with no argument. It errors (with the ids to choose from) when there is
// not exactly one, so the convenience never silently picks among several.
func resolveSolePoolID(ctx context.Context, cmd *cobra.Command, w *databricks.WorkspaceClient) (string, error) {
	pools, err := gpupools.List(ctx, w)
	if err != nil {
		return "", poolAPIError(ctx, cmd, "list GPU Pools", err)
	}
	switch len(pools) {
	case 1:
		return poolID(pools[0].Name), nil
	case 0:
		return "", renderError(ctx, cmd, "NOT_FOUND", "NOT_FOUND", false,
			errors.New("no GPU Pools found in this workspace"))
	default:
		ids := make([]string, len(pools))
		for i, p := range pools {
			ids[i] = poolID(p.Name)
		}
		return "", renderError(ctx, cmd, "INVALID_ARGS", "PERMANENT", false,
			fmt.Errorf("workspace has %d GPU Pools; specify one of: %s", len(pools), strings.Join(ids, ", ")))
	}
}

// poolRowFrom projects a wire ProvisionedCapacity to a list row.
func poolRowFrom(p gpupools.Pool) poolRow {
	row := poolRow{ID: poolID(p.Name)}
	if p.Spec != nil {
		row.AcceleratorType = p.Spec.AcceleratorType
		row.ReservedAccelerators = int64(p.Spec.AcceleratorCount)
	}
	return row
}

// poolDetailFrom projects a wire ProvisionedCapacity to the detail payload.
func poolDetailFrom(p gpupools.Pool) poolDetailData {
	data := poolDetailData{ID: poolID(p.Name)}
	if p.Spec != nil {
		data.AcceleratorType = p.Spec.AcceleratorType
		data.ReservedAccelerators = int64(p.Spec.AcceleratorCount)
	}
	if p.Status != nil && p.Status.Usage != nil {
		used, idle := int64(p.Status.Usage.UsedAcceleratorCount), int64(p.Status.Usage.IdleAcceleratorCount)
		data.UsedAccelerators = &used
		data.IdleAccelerators = &idle
	}
	return data
}

// renderPoolTable prints the list as an aligned text table.
func renderPoolTable(out io.Writer, rows []poolRow) {
	if len(rows) == 0 {
		fmt.Fprintln(out, "No GPU Pools found.")
		return
	}
	fmt.Fprintf(out, "%-40s %-14s %s\n", "ID", "ACCELERATOR", "RESERVED")
	for _, r := range rows {
		fmt.Fprintf(out, "%-40s %-14s %d\n", orNA(r.ID), orNA(r.AcceleratorType), r.ReservedAccelerators)
	}
}

// renderPoolDetail prints the get view as aligned label/value lines.
func renderPoolDetail(out io.Writer, d poolDetailData) {
	line := func(label, value string) { fmt.Fprintf(out, "%-24s %s\n", label+":", value) }
	line("Pool ID", orNA(d.ID))
	line("Accelerator Type", orNA(d.AcceleratorType))
	line("Reserved Accelerators", strconv.FormatInt(d.ReservedAccelerators, 10))
	line("Used Accelerators", acceleratorCell(d.UsedAccelerators))
	line("Idle Accelerators", acceleratorCell(d.IdleAccelerators))
}

// acceleratorCell renders an optional count, showing N/A when the pool did not
// report usage.
func acceleratorCell(v *int64) string {
	if v == nil {
		return na
	}
	return strconv.FormatInt(*v, 10)
}
