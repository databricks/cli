// Code generated from OpenAPI specs by Databricks SDK Generator. DO NOT EDIT.

package vector_search_endpoints

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/cli/libs/sdkgo"
	"github.com/databricks/databricks-sdk-go/service/vectorsearch"
	vectorsearchv1 "github.com/databricks/sdk-go/vectorsearch/v1"
	"github.com/spf13/cobra"
)

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var cmdOverrides []func(*cobra.Command)

// Spec declares the command for this service.
var Spec = root.CommandSpec{
	Use:     "vector-search-endpoints",
	Short:   `**Endpoint**: Represents the compute resources to host AI Search indexes.`,
	GroupID: "vectorsearch",
	Build:   buildCommand,
}

func buildCommand(ctx context.Context, cmd *cobra.Command) {
	cmd.Long = `**Endpoint**: Represents the compute resources to host AI Search indexes.`
	cmd.RunE = root.ReportUnknownSubcommand

	cmd.Annotations = map[string]string{
		"launch_stage":         "GA",
		"launch_stage_display": "GA",
	}

	// Add methods
	cmd.AddCommand(newCreateEndpoint())
	cmd.AddCommand(newDeleteEndpoint(ctx))
	cmd.AddCommand(newGetEndpoint(ctx))
	cmd.AddCommand(newGetPermissionLevels())
	cmd.AddCommand(newGetPermissions())
	cmd.AddCommand(newListEndpoints(ctx))
	cmd.AddCommand(newPatchEndpoint(ctx))
	cmd.AddCommand(newRetrieveUserVisibleMetrics())
	cmd.AddCommand(newSetPermissions())
	cmd.AddCommand(newStartEndpoint(ctx))
	cmd.AddCommand(newStopEndpoint(ctx))
	cmd.AddCommand(newUpdateEndpointBudgetPolicy(ctx))
	cmd.AddCommand(newUpdateEndpointCustomTags(ctx))
	cmd.AddCommand(newUpdatePermissions())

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
	*vectorsearch.CreateEndpoint,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createEndpointModularOverrides []func(
	*cobra.Command,
	*vectorsearchv1.CreateEndpointRequest,
)

func newCreateEndpoint() *cobra.Command {
	cmd := &cobra.Command{}

	var createEndpointReq vectorsearch.CreateEndpoint
	var createEndpointJson flags.JsonFlag

	var createEndpointSkipWait bool
	var createEndpointTimeout time.Duration

	cmd.Flags().BoolVar(&createEndpointSkipWait, "no-wait", createEndpointSkipWait, `do not wait to reach ONLINE state`)
	cmd.Flags().DurationVar(&createEndpointTimeout, "timeout", 20*time.Minute, `maximum amount of time to reach ONLINE state`)

	cmd.Flags().Var(&createEndpointJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().StringVar(&createEndpointReq.BudgetPolicyId, "budget-policy-id", createEndpointReq.BudgetPolicyId, `Budget policy to attribute the endpoint's usage to.`)
	cmd.Flags().Int64Var(&createEndpointReq.TargetQps, "target-qps", createEndpointReq.TargetQps, `Target queries per second (QPS) for the endpoint.`)
	cmd.Flags().StringVar(&createEndpointReq.UsagePolicyId, "usage-policy-id", createEndpointReq.UsagePolicyId, `The usage policy id to be applied once we've migrated to usage policies.`)

	cmd.Use = "create-endpoint NAME ENDPOINT_TYPE"
	cmd.Short = `Create an endpoint.`
	cmd.Long = `Create an endpoint.

  Create a new endpoint.

  Arguments:
    NAME: Name of the AI Search endpoint. The name must be unique within the
      workspace, have at most 50 characters, contain only lowercase letters,
      digits, hyphens, underscores and periods, and start and end with a letter
      or digit.
    ENDPOINT_TYPE: Type of endpoint to create. STANDARD endpoints are optimized for
      low-latency queries and support Target QPS scaling. STORAGE_OPTIMIZED
      endpoints hold much larger indexes and index faster, with higher query
      latency. See
      https://docs.databricks.com/aws/en/ai-search/ai-search#endpoint-options.
      Supported values: [STANDARD, STORAGE_OPTIMIZED]`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(0)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, no positional arguments are allowed. Provide 'name', 'endpoint_type' in your JSON input")
			}
			return nil
		}
		check := root.ExactArgs(2)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		if cmd.Flags().Changed("json") {
			diags := createEndpointJson.Unmarshal(&createEndpointReq)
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
			createEndpointReq.Name = args[0]
		}
		if !cmd.Flags().Changed("json") {
			_, err = fmt.Sscan(args[1], &createEndpointReq.EndpointType)
			if err != nil {
				return fmt.Errorf("invalid ENDPOINT_TYPE: %s", args[1])
			}

		}

		wait, err := w.VectorSearchEndpoints.CreateEndpoint(ctx, createEndpointReq)
		if err != nil {
			return err
		}
		if createEndpointSkipWait {
			return cmdio.Render(ctx, wait.Response)
		}
		sp := cmdio.NewSpinner(ctx)
		info, err := wait.OnProgress(func(i *vectorsearch.EndpointInfo) {
			if i.EndpointStatus == nil {
				return
			}
			status := i.EndpointStatus.State
			statusMessage := fmt.Sprintf("current status: %s", status)
			if i.EndpointStatus != nil {
				statusMessage = i.EndpointStatus.Message
			}
			sp.Update(statusMessage)
		}).GetWithTimeout(createEndpointTimeout)
		sp.Close()
		if err != nil {
			return err
		}
		return cmdio.Render(ctx, info)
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

// start delete-endpoint command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteEndpointOverrides []func(
	*cobra.Command,
	*vectorsearch.DeleteEndpointRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteEndpointModularOverrides []func(
	*cobra.Command,
	*vectorsearchv1.DeleteEndpointRequest,
)

func newDeleteEndpoint(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "vector-search-endpoints", newDeleteEndpointLegacy, newDeleteEndpointModular)
}

func newDeleteEndpointLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteEndpointReq vectorsearch.DeleteEndpointRequest

	cmd.Use = "delete-endpoint ENDPOINT_NAME"
	cmd.Short = `Delete an endpoint.`
	cmd.Long = `Delete an endpoint.

  Delete an AI Search endpoint.

  Arguments:
    ENDPOINT_NAME: Name of the AI Search endpoint`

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

		deleteEndpointReq.EndpointName = args[0]

		err = w.VectorSearchEndpoints.DeleteEndpoint(ctx, deleteEndpointReq)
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

	var deleteEndpointReq vectorsearchv1.DeleteEndpointRequest

	cmd.Use = "delete-endpoint ENDPOINT_NAME"
	cmd.Short = `Delete an endpoint.`
	cmd.Long = `Delete an endpoint.

  Delete an AI Search endpoint.

  Arguments:
    ENDPOINT_NAME: Name of the AI Search endpoint`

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
		c, err := sdkgo.NewClient(ctx, w.Config, vectorsearchv1.NewClient)
		if err != nil {
			return err
		}
		deleteEndpointReq.Name = &args[0]

		_, err = c.DeleteEndpoint(ctx, deleteEndpointReq)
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
	*vectorsearch.GetEndpointRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getEndpointModularOverrides []func(
	*cobra.Command,
	*vectorsearchv1.GetEndpointRequest,
)

func newGetEndpoint(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "vector-search-endpoints", newGetEndpointLegacy, newGetEndpointModular)
}

func newGetEndpointLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var getEndpointReq vectorsearch.GetEndpointRequest

	cmd.Use = "get-endpoint ENDPOINT_NAME"
	cmd.Short = `Get an endpoint.`
	cmd.Long = `Get an endpoint.

  Get details for a single AI Search endpoint.

  Arguments:
    ENDPOINT_NAME: Name of the endpoint`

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

		getEndpointReq.EndpointName = args[0]

		response, err := w.VectorSearchEndpoints.GetEndpoint(ctx, getEndpointReq)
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

	var getEndpointReq vectorsearchv1.GetEndpointRequest

	cmd.Use = "get-endpoint ENDPOINT_NAME"
	cmd.Short = `Get an endpoint.`
	cmd.Long = `Get an endpoint.

  Get details for a single AI Search endpoint.

  Arguments:
    ENDPOINT_NAME: Name of the endpoint`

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
		c, err := sdkgo.NewClient(ctx, w.Config, vectorsearchv1.NewClient)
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

// start get-permission-levels command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getPermissionLevelsOverrides []func(
	*cobra.Command,
	*vectorsearch.GetVectorSearchEndpointPermissionLevelsRequest,
)

func newGetPermissionLevels() *cobra.Command {
	cmd := &cobra.Command{}

	var getPermissionLevelsReq vectorsearch.GetVectorSearchEndpointPermissionLevelsRequest

	cmd.Use = "get-permission-levels ENDPOINT_ID"
	cmd.Short = `Get vector search endpoint permission levels.`
	cmd.Long = `Get vector search endpoint permission levels.

  Gets the permission levels that a user can have on an object.

  Arguments:
    ENDPOINT_ID: The vector search endpoint for which to get or manage permissions.`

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

		getPermissionLevelsReq.EndpointId = args[0]

		response, err := w.VectorSearchEndpoints.GetPermissionLevels(ctx, getPermissionLevelsReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getPermissionLevelsOverrides {
		fn(cmd, &getPermissionLevelsReq)
	}

	return cmd
}

// start get-permissions command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getPermissionsOverrides []func(
	*cobra.Command,
	*vectorsearch.GetVectorSearchEndpointPermissionsRequest,
)

func newGetPermissions() *cobra.Command {
	cmd := &cobra.Command{}

	var getPermissionsReq vectorsearch.GetVectorSearchEndpointPermissionsRequest

	cmd.Use = "get-permissions ENDPOINT_ID"
	cmd.Short = `Get vector search endpoint permissions.`
	cmd.Long = `Get vector search endpoint permissions.

  Gets the permissions of a vector search endpoint. Vector search endpoints can
  inherit permissions from their root object.

  Arguments:
    ENDPOINT_ID: The vector search endpoint for which to get or manage permissions.`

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

		getPermissionsReq.EndpointId = args[0]

		response, err := w.VectorSearchEndpoints.GetPermissions(ctx, getPermissionsReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getPermissionsOverrides {
		fn(cmd, &getPermissionsReq)
	}

	return cmd
}

// start list-endpoints command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listEndpointsOverrides []func(
	*cobra.Command,
	*vectorsearch.ListEndpointsRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listEndpointsModularOverrides []func(
	*cobra.Command,
	*vectorsearchv1.ListEndpointsRequest,
)

func newListEndpoints(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "vector-search-endpoints", newListEndpointsLegacy, newListEndpointsModular)
}

func newListEndpointsLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var listEndpointsReq vectorsearch.ListEndpointsRequest
	// Registered for all paginated methods. Validated at call time in the
	// method-call template. Paginated list methods never have Wait or LRO
	// branches, so the method-call path is always reached.
	var listEndpointsLimit int

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listEndpointsLimit, "limit", 0, `Maximum number of results to return.`)

	// Hidden pagination flags (internal API parameters).
	cmd.Flags().StringVar(&listEndpointsReq.PageToken, "page-token", listEndpointsReq.PageToken, `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-endpoints"
	cmd.Short = `List all endpoints.`
	cmd.Long = `List all endpoints.

  List all AI Search endpoints in the workspace.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(0)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		response := w.VectorSearchEndpoints.ListEndpoints(ctx, listEndpointsReq)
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

	var listEndpointsReq vectorsearchv1.ListEndpointsRequest
	var listEndpointsLimit int

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listEndpointsLimit, "limit", 0, `Maximum number of results to return.`)
	flags.PtrVar(cmd.Flags(), &listEndpointsReq.PageToken, "page-token", `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-endpoints"
	cmd.Short = `List all endpoints.`
	cmd.Long = `List all endpoints.

  List all AI Search endpoints in the workspace.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(0)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, vectorsearchv1.NewClient)
		if err != nil {
			return err
		}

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

// start patch-endpoint command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var patchEndpointOverrides []func(
	*cobra.Command,
	*vectorsearch.PatchEndpointRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var patchEndpointModularOverrides []func(
	*cobra.Command,
	*vectorsearchv1.PatchEndpointRequest,
)

func newPatchEndpoint(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "vector-search-endpoints", newPatchEndpointLegacy, newPatchEndpointModular)
}

func newPatchEndpointLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var patchEndpointReq vectorsearch.PatchEndpointRequest
	var patchEndpointJson flags.JsonFlag

	cmd.Flags().Var(&patchEndpointJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().Int64Var(&patchEndpointReq.TargetQps, "target-qps", patchEndpointReq.TargetQps, `Target QPS for the endpoint.`)

	cmd.Use = "patch-endpoint ENDPOINT_NAME"
	cmd.Short = `*Public Preview* Update an endpoint.`
	cmd.Long = `This command is in Public Preview and may change without notice.

Update an endpoint.

  Update the Target QPS of a STANDARD endpoint. The response is the updated
  endpoint; its scaling_info shows whether the resulting scaling change is
  applied or still in progress.

  Arguments:
    ENDPOINT_NAME: Name of the AI Search endpoint`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Public Preview"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		if cmd.Flags().Changed("json") {
			diags := patchEndpointJson.Unmarshal(&patchEndpointReq)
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
		patchEndpointReq.EndpointName = args[0]

		response, err := w.VectorSearchEndpoints.PatchEndpoint(ctx, patchEndpointReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range patchEndpointOverrides {
		fn(cmd, &patchEndpointReq)
	}

	return cmd
}

func newPatchEndpointModular() *cobra.Command {
	cmd := &cobra.Command{}

	var patchEndpointReq vectorsearchv1.PatchEndpointRequest
	var patchEndpointJson flags.JsonFlag

	cmd.Flags().Var(&patchEndpointJson, "json", `either inline JSON string or @path/to/file.json with request body`)
	flags.PtrVar(cmd.Flags(), &patchEndpointReq.TargetQps, "target-qps", `Target QPS for the endpoint.`)

	cmd.Use = "patch-endpoint ENDPOINT_NAME"
	cmd.Short = `*Public Preview* Update an endpoint.`
	cmd.Long = `This command is in Public Preview and may change without notice.

Update an endpoint.

  Update the Target QPS of a STANDARD endpoint. The response is the updated
  endpoint; its scaling_info shows whether the resulting scaling change is
  applied or still in progress.

  Arguments:
    ENDPOINT_NAME: Name of the AI Search endpoint`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Public Preview"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, vectorsearchv1.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&patchEndpointJson, &patchEndpointReq, &climodMapping, "vectorsearch/v1.PatchEndpointRequest")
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
		patchEndpointReq.Name = &args[0]

		response, err := c.PatchEndpoint(ctx, patchEndpointReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range patchEndpointModularOverrides {
		fn(cmd, &patchEndpointReq)
	}

	return cmd
}

// start retrieve-user-visible-metrics command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var retrieveUserVisibleMetricsOverrides []func(
	*cobra.Command,
	*vectorsearch.RetrieveUserVisibleMetricsRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var retrieveUserVisibleMetricsModularOverrides []func(
	*cobra.Command,
	*vectorsearchv1.RetrieveUserVisibleMetricsRequest,
)

func newRetrieveUserVisibleMetrics() *cobra.Command {
	cmd := &cobra.Command{}

	var retrieveUserVisibleMetricsReq vectorsearch.RetrieveUserVisibleMetricsRequest
	var retrieveUserVisibleMetricsJson flags.JsonFlag

	cmd.Flags().Var(&retrieveUserVisibleMetricsJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().StringVar(&retrieveUserVisibleMetricsReq.EndTime, "end-time", retrieveUserVisibleMetricsReq.EndTime, `End of the time range.`)
	cmd.Flags().IntVar(&retrieveUserVisibleMetricsReq.GranularityInSeconds, "granularity-in-seconds", retrieveUserVisibleMetricsReq.GranularityInSeconds, `Requested interval between data points, in seconds.`)
	// TODO: array: metrics
	cmd.Flags().StringVar(&retrieveUserVisibleMetricsReq.PageToken, "page-token", retrieveUserVisibleMetricsReq.PageToken, `Not used.`)
	cmd.Flags().StringVar(&retrieveUserVisibleMetricsReq.StartTime, "start-time", retrieveUserVisibleMetricsReq.StartTime, `Start of the time range.`)

	cmd.Use = "retrieve-user-visible-metrics NAME"
	cmd.Short = `Retrieve user-visible metrics for an endpoint.`
	cmd.Long = `Retrieve user-visible metrics for an endpoint.

  Retrieve time series of usage and health metrics for an endpoint and its
  indexes, such as request counts, request latency percentiles and endpoint
  utilization.

  Arguments:
    NAME: Name of the endpoint whose metrics to retrieve.`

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

		if cmd.Flags().Changed("json") {
			diags := retrieveUserVisibleMetricsJson.Unmarshal(&retrieveUserVisibleMetricsReq)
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
		retrieveUserVisibleMetricsReq.Name = args[0]

		response, err := w.VectorSearchEndpoints.RetrieveUserVisibleMetrics(ctx, retrieveUserVisibleMetricsReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range retrieveUserVisibleMetricsOverrides {
		fn(cmd, &retrieveUserVisibleMetricsReq)
	}

	return cmd
}

// start set-permissions command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var setPermissionsOverrides []func(
	*cobra.Command,
	*vectorsearch.VectorSearchEndpointPermissionsRequest,
)

func newSetPermissions() *cobra.Command {
	cmd := &cobra.Command{}

	var setPermissionsReq vectorsearch.VectorSearchEndpointPermissionsRequest
	var setPermissionsJson flags.JsonFlag

	cmd.Flags().Var(&setPermissionsJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	// TODO: array: access_control_list

	cmd.Use = "set-permissions ENDPOINT_ID"
	cmd.Short = `Set vector search endpoint permissions.`
	cmd.Long = `Set vector search endpoint permissions.

  Sets permissions on an object, replacing existing permissions if they exist.
  Deletes all direct permissions if none are specified. Objects can inherit
  permissions from their root object.

  Arguments:
    ENDPOINT_ID: The vector search endpoint for which to get or manage permissions.`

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

		if cmd.Flags().Changed("json") {
			diags := setPermissionsJson.Unmarshal(&setPermissionsReq)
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
		setPermissionsReq.EndpointId = args[0]

		response, err := w.VectorSearchEndpoints.SetPermissions(ctx, setPermissionsReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range setPermissionsOverrides {
		fn(cmd, &setPermissionsReq)
	}

	return cmd
}

// start start-endpoint command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var startEndpointOverrides []func(
	*cobra.Command,
	*vectorsearch.StartEndpointRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var startEndpointModularOverrides []func(
	*cobra.Command,
	*vectorsearchv1.StartEndpointRequest,
)

func newStartEndpoint(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "vector-search-endpoints", newStartEndpointLegacy, newStartEndpointModular)
}

func newStartEndpointLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var startEndpointReq vectorsearch.StartEndpointRequest

	cmd.Use = "start-endpoint ENDPOINT_NAME"
	cmd.Short = `Start an endpoint.`
	cmd.Long = `Start an endpoint.

  Start a stopped endpoint. The endpoint serves the same indexes it had when it
  stopped.

  Arguments:
    ENDPOINT_NAME: Name of the AI Search endpoint`

	// This command is being previewed; hide from help output.
	cmd.Hidden = true

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PRIVATE_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Private Preview"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		startEndpointReq.EndpointName = args[0]

		response, err := w.VectorSearchEndpoints.StartEndpoint(ctx, startEndpointReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range startEndpointOverrides {
		fn(cmd, &startEndpointReq)
	}

	return cmd
}

func newStartEndpointModular() *cobra.Command {
	cmd := &cobra.Command{}

	var startEndpointReq vectorsearchv1.StartEndpointRequest

	cmd.Use = "start-endpoint ENDPOINT_NAME"
	cmd.Short = `Start an endpoint.`
	cmd.Long = `Start an endpoint.

  Start a stopped endpoint. The endpoint serves the same indexes it had when it
  stopped.

  Arguments:
    ENDPOINT_NAME: Name of the AI Search endpoint`

	// This command is being previewed; hide from help output.
	cmd.Hidden = true

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PRIVATE_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Private Preview"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, vectorsearchv1.NewClient)
		if err != nil {
			return err
		}
		startEndpointReq.Name = &args[0]

		response, err := c.StartEndpoint(ctx, startEndpointReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range startEndpointModularOverrides {
		fn(cmd, &startEndpointReq)
	}

	return cmd
}

// start stop-endpoint command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var stopEndpointOverrides []func(
	*cobra.Command,
	*vectorsearch.StopEndpointRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var stopEndpointModularOverrides []func(
	*cobra.Command,
	*vectorsearchv1.StopEndpointRequest,
)

func newStopEndpoint(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "vector-search-endpoints", newStopEndpointLegacy, newStopEndpointModular)
}

func newStopEndpointLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var stopEndpointReq vectorsearch.StopEndpointRequest

	cmd.Use = "stop-endpoint ENDPOINT_NAME"
	cmd.Short = `Stop an endpoint.`
	cmd.Long = `Stop an endpoint.

  Stop an endpoint. Stopping removes the endpoint's serving compute and retains
  its indexes. A stopped endpoint can't serve queries or sync indexes until it
  is started.

  Arguments:
    ENDPOINT_NAME: Name of the AI Search endpoint`

	// This command is being previewed; hide from help output.
	cmd.Hidden = true

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PRIVATE_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Private Preview"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		stopEndpointReq.EndpointName = args[0]

		response, err := w.VectorSearchEndpoints.StopEndpoint(ctx, stopEndpointReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range stopEndpointOverrides {
		fn(cmd, &stopEndpointReq)
	}

	return cmd
}

func newStopEndpointModular() *cobra.Command {
	cmd := &cobra.Command{}

	var stopEndpointReq vectorsearchv1.StopEndpointRequest

	cmd.Use = "stop-endpoint ENDPOINT_NAME"
	cmd.Short = `Stop an endpoint.`
	cmd.Long = `Stop an endpoint.

  Stop an endpoint. Stopping removes the endpoint's serving compute and retains
  its indexes. A stopped endpoint can't serve queries or sync indexes until it
  is started.

  Arguments:
    ENDPOINT_NAME: Name of the AI Search endpoint`

	// This command is being previewed; hide from help output.
	cmd.Hidden = true

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PRIVATE_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Private Preview"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, vectorsearchv1.NewClient)
		if err != nil {
			return err
		}
		stopEndpointReq.Name = &args[0]

		response, err := c.StopEndpoint(ctx, stopEndpointReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range stopEndpointModularOverrides {
		fn(cmd, &stopEndpointReq)
	}

	return cmd
}

// start update-endpoint-budget-policy command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateEndpointBudgetPolicyOverrides []func(
	*cobra.Command,
	*vectorsearch.PatchEndpointBudgetPolicyRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateEndpointBudgetPolicyModularOverrides []func(
	*cobra.Command,
	*vectorsearchv1.PatchEndpointBudgetPolicyRequest,
)

func newUpdateEndpointBudgetPolicy(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "vector-search-endpoints", newUpdateEndpointBudgetPolicyLegacy, newUpdateEndpointBudgetPolicyModular)
}

func newUpdateEndpointBudgetPolicyLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var updateEndpointBudgetPolicyReq vectorsearch.PatchEndpointBudgetPolicyRequest
	var updateEndpointBudgetPolicyJson flags.JsonFlag

	cmd.Flags().Var(&updateEndpointBudgetPolicyJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Use = "update-endpoint-budget-policy ENDPOINT_NAME BUDGET_POLICY_ID"
	cmd.Short = `*Public Preview* Update the budget policy of an endpoint.`
	cmd.Long = `This command is in Public Preview and may change without notice.

Update the budget policy of an endpoint.

  Update the budget policy that the endpoint's usage is attributed to.

  Arguments:
    ENDPOINT_NAME: Name of the AI Search endpoint
    BUDGET_POLICY_ID: The budget policy id to be applied`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Public Preview"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(1)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, provide only ENDPOINT_NAME as positional arguments. Provide 'budget_policy_id' in your JSON input")
			}
			return nil
		}
		check := root.ExactArgs(2)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		if cmd.Flags().Changed("json") {
			diags := updateEndpointBudgetPolicyJson.Unmarshal(&updateEndpointBudgetPolicyReq)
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
		updateEndpointBudgetPolicyReq.EndpointName = args[0]
		if !cmd.Flags().Changed("json") {
			updateEndpointBudgetPolicyReq.BudgetPolicyId = args[1]
		}

		response, err := w.VectorSearchEndpoints.UpdateEndpointBudgetPolicy(ctx, updateEndpointBudgetPolicyReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range updateEndpointBudgetPolicyOverrides {
		fn(cmd, &updateEndpointBudgetPolicyReq)
	}

	return cmd
}

func newUpdateEndpointBudgetPolicyModular() *cobra.Command {
	cmd := &cobra.Command{}

	var updateEndpointBudgetPolicyReq vectorsearchv1.PatchEndpointBudgetPolicyRequest
	var updateEndpointBudgetPolicyJson flags.JsonFlag

	cmd.Flags().Var(&updateEndpointBudgetPolicyJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Use = "update-endpoint-budget-policy ENDPOINT_NAME BUDGET_POLICY_ID"
	cmd.Short = `*Public Preview* Update the budget policy of an endpoint.`
	cmd.Long = `This command is in Public Preview and may change without notice.

Update the budget policy of an endpoint.

  Update the budget policy that the endpoint's usage is attributed to.

  Arguments:
    ENDPOINT_NAME: Name of the AI Search endpoint
    BUDGET_POLICY_ID: The budget policy id to be applied`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Public Preview"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(1)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, provide only ENDPOINT_NAME as positional arguments. Provide 'budget_policy_id' in your JSON input")
			}
			return nil
		}
		check := root.ExactArgs(2)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, vectorsearchv1.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&updateEndpointBudgetPolicyJson, &updateEndpointBudgetPolicyReq, &climodMapping, "vectorsearch/v1.PatchEndpointBudgetPolicyRequest")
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
		updateEndpointBudgetPolicyReq.Name = &args[0]
		if !cmd.Flags().Changed("json") {
			updateEndpointBudgetPolicyReq.BudgetPolicyId = &args[1]
		}

		// The classic SDK sends a required field that nothing sets as its zero value.
		if updateEndpointBudgetPolicyReq.BudgetPolicyId == nil {
			updateEndpointBudgetPolicyReq.BudgetPolicyId = new(string)
		}

		response, err := c.PatchEndpointBudgetPolicy(ctx, updateEndpointBudgetPolicyReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range updateEndpointBudgetPolicyModularOverrides {
		fn(cmd, &updateEndpointBudgetPolicyReq)
	}

	return cmd
}

// start update-endpoint-custom-tags command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateEndpointCustomTagsOverrides []func(
	*cobra.Command,
	*vectorsearch.UpdateEndpointCustomTagsRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateEndpointCustomTagsModularOverrides []func(
	*cobra.Command,
	*vectorsearchv1.UpdateEndpointCustomTagsRequest,
)

func newUpdateEndpointCustomTags(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "vector-search-endpoints", newUpdateEndpointCustomTagsLegacy, newUpdateEndpointCustomTagsModular)
}

func newUpdateEndpointCustomTagsLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var updateEndpointCustomTagsReq vectorsearch.UpdateEndpointCustomTagsRequest
	var updateEndpointCustomTagsJson flags.JsonFlag

	cmd.Flags().Var(&updateEndpointCustomTagsJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Use = "update-endpoint-custom-tags ENDPOINT_NAME"
	cmd.Short = `Update the custom tags of an endpoint.`
	cmd.Long = `Update the custom tags of an endpoint.

  Arguments:
    ENDPOINT_NAME: Name of the AI Search endpoint`

	// This command is being previewed; hide from help output.
	cmd.Hidden = true

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PRIVATE_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Private Preview"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		if cmd.Flags().Changed("json") {
			diags := updateEndpointCustomTagsJson.Unmarshal(&updateEndpointCustomTagsReq)
			if diags.HasError() {
				return diags.Error()
			}
			if len(diags) > 0 {
				err := cmdio.RenderDiagnostics(ctx, diags)
				if err != nil {
					return err
				}
			}
		} else {
			return errors.New("please provide command input in JSON format by specifying the --json flag")
		}
		updateEndpointCustomTagsReq.EndpointName = args[0]

		response, err := w.VectorSearchEndpoints.UpdateEndpointCustomTags(ctx, updateEndpointCustomTagsReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range updateEndpointCustomTagsOverrides {
		fn(cmd, &updateEndpointCustomTagsReq)
	}

	return cmd
}

func newUpdateEndpointCustomTagsModular() *cobra.Command {
	cmd := &cobra.Command{}

	var updateEndpointCustomTagsReq vectorsearchv1.UpdateEndpointCustomTagsRequest
	var updateEndpointCustomTagsJson flags.JsonFlag

	cmd.Flags().Var(&updateEndpointCustomTagsJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Use = "update-endpoint-custom-tags ENDPOINT_NAME"
	cmd.Short = `Update the custom tags of an endpoint.`
	cmd.Long = `Update the custom tags of an endpoint.

  Arguments:
    ENDPOINT_NAME: Name of the AI Search endpoint`

	// This command is being previewed; hide from help output.
	cmd.Hidden = true

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PRIVATE_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Private Preview"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, vectorsearchv1.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&updateEndpointCustomTagsJson, &updateEndpointCustomTagsReq, &climodMapping, "vectorsearch/v1.UpdateEndpointCustomTagsRequest")
			if diags.HasError() {
				return diags.Error()
			}
			if len(diags) > 0 {
				err := cmdio.RenderDiagnostics(ctx, diags)
				if err != nil {
					return err
				}
			}
		} else {
			return errors.New("please provide command input in JSON format by specifying the --json flag")
		}
		updateEndpointCustomTagsReq.Name = &args[0]

		response, err := c.UpdateEndpointCustomTags(ctx, updateEndpointCustomTagsReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range updateEndpointCustomTagsModularOverrides {
		fn(cmd, &updateEndpointCustomTagsReq)
	}

	return cmd
}

// start update-permissions command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updatePermissionsOverrides []func(
	*cobra.Command,
	*vectorsearch.VectorSearchEndpointPermissionsRequest,
)

func newUpdatePermissions() *cobra.Command {
	cmd := &cobra.Command{}

	var updatePermissionsReq vectorsearch.VectorSearchEndpointPermissionsRequest
	var updatePermissionsJson flags.JsonFlag

	cmd.Flags().Var(&updatePermissionsJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	// TODO: array: access_control_list

	cmd.Use = "update-permissions ENDPOINT_ID"
	cmd.Short = `Update vector search endpoint permissions.`
	cmd.Long = `Update vector search endpoint permissions.

  Updates the permissions on a vector search endpoint. Vector search endpoints
  can inherit permissions from their root object.

  Arguments:
    ENDPOINT_ID: The vector search endpoint for which to get or manage permissions.`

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

		if cmd.Flags().Changed("json") {
			diags := updatePermissionsJson.Unmarshal(&updatePermissionsReq)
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
		updatePermissionsReq.EndpointId = args[0]

		response, err := w.VectorSearchEndpoints.UpdatePermissions(ctx, updatePermissionsReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range updatePermissionsOverrides {
		fn(cmd, &updatePermissionsReq)
	}

	return cmd
}

// end service VectorSearchEndpoints
