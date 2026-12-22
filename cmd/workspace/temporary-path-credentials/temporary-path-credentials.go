// Code generated from OpenAPI specs by Databricks SDK Generator. DO NOT EDIT.

package temporary_path_credentials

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
	credentials "github.com/databricks/sdk-go/uc/credentials/v1"
	"github.com/spf13/cobra"
)

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var cmdOverrides []func(*cobra.Command)

// Spec declares the command for this service.
var Spec = root.CommandSpec{
	Use:     "temporary-path-credentials",
	Short:   `Temporary Path Credentials are short-lived, downscoped credentials used to access external cloud storage locations registered in Databricks.`,
	GroupID: "catalog",
	Build:   buildCommand,
}

func buildCommand(ctx context.Context, cmd *cobra.Command) {
	cmd.Long = `Temporary Path Credentials are short-lived, downscoped credentials used to
  access external cloud storage locations registered in Databricks. These
  credentials provide secure and time-limited access to data in cloud
  environments such as AWS, Azure, and Google Cloud. Each cloud provider has its
  own type of credentials: AWS uses temporary session tokens through AWS
  Security Token Service (STS), Azure uses Shared Access Signatures (SAS) for
  its data storage services, and Google Cloud supports temporary credentials
  through OAuth 2.0.

  Temporary path credentials ensure that data access is limited in scope and
  duration, reducing the risk of unauthorized access or misuse. To use the
  temporary path credentials API, a metastore admin must enable the
  external_access_enabled flag (off by default) at the metastore level. A user
  must be granted the EXTERNAL USE LOCATION permission by the external location
  owner. For requests on existing external tables and external volumes, the user
  must also be granted the EXTERNAL USE SCHEMA permission at the schema level by
  the catalog owner.

  Note that EXTERNAL USE SCHEMA is a schema level permission that can only be
  granted by the catalog owner explicitly and is not included in schema
  ownership or ALL PRIVILEGES on the schema for security reasons. Similarly,
  EXTERNAL USE LOCATION is an external location level permission that can only
  be granted by the external location owner explicitly and is not included in
  external location ownership or ALL PRIVILEGES on the external location for
  security reasons.`
	cmd.RunE = root.ReportUnknownSubcommand

	cmd.Annotations = map[string]string{
		"launch_stage":         "GA",
		"launch_stage_display": "GA",
	}

	// Add methods
	generateTemporaryPathCredentialsCmd := newGenerateTemporaryPathCredentials(ctx)
	root.RegisterGenerateSkeleton[catalog.GenerateTemporaryPathCredentialRequest](generateTemporaryPathCredentialsCmd)
	cmd.AddCommand(generateTemporaryPathCredentialsCmd)

	// Apply optional overrides to this command.
	for _, fn := range cmdOverrides {
		fn(cmd)
	}
}

// start generate-temporary-path-credentials command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var generateTemporaryPathCredentialsOverrides []func(
	*cobra.Command,
	*catalog.GenerateTemporaryPathCredentialRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var generateTemporaryPathCredentialsModularOverrides []func(
	*cobra.Command,
	*credentials.GenerateTemporaryPathCredentialRequest,
)

func newGenerateTemporaryPathCredentials(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "temporary-path-credentials", newGenerateTemporaryPathCredentialsLegacy, newGenerateTemporaryPathCredentialsModular)
}

func newGenerateTemporaryPathCredentialsLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var generateTemporaryPathCredentialsReq catalog.GenerateTemporaryPathCredentialRequest
	var generateTemporaryPathCredentialsJson flags.JsonFlag

	cmd.Flags().Var(&generateTemporaryPathCredentialsJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().BoolVar(&generateTemporaryPathCredentialsReq.DryRun, "dry-run", generateTemporaryPathCredentialsReq.DryRun, `Optional.`)

	cmd.Use = "generate-temporary-path-credentials URL OPERATION"
	cmd.Short = `Generate a temporary path credential.`
	cmd.Long = `Generate a temporary path credential.

  Get a short-lived credential for directly accessing cloud storage locations
  registered in Databricks. The Generate Temporary Path Credentials API is only
  supported for external storage paths, specifically external locations and
  external tables. Managed tables are not supported by this API. The metastore
  must have **external_access_enabled** flag set to true (default false). The
  caller must have the **EXTERNAL_USE_LOCATION** privilege on the external
  location; this privilege can only be granted by external location owners. For
  requests on existing external tables, the caller must also have the
  **EXTERNAL_USE_SCHEMA** privilege on the parent schema; this privilege can
  only be granted by catalog owners.

  Arguments:
    URL: URL for path-based access.
    OPERATION: The operation being performed on the path.
      Supported values: [PATH_CREATE_TABLE, PATH_READ, PATH_READ_WRITE]`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(0)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, no positional arguments are allowed. Provide 'url', 'operation' in your JSON input")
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
			diags := generateTemporaryPathCredentialsJson.Unmarshal(&generateTemporaryPathCredentialsReq)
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
			generateTemporaryPathCredentialsReq.Url = args[0]
		}
		if !cmd.Flags().Changed("json") {
			_, err = fmt.Sscan(args[1], &generateTemporaryPathCredentialsReq.Operation)
			if err != nil {
				return fmt.Errorf("invalid OPERATION: %s", args[1])
			}

		}

		response, err := w.TemporaryPathCredentials.GenerateTemporaryPathCredentials(ctx, generateTemporaryPathCredentialsReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range generateTemporaryPathCredentialsOverrides {
		fn(cmd, &generateTemporaryPathCredentialsReq)
	}

	return cmd
}

func newGenerateTemporaryPathCredentialsModular() *cobra.Command {
	cmd := &cobra.Command{}

	var generateTemporaryPathCredentialsReq credentials.GenerateTemporaryPathCredentialRequest
	var generateTemporaryPathCredentialsJson flags.JsonFlag

	cmd.Flags().Var(&generateTemporaryPathCredentialsJson, "json", `either inline JSON string or @path/to/file.json with request body`)
	flags.PtrVar(cmd.Flags(), &generateTemporaryPathCredentialsReq.DryRun, "dry-run", `Optional.`)

	cmd.Use = "generate-temporary-path-credentials URL OPERATION"
	cmd.Short = `Generate a temporary path credential.`
	cmd.Long = `Generate a temporary path credential.

  Get a short-lived credential for directly accessing cloud storage locations
  registered in Databricks. The Generate Temporary Path Credentials API is only
  supported for external storage paths, specifically external locations and
  external tables. Managed tables are not supported by this API. The metastore
  must have **external_access_enabled** flag set to true (default false). The
  caller must have the **EXTERNAL_USE_LOCATION** privilege on the external
  location; this privilege can only be granted by external location owners. For
  requests on existing external tables, the caller must also have the
  **EXTERNAL_USE_SCHEMA** privilege on the parent schema; this privilege can
  only be granted by catalog owners.

  Arguments:
    URL: URL for path-based access.
    OPERATION: The operation being performed on the path.
      Supported values: [PATH_CREATE_TABLE, PATH_READ, PATH_READ_WRITE]`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(0)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, no positional arguments are allowed. Provide 'url', 'operation' in your JSON input")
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
		c, err := sdkgo.NewClient(ctx, w.Config, credentials.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&generateTemporaryPathCredentialsJson, &generateTemporaryPathCredentialsReq, &climodMapping, "uc/credentials/v1.GenerateTemporaryPathCredentialRequest")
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
			generateTemporaryPathCredentialsReq.Url = &args[0]
		}
		if !cmd.Flags().Changed("json") {
			_, err = fmt.Sscan(args[1], &generateTemporaryPathCredentialsReq.Operation)
			if err != nil {
				return fmt.Errorf("invalid OPERATION: %s", args[1])
			}
		}

		// The classic SDK sends a required field that nothing sets as its zero value.
		if generateTemporaryPathCredentialsReq.Url == nil {
			generateTemporaryPathCredentialsReq.Url = new(string)
		}

		response, err := c.GenerateTemporaryPathCredential(ctx, generateTemporaryPathCredentialsReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range generateTemporaryPathCredentialsModularOverrides {
		fn(cmd, &generateTemporaryPathCredentialsReq)
	}

	return cmd
}

// end service TemporaryPathCredentials
