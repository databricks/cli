// Code generated from OpenAPI specs by Databricks SDK Generator. DO NOT EDIT.

package policy_compliance_for_clusters

import (
	"context"
	"errors"
	"fmt"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/cli/libs/sdkgo"
	"github.com/databricks/databricks-sdk-go/service/compute"
	clusters "github.com/databricks/sdk-go/clusters/v2"
	"github.com/spf13/cobra"
)

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var cmdOverrides []func(*cobra.Command)

// Spec declares the command for this service.
var Spec = root.CommandSpec{
	Use:     "policy-compliance-for-clusters",
	Short:   `The policy compliance APIs allow you to view and manage the policy compliance status of clusters in your workspace.`,
	GroupID: "compute",
	Build:   buildCommand,
}

func buildCommand(ctx context.Context, cmd *cobra.Command) {
	cmd.Long = `The policy compliance APIs allow you to view and manage the policy compliance
  status of clusters in your workspace.

  A cluster is compliant with its policy if its configuration satisfies all its
  policy rules. Clusters could be out of compliance if their policy was updated
  after the cluster was last edited.

  The get and list compliance APIs allow you to view the policy compliance
  status of a cluster. The enforce compliance API allows you to update a cluster
  to be compliant with the current version of its policy.`
	cmd.RunE = root.ReportUnknownSubcommand

	cmd.Annotations = map[string]string{
		"launch_stage":         "GA",
		"launch_stage_display": "GA",
	}

	// Add methods
	cancelPendingClusterEnforcementCmd := newCancelPendingClusterEnforcement(ctx)
	root.RegisterGenerateSkeleton[compute.CancelPendingClusterEnforcementRequest](cancelPendingClusterEnforcementCmd)
	cmd.AddCommand(cancelPendingClusterEnforcementCmd)
	enforceComplianceCmd := newEnforceCompliance(ctx)
	root.RegisterGenerateSkeleton[compute.EnforceClusterComplianceRequest](enforceComplianceCmd)
	cmd.AddCommand(enforceComplianceCmd)
	cmd.AddCommand(newGetCompliance(ctx))
	cmd.AddCommand(newListCompliance(ctx))

	// Apply optional overrides to this command.
	for _, fn := range cmdOverrides {
		fn(cmd)
	}
}

// start cancel-pending-cluster-enforcement command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var cancelPendingClusterEnforcementOverrides []func(
	*cobra.Command,
	*compute.CancelPendingClusterEnforcementRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var cancelPendingClusterEnforcementModularOverrides []func(
	*cobra.Command,
	*clusters.CancelPendingClusterEnforcementRequest,
)

func newCancelPendingClusterEnforcement(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "policy-compliance-for-clusters", newCancelPendingClusterEnforcementLegacy, newCancelPendingClusterEnforcementModular)
}

func newCancelPendingClusterEnforcementLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var cancelPendingClusterEnforcementReq compute.CancelPendingClusterEnforcementRequest
	var cancelPendingClusterEnforcementJson flags.JsonFlag

	cmd.Flags().Var(&cancelPendingClusterEnforcementJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().BoolVar(&cancelPendingClusterEnforcementReq.AllowMissing, "allow-missing", cancelPendingClusterEnforcementReq.AllowMissing, `If true and no pending enforcement exists, the request will succeed but no action will be taken.`)

	cmd.Use = "cancel-pending-cluster-enforcement CLUSTER_ID"
	cmd.Short = `Cancel pending policy enforcement for a cluster.`
	cmd.Long = `Cancel pending policy enforcement for a cluster.

  Cancels a pending enforcement on a cluster. After canceling the pending
  enforcement, the cluster will no longer update on the next termination or
  restart. Pending enforcements cannot be canceled when a cluster is in
  TERMINATING state. Only workspace admins can cancel pending enforcements.

  Arguments:
    CLUSTER_ID: The ID of the cluster to cancel the pending enforcement for.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(0)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, no positional arguments are allowed. Provide 'cluster_id' in your JSON input")
			}
			return nil
		}
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		if cmd.Flags().Changed("json") {
			diags := cancelPendingClusterEnforcementJson.Unmarshal(&cancelPendingClusterEnforcementReq)
			if diags.HasError() {
				return diags.Error()
			}
			if len(diags) > 0 {
				err := cmdio.RenderDiagnostics(ctx, diags)
				if err != nil {
					return err
				}
			}
		}
		if !cmd.Flags().Changed("json") {
			cancelPendingClusterEnforcementReq.ClusterId = args[0]
		}

		response, err := w.PolicyComplianceForClusters.CancelPendingClusterEnforcement(ctx, cancelPendingClusterEnforcementReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range cancelPendingClusterEnforcementOverrides {
		fn(cmd, &cancelPendingClusterEnforcementReq)
	}

	return cmd
}

func newCancelPendingClusterEnforcementModular() *cobra.Command {
	cmd := &cobra.Command{}

	var cancelPendingClusterEnforcementReq clusters.CancelPendingClusterEnforcementRequest
	var cancelPendingClusterEnforcementJson flags.JsonFlag

	cmd.Flags().Var(&cancelPendingClusterEnforcementJson, "json", `either inline JSON string or @path/to/file.json with request body`)
	flags.PtrVar(cmd.Flags(), &cancelPendingClusterEnforcementReq.AllowMissing, "allow-missing", `If true and no pending enforcement exists, the request will succeed but no action will be taken.`)

	cmd.Use = "cancel-pending-cluster-enforcement CLUSTER_ID"
	cmd.Short = `Cancel pending policy enforcement for a cluster.`
	cmd.Long = `Cancel pending policy enforcement for a cluster.

  Cancels a pending enforcement on a cluster. After canceling the pending
  enforcement, the cluster will no longer update on the next termination or
  restart. Pending enforcements cannot be canceled when a cluster is in
  TERMINATING state. Only workspace admins can cancel pending enforcements.

  Arguments:
    CLUSTER_ID: The ID of the cluster to cancel the pending enforcement for.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(0)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, no positional arguments are allowed. Provide 'cluster_id' in your JSON input")
			}
			return nil
		}
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, clusters.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&cancelPendingClusterEnforcementJson, &cancelPendingClusterEnforcementReq, &climodMapping, "clusters/v2.CancelPendingClusterEnforcementRequest")
			if diags.HasError() {
				return diags.Error()
			}
			if len(diags) > 0 {
				err := cmdio.RenderDiagnostics(ctx, diags)
				if err != nil {
					return err
				}
			}
		}
		if !cmd.Flags().Changed("json") {
			cancelPendingClusterEnforcementReq.ClusterId = &args[0]
		}

		// The classic SDK sends a required field that nothing sets as its zero value.
		if cancelPendingClusterEnforcementReq.ClusterId == nil {
			cancelPendingClusterEnforcementReq.ClusterId = new(string)
		}

		response, err := c.CancelPendingClusterEnforcement(ctx, cancelPendingClusterEnforcementReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range cancelPendingClusterEnforcementModularOverrides {
		fn(cmd, &cancelPendingClusterEnforcementReq)
	}

	return cmd
}

// start enforce-compliance command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var enforceComplianceOverrides []func(
	*cobra.Command,
	*compute.EnforceClusterComplianceRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var enforceComplianceModularOverrides []func(
	*cobra.Command,
	*clusters.EnforcePolicyComplianceForClusterRequest,
)

func newEnforceCompliance(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "policy-compliance-for-clusters", newEnforceComplianceLegacy, newEnforceComplianceModular)
}

func newEnforceComplianceLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var enforceComplianceReq compute.EnforceClusterComplianceRequest
	var enforceComplianceJson flags.JsonFlag

	cmd.Flags().Var(&enforceComplianceJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().Var(&enforceComplianceReq.EnforceMode, "enforce-mode", `Determines how changes should be made to clusters that are not in TERMINATED state. Supported values: [ENFORCE_IMMEDIATELY, WAIT_FOR_TERMINATION]`)
	cmd.Flags().BoolVar(&enforceComplianceReq.ValidateOnly, "validate-only", enforceComplianceReq.ValidateOnly, `If set, previews the changes that would be made to a cluster to enforce compliance but does not update the cluster.`)

	cmd.Use = "enforce-compliance CLUSTER_ID"
	cmd.Short = `Enforce cluster policy compliance.`
	cmd.Long = `Enforce cluster policy compliance.

  Updates a cluster to be compliant with the current version of its policy.

  If a cluster is updated while in a TERMINATED state, it will remain
  TERMINATED. The next time the cluster is started, the new attributes will
  take effect.

  For clusters in other states, the behavior depends on the enforce_mode used.

  Clusters created by the Databricks Jobs, SDP, or Models services cannot be
  enforced by this API. Instead, use the "Enforce job policy compliance" API to
  enforce policy compliance on jobs.

  Arguments:
    CLUSTER_ID: The ID of the cluster you want to enforce policy compliance on.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(0)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, no positional arguments are allowed. Provide 'cluster_id' in your JSON input")
			}
			return nil
		}
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		if cmd.Flags().Changed("json") {
			diags := enforceComplianceJson.Unmarshal(&enforceComplianceReq)
			if diags.HasError() {
				return diags.Error()
			}
			if len(diags) > 0 {
				err := cmdio.RenderDiagnostics(ctx, diags)
				if err != nil {
					return err
				}
			}
		}
		if !cmd.Flags().Changed("json") {
			enforceComplianceReq.ClusterId = args[0]
		}

		response, err := w.PolicyComplianceForClusters.EnforceCompliance(ctx, enforceComplianceReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range enforceComplianceOverrides {
		fn(cmd, &enforceComplianceReq)
	}

	return cmd
}

func newEnforceComplianceModular() *cobra.Command {
	cmd := &cobra.Command{}

	var enforceComplianceReq clusters.EnforcePolicyComplianceForClusterRequest
	var enforceComplianceJson flags.JsonFlag

	cmd.Flags().Var(&enforceComplianceJson, "json", `either inline JSON string or @path/to/file.json with request body`)
	flags.EnumVar(cmd.Flags(), &enforceComplianceReq.EnforceMode, "enforce-mode", "EnforcePolicyComplianceForClusterEnforceMode", `Determines how changes should be made to clusters that are not in TERMINATED state. Supported values: [ENFORCE_IMMEDIATELY, WAIT_FOR_TERMINATION]`, "ENFORCE_IMMEDIATELY", "WAIT_FOR_TERMINATION")
	flags.PtrVar(cmd.Flags(), &enforceComplianceReq.ValidateOnly, "validate-only", `If set, previews the changes that would be made to a cluster to enforce compliance but does not update the cluster.`)

	cmd.Use = "enforce-compliance CLUSTER_ID"
	cmd.Short = `Enforce cluster policy compliance.`
	cmd.Long = `Enforce cluster policy compliance.

  Updates a cluster to be compliant with the current version of its policy.

  If a cluster is updated while in a TERMINATED state, it will remain
  TERMINATED. The next time the cluster is started, the new attributes will
  take effect.

  For clusters in other states, the behavior depends on the enforce_mode used.

  Clusters created by the Databricks Jobs, SDP, or Models services cannot be
  enforced by this API. Instead, use the "Enforce job policy compliance" API to
  enforce policy compliance on jobs.

  Arguments:
    CLUSTER_ID: The ID of the cluster you want to enforce policy compliance on.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(0)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, no positional arguments are allowed. Provide 'cluster_id' in your JSON input")
			}
			return nil
		}
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, clusters.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&enforceComplianceJson, &enforceComplianceReq, &climodMapping, "clusters/v2.EnforcePolicyComplianceForClusterRequest")
			if diags.HasError() {
				return diags.Error()
			}
			if len(diags) > 0 {
				err := cmdio.RenderDiagnostics(ctx, diags)
				if err != nil {
					return err
				}
			}
		}
		if !cmd.Flags().Changed("json") {
			enforceComplianceReq.ClusterId = &args[0]
		}

		// The classic SDK sends a required field that nothing sets as its zero value.
		if enforceComplianceReq.ClusterId == nil {
			enforceComplianceReq.ClusterId = new(string)
		}

		response, err := c.EnforcePolicyComplianceForCluster(ctx, enforceComplianceReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range enforceComplianceModularOverrides {
		fn(cmd, &enforceComplianceReq)
	}

	return cmd
}

// start get-compliance command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getComplianceOverrides []func(
	*cobra.Command,
	*compute.GetClusterComplianceRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getComplianceModularOverrides []func(
	*cobra.Command,
	*clusters.GetPolicyComplianceForClusterRequest,
)

func newGetCompliance(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "policy-compliance-for-clusters", newGetComplianceLegacy, newGetComplianceModular)
}

func newGetComplianceLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var getComplianceReq compute.GetClusterComplianceRequest

	cmd.Use = "get-compliance CLUSTER_ID"
	cmd.Short = `Get cluster policy compliance.`
	cmd.Long = `Get cluster policy compliance.

  Returns the policy compliance status of a cluster. Clusters could be out of
  compliance if their policy was updated after the cluster was last edited.

  Arguments:
    CLUSTER_ID: The ID of the cluster to get the compliance status`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		getComplianceReq.ClusterId = args[0]

		response, err := w.PolicyComplianceForClusters.GetCompliance(ctx, getComplianceReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getComplianceOverrides {
		fn(cmd, &getComplianceReq)
	}

	return cmd
}

func newGetComplianceModular() *cobra.Command {
	cmd := &cobra.Command{}

	var getComplianceReq clusters.GetPolicyComplianceForClusterRequest

	cmd.Use = "get-compliance CLUSTER_ID"
	cmd.Short = `Get cluster policy compliance.`
	cmd.Long = `Get cluster policy compliance.

  Returns the policy compliance status of a cluster. Clusters could be out of
  compliance if their policy was updated after the cluster was last edited.

  Arguments:
    CLUSTER_ID: The ID of the cluster to get the compliance status`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, clusters.NewClient)
		if err != nil {
			return err
		}
		getComplianceReq.ClusterId = &args[0]

		response, err := c.GetPolicyComplianceForCluster(ctx, getComplianceReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getComplianceModularOverrides {
		fn(cmd, &getComplianceReq)
	}

	return cmd
}

// start list-compliance command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listComplianceOverrides []func(
	*cobra.Command,
	*compute.ListClusterCompliancesRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listComplianceModularOverrides []func(
	*cobra.Command,
	*clusters.ListClusterComplianceForPolicyRequest,
)

func newListCompliance(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "policy-compliance-for-clusters", newListComplianceLegacy, newListComplianceModular)
}

func newListComplianceLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var listComplianceReq compute.ListClusterCompliancesRequest
	// Registered for all paginated methods. Validated at call time in the
	// method-call template. Paginated list methods never have Wait or LRO
	// branches, so the method-call path is always reached.
	var listComplianceLimit int

	cmd.Flags().IntVar(&listComplianceReq.PageSize, "page-size", listComplianceReq.PageSize, `Use this field to specify the maximum number of results to be returned by the server.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listComplianceLimit, "limit", 0, `Maximum number of results to return.`)

	// Hidden pagination flags (internal API parameters).
	cmd.Flags().StringVar(&listComplianceReq.PageToken, "page-token", listComplianceReq.PageToken, `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-compliance POLICY_ID"
	cmd.Short = `List cluster policy compliance.`
	cmd.Long = `List cluster policy compliance.

  Returns the policy compliance status of all clusters that use a given policy.
  Clusters could be out of compliance if their policy was updated after the
  cluster was last edited.

  Arguments:
    POLICY_ID: Canonical unique identifier for the cluster policy.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		listComplianceReq.PolicyId = args[0]

		response := w.PolicyComplianceForClusters.ListCompliance(ctx, listComplianceReq)
		if listComplianceLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listComplianceLimit)
		}
		if listComplianceLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listComplianceLimit)
		}

		return cmdio.RenderIterator(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listComplianceOverrides {
		fn(cmd, &listComplianceReq)
	}

	return cmd
}

func newListComplianceModular() *cobra.Command {
	cmd := &cobra.Command{}

	var listComplianceReq clusters.ListClusterComplianceForPolicyRequest
	var listComplianceLimit int
	flags.PtrVar(cmd.Flags(), &listComplianceReq.PageSize, "page-size", `Use this field to specify the maximum number of results to be returned by the server.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listComplianceLimit, "limit", 0, `Maximum number of results to return.`)
	flags.PtrVar(cmd.Flags(), &listComplianceReq.PageToken, "page-token", `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-compliance POLICY_ID"
	cmd.Short = `List cluster policy compliance.`
	cmd.Long = `List cluster policy compliance.

  Returns the policy compliance status of all clusters that use a given policy.
  Clusters could be out of compliance if their policy was updated after the
  cluster was last edited.

  Arguments:
    POLICY_ID: Canonical unique identifier for the cluster policy.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, clusters.NewClient)
		if err != nil {
			return err
		}
		listComplianceReq.PolicyId = &args[0]

		if listComplianceLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listComplianceLimit)
		}
		if listComplianceLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listComplianceLimit)
		}
		items := c.ListClusterComplianceForPolicyIter(sdkgo.WithPaginationUserAgent(ctx), listComplianceReq)
		return cmdio.RenderSeq(cmdio.WithSortedKeys(ctx), items)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listComplianceModularOverrides {
		fn(cmd, &listComplianceReq)
	}

	return cmd
}

// end service PolicyComplianceForClusters
