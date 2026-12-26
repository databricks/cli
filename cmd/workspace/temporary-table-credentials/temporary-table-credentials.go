// Code generated from OpenAPI specs by Databricks SDK Generator. DO NOT EDIT.

package temporary_table_credentials

import (
	"context"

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
	Use:     "temporary-table-credentials",
	Short:   `Temporary Table Credentials are short-lived, downscoped credentials used to access cloud storage locations where table data is stored in Databricks.`,
	GroupID: "catalog",
	Build:   buildCommand,
}

func buildCommand(ctx context.Context, cmd *cobra.Command) {
	cmd.Long = `Temporary Table Credentials are short-lived, downscoped credentials used to
  access cloud storage locations where table data is stored in Databricks. These
  credentials provide secure and time-limited access to data in cloud
  environments such as AWS, Azure, and Google Cloud. Each cloud provider has its
  own type of credentials: AWS uses temporary session tokens through AWS
  Security Token Service (STS), Azure uses Shared Access Signatures (SAS) for
  its data storage services, and Google Cloud supports temporary credentials
  through OAuth 2.0.

  Temporary table credentials ensure that data access is limited in scope and
  duration, reducing the risk of unauthorized access or misuse. To use the
  temporary table credentials API, a metastore admin must enable the
  external_access_enabled flag (off by default) at the metastore level, and the
  user must be granted the EXTERNAL USE SCHEMA permission at the schema level by
  the catalog owner. Note that EXTERNAL USE SCHEMA is a schema level permission
  that can only be granted by the catalog owner explicitly and is not included
  in schema ownership or ALL PRIVILEGES on the schema for security reasons.`
	cmd.RunE = root.ReportUnknownSubcommand

	cmd.Annotations = map[string]string{
		"launch_stage":         "GA",
		"launch_stage_display": "GA",
	}

	// Add methods
	generateTemporaryTableCredentialsCmd := newGenerateTemporaryTableCredentials(ctx)
	root.RegisterGenerateSkeleton[catalog.GenerateTemporaryTableCredentialRequest](generateTemporaryTableCredentialsCmd)
	cmd.AddCommand(generateTemporaryTableCredentialsCmd)

	// Apply optional overrides to this command.
	for _, fn := range cmdOverrides {
		fn(cmd)
	}
}

// start generate-temporary-table-credentials command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var generateTemporaryTableCredentialsOverrides []func(
	*cobra.Command,
	*catalog.GenerateTemporaryTableCredentialRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var generateTemporaryTableCredentialsModularOverrides []func(
	*cobra.Command,
	*credentials.GenerateTemporaryTableCredentialRequest,
)

func newGenerateTemporaryTableCredentials(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "temporary-table-credentials", newGenerateTemporaryTableCredentialsLegacy, newGenerateTemporaryTableCredentialsModular)
}

func newGenerateTemporaryTableCredentialsLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var generateTemporaryTableCredentialsReq catalog.GenerateTemporaryTableCredentialRequest
	var generateTemporaryTableCredentialsJson flags.JsonFlag

	cmd.Flags().Var(&generateTemporaryTableCredentialsJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().Var(&generateTemporaryTableCredentialsReq.Operation, "operation", `The operation performed against the table data, either READ or READ_WRITE. Supported values: [READ, READ_WRITE]`)
	cmd.Flags().StringVar(&generateTemporaryTableCredentialsReq.TableId, "table-id", generateTemporaryTableCredentialsReq.TableId, `UUID of the table to read or write.`)

	cmd.Use = "generate-temporary-table-credentials"
	cmd.Short = `Generate a temporary table credential.`
	cmd.Long = `Generate a temporary table credential.

  Get a short-lived credential for directly accessing the table data on cloud
  storage. The metastore must have **external_access_enabled** flag set to true
  (default false). The caller must have the **EXTERNAL_USE_SCHEMA** privilege on
  the parent schema and this privilege can only be granted by catalog owners.`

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

		if cmd.Flags().Changed("json") {
			diags := generateTemporaryTableCredentialsJson.Unmarshal(&generateTemporaryTableCredentialsReq)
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

		response, err := w.TemporaryTableCredentials.GenerateTemporaryTableCredentials(ctx, generateTemporaryTableCredentialsReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range generateTemporaryTableCredentialsOverrides {
		fn(cmd, &generateTemporaryTableCredentialsReq)
	}

	return cmd
}

func newGenerateTemporaryTableCredentialsModular() *cobra.Command {
	cmd := &cobra.Command{}

	var generateTemporaryTableCredentialsReq credentials.GenerateTemporaryTableCredentialRequest
	var generateTemporaryTableCredentialsJson flags.JsonFlag

	cmd.Flags().Var(&generateTemporaryTableCredentialsJson, "json", `either inline JSON string or @path/to/file.json with request body`)
	flags.EnumVar(cmd.Flags(), &generateTemporaryTableCredentialsReq.Operation, "operation", "TableOperation", `The operation performed against the table data, either READ or READ_WRITE. Supported values: [READ, READ_WRITE]`, "READ", "READ_WRITE")
	flags.PtrVar(cmd.Flags(), &generateTemporaryTableCredentialsReq.TableId, "table-id", `UUID of the table to read or write.`)

	cmd.Use = "generate-temporary-table-credentials"
	cmd.Short = `Generate a temporary table credential.`
	cmd.Long = `Generate a temporary table credential.

  Get a short-lived credential for directly accessing the table data on cloud
  storage. The metastore must have **external_access_enabled** flag set to true
  (default false). The caller must have the **EXTERNAL_USE_SCHEMA** privilege on
  the parent schema and this privilege can only be granted by catalog owners.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, credentials.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&generateTemporaryTableCredentialsJson, &generateTemporaryTableCredentialsReq, &climodMapping, "uc/credentials/v1.GenerateTemporaryTableCredentialRequest")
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

		response, err := c.GenerateTemporaryTableCredential(ctx, generateTemporaryTableCredentialsReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range generateTemporaryTableCredentialsModularOverrides {
		fn(cmd, &generateTemporaryTableCredentialsReq)
	}

	return cmd
}

// end service TemporaryTableCredentials
