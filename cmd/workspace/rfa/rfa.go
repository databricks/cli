// Code generated from OpenAPI specs by Databricks SDK Generator. DO NOT EDIT.

package rfa

import (
	"context"
	"errors"
	"fmt"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/cli/libs/sdkgo"
	"github.com/databricks/databricks-sdk-go/service/catalog"
	rfa "github.com/databricks/sdk-go/uc/rfa/v1"
	"github.com/spf13/cobra"
)

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var cmdOverrides []func(*cobra.Command)

// Spec declares the command for this service.
var Spec = root.CommandSpec{
	Use:     "rfa",
	Short:   `*Public Preview* Request for Access enables users to request access for Unity Catalog securables.`,
	GroupID: "catalog",
	Build:   buildCommand,
}

func buildCommand(ctx context.Context, cmd *cobra.Command) {
	cmd.Long = `This command is in Public Preview and may change without notice.

Request for Access enables users to request access for Unity Catalog
  securables.

  These APIs provide a standardized way for securable owners (or users with
  MANAGE privileges) to manage access request destinations.`
	cmd.RunE = root.ReportUnknownSubcommand

	cmd.Annotations = map[string]string{
		"launch_stage":         "PUBLIC_PREVIEW",
		"launch_stage_display": "Public Preview",
	}

	// Add methods
	cmd.AddCommand(newBatchCreateAccessRequests(ctx))
	cmd.AddCommand(newGetAccessRequestDestinations(ctx))
	cmd.AddCommand(newUpdateAccessRequestDestinations())

	// Apply optional overrides to this command.
	for _, fn := range cmdOverrides {
		fn(cmd)
	}
}

// start batch-create-access-requests command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var batchCreateAccessRequestsOverrides []func(
	*cobra.Command,
	*catalog.BatchCreateAccessRequestsRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var batchCreateAccessRequestsModularOverrides []func(
	*cobra.Command,
	*rfa.BatchCreateAccessRequestsRequest,
)

func newBatchCreateAccessRequests(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "rfa", newBatchCreateAccessRequestsLegacy, newBatchCreateAccessRequestsModular)
}

func newBatchCreateAccessRequestsLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var batchCreateAccessRequestsReq catalog.BatchCreateAccessRequestsRequest
	var batchCreateAccessRequestsJson flags.JsonFlag

	cmd.Flags().Var(&batchCreateAccessRequestsJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	// TODO: array: requests

	cmd.Use = "batch-create-access-requests"
	cmd.Short = `*Public Preview* Create Access Requests.`
	cmd.Long = `This command is in Public Preview and may change without notice.

Create Access Requests.

  Creates access requests for Unity Catalog permissions for a specified
  principal on a securable object. This Batch API can take in multiple
  principals, securable objects, and permissions as the input and returns the
  access request destinations for each. Principals must be unique across the API
  call.

  The supported securable types are: "metastore", "catalog", "schema", "table",
  "external_location", "connection", "credential", "function",
  "registered_model", and "volume".`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Public Preview"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(0)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		if cmd.Flags().Changed("json") {
			diags := batchCreateAccessRequestsJson.Unmarshal(&batchCreateAccessRequestsReq)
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

		response, err := w.Rfa.BatchCreateAccessRequests(ctx, batchCreateAccessRequestsReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range batchCreateAccessRequestsOverrides {
		fn(cmd, &batchCreateAccessRequestsReq)
	}

	return cmd
}

func newBatchCreateAccessRequestsModular() *cobra.Command {
	cmd := &cobra.Command{}

	var batchCreateAccessRequestsReq rfa.BatchCreateAccessRequestsRequest
	var batchCreateAccessRequestsJson flags.JsonFlag

	cmd.Flags().Var(&batchCreateAccessRequestsJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Use = "batch-create-access-requests"
	cmd.Short = `*Public Preview* Create Access Requests.`
	cmd.Long = `This command is in Public Preview and may change without notice.

Create Access Requests.

  Creates access requests for Unity Catalog permissions for a specified
  principal on a securable object. This Batch API can take in multiple
  principals, securable objects, and permissions as the input and returns the
  access request destinations for each. Principals must be unique across the API
  call.

  The supported securable types are: "metastore", "catalog", "schema", "table",
  "external_location", "connection", "credential", "function",
  "registered_model", and "volume".`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Public Preview"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(0)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, rfa.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&batchCreateAccessRequestsJson, &batchCreateAccessRequestsReq, &climodMapping, "uc/rfa/v1.BatchCreateAccessRequestsRequest")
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

		response, err := c.BatchCreateAccessRequests(ctx, batchCreateAccessRequestsReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range batchCreateAccessRequestsModularOverrides {
		fn(cmd, &batchCreateAccessRequestsReq)
	}

	return cmd
}

// start get-access-request-destinations command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getAccessRequestDestinationsOverrides []func(
	*cobra.Command,
	*catalog.GetAccessRequestDestinationsRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getAccessRequestDestinationsModularOverrides []func(
	*cobra.Command,
	*rfa.GetAccessRequestDestinationsRequest,
)

func newGetAccessRequestDestinations(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "rfa", newGetAccessRequestDestinationsLegacy, newGetAccessRequestDestinationsModular)
}

func newGetAccessRequestDestinationsLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var getAccessRequestDestinationsReq catalog.GetAccessRequestDestinationsRequest

	cmd.Use = "get-access-request-destinations SECURABLE_TYPE FULL_NAME"
	cmd.Short = `*Public Preview* Get Access Request Destinations.`
	cmd.Long = `This command is in Public Preview and may change without notice.

Get Access Request Destinations.

  Gets an array of access request destinations for the specified securable. Any
  caller can see URL destinations or the destinations on the metastore.
  Otherwise, only those with **BROWSE** permissions on the securable can see
  destinations.

  The supported securable types are: "metastore", "catalog", "schema", "table",
  "external_location", "connection", "credential", "function",
  "registered_model", and "volume".

  Arguments:
    SECURABLE_TYPE: The type of the securable. Matching is case-insensitive, and hyphens may
      replace underscores in multi-word types.
    FULL_NAME: The full name of the securable: the names of its parents followed by its
      own name, separated by dots, for example main.sales.orders for a table.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Public Preview"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(2)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		getAccessRequestDestinationsReq.SecurableType = args[0]
		getAccessRequestDestinationsReq.FullName = args[1]

		response, err := w.Rfa.GetAccessRequestDestinations(ctx, getAccessRequestDestinationsReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getAccessRequestDestinationsOverrides {
		fn(cmd, &getAccessRequestDestinationsReq)
	}

	return cmd
}

func newGetAccessRequestDestinationsModular() *cobra.Command {
	cmd := &cobra.Command{}

	var getAccessRequestDestinationsReq rfa.GetAccessRequestDestinationsRequest

	cmd.Use = "get-access-request-destinations SECURABLE_TYPE FULL_NAME"
	cmd.Short = `*Public Preview* Get Access Request Destinations.`
	cmd.Long = `This command is in Public Preview and may change without notice.

Get Access Request Destinations.

  Gets an array of access request destinations for the specified securable. Any
  caller can see URL destinations or the destinations on the metastore.
  Otherwise, only those with **BROWSE** permissions on the securable can see
  destinations.

  The supported securable types are: "metastore", "catalog", "schema", "table",
  "external_location", "connection", "credential", "function",
  "registered_model", and "volume".

  Arguments:
    SECURABLE_TYPE: The type of the securable. Matching is case-insensitive, and hyphens may
      replace underscores in multi-word types.
    FULL_NAME: The full name of the securable: the names of its parents followed by its
      own name, separated by dots, for example main.sales.orders for a table.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Public Preview"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(2)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, rfa.NewClient)
		if err != nil {
			return err
		}
		getAccessRequestDestinationsReq.SecurableType = &args[0]
		getAccessRequestDestinationsReq.FullName = &args[1]

		response, err := c.GetAccessRequestDestinations(ctx, getAccessRequestDestinationsReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getAccessRequestDestinationsModularOverrides {
		fn(cmd, &getAccessRequestDestinationsReq)
	}

	return cmd
}

// start update-access-request-destinations command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateAccessRequestDestinationsOverrides []func(
	*cobra.Command,
	*catalog.UpdateAccessRequestDestinationsRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateAccessRequestDestinationsModularOverrides []func(
	*cobra.Command,
	*rfa.UpdateAccessRequestDestinationsRequest,
)

func newUpdateAccessRequestDestinations() *cobra.Command {
	cmd := &cobra.Command{}

	var updateAccessRequestDestinationsReq catalog.UpdateAccessRequestDestinationsRequest
	updateAccessRequestDestinationsReq.AccessRequestDestinations = catalog.AccessRequestDestinations{}
	var updateAccessRequestDestinationsJson flags.JsonFlag

	cmd.Flags().Var(&updateAccessRequestDestinationsJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	// TODO: complex arg: destination_source_securable
	// TODO: array: destinations
	// TODO: complex arg: url_configuration

	cmd.Use = "update-access-request-destinations UPDATE_MASK SECURABLE"
	cmd.Short = `*Public Preview* Update Access Request Destinations.`
	cmd.Long = `This command is in Public Preview and may change without notice.

Update Access Request Destinations.

  Updates the access request destinations for the given securable. The caller
  must be a metastore admin, the owner of the securable, or a user that has the
  **MANAGE** privilege on the securable in order to assign destinations. A
  maximum of 5 emails and 5 external notification destinations (Slack, Microsoft
  Teams, Generic Webhook, Databricks App Slack/Teams, Asana, ServiceNow, and
  EventBridge destinations) can be assigned to a securable. If a URL destination
  is assigned, no other destinations can be set. An update replaces every
  destination assigned directly to the securable in this workspace. An empty
  list removes them all.

  The supported securable types are: "metastore", "catalog", "schema", "table",
  "external_location", "connection", "credential", "function",
  "registered_model", and "volume".

  On a metastore that has a **url_configuration**, its URLs are shared by every
  workspace, while emails and webhooks are still saved per workspace. There, a
  URL destination replaces the configuration's **redirect_url** and clears its
  **dynamic_url**, so requests that used the **dynamic_url** go to the new URL.
  An update that has no URL destination and does not set **url_configuration**
  clears both URLs, in every workspace.

  Arguments:
    UPDATE_MASK: The paths of the field mask are not evaluated, because an update always
      replaces the full list of destinations.
    SECURABLE: The securable for which the access request destinations are being modified
      or read.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Public Preview"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(1)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, provide only UPDATE_MASK as positional arguments. Provide 'securable' in your JSON input")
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
			diags := updateAccessRequestDestinationsJson.Unmarshal(&updateAccessRequestDestinationsReq.AccessRequestDestinations)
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
		updateAccessRequestDestinationsReq.UpdateMask = args[0]
		if !cmd.Flags().Changed("json") {
			_, err = fmt.Sscan(args[1], &updateAccessRequestDestinationsReq.AccessRequestDestinations.Securable)
			if err != nil {
				return fmt.Errorf("invalid SECURABLE: %s", args[1])
			}

		}

		response, err := w.Rfa.UpdateAccessRequestDestinations(ctx, updateAccessRequestDestinationsReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range updateAccessRequestDestinationsOverrides {
		fn(cmd, &updateAccessRequestDestinationsReq)
	}

	return cmd
}

// end service Rfa
