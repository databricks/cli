// Code generated from OpenAPI specs by Databricks SDK Generator. DO NOT EDIT.

package current_user

import (
	"context"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/cli/libs/sdkgo"
	"github.com/databricks/databricks-sdk-go/service/iam"
	scim "github.com/databricks/sdk-go/scim/v1"
	"github.com/spf13/cobra"
)

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var cmdOverrides []func(*cobra.Command)

// Spec declares the command for this service.
var Spec = root.CommandSpec{
	Use:     "current-user",
	Short:   `*Public Preview* This API allows retrieving information about currently authenticated user or service principal.`,
	GroupID: "iam",
	Build:   buildCommand,
}

func buildCommand(ctx context.Context, cmd *cobra.Command) {
	cmd.Long = `This command is in Public Preview and may change without notice.

This API allows retrieving information about currently authenticated user or
  service principal.`
	cmd.RunE = root.ReportUnknownSubcommand

	cmd.Annotations = map[string]string{
		"launch_stage":         "PUBLIC_PREVIEW",
		"launch_stage_display": "Public Preview",
	}

	// Add methods
	cmd.AddCommand(newMe(ctx))

	// Apply optional overrides to this command.
	for _, fn := range cmdOverrides {
		fn(cmd)
	}
}

// start me command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var meOverrides []func(
	*cobra.Command,
	*iam.MeRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var meModularOverrides []func(
	*cobra.Command,
	*scim.MeRequest,
)

func newMe(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "current-user", newMeLegacy, newMeModular)
}

func newMeLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var meReq iam.MeRequest

	cmd.Flags().StringVar(&meReq.Attributes, "attributes", meReq.Attributes, `Comma-separated list of attributes to return in response.`)
	cmd.Flags().StringVar(&meReq.ExcludedAttributes, "excluded-attributes", meReq.ExcludedAttributes, `Comma-separated list of attributes to exclude in response.`)

	cmd.Use = "me"
	cmd.Short = `*Public Preview* Get current user info.`
	cmd.Long = `This command is in Public Preview and may change without notice.

Get current user info.

  Get details about the current method caller's identity.`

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

		response, err := w.CurrentUser.Me(ctx, meReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range meOverrides {
		fn(cmd, &meReq)
	}

	return cmd
}

func newMeModular() *cobra.Command {
	cmd := &cobra.Command{}

	var meReq scim.MeRequest
	flags.PtrVar(cmd.Flags(), &meReq.Attributes, "attributes", `Comma-separated list of attributes to return in response.`)
	flags.PtrVar(cmd.Flags(), &meReq.ExcludedAttributes, "excluded-attributes", `Comma-separated list of attributes to exclude in response.`)

	cmd.Use = "me"
	cmd.Short = `*Public Preview* Get current user info.`
	cmd.Long = `This command is in Public Preview and may change without notice.

Get current user info.

  Get details about the current method caller's identity.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, scim.NewClient)
		if err != nil {
			return err
		}

		response, err := c.Me(ctx, meReq)
		if err != nil {
			return err
		}
		sdkgo.RecordResponse(ctx, response)
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range meModularOverrides {
		fn(cmd, &meReq)
	}

	return cmd
}

// end service CurrentUser
