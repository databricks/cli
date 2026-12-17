// Code generated from OpenAPI specs by Databricks SDK Generator. DO NOT EDIT.

package recipient_activation

import (
	"context"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/sdkgo"
	"github.com/databricks/databricks-sdk-go/service/sharing"
	sharingv1 "github.com/databricks/sdk-go/sharing/v1"
	"github.com/spf13/cobra"
)

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var cmdOverrides []func(*cobra.Command)

// Spec declares the command for this service.
var Spec = root.CommandSpec{
	Use:     "recipient-activation",
	Short:   `The Recipient Activation API is only applicable in the open sharing model where the recipient object has the authentication type of TOKEN.`,
	GroupID: "sharing",
	Build:   buildCommand,
}

func buildCommand(ctx context.Context, cmd *cobra.Command) {
	cmd.Long = `The Recipient Activation API is only applicable in the open sharing model
  where the recipient object has the authentication type of TOKEN. The data
  recipient follows the activation link shared by the data provider to download
  the credential file that includes the access token. The recipient will then
  use the credential file to establish a secure connection with the provider to
  receive the shared data.

  Note that you can download the credential file only once. Recipients should
  treat the downloaded credential as a secret and must not share it outside of
  their organization.`
	cmd.RunE = root.ReportUnknownSubcommand

	cmd.Annotations = map[string]string{
		"launch_stage":         "GA",
		"launch_stage_display": "GA",
	}

	// Add methods
	cmd.AddCommand(newGetActivationUrlInfo(ctx))
	cmd.AddCommand(newRetrieveToken(ctx))

	// Apply optional overrides to this command.
	for _, fn := range cmdOverrides {
		fn(cmd)
	}
}

// start get-activation-url-info command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getActivationUrlInfoOverrides []func(
	*cobra.Command,
	*sharing.GetActivationUrlInfoRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getActivationUrlInfoModularOverrides []func(
	*cobra.Command,
	*sharingv1.GetActivationUrlInfoRequest,
)

func newGetActivationUrlInfo(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "recipient-activation", newGetActivationUrlInfoLegacy, newGetActivationUrlInfoModular)
}

func newGetActivationUrlInfoLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var getActivationUrlInfoReq sharing.GetActivationUrlInfoRequest

	cmd.Use = "get-activation-url-info ACTIVATION_URL"
	cmd.Short = `Get a share activation URL.`
	cmd.Long = `Get a share activation URL.

  Gets an activation URL for a share.

  Arguments:
    ACTIVATION_URL: The one time activation url. It also accepts activation token.`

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

		getActivationUrlInfoReq.ActivationUrl = args[0]

		err = w.RecipientActivation.GetActivationUrlInfo(ctx, getActivationUrlInfoReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getActivationUrlInfoOverrides {
		fn(cmd, &getActivationUrlInfoReq)
	}

	return cmd
}

func newGetActivationUrlInfoModular() *cobra.Command {
	cmd := &cobra.Command{}

	var getActivationUrlInfoReq sharingv1.GetActivationUrlInfoRequest

	cmd.Use = "get-activation-url-info ACTIVATION_URL"
	cmd.Short = `Get a share activation URL.`
	cmd.Long = `Get a share activation URL.

  Gets an activation URL for a share.

  Arguments:
    ACTIVATION_URL: The one time activation url. It also accepts activation token.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, sharingv1.NewClient)
		if err != nil {
			return err
		}
		getActivationUrlInfoReq.ActivationUrl = &args[0]

		_, err = c.GetActivationUrlInfo(ctx, getActivationUrlInfoReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getActivationUrlInfoModularOverrides {
		fn(cmd, &getActivationUrlInfoReq)
	}

	return cmd
}

// start retrieve-token command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var retrieveTokenOverrides []func(
	*cobra.Command,
	*sharing.RetrieveTokenRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var retrieveTokenModularOverrides []func(
	*cobra.Command,
	*sharingv1.RetrieveTokenRequest,
)

func newRetrieveToken(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "recipient-activation", newRetrieveTokenLegacy, newRetrieveTokenModular)
}

func newRetrieveTokenLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var retrieveTokenReq sharing.RetrieveTokenRequest

	cmd.Use = "retrieve-token ACTIVATION_URL"
	cmd.Short = `Get an access token.`
	cmd.Long = `Get an access token.

  Retrieve access token with an activation url. This is a public API without any
  authentication.

  Arguments:
    ACTIVATION_URL: The one time activation url. It also accepts activation token.`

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

		retrieveTokenReq.ActivationUrl = args[0]

		response, err := w.RecipientActivation.RetrieveToken(ctx, retrieveTokenReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range retrieveTokenOverrides {
		fn(cmd, &retrieveTokenReq)
	}

	return cmd
}

func newRetrieveTokenModular() *cobra.Command {
	cmd := &cobra.Command{}

	var retrieveTokenReq sharingv1.RetrieveTokenRequest

	cmd.Use = "retrieve-token ACTIVATION_URL"
	cmd.Short = `Get an access token.`
	cmd.Long = `Get an access token.

  Retrieve access token with an activation url. This is a public API without any
  authentication.

  Arguments:
    ACTIVATION_URL: The one time activation url. It also accepts activation token.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, sharingv1.NewClient)
		if err != nil {
			return err
		}
		retrieveTokenReq.ActivationUrl = &args[0]

		response, err := c.RetrieveAccessToken(ctx, retrieveTokenReq)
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
	for _, fn := range retrieveTokenModularOverrides {
		fn(cmd, &retrieveTokenReq)
	}

	return cmd
}

// end service RecipientActivation
