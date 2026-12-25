package aircmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/auth"
	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/exitcode"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/client"
	"github.com/spf13/cobra"
)

// A "GPU Pool" is a pre-provisioned AI Runtime accelerator reservation — the
// same reservation a run targets via compute.accelerator_pool_id. "GPU
// Pool" (or "pool") is the product-facing name used across the Compute page and
// this CLI. The backend serves them as AiWorkflowService AcceleratorPool
// resources and, under its older name, as ProvisionedCapacity resources. The
// two have the same JSON shape, and the wire structs below keep the older name.
const poolsAPIPath = "/api/2.0/ai-training/accelerator-pools"

// legacyPoolsAPIPath serves the same pools through the older calls. It is the
// only path on backends without the accelerator-pools calls, and the only one
// that answers where their flag is off.
const legacyPoolsAPIPath = "/api/2.0/ai-training/provisioned-capacities"

// The AIP resource-name prefixes on a pool's name: "accelerator-pools/{id}" from
// poolsAPIPath, "provisioned-capacities/{id}" from legacyPoolsAPIPath. The CLI
// shows and accepts the bare id.
const (
	resourceNamePrefix       = "accelerator-pools/"
	legacyResourceNamePrefix = "provisioned-capacities/"
)

// poolListPageSize is the per-request page size for the list endpoint. A
// workspace holds very few pools, so this is effectively a single page.
const poolListPageSize = 100

// poolListMaxPages caps pagination so a misbehaving next_page_token can't loop
// forever.
const poolListMaxPages = 50

// apiInt64 decodes an int64 that the REST gateway may send either as a JSON
// number or, per proto3 JSON, as a quoted string.
type apiInt64 int64

func (n *apiInt64) UnmarshalJSON(b []byte) error {
	s := strings.Trim(string(b), `"`)
	if s == "" || s == "null" {
		return nil
	}
	v, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return err
	}
	*n = apiInt64(v)
	return nil
}

// The wire structs below mirror the JSON of the AcceleratorPool and
// ProvisionedCapacity protos (the backend names for a GPU Pool).
type provisionedCapacity struct {
	Name   string                     `json:"name"`
	Spec   *provisionedCapacitySpec   `json:"spec"`
	Status *provisionedCapacityStatus `json:"status"`
}

type provisionedCapacitySpec struct {
	AcceleratorType  string   `json:"accelerator_type"`
	AcceleratorCount apiInt64 `json:"accelerator_count"`
}

type provisionedCapacityStatus struct {
	Usage *provisionedCapacityUsage `json:"usage"`
}

type provisionedCapacityUsage struct {
	UsedAcceleratorCount apiInt64 `json:"used_accelerator_count"`
	IdleAcceleratorCount apiInt64 `json:"idle_accelerator_count"`
}

type listProvisionedCapacitiesResponse struct {
	// poolsAPIPath answers with AcceleratorPools, legacyPoolsAPIPath with
	// ProvisionedCapacities.
	AcceleratorPools      []provisionedCapacity `json:"accelerator_pools"`
	ProvisionedCapacities []provisionedCapacity `json:"provisioned_capacities"`
	NextPageToken         string                `json:"next_page_token"`
}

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

// poolID strips either AIP resource-name prefix, returning the bare id. Input may
// already be the bare id (from a user argument) or the full resource name (from
// a response's name field).
func poolID(name string) string {
	if id, ok := strings.CutPrefix(name, resourceNamePrefix); ok {
		return id
	}
	return strings.TrimPrefix(name, legacyResourceNamePrefix)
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
	if errors.Is(ctx.Err(), context.Canceled) {
		return renderError(ctx, cmd, codeInterrupted, "PERMANENT", false, fmt.Errorf("%s: interrupted", action))
	}
	if errors.Is(err, apierr.ErrUnauthenticated) || errors.Is(err, apierr.ErrPermissionDenied) {
		return authError(ctx, cmd, err)
	}
	return renderAPIError(ctx, cmd,
		fmt.Errorf("failed to %s: %w", action, err))
}

// workloadViewError classifies a failed call of the workload view about a named
// pool. Unlike poolLookupError, a 403 there is missing access to that pool
// unless the credentials themselves turn out to be bad.
func workloadViewError(ctx context.Context, cmd *cobra.Command, id, action string, err error) error {
	if errors.Is(err, apierr.ErrPermissionDenied) && !hasErrorCode(err, "FEATURE_DISABLED") {
		if credErr := credentialError(ctx, cmdctx.WorkspaceClient(ctx), err); credErr != nil {
			return authError(ctx, cmd, credErr)
		}
		return renderError(ctx, cmd, "PERMISSION_DENIED", "PERMANENT", false,
			exitcode.WithCause(fmt.Sprintf("you do not have access to GPU Pool %q", id), err))
	}
	return poolLookupError(ctx, cmd, id, action, err)
}

// hasErrorCode reports whether err is an API error with one of the given error
// codes. A 404 status alone tells nothing here: a missing pool, a missing route
// and a disabled feature can all answer 404.
func hasErrorCode(err error, codes ...string) bool {
	apiErr, ok := errors.AsType[*apierr.APIError](err)
	return ok && slices.Contains(codes, apiErr.ErrorCode)
}

// poolsClient issues the pool calls of one command.
type poolsClient struct {
	api     *client.DatabricksClient
	headers map[string]string
	// legacyPaths is set once a pool call finds poolsAPIPath unavailable (see
	// call). The rest of the command then calls legacyPoolsAPIPath directly.
	legacyPaths bool
}

func newPoolsClient(w *databricks.WorkspaceClient) (*poolsClient, error) {
	apiClient, err := client.New(w.Config)
	if err != nil {
		return nil, fmt.Errorf("failed to create API client: %w", err)
	}
	// WorkspaceIDHeaders is required so unified hosts route the call to the
	// caller's workspace rather than relying on Config.WorkspaceID alone.
	return &poolsClient{api: apiClient, headers: auth.WorkspaceIDHeaders(w.Config)}, nil
}

// call sends a GET for the pool collection (suffix "") or one pool (suffix
// "/{id}"). The accelerator-pools calls are unavailable on a backend that
// predates them (ENDPOINT_NOT_FOUND) and where their own flag is off
// (FEATURE_DISABLED), while the legacy calls may still work there. On either
// code the call is repeated once on the legacy path, whose answer is the
// result. Every other answer is final, a missing pool included.
func (p *poolsClient) call(ctx context.Context, suffix string, query, resp any) error {
	if !p.legacyPaths {
		err := p.api.Do(ctx, http.MethodGet, poolsAPIPath+suffix, p.headers, nil, query, resp)
		if !hasErrorCode(err, "ENDPOINT_NOT_FOUND", "FEATURE_DISABLED") {
			return err
		}
		p.legacyPaths = true
	}
	return p.api.Do(ctx, http.MethodGet, legacyPoolsAPIPath+suffix, p.headers, nil, query, resp)
}

// list pages the list endpoint fully.
func (p *poolsClient) list(ctx context.Context) ([]provisionedCapacity, error) {
	var out []provisionedCapacity
	pageToken := ""
	for range poolListMaxPages {
		// GET query params ride the request arg (the SDK serializes them for a
		// GET), matching the sibling workflows call.
		query := map[string]any{"page_size": poolListPageSize}
		if pageToken != "" {
			query["page_token"] = pageToken
		}
		var resp listProvisionedCapacitiesResponse
		if err := p.call(ctx, "", query, &resp); err != nil {
			return nil, err
		}
		if p.legacyPaths {
			out = append(out, resp.ProvisionedCapacities...)
		} else {
			out = append(out, resp.AcceleratorPools...)
		}
		// A page may be empty while more remain, so only the token ends the loop.
		if resp.NextPageToken == "" {
			break
		}
		pageToken = resp.NextPageToken
	}
	return out, nil
}

// get fetches one pool, including its usage summary.
func (p *poolsClient) get(ctx context.Context, id string) (*provisionedCapacity, error) {
	var pc provisionedCapacity
	// PathEscape the id: it is user-supplied, so a stray "/" or "?" would
	// otherwise be parsed as extra path segments or a query string rather than
	// staying part of the resource id.
	if err := p.call(ctx, "/"+url.PathEscape(id), nil, &pc); err != nil {
		return nil, err
	}
	return &pc, nil
}

func newPoolsCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "pools",
		Short: "View GPU Pools, if any (not required to run)",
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
			return renderBundleDiagnosticsError(cmd, err)
		}
		return authError(cmd.Context(), cmd, err)
	}

	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		ctx := cmd.Context()
		api, err := newPoolsClient(cmdctx.WorkspaceClient(ctx))
		if err != nil {
			return poolAPIError(ctx, cmd, "list GPU Pools", err)
		}

		pools, err := api.list(ctx)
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
		Short: "Show GPU Pools with their running and queued workloads",
		Long: `Show GPU Pools with their running and queued workloads.

With POOL_ID, shows that pool. Without it, shows every GPU Pool you can use.
Each pool lists its running and other active workloads first, then its queued
(PENDING) workloads in the order the scheduler will try them. That is not a
promised start order: a later workload that fits can start first, and a
workload held by a limit keeps its place.

STARTED is when a workload started running on the pool, and how long ago.

Where the workload view is not enabled yet, the command shows each pool's
accelerator usage only.`,
	}

	cmd.PreRunE = func(cmd *cobra.Command, args []string) error {
		err := root.MustWorkspaceClient(cmd, args)
		if err == nil || errors.Is(err, root.ErrAlreadyPrinted) {
			return renderBundleDiagnosticsError(cmd, err)
		}
		return authError(cmd.Context(), cmd, err)
	}

	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		ctx := cmd.Context()
		api, err := newPoolsClient(cmdctx.WorkspaceClient(ctx))
		if err != nil {
			return poolAPIError(ctx, cmd, "get GPU Pools", err)
		}

		if len(args) == 1 {
			// Accept either the bare id or the full resource name.
			id := poolID(strings.TrimSpace(args[0]))
			if id == "" {
				return renderError(ctx, cmd, "INVALID_ARGS", "PERMANENT", false,
					exitcode.AsUsage(errors.New("pool_id cannot be empty")))
			}
			return showNamedPool(ctx, cmd, api, id)
		}
		return showAllPools(ctx, cmd, api)
	}

	return cmd
}

// workloadViewOff reports whether the workloads call failed because the view is
// not on here (its flag, or a backend without the route). Any other failure is
// an error, a plain 404 included.
func workloadViewOff(err error) bool {
	return hasErrorCode(err, "FEATURE_DISABLED", "ENDPOINT_NOT_FOUND")
}

// poolsFailure is a failed pools call together with how the command reports
// it. The interactive view's reload shows only the error, so loading and
// reporting are kept apart.
type poolsFailure struct {
	err    error
	report func(ctx context.Context, cmd *cobra.Command) error
}

func (f *poolsFailure) Error() string { return f.err.Error() }

func (f *poolsFailure) Unwrap() error { return f.err }

// reportPoolsFailure reports a failure of loadNamedPool or loadAllPools.
func reportPoolsFailure(ctx context.Context, cmd *cobra.Command, err error) error {
	if f, ok := errors.AsType[*poolsFailure](err); ok {
		return f.report(ctx, cmd)
	}
	return poolAPIError(ctx, cmd, "get GPU Pools", err)
}

// errViewOff is the reload error where the workload view has been turned off
// since the command started.
var errViewOff = errors.New("the GPU Pool workload view is not enabled for this workspace")

func showNamedPool(ctx context.Context, cmd *cobra.Command, api *poolsClient, id string) error {
	data, err := loadNamedPool(ctx, api, id)
	if errors.Is(err, errViewOff) {
		return showViewOff(ctx, cmd, api, id)
	}
	if err != nil {
		return reportPoolsFailure(ctx, cmd, err)
	}
	return showPoolWorkloads(ctx, cmd, true, data, func(ctx context.Context) ([]poolWorkloadsData, error) {
		return loadNamedPool(ctx, api, id)
	})
}

// loadNamedPool reads one pool and its workloads.
func loadNamedPool(ctx context.Context, api *poolsClient, id string) ([]poolWorkloadsData, error) {
	pw, err := api.workloads(ctx, id)
	if workloadViewOff(err) {
		return nil, errViewOff
	}
	if err != nil {
		return nil, &poolsFailure{err, func(ctx context.Context, cmd *cobra.Command) error {
			return workloadViewError(ctx, cmd, id, fmt.Sprintf("get workloads of GPU Pool %q", id), err)
		}}
	}
	pool, err := api.get(ctx, id)
	if err != nil {
		return nil, &poolsFailure{err, func(ctx context.Context, cmd *cobra.Command) error {
			return workloadViewError(ctx, cmd, id, fmt.Sprintf("get GPU Pool %q", id), err)
		}}
	}
	return []poolWorkloadsData{poolWorkloadsFrom(poolDetailFrom(*pool), pw)}, nil
}

// showAllPools shows every pool the caller can use, one workloads call per
// pool. The payload is a list of pools whether or not the view is on.
func showAllPools(ctx context.Context, cmd *cobra.Command, api *poolsClient) error {
	data, viewOff, err := loadAllPools(ctx, api)
	if err != nil {
		return reportPoolsFailure(ctx, cmd, err)
	}
	if viewOff && root.OutputType(cmd) == flags.OutputText {
		renderPoolWorkloads(cmd.OutOrStdout(), data)
		cmdio.LogString(ctx, "Workload view is not enabled for this workspace yet.")
		return nil
	}
	var reload func(context.Context) ([]poolWorkloadsData, error)
	if !viewOff {
		reload = func(ctx context.Context) ([]poolWorkloadsData, error) {
			data, _, err := loadAllPools(ctx, api)
			return data, err
		}
	}
	return showPoolWorkloads(ctx, cmd, false, data, reload)
}

// loadAllPools reads every pool the caller can use and its workloads. A pool
// whose workloads cannot be read gets a note rather than failing the load.
// viewOff reports that the first pool found the workload view off.
func loadAllPools(ctx context.Context, api *poolsClient) (data []poolWorkloadsData, viewOff bool, err error) {
	pools, err := api.list(ctx)
	if err != nil {
		return nil, false, &poolsFailure{err, func(ctx context.Context, cmd *cobra.Command) error {
			return poolAPIError(ctx, cmd, "list GPU Pools", err)
		}}
	}
	if len(pools) == 0 {
		return nil, false, &poolsFailure{errors.New("no GPU Pools found in this workspace"), noPoolsError}
	}

	// viewOff is decided by the first pool only: a later pool answering a
	// view-off code, after others returned workloads, is shown without them.
	data = make([]poolWorkloadsData, 0, len(pools))
	for i, p := range pools {
		id := poolID(p.Name)
		var pw poolWorkloads
		var code, note string
		if !viewOff {
			pw, err = api.workloads(ctx, id)
			switch {
			case workloadViewOff(err):
				viewOff = i == 0
				code = "VIEW_OFF"
			case errors.Is(err, apierr.ErrPermissionDenied):
				code, note = "PERMISSION_DENIED", "Workloads could not be read: permission denied."
			case errors.Is(err, apierr.ErrNotFound):
				code, note = "NOT_FOUND", "Workloads could not be read: not found."
			case err != nil:
				return nil, false, &poolsFailure{err, func(ctx context.Context, cmd *cobra.Command) error {
					return poolAPIError(ctx, cmd, fmt.Sprintf("get workloads of GPU Pool %q", id), err)
				}}
			}
		}

		detail := poolDetailFrom(p)
		pool, err := api.get(ctx, id)
		switch {
		case err == nil:
			detail = poolDetailFrom(*pool)
		case !errors.Is(err, apierr.ErrPermissionDenied) && !errors.Is(err, apierr.ErrNotFound):
			return nil, false, &poolsFailure{err, func(ctx context.Context, cmd *cobra.Command) error {
				return poolAPIError(ctx, cmd, fmt.Sprintf("get GPU Pool %q", id), err)
			}}
		}

		switch {
		case viewOff || code == "VIEW_OFF":
			data = append(data, poolWorkloadsData{poolDetailData: detail, viewOff: true})
		case code != "":
			data = append(data, poolWorkloadsData{poolDetailData: detail, WorkloadsErrorCode: code, WorkloadsError: note, Workloads: []poolWorkloadRow{}})
		default:
			data = append(data, poolWorkloadsFrom(detail, pw))
		}
	}
	return data, viewOff, nil
}

// showViewOff prints one pool as `air pools get` did before the workload view.
func showViewOff(ctx context.Context, cmd *cobra.Command, api *poolsClient, id string) error {
	pool, err := api.get(ctx, id)
	if err != nil {
		return poolLookupError(ctx, cmd, id, fmt.Sprintf("get GPU Pool %q", id), err)
	}

	data := poolDetailFrom(*pool)
	if root.OutputType(cmd) != flags.OutputText {
		return renderEnvelope(ctx, data)
	}
	renderPoolDetail(cmd.OutOrStdout(), data)
	cmdio.LogString(ctx, "Workload view is not enabled for this workspace yet.")
	return nil
}

// poolLookupError classifies a failed call about the pool with the given id.
func poolLookupError(ctx context.Context, cmd *cobra.Command, id, action string, err error) error {
	// ErrNotFound covers a plain 404 as well as RESOURCE_DOES_NOT_EXIST.
	if errors.Is(err, apierr.ErrNotFound) {
		return poolNotFoundError(ctx, cmd, id, err)
	}
	return poolAPIError(ctx, cmd, action, err)
}

// poolNotFoundError renders a missing pool; the 404 decides the exit status.
func poolNotFoundError(ctx context.Context, cmd *cobra.Command, id string, err error) error {
	return renderError(ctx, cmd, "NOT_FOUND", "NOT_FOUND", false,
		exitcode.WithCause(fmt.Sprintf("GPU Pool %q not found: check the id with `air pools list`", id), err))
}

// noPoolsError is the error of `air pools get` with no argument in a workspace
// without pools.
func noPoolsError(ctx context.Context, cmd *cobra.Command) error {
	return renderError(ctx, cmd, "NOT_FOUND", "NOT_FOUND", false,
		errors.New("no GPU Pools found in this workspace"))
}

// poolRowFrom projects a wire ProvisionedCapacity to a list row.
func poolRowFrom(p provisionedCapacity) poolRow {
	row := poolRow{ID: poolID(p.Name)}
	if p.Spec != nil {
		row.AcceleratorType = p.Spec.AcceleratorType
		row.ReservedAccelerators = int64(p.Spec.AcceleratorCount)
	}
	return row
}

// poolDetailFrom projects a wire ProvisionedCapacity to the detail payload.
func poolDetailFrom(p provisionedCapacity) poolDetailData {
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
