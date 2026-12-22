// Code generated from OpenAPI specs by Databricks SDK Generator. DO NOT EDIT.

package network_policies

import (
	"context"
	"fmt"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/cli/libs/sdkgo"
	"github.com/databricks/databricks-sdk-go/service/settings"
	networking "github.com/databricks/sdk-go/networking/v1"
	"github.com/spf13/cobra"
)

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var cmdOverrides []func(*cobra.Command)

// Spec declares the command for this service.
var Spec = root.CommandSpec{
	Use:     "network-policies",
	Short:   `These APIs manage network policies for this account.`,
	GroupID: "settings",
	Build:   buildCommand,
}

func buildCommand(ctx context.Context, cmd *cobra.Command) {
	cmd.Long = `These APIs manage network policies for this account. Network policies control
  which network destinations can be accessed from the Databricks environment.
  Each Databricks account includes a default policy named 'default-policy'.
  'default-policy' is associated with any workspace lacking an explicit network
  policy assignment, and is automatically associated with each newly created
  workspace. 'default-policy' is reserved and cannot be deleted, but it can be
  updated to customize the default network access rules for your account.`
	cmd.RunE = root.ReportUnknownSubcommand

	cmd.Annotations = map[string]string{
		"launch_stage":         "GA",
		"launch_stage_display": "GA",
	}

	// Add methods
	createNetworkPolicyRpcCmd := newCreateNetworkPolicyRpc(ctx)
	root.RegisterGenerateSkeleton[settings.AccountNetworkPolicy](createNetworkPolicyRpcCmd)
	cmd.AddCommand(createNetworkPolicyRpcCmd)
	cmd.AddCommand(newDeleteNetworkPolicyRpc(ctx))
	cmd.AddCommand(newGetNetworkPolicyRpc(ctx))
	cmd.AddCommand(newListNetworkPoliciesRpc(ctx))
	updateNetworkPolicyRpcCmd := newUpdateNetworkPolicyRpc(ctx)
	root.RegisterGenerateSkeleton[settings.AccountNetworkPolicy](updateNetworkPolicyRpcCmd)
	cmd.AddCommand(updateNetworkPolicyRpcCmd)

	// Apply optional overrides to this command.
	for _, fn := range cmdOverrides {
		fn(cmd)
	}
}

// start create-network-policy-rpc command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createNetworkPolicyRpcOverrides []func(
	*cobra.Command,
	*settings.CreateNetworkPolicyRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createNetworkPolicyRpcModularOverrides []func(
	*cobra.Command,
	*networking.CreateNetworkPolicyRequest,
)

func newCreateNetworkPolicyRpc(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "account network-policies", newCreateNetworkPolicyRpcLegacy, newCreateNetworkPolicyRpcModular)
}

func newCreateNetworkPolicyRpcLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var createNetworkPolicyRpcReq settings.CreateNetworkPolicyRequest
	createNetworkPolicyRpcReq.NetworkPolicy = settings.AccountNetworkPolicy{}
	var createNetworkPolicyRpcJson flags.JsonFlag

	cmd.Flags().Var(&createNetworkPolicyRpcJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	// TODO: complex arg: cross_workspace_policy
	// TODO: complex arg: egress
	// TODO: complex arg: ingress
	// TODO: complex arg: ingress_dry_run
	cmd.Flags().StringVar(&createNetworkPolicyRpcReq.NetworkPolicy.NetworkPolicyId, "network-policy-id", createNetworkPolicyRpcReq.NetworkPolicy.NetworkPolicyId, `The unique identifier for the network policy.`)

	cmd.Use = "create-network-policy-rpc"
	cmd.Short = `Create a network policy.`
	cmd.Long = `Create a network policy.

  Creates a new network policy to manage which network destinations can be
  accessed from the Databricks environment.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(0)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustAccountClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		a := cmdctx.AccountClient(ctx)

		if cmd.Flags().Changed("json") {
			diags := createNetworkPolicyRpcJson.Unmarshal(&createNetworkPolicyRpcReq.NetworkPolicy)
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

		response, err := a.NetworkPolicies.CreateNetworkPolicyRpc(ctx, createNetworkPolicyRpcReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createNetworkPolicyRpcOverrides {
		fn(cmd, &createNetworkPolicyRpcReq)
	}

	return cmd
}

func newCreateNetworkPolicyRpcModular() *cobra.Command {
	cmd := &cobra.Command{}

	var createNetworkPolicyRpcReq networking.CreateNetworkPolicyRequest
	createNetworkPolicyRpcReq.NetworkPolicy = &networking.AccountNetworkPolicy{}
	var createNetworkPolicyRpcJson flags.JsonFlag

	cmd.Flags().Var(&createNetworkPolicyRpcJson, "json", `either inline JSON string or @path/to/file.json with request body`)
	flags.PtrVar(cmd.Flags(), &createNetworkPolicyRpcReq.NetworkPolicy.NetworkPolicyId, "network-policy-id", `The unique identifier for the network policy.`)

	cmd.Use = "create-network-policy-rpc"
	cmd.Short = `Create a network policy.`
	cmd.Long = `Create a network policy.

  Creates a new network policy to manage which network destinations can be
  accessed from the Databricks environment.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(0)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustAccountClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		a := cmdctx.AccountClient(ctx)
		c, err := sdkgo.NewClient(ctx, a.Config, networking.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&createNetworkPolicyRpcJson, createNetworkPolicyRpcReq.NetworkPolicy, &climodMapping, "networking/v1.AccountNetworkPolicy")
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

		response, err := c.CreateNetworkPolicyRpc(ctx, createNetworkPolicyRpcReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createNetworkPolicyRpcModularOverrides {
		fn(cmd, &createNetworkPolicyRpcReq)
	}

	return cmd
}

// start delete-network-policy-rpc command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteNetworkPolicyRpcOverrides []func(
	*cobra.Command,
	*settings.DeleteNetworkPolicyRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteNetworkPolicyRpcModularOverrides []func(
	*cobra.Command,
	*networking.DeleteNetworkPolicyRequest,
)

func newDeleteNetworkPolicyRpc(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "account network-policies", newDeleteNetworkPolicyRpcLegacy, newDeleteNetworkPolicyRpcModular)
}

func newDeleteNetworkPolicyRpcLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteNetworkPolicyRpcReq settings.DeleteNetworkPolicyRequest

	cmd.Use = "delete-network-policy-rpc NETWORK_POLICY_ID"
	cmd.Short = `Delete a network policy.`
	cmd.Long = `Delete a network policy.

  Deletes a network policy. Cannot be called on 'default-policy'.

  Arguments:
    NETWORK_POLICY_ID: The unique identifier of the network policy to delete.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustAccountClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		a := cmdctx.AccountClient(ctx)

		deleteNetworkPolicyRpcReq.NetworkPolicyId = args[0]

		err = a.NetworkPolicies.DeleteNetworkPolicyRpc(ctx, deleteNetworkPolicyRpcReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteNetworkPolicyRpcOverrides {
		fn(cmd, &deleteNetworkPolicyRpcReq)
	}

	return cmd
}

func newDeleteNetworkPolicyRpcModular() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteNetworkPolicyRpcReq networking.DeleteNetworkPolicyRequest

	cmd.Use = "delete-network-policy-rpc NETWORK_POLICY_ID"
	cmd.Short = `Delete a network policy.`
	cmd.Long = `Delete a network policy.

  Deletes a network policy. Cannot be called on 'default-policy'.

  Arguments:
    NETWORK_POLICY_ID: The unique identifier of the network policy to delete.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustAccountClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		a := cmdctx.AccountClient(ctx)
		c, err := sdkgo.NewClient(ctx, a.Config, networking.NewClient)
		if err != nil {
			return err
		}
		deleteNetworkPolicyRpcReq.NetworkPolicyId = &args[0]

		err = c.DeleteNetworkPolicyRpc(ctx, deleteNetworkPolicyRpcReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteNetworkPolicyRpcModularOverrides {
		fn(cmd, &deleteNetworkPolicyRpcReq)
	}

	return cmd
}

// start get-network-policy-rpc command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getNetworkPolicyRpcOverrides []func(
	*cobra.Command,
	*settings.GetNetworkPolicyRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getNetworkPolicyRpcModularOverrides []func(
	*cobra.Command,
	*networking.GetNetworkPolicyRequest,
)

func newGetNetworkPolicyRpc(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "account network-policies", newGetNetworkPolicyRpcLegacy, newGetNetworkPolicyRpcModular)
}

func newGetNetworkPolicyRpcLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var getNetworkPolicyRpcReq settings.GetNetworkPolicyRequest

	cmd.Use = "get-network-policy-rpc NETWORK_POLICY_ID"
	cmd.Short = `Get a network policy.`
	cmd.Long = `Get a network policy.

  Gets a network policy.

  Arguments:
    NETWORK_POLICY_ID: The unique identifier of the network policy to retrieve.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustAccountClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		a := cmdctx.AccountClient(ctx)

		getNetworkPolicyRpcReq.NetworkPolicyId = args[0]

		response, err := a.NetworkPolicies.GetNetworkPolicyRpc(ctx, getNetworkPolicyRpcReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getNetworkPolicyRpcOverrides {
		fn(cmd, &getNetworkPolicyRpcReq)
	}

	return cmd
}

func newGetNetworkPolicyRpcModular() *cobra.Command {
	cmd := &cobra.Command{}

	var getNetworkPolicyRpcReq networking.GetNetworkPolicyRequest

	cmd.Use = "get-network-policy-rpc NETWORK_POLICY_ID"
	cmd.Short = `Get a network policy.`
	cmd.Long = `Get a network policy.

  Gets a network policy.

  Arguments:
    NETWORK_POLICY_ID: The unique identifier of the network policy to retrieve.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustAccountClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		a := cmdctx.AccountClient(ctx)
		c, err := sdkgo.NewClient(ctx, a.Config, networking.NewClient)
		if err != nil {
			return err
		}
		getNetworkPolicyRpcReq.NetworkPolicyId = &args[0]

		response, err := c.GetNetworkPolicyRpc(ctx, getNetworkPolicyRpcReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getNetworkPolicyRpcModularOverrides {
		fn(cmd, &getNetworkPolicyRpcReq)
	}

	return cmd
}

// start list-network-policies-rpc command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listNetworkPoliciesRpcOverrides []func(
	*cobra.Command,
	*settings.ListNetworkPoliciesRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listNetworkPoliciesRpcModularOverrides []func(
	*cobra.Command,
	*networking.ListNetworkPoliciesRequest,
)

func newListNetworkPoliciesRpc(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "account network-policies", newListNetworkPoliciesRpcLegacy, newListNetworkPoliciesRpcModular)
}

func newListNetworkPoliciesRpcLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var listNetworkPoliciesRpcReq settings.ListNetworkPoliciesRequest
	// Registered for all paginated methods. Validated at call time in the
	// method-call template. Paginated list methods never have Wait or LRO
	// branches, so the method-call path is always reached.
	var listNetworkPoliciesRpcLimit int

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listNetworkPoliciesRpcLimit, "limit", 0, `Maximum number of results to return.`)

	// Hidden pagination flags (internal API parameters).
	cmd.Flags().StringVar(&listNetworkPoliciesRpcReq.PageToken, "page-token", listNetworkPoliciesRpcReq.PageToken, `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-network-policies-rpc"
	cmd.Short = `List network policies.`
	cmd.Long = `List network policies.

  Gets an array of network policies.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(0)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustAccountClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		a := cmdctx.AccountClient(ctx)

		response := a.NetworkPolicies.ListNetworkPoliciesRpc(ctx, listNetworkPoliciesRpcReq)
		if listNetworkPoliciesRpcLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listNetworkPoliciesRpcLimit)
		}
		if listNetworkPoliciesRpcLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listNetworkPoliciesRpcLimit)
		}

		return cmdio.RenderIterator(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listNetworkPoliciesRpcOverrides {
		fn(cmd, &listNetworkPoliciesRpcReq)
	}

	return cmd
}

func newListNetworkPoliciesRpcModular() *cobra.Command {
	cmd := &cobra.Command{}

	var listNetworkPoliciesRpcReq networking.ListNetworkPoliciesRequest
	var listNetworkPoliciesRpcLimit int

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listNetworkPoliciesRpcLimit, "limit", 0, `Maximum number of results to return.`)
	flags.PtrVar(cmd.Flags(), &listNetworkPoliciesRpcReq.PageToken, "page-token", `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-network-policies-rpc"
	cmd.Short = `List network policies.`
	cmd.Long = `List network policies.

  Gets an array of network policies.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(0)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustAccountClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		a := cmdctx.AccountClient(ctx)
		c, err := sdkgo.NewClient(ctx, a.Config, networking.NewClient)
		if err != nil {
			return err
		}

		if listNetworkPoliciesRpcLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listNetworkPoliciesRpcLimit)
		}
		if listNetworkPoliciesRpcLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listNetworkPoliciesRpcLimit)
		}
		items := c.ListNetworkPoliciesRpcIter(sdkgo.WithPaginationUserAgent(ctx), listNetworkPoliciesRpcReq)
		return cmdio.RenderSeq(cmdio.WithSortedKeys(ctx), items)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listNetworkPoliciesRpcModularOverrides {
		fn(cmd, &listNetworkPoliciesRpcReq)
	}

	return cmd
}

// start update-network-policy-rpc command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateNetworkPolicyRpcOverrides []func(
	*cobra.Command,
	*settings.UpdateNetworkPolicyRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateNetworkPolicyRpcModularOverrides []func(
	*cobra.Command,
	*networking.UpdateNetworkPolicyRequest,
)

func newUpdateNetworkPolicyRpc(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "account network-policies", newUpdateNetworkPolicyRpcLegacy, newUpdateNetworkPolicyRpcModular)
}

func newUpdateNetworkPolicyRpcLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var updateNetworkPolicyRpcReq settings.UpdateNetworkPolicyRequest
	updateNetworkPolicyRpcReq.NetworkPolicy = settings.AccountNetworkPolicy{}
	var updateNetworkPolicyRpcJson flags.JsonFlag

	cmd.Flags().Var(&updateNetworkPolicyRpcJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	// TODO: complex arg: cross_workspace_policy
	// TODO: complex arg: egress
	// TODO: complex arg: ingress
	// TODO: complex arg: ingress_dry_run
	cmd.Flags().StringVar(&updateNetworkPolicyRpcReq.NetworkPolicy.NetworkPolicyId, "network-policy-id", updateNetworkPolicyRpcReq.NetworkPolicy.NetworkPolicyId, `The unique identifier for the network policy.`)

	cmd.Use = "update-network-policy-rpc NETWORK_POLICY_ID"
	cmd.Short = `Update a network policy.`
	cmd.Long = `Update a network policy.

  Updates a network policy. This allows you to modify the configuration of a
  network policy.

  Arguments:
    NETWORK_POLICY_ID: The unique identifier for the network policy.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustAccountClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		a := cmdctx.AccountClient(ctx)

		if cmd.Flags().Changed("json") {
			diags := updateNetworkPolicyRpcJson.Unmarshal(&updateNetworkPolicyRpcReq.NetworkPolicy)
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
		updateNetworkPolicyRpcReq.NetworkPolicyId = args[0]

		response, err := a.NetworkPolicies.UpdateNetworkPolicyRpc(ctx, updateNetworkPolicyRpcReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range updateNetworkPolicyRpcOverrides {
		fn(cmd, &updateNetworkPolicyRpcReq)
	}

	return cmd
}

func newUpdateNetworkPolicyRpcModular() *cobra.Command {
	cmd := &cobra.Command{}

	var updateNetworkPolicyRpcReq networking.UpdateNetworkPolicyRequest
	updateNetworkPolicyRpcReq.NetworkPolicy = &networking.AccountNetworkPolicy{}
	var updateNetworkPolicyRpcJson flags.JsonFlag

	cmd.Flags().Var(&updateNetworkPolicyRpcJson, "json", `either inline JSON string or @path/to/file.json with request body`)
	flags.PtrVar(cmd.Flags(), &updateNetworkPolicyRpcReq.NetworkPolicy.NetworkPolicyId, "network-policy-id", `The unique identifier for the network policy.`)

	cmd.Use = "update-network-policy-rpc NETWORK_POLICY_ID"
	cmd.Short = `Update a network policy.`
	cmd.Long = `Update a network policy.

  Updates a network policy. This allows you to modify the configuration of a
  network policy.

  Arguments:
    NETWORK_POLICY_ID: The unique identifier for the network policy.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustAccountClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		a := cmdctx.AccountClient(ctx)
		c, err := sdkgo.NewClient(ctx, a.Config, networking.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&updateNetworkPolicyRpcJson, updateNetworkPolicyRpcReq.NetworkPolicy, &climodMapping, "networking/v1.AccountNetworkPolicy")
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
		updateNetworkPolicyRpcReq.NetworkPolicyId = &args[0]

		response, err := c.UpdateNetworkPolicyRpc(ctx, updateNetworkPolicyRpcReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range updateNetworkPolicyRpcModularOverrides {
		fn(cmd, &updateNetworkPolicyRpcReq)
	}

	return cmd
}

// end service NetworkPolicies
