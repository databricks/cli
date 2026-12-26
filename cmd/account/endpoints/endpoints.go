// Code generated from OpenAPI specs by Databricks SDK Generator. DO NOT EDIT.

package endpoints

import (
	"context"
	"errors"
	"fmt"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/cli/libs/sdkgo"
	"github.com/databricks/databricks-sdk-go/service/networking"
	networkingv1 "github.com/databricks/sdk-go/networking/v1"
	"github.com/spf13/cobra"
)

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var cmdOverrides []func(*cobra.Command)

// Spec declares the command for this service.
var Spec = root.CommandSpec{
	Use:     "endpoints",
	Short:   `These APIs manage endpoint configurations for this account.`,
	GroupID: "provisioning",
	Build:   buildCommand,
}

func buildCommand(ctx context.Context, cmd *cobra.Command) {
	cmd.Long = `These APIs manage endpoint configurations for this account.`
	cmd.RunE = root.ReportUnknownSubcommand

	cmd.Annotations = map[string]string{
		"launch_stage":         "GA",
		"launch_stage_display": "GA",
	}

	// Add methods
	createEndpointCmd := newCreateEndpoint(ctx)
	root.RegisterGenerateSkeleton[networking.Endpoint](createEndpointCmd)
	cmd.AddCommand(createEndpointCmd)
	cmd.AddCommand(newDeleteEndpoint(ctx))
	cmd.AddCommand(newGetEndpoint(ctx))
	cmd.AddCommand(newListEndpoints(ctx))

	// Apply optional overrides to this command.
	for _, fn := range cmdOverrides {
		fn(cmd)
	}
}

// start create-endpoint command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createEndpointOverrides []func(
	*cobra.Command,
	*networking.CreateEndpointRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createEndpointModularOverrides []func(
	*cobra.Command,
	*networkingv1.CreateEndpointRequest,
)

func newCreateEndpoint(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "account endpoints", newCreateEndpointLegacy, newCreateEndpointModular)
}

func newCreateEndpointLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var createEndpointReq networking.CreateEndpointRequest
	createEndpointReq.Endpoint = networking.Endpoint{}
	var createEndpointJson flags.JsonFlag

	cmd.Flags().Var(&createEndpointJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	// TODO: complex arg: aws_vpc_endpoint_info
	// TODO: complex arg: azure_private_endpoint_info
	// TODO: complex arg: gcp_psc_endpoint_info

	cmd.Use = "create-endpoint PARENT DISPLAY_NAME REGION"
	cmd.Short = `Create a network endpoint.`
	cmd.Long = `Create a network endpoint.

  Creates a new network connectivity endpoint that enables private connectivity
  between your network resources and Databricks services.

  After creation, the endpoint is initially in the PENDING state. The Databricks
  endpoint service automatically reviews and approves the endpoint within a few
  minutes. Use the GET method to retrieve the latest endpoint state.

  An endpoint can be used only after it reaches the APPROVED state.

  Arguments:
    PARENT: The parent resource name of the account under which the endpoint is
      created. Format: accounts/{account_id}.
    DISPLAY_NAME: The human-readable display name of this endpoint. The input should conform
      to RFC-1034, which restricts to letters, numbers, and hyphens, with the
      first character a letter, the last a letter or a number, and a 63
      character maximum.
    REGION: The cloud provider region where this endpoint is located.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(1)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, provide only PARENT as positional arguments. Provide 'display_name', 'region' in your JSON input")
			}
			return nil
		}
		check := root.ExactArgs(3)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustAccountClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		a := cmdctx.AccountClient(ctx)

		if cmd.Flags().Changed("json") {
			diags := createEndpointJson.Unmarshal(&createEndpointReq.Endpoint)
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
		createEndpointReq.Parent = args[0]
		if !cmd.Flags().Changed("json") {
			createEndpointReq.Endpoint.DisplayName = args[1]
		}
		if !cmd.Flags().Changed("json") {
			createEndpointReq.Endpoint.Region = args[2]
		}

		response, err := a.Endpoints.CreateEndpoint(ctx, createEndpointReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createEndpointOverrides {
		fn(cmd, &createEndpointReq)
	}

	return cmd
}

func newCreateEndpointModular() *cobra.Command {
	cmd := &cobra.Command{}

	var createEndpointReq networkingv1.CreateEndpointRequest
	createEndpointReq.Endpoint = &networkingv1.Endpoint{}
	var createEndpointJson flags.JsonFlag

	cmd.Flags().Var(&createEndpointJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Use = "create-endpoint PARENT DISPLAY_NAME REGION"
	cmd.Short = `Create a network endpoint.`
	cmd.Long = `Create a network endpoint.

  Creates a new network connectivity endpoint that enables private connectivity
  between your network resources and Databricks services.

  After creation, the endpoint is initially in the PENDING state. The Databricks
  endpoint service automatically reviews and approves the endpoint within a few
  minutes. Use the GET method to retrieve the latest endpoint state.

  An endpoint can be used only after it reaches the APPROVED state.

  Arguments:
    PARENT: The parent resource name of the account under which the endpoint is
      created. Format: accounts/{account_id}.
    DISPLAY_NAME: The human-readable display name of this endpoint. The input should conform
      to RFC-1034, which restricts to letters, numbers, and hyphens, with the
      first character a letter, the last a letter or a number, and a 63
      character maximum.
    REGION: The cloud provider region where this endpoint is located.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(1)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, provide only PARENT as positional arguments. Provide 'display_name', 'region' in your JSON input")
			}
			return nil
		}
		check := root.ExactArgs(3)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustAccountClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		a := cmdctx.AccountClient(ctx)
		c, err := sdkgo.NewClient(ctx, a.Config, networkingv1.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&createEndpointJson, createEndpointReq.Endpoint, &climodMapping, "networking/v1.Endpoint")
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
		createEndpointReq.Parent = &args[0]
		if !cmd.Flags().Changed("json") {
			createEndpointReq.Endpoint.DisplayName = &args[1]
		}
		if !cmd.Flags().Changed("json") {
			createEndpointReq.Endpoint.Region = &args[2]
		}

		// The classic SDK sends a required field that nothing sets as its zero value.
		if createEndpointReq.Endpoint.DisplayName == nil {
			createEndpointReq.Endpoint.DisplayName = new(string)
		}
		if createEndpointReq.Endpoint.Region == nil {
			createEndpointReq.Endpoint.Region = new(string)
		}

		response, err := c.CreateEndpoint(ctx, createEndpointReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createEndpointModularOverrides {
		fn(cmd, &createEndpointReq)
	}

	return cmd
}

// start delete-endpoint command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteEndpointOverrides []func(
	*cobra.Command,
	*networking.DeleteEndpointRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteEndpointModularOverrides []func(
	*cobra.Command,
	*networkingv1.DeleteEndpointRequest,
)

func newDeleteEndpoint(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "account endpoints", newDeleteEndpointLegacy, newDeleteEndpointModular)
}

func newDeleteEndpointLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteEndpointReq networking.DeleteEndpointRequest

	cmd.Use = "delete-endpoint NAME"
	cmd.Short = `Delete a network endpoint.`
	cmd.Long = `Delete a network endpoint.

  Deletes a network endpoint. This will remove the endpoint configuration from
  Databricks. Depending on the endpoint type and use case, you may also need to
  delete corresponding network resources in your cloud provider account.`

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

		deleteEndpointReq.Name = args[0]

		err = a.Endpoints.DeleteEndpoint(ctx, deleteEndpointReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteEndpointOverrides {
		fn(cmd, &deleteEndpointReq)
	}

	return cmd
}

func newDeleteEndpointModular() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteEndpointReq networkingv1.DeleteEndpointRequest

	cmd.Use = "delete-endpoint NAME"
	cmd.Short = `Delete a network endpoint.`
	cmd.Long = `Delete a network endpoint.

  Deletes a network endpoint. This will remove the endpoint configuration from
  Databricks. Depending on the endpoint type and use case, you may also need to
  delete corresponding network resources in your cloud provider account.`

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
		c, err := sdkgo.NewClient(ctx, a.Config, networkingv1.NewClient)
		if err != nil {
			return err
		}
		deleteEndpointReq.Name = &args[0]

		err = c.DeleteEndpoint(ctx, deleteEndpointReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteEndpointModularOverrides {
		fn(cmd, &deleteEndpointReq)
	}

	return cmd
}

// start get-endpoint command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getEndpointOverrides []func(
	*cobra.Command,
	*networking.GetEndpointRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getEndpointModularOverrides []func(
	*cobra.Command,
	*networkingv1.GetEndpointRequest,
)

func newGetEndpoint(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "account endpoints", newGetEndpointLegacy, newGetEndpointModular)
}

func newGetEndpointLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var getEndpointReq networking.GetEndpointRequest

	cmd.Use = "get-endpoint NAME"
	cmd.Short = `Get a network endpoint.`
	cmd.Long = `Get a network endpoint.

  Gets details of a specific network endpoint.`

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

		getEndpointReq.Name = args[0]

		response, err := a.Endpoints.GetEndpoint(ctx, getEndpointReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getEndpointOverrides {
		fn(cmd, &getEndpointReq)
	}

	return cmd
}

func newGetEndpointModular() *cobra.Command {
	cmd := &cobra.Command{}

	var getEndpointReq networkingv1.GetEndpointRequest

	cmd.Use = "get-endpoint NAME"
	cmd.Short = `Get a network endpoint.`
	cmd.Long = `Get a network endpoint.

  Gets details of a specific network endpoint.`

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
		c, err := sdkgo.NewClient(ctx, a.Config, networkingv1.NewClient)
		if err != nil {
			return err
		}
		getEndpointReq.Name = &args[0]

		response, err := c.GetEndpoint(ctx, getEndpointReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getEndpointModularOverrides {
		fn(cmd, &getEndpointReq)
	}

	return cmd
}

// start list-endpoints command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listEndpointsOverrides []func(
	*cobra.Command,
	*networking.ListEndpointsRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listEndpointsModularOverrides []func(
	*cobra.Command,
	*networkingv1.ListEndpointsRequest,
)

func newListEndpoints(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "account endpoints", newListEndpointsLegacy, newListEndpointsModular)
}

func newListEndpointsLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var listEndpointsReq networking.ListEndpointsRequest
	// Registered for all paginated methods. Validated at call time in the
	// method-call template. Paginated list methods never have Wait or LRO
	// branches, so the method-call path is always reached.
	var listEndpointsLimit int

	cmd.Flags().IntVar(&listEndpointsReq.PageSize, "page-size", listEndpointsReq.PageSize, ``)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listEndpointsLimit, "limit", 0, `Maximum number of results to return.`)

	// Hidden pagination flags (internal API parameters).
	cmd.Flags().StringVar(&listEndpointsReq.PageToken, "page-token", listEndpointsReq.PageToken, `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-endpoints PARENT"
	cmd.Short = `List network endpoints.`
	cmd.Long = `List network endpoints.

  Lists all network connectivity endpoints for the account.

  Arguments:
    PARENT: The parent resource name of the account to list endpoints for. Format:
      accounts/{account_id}.`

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

		listEndpointsReq.Parent = args[0]

		response := a.Endpoints.ListEndpoints(ctx, listEndpointsReq)
		if listEndpointsLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listEndpointsLimit)
		}
		if listEndpointsLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listEndpointsLimit)
		}

		return cmdio.RenderIterator(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listEndpointsOverrides {
		fn(cmd, &listEndpointsReq)
	}

	return cmd
}

func newListEndpointsModular() *cobra.Command {
	cmd := &cobra.Command{}

	var listEndpointsReq networkingv1.ListEndpointsRequest
	var listEndpointsLimit int
	flags.PtrVar(cmd.Flags(), &listEndpointsReq.PageSize, "page-size", ``)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listEndpointsLimit, "limit", 0, `Maximum number of results to return.`)
	flags.PtrVar(cmd.Flags(), &listEndpointsReq.PageToken, "page-token", `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-endpoints PARENT"
	cmd.Short = `List network endpoints.`
	cmd.Long = `List network endpoints.

  Lists all network connectivity endpoints for the account.

  Arguments:
    PARENT: The parent resource name of the account to list endpoints for. Format:
      accounts/{account_id}.`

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
		c, err := sdkgo.NewClient(ctx, a.Config, networkingv1.NewClient)
		if err != nil {
			return err
		}
		listEndpointsReq.Parent = &args[0]

		if listEndpointsLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listEndpointsLimit)
		}
		if listEndpointsLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listEndpointsLimit)
		}
		items := c.ListEndpointsIter(sdkgo.WithPaginationUserAgent(ctx), listEndpointsReq)
		return cmdio.RenderSeq(cmdio.WithSortedKeys(ctx), items)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listEndpointsModularOverrides {
		fn(cmd, &listEndpointsReq)
	}

	return cmd
}

// end service Endpoints
