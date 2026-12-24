// Code generated from OpenAPI specs by Databricks SDK Generator. DO NOT EDIT.

package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/cli/libs/sdkgo"
	"github.com/databricks/databricks-sdk-go/common/types/duration"
	"github.com/databricks/databricks-sdk-go/common/types/fieldmask"
	sdktime "github.com/databricks/databricks-sdk-go/common/types/time"
	"github.com/databricks/databricks-sdk-go/experimental/api"
	"github.com/databricks/databricks-sdk-go/service/postgres"
	postgresv1 "github.com/databricks/sdk-go/postgres/v1"
	"github.com/spf13/cobra"
)

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var cmdOverrides []func(*cobra.Command)

// Spec declares the command for this service.
var Spec = root.CommandSpec{
	Use:     "postgres",
	Short:   `Use the Postgres API to create and manage Lakebase Autoscaling Postgres infrastructure, including projects, branches, compute endpoints, and roles.`,
	GroupID: "postgres",
	Build:   buildCommand,
}

func buildCommand(ctx context.Context, cmd *cobra.Command) {
	cmd.Long = `Use the Postgres API to create and manage Lakebase Autoscaling Postgres
  infrastructure, including projects, branches, compute endpoints, and roles.

  This API manages database infrastructure only. To query or modify data, use
  the Data API or direct SQL connections.

  **About resource IDs and names**

  Resources are identified by hierarchical resource names like
  projects/{project_id}/branches/{branch_id}/endpoints/{endpoint_id}. The
  name field on each resource contains this full path and is output-only. Note
  that name refers to this resource path, not the user-visible display_name.`
	cmd.RunE = root.ReportUnknownSubcommand

	cmd.Annotations = map[string]string{
		"launch_stage":         "GA",
		"launch_stage_display": "GA",
	}

	// Add methods
	cmd.AddCommand(newAcknowledgeAssessmentWarnings(ctx))
	cmd.AddCommand(newAssessMigration(ctx))
	createBranchCmd := newCreateBranch()
	root.RegisterGenerateSkeleton[postgres.Branch](createBranchCmd)
	cmd.AddCommand(createBranchCmd)
	createCatalogCmd := newCreateCatalog(ctx)
	root.RegisterGenerateSkeleton[postgres.Catalog](createCatalogCmd)
	cmd.AddCommand(createCatalogCmd)
	createCdfConfigCmd := newCreateCdfConfig(ctx)
	root.RegisterGenerateSkeleton[postgres.CdfConfig](createCdfConfigCmd)
	cmd.AddCommand(createCdfConfigCmd)
	createDataApiCmd := newCreateDataApi(ctx)
	root.RegisterGenerateSkeleton[postgres.DataApi](createDataApiCmd)
	cmd.AddCommand(createDataApiCmd)
	createDatabaseCmd := newCreateDatabase(ctx)
	root.RegisterGenerateSkeleton[postgres.Database](createDatabaseCmd)
	cmd.AddCommand(createDatabaseCmd)
	createEndpointCmd := newCreateEndpoint(ctx)
	root.RegisterGenerateSkeleton[postgres.Endpoint](createEndpointCmd)
	cmd.AddCommand(createEndpointCmd)
	createMigrationCmd := newCreateMigration(ctx)
	root.RegisterGenerateSkeleton[postgres.Migration](createMigrationCmd)
	cmd.AddCommand(createMigrationCmd)
	createProjectCmd := newCreateProject(ctx)
	root.RegisterGenerateSkeleton[postgres.Project](createProjectCmd)
	cmd.AddCommand(createProjectCmd)
	createRoleCmd := newCreateRole()
	root.RegisterGenerateSkeleton[postgres.Role](createRoleCmd)
	cmd.AddCommand(createRoleCmd)
	createSnapshotCmd := newCreateSnapshot(ctx)
	root.RegisterGenerateSkeleton[postgres.Snapshot](createSnapshotCmd)
	cmd.AddCommand(createSnapshotCmd)
	createSyncedTableCmd := newCreateSyncedTable(ctx)
	root.RegisterGenerateSkeleton[postgres.SyncedTable](createSyncedTableCmd)
	cmd.AddCommand(createSyncedTableCmd)
	cmd.AddCommand(newDeleteBranch(ctx))
	cmd.AddCommand(newDeleteCatalog(ctx))
	cmd.AddCommand(newDeleteCdfConfig(ctx))
	cmd.AddCommand(newDeleteDataApi(ctx))
	cmd.AddCommand(newDeleteDatabase(ctx))
	cmd.AddCommand(newDeleteEndpoint(ctx))
	cmd.AddCommand(newDeleteMigration(ctx))
	cmd.AddCommand(newDeleteProject(ctx))
	cmd.AddCommand(newDeleteRole(ctx))
	cmd.AddCommand(newDeleteSnapshot(ctx))
	cmd.AddCommand(newDeleteSyncedTable(ctx))
	generateDatabaseCredentialCmd := newGenerateDatabaseCredential()
	root.RegisterGenerateSkeleton[postgres.GenerateDatabaseCredentialRequest](generateDatabaseCredentialCmd)
	cmd.AddCommand(generateDatabaseCredentialCmd)
	cmd.AddCommand(newGetAssessment(ctx))
	cmd.AddCommand(newGetBranch(ctx))
	cmd.AddCommand(newGetCatalog(ctx))
	cmd.AddCommand(newGetCdfConfig(ctx))
	cmd.AddCommand(newGetCdfStatus(ctx))
	cmd.AddCommand(newGetDataApi(ctx))
	cmd.AddCommand(newGetDatabase(ctx))
	cmd.AddCommand(newGetEndpoint(ctx))
	cmd.AddCommand(newGetMigration(ctx))
	cmd.AddCommand(newGetOperation(ctx))
	cmd.AddCommand(newGetProject(ctx))
	cmd.AddCommand(newGetRole(ctx))
	cmd.AddCommand(newGetSnapshot(ctx))
	cmd.AddCommand(newGetSnapshotSchedule(ctx))
	cmd.AddCommand(newGetSyncedTable(ctx))
	cmd.AddCommand(newListAssessments(ctx))
	cmd.AddCommand(newListBranches(ctx))
	cmd.AddCommand(newListCdfConfigs(ctx))
	cmd.AddCommand(newListCdfStatuses(ctx))
	cmd.AddCommand(newListDatabases(ctx))
	cmd.AddCommand(newListEndpoints(ctx))
	cmd.AddCommand(newListMigrations(ctx))
	cmd.AddCommand(newListProjects(ctx))
	cmd.AddCommand(newListRoles(ctx))
	cmd.AddCommand(newListSnapshots(ctx))
	cmd.AddCommand(newRevealRolePassword(ctx))
	cmd.AddCommand(newStartMigration(ctx))
	cmd.AddCommand(newUndeleteBranch(ctx))
	cmd.AddCommand(newUndeleteMigration(ctx))
	cmd.AddCommand(newUndeleteProject(ctx))
	updateBranchCmd := newUpdateBranch()
	root.RegisterGenerateSkeleton[postgres.Branch](updateBranchCmd)
	cmd.AddCommand(updateBranchCmd)
	updateDataApiCmd := newUpdateDataApi()
	root.RegisterGenerateSkeleton[postgres.DataApi](updateDataApiCmd)
	cmd.AddCommand(updateDataApiCmd)
	updateDatabaseCmd := newUpdateDatabase()
	root.RegisterGenerateSkeleton[postgres.Database](updateDatabaseCmd)
	cmd.AddCommand(updateDatabaseCmd)
	updateEndpointCmd := newUpdateEndpoint()
	root.RegisterGenerateSkeleton[postgres.Endpoint](updateEndpointCmd)
	cmd.AddCommand(updateEndpointCmd)
	updateMigrationCmd := newUpdateMigration()
	root.RegisterGenerateSkeleton[postgres.Migration](updateMigrationCmd)
	cmd.AddCommand(updateMigrationCmd)
	updateProjectCmd := newUpdateProject()
	root.RegisterGenerateSkeleton[postgres.Project](updateProjectCmd)
	cmd.AddCommand(updateProjectCmd)
	updateRoleCmd := newUpdateRole()
	root.RegisterGenerateSkeleton[postgres.Role](updateRoleCmd)
	cmd.AddCommand(updateRoleCmd)
	updateSnapshotScheduleCmd := newUpdateSnapshotSchedule()
	root.RegisterGenerateSkeleton[postgres.SnapshotSchedule](updateSnapshotScheduleCmd)
	cmd.AddCommand(updateSnapshotScheduleCmd)
	updateSyncedTableCmd := newUpdateSyncedTable()
	root.RegisterGenerateSkeleton[postgres.SyncedTable](updateSyncedTableCmd)
	cmd.AddCommand(updateSyncedTableCmd)

	// Apply optional overrides to this command.
	for _, fn := range cmdOverrides {
		fn(cmd)
	}
}

// start acknowledge-assessment-warnings command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var acknowledgeAssessmentWarningsOverrides []func(
	*cobra.Command,
	*postgres.AcknowledgeAssessmentWarningsRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var acknowledgeAssessmentWarningsModularOverrides []func(
	*cobra.Command,
	*postgresv1.AcknowledgeAssessmentWarningsRequest,
)

func newAcknowledgeAssessmentWarnings(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "postgres", newAcknowledgeAssessmentWarningsLegacy, newAcknowledgeAssessmentWarningsModular)
}

func newAcknowledgeAssessmentWarningsLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var acknowledgeAssessmentWarningsReq postgres.AcknowledgeAssessmentWarningsRequest

	var acknowledgeAssessmentWarningsSkipWait bool
	var acknowledgeAssessmentWarningsTimeout time.Duration

	cmd.Flags().BoolVar(&acknowledgeAssessmentWarningsSkipWait, "no-wait", acknowledgeAssessmentWarningsSkipWait, `do not wait to reach DONE state`)
	cmd.Flags().DurationVar(&acknowledgeAssessmentWarningsTimeout, "timeout", 0, `maximum amount of time to reach DONE state`)

	cmd.Use = "acknowledge-assessment-warnings NAME"
	cmd.Short = `*Beta* Acknowledge assessment warnings.`
	cmd.Long = `This command is in Beta and may change without notice.

Acknowledge assessment warnings.

  Acknowledges non-blocking warnings on a specific assessment.

  This is a long-running operation. By default, the command waits for the
  operation to complete. Use --no-wait to return immediately with the raw
  operation details. The operation's 'name' field can then be used to poll for
  completion using the get-operation command.

  Arguments:
    NAME: Required. The assessment resource name, in the format
      migrations/{migration}/assessments/{assessment}.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		acknowledgeAssessmentWarningsReq.Name = args[0]

		// Determine which mode to execute based on flags.
		switch {
		case acknowledgeAssessmentWarningsSkipWait:
			wait, err := w.Postgres.AcknowledgeAssessmentWarnings(ctx, acknowledgeAssessmentWarningsReq)
			if err != nil {
				return err
			}

			// Return operation immediately without waiting.
			operation, err := w.Postgres.GetOperation(ctx, postgres.GetOperationRequest{
				Name: wait.Name(),
			})
			if err != nil {
				return err
			}
			return cmdio.Render(ctx, operation)

		default:
			wait, err := w.Postgres.AcknowledgeAssessmentWarnings(ctx, acknowledgeAssessmentWarningsReq)
			if err != nil {
				return err
			}

			// Show spinner while waiting for completion.
			sp := cmdio.NewSpinner(ctx)
			sp.Update("Waiting for acknowledge-assessment-warnings to complete...")

			// Wait for completion.
			opts := api.WithTimeout(acknowledgeAssessmentWarningsTimeout)
			response, err := wait.Wait(ctx, opts)
			if err != nil {
				return err
			}
			sp.Close()
			return cmdio.Render(ctx, response)
		}
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range acknowledgeAssessmentWarningsOverrides {
		fn(cmd, &acknowledgeAssessmentWarningsReq)
	}

	return cmd
}

func newAcknowledgeAssessmentWarningsModular() *cobra.Command {
	cmd := &cobra.Command{}

	var acknowledgeAssessmentWarningsReq postgresv1.AcknowledgeAssessmentWarningsRequest

	var acknowledgeAssessmentWarningsSkipWait bool
	var acknowledgeAssessmentWarningsTimeout time.Duration

	cmd.Flags().BoolVar(&acknowledgeAssessmentWarningsSkipWait, "no-wait", acknowledgeAssessmentWarningsSkipWait, `do not wait to reach DONE state`)
	cmd.Flags().DurationVar(&acknowledgeAssessmentWarningsTimeout, "timeout", 0, `maximum amount of time to reach DONE state`)

	cmd.Use = "acknowledge-assessment-warnings NAME"
	cmd.Short = `*Beta* Acknowledge assessment warnings.`
	cmd.Long = `This command is in Beta and may change without notice.

Acknowledge assessment warnings.

  Acknowledges non-blocking warnings on a specific assessment.

  This is a long-running operation. By default, the command waits for the
  operation to complete. Use --no-wait to return immediately with the raw
  operation details. The operation's 'name' field can then be used to poll for
  completion using the get-operation command.

  Arguments:
    NAME: Required. The assessment resource name, in the format
      migrations/{migration}/assessments/{assessment}.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, postgresv1.NewClient)
		if err != nil {
			return err
		}
		acknowledgeAssessmentWarningsReq.Name = &args[0]

		wait, err := c.AcknowledgeAssessmentWarnings(ctx, acknowledgeAssessmentWarningsReq)
		if err != nil {
			return err
		}
		if acknowledgeAssessmentWarningsSkipWait {
			operation, err := c.GetOperation(ctx, postgresv1.GetOperationRequest{
				Name: wait.Name(),
			})
			if err != nil {
				return err
			}
			return sdkgo.RenderOperation(ctx, operation)
		}
		response, err := sdkgo.WaitOperation(ctx, "acknowledge-assessment-warnings", acknowledgeAssessmentWarningsTimeout, wait.Wait)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range acknowledgeAssessmentWarningsModularOverrides {
		fn(cmd, &acknowledgeAssessmentWarningsReq)
	}

	return cmd
}

// start assess-migration command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var assessMigrationOverrides []func(
	*cobra.Command,
	*postgres.AssessMigrationRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var assessMigrationModularOverrides []func(
	*cobra.Command,
	*postgresv1.AssessMigrationRequest,
)

func newAssessMigration(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "postgres", newAssessMigrationLegacy, newAssessMigrationModular)
}

func newAssessMigrationLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var assessMigrationReq postgres.AssessMigrationRequest

	var assessMigrationSkipWait bool
	var assessMigrationTimeout time.Duration

	cmd.Flags().BoolVar(&assessMigrationSkipWait, "no-wait", assessMigrationSkipWait, `do not wait to reach DONE state`)
	cmd.Flags().DurationVar(&assessMigrationTimeout, "timeout", 0, `maximum amount of time to reach DONE state`)

	cmd.Use = "assess-migration NAME"
	cmd.Short = `*Beta* Assess a migration.`
	cmd.Long = `This command is in Beta and may change without notice.

Assess a migration.

  Creates an immutable assessment run for the migration's current source
  configuration.

  This is a long-running operation. By default, the command waits for the
  operation to complete. Use --no-wait to return immediately with the raw
  operation details. The operation's 'name' field can then be used to poll for
  completion using the get-operation command.

  Arguments:
    NAME: Required. The migration resource name, in the format
      migrations/{migration}.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		assessMigrationReq.Name = args[0]

		// Determine which mode to execute based on flags.
		switch {
		case assessMigrationSkipWait:
			wait, err := w.Postgres.AssessMigration(ctx, assessMigrationReq)
			if err != nil {
				return err
			}

			// Return operation immediately without waiting.
			operation, err := w.Postgres.GetOperation(ctx, postgres.GetOperationRequest{
				Name: wait.Name(),
			})
			if err != nil {
				return err
			}
			return cmdio.Render(ctx, operation)

		default:
			wait, err := w.Postgres.AssessMigration(ctx, assessMigrationReq)
			if err != nil {
				return err
			}

			// Show spinner while waiting for completion.
			sp := cmdio.NewSpinner(ctx)
			sp.Update("Waiting for assess-migration to complete...")

			// Wait for completion.
			opts := api.WithTimeout(assessMigrationTimeout)
			response, err := wait.Wait(ctx, opts)
			if err != nil {
				return err
			}
			sp.Close()
			return cmdio.Render(ctx, response)
		}
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range assessMigrationOverrides {
		fn(cmd, &assessMigrationReq)
	}

	return cmd
}

func newAssessMigrationModular() *cobra.Command {
	cmd := &cobra.Command{}

	var assessMigrationReq postgresv1.AssessMigrationRequest

	var assessMigrationSkipWait bool
	var assessMigrationTimeout time.Duration

	cmd.Flags().BoolVar(&assessMigrationSkipWait, "no-wait", assessMigrationSkipWait, `do not wait to reach DONE state`)
	cmd.Flags().DurationVar(&assessMigrationTimeout, "timeout", 0, `maximum amount of time to reach DONE state`)

	cmd.Use = "assess-migration NAME"
	cmd.Short = `*Beta* Assess a migration.`
	cmd.Long = `This command is in Beta and may change without notice.

Assess a migration.

  Creates an immutable assessment run for the migration's current source
  configuration.

  This is a long-running operation. By default, the command waits for the
  operation to complete. Use --no-wait to return immediately with the raw
  operation details. The operation's 'name' field can then be used to poll for
  completion using the get-operation command.

  Arguments:
    NAME: Required. The migration resource name, in the format
      migrations/{migration}.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, postgresv1.NewClient)
		if err != nil {
			return err
		}
		assessMigrationReq.Name = &args[0]

		wait, err := c.AssessMigration(ctx, assessMigrationReq)
		if err != nil {
			return err
		}
		if assessMigrationSkipWait {
			operation, err := c.GetOperation(ctx, postgresv1.GetOperationRequest{
				Name: wait.Name(),
			})
			if err != nil {
				return err
			}
			return sdkgo.RenderOperation(ctx, operation)
		}
		response, err := sdkgo.WaitOperation(ctx, "assess-migration", assessMigrationTimeout, wait.Wait)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range assessMigrationModularOverrides {
		fn(cmd, &assessMigrationReq)
	}

	return cmd
}

// start create-branch command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createBranchOverrides []func(
	*cobra.Command,
	*postgres.CreateBranchRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createBranchModularOverrides []func(
	*cobra.Command,
	*postgresv1.CreateBranchRequest,
)

func newCreateBranch() *cobra.Command {
	cmd := &cobra.Command{}

	var createBranchReq postgres.CreateBranchRequest
	createBranchReq.Branch = postgres.Branch{}
	var createBranchJson flags.JsonFlag

	var createBranchSkipWait bool
	var createBranchTimeout time.Duration

	cmd.Flags().BoolVar(&createBranchSkipWait, "no-wait", createBranchSkipWait, `do not wait to reach DONE state`)
	cmd.Flags().DurationVar(&createBranchTimeout, "timeout", 0, `maximum amount of time to reach DONE state`)

	cmd.Flags().Var(&createBranchJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().BoolVar(&createBranchReq.ReplaceExisting, "replace-existing", createBranchReq.ReplaceExisting, `If true, update the branch if it already exists instead of returning an error.`)
	cmd.Flags().StringVar(&createBranchReq.Branch.Name, "name", createBranchReq.Branch.Name, `Output only.`)
	// TODO: complex arg: spec
	// TODO: complex arg: status

	cmd.Use = "create-branch PARENT BRANCH_ID"
	cmd.Short = `Create a Branch.`
	cmd.Long = `Create a Branch.

  Creates a new database branch in the project.

  This is a long-running operation. By default, the command waits for the
  operation to complete. Use --no-wait to return immediately with the raw
  operation details. The operation's 'name' field can then be used to poll for
  completion using the get-operation command.

  Arguments:
    PARENT: The Project where this Branch will be created. Format:
      projects/{project_id}
    BRANCH_ID: The ID to use for the Branch. This becomes the final component of the
      branch's resource name. The ID is required and must be 1-63 characters
      long, start with a lowercase letter, and contain only lowercase letters,
      numbers, and hyphens. For example, development becomes
      projects/my-app/branches/development.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(2)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		if cmd.Flags().Changed("json") {
			diags := createBranchJson.Unmarshal(&createBranchReq.Branch)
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
		createBranchReq.Parent = args[0]
		createBranchReq.BranchId = args[1]

		// Determine which mode to execute based on flags.
		switch {
		case createBranchSkipWait:
			wait, err := w.Postgres.CreateBranch(ctx, createBranchReq)
			if err != nil {
				return err
			}

			// Return operation immediately without waiting.
			operation, err := w.Postgres.GetOperation(ctx, postgres.GetOperationRequest{
				Name: wait.Name(),
			})
			if err != nil {
				return err
			}
			return cmdio.Render(ctx, operation)

		default:
			wait, err := w.Postgres.CreateBranch(ctx, createBranchReq)
			if err != nil {
				return err
			}

			// Show spinner while waiting for completion.
			sp := cmdio.NewSpinner(ctx)
			sp.Update("Waiting for create-branch to complete...")

			// Wait for completion.
			opts := api.WithTimeout(createBranchTimeout)
			response, err := wait.Wait(ctx, opts)
			if err != nil {
				return err
			}
			sp.Close()
			return cmdio.Render(ctx, response)
		}
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createBranchOverrides {
		fn(cmd, &createBranchReq)
	}

	return cmd
}

// start create-catalog command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createCatalogOverrides []func(
	*cobra.Command,
	*postgres.CreateCatalogRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createCatalogModularOverrides []func(
	*cobra.Command,
	*postgresv1.CreateCatalogRequest,
)

func newCreateCatalog(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "postgres", newCreateCatalogLegacy, newCreateCatalogModular)
}

func newCreateCatalogLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var createCatalogReq postgres.CreateCatalogRequest
	createCatalogReq.Catalog = postgres.Catalog{}
	var createCatalogJson flags.JsonFlag

	var createCatalogSkipWait bool
	var createCatalogTimeout time.Duration

	cmd.Flags().BoolVar(&createCatalogSkipWait, "no-wait", createCatalogSkipWait, `do not wait to reach DONE state`)
	cmd.Flags().DurationVar(&createCatalogTimeout, "timeout", 0, `maximum amount of time to reach DONE state`)

	cmd.Flags().Var(&createCatalogJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().StringVar(&createCatalogReq.Catalog.Name, "name", createCatalogReq.Catalog.Name, `Output only.`)
	// TODO: complex arg: spec
	// TODO: complex arg: status

	cmd.Use = "create-catalog CATALOG_ID"
	cmd.Short = `Register a Database in UC.`
	cmd.Long = `Register a Database in UC.

  Registers a Postgres database from a Lakebase project branch as a catalog in
  Unity Catalog, so that its schemas, tables and views are governed and
  discoverable through Unity Catalog. The catalog is read-only; the data stays
  managed through Postgres. Returns a long-running operation. Poll it until done
  is true; its response holds the new catalog. For an overview, see
  https://docs.databricks.com/aws/en/oltp/projects/register-uc.

  This is a long-running operation. By default, the command waits for the
  operation to complete. Use --no-wait to return immediately with the raw
  operation details. The operation's 'name' field can then be used to poll for
  completion using the get-operation command.

  Arguments:
    CATALOG_ID: The ID of the catalog to create, which is also its name in Unity Catalog.
      It becomes the last segment of the catalog's resource name,
      catalogs/{catalog_id}.`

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
			diags := createCatalogJson.Unmarshal(&createCatalogReq.Catalog)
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
		createCatalogReq.CatalogId = args[0]

		// Determine which mode to execute based on flags.
		switch {
		case createCatalogSkipWait:
			wait, err := w.Postgres.CreateCatalog(ctx, createCatalogReq)
			if err != nil {
				return err
			}

			// Return operation immediately without waiting.
			operation, err := w.Postgres.GetOperation(ctx, postgres.GetOperationRequest{
				Name: wait.Name(),
			})
			if err != nil {
				return err
			}
			return cmdio.Render(ctx, operation)

		default:
			wait, err := w.Postgres.CreateCatalog(ctx, createCatalogReq)
			if err != nil {
				return err
			}

			// Show spinner while waiting for completion.
			sp := cmdio.NewSpinner(ctx)
			sp.Update("Waiting for create-catalog to complete...")

			// Wait for completion.
			opts := api.WithTimeout(createCatalogTimeout)
			response, err := wait.Wait(ctx, opts)
			if err != nil {
				return err
			}
			sp.Close()
			return cmdio.Render(ctx, response)
		}
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createCatalogOverrides {
		fn(cmd, &createCatalogReq)
	}

	return cmd
}

func newCreateCatalogModular() *cobra.Command {
	cmd := &cobra.Command{}

	var createCatalogReq postgresv1.CreateCatalogRequest
	createCatalogReq.Catalog = &postgresv1.Catalog{}
	var createCatalogJson flags.JsonFlag

	var createCatalogSkipWait bool
	var createCatalogTimeout time.Duration

	cmd.Flags().BoolVar(&createCatalogSkipWait, "no-wait", createCatalogSkipWait, `do not wait to reach DONE state`)
	cmd.Flags().DurationVar(&createCatalogTimeout, "timeout", 0, `maximum amount of time to reach DONE state`)

	cmd.Flags().Var(&createCatalogJson, "json", `either inline JSON string or @path/to/file.json with request body`)
	flags.PtrVar(cmd.Flags(), &createCatalogReq.Catalog.Name, "name", `Output only.`)

	cmd.Use = "create-catalog CATALOG_ID"
	cmd.Short = `Register a Database in UC.`
	cmd.Long = `Register a Database in UC.

  Registers a Postgres database from a Lakebase project branch as a catalog in
  Unity Catalog, so that its schemas, tables and views are governed and
  discoverable through Unity Catalog. The catalog is read-only; the data stays
  managed through Postgres. Returns a long-running operation. Poll it until done
  is true; its response holds the new catalog. For an overview, see
  https://docs.databricks.com/aws/en/oltp/projects/register-uc.

  This is a long-running operation. By default, the command waits for the
  operation to complete. Use --no-wait to return immediately with the raw
  operation details. The operation's 'name' field can then be used to poll for
  completion using the get-operation command.

  Arguments:
    CATALOG_ID: The ID of the catalog to create, which is also its name in Unity Catalog.
      It becomes the last segment of the catalog's resource name,
      catalogs/{catalog_id}.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, postgresv1.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&createCatalogJson, createCatalogReq.Catalog, &climodMapping, "postgres/v1.Catalog")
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
		createCatalogReq.CatalogId = &args[0]

		wait, err := c.CreateCatalog(ctx, createCatalogReq)
		if err != nil {
			return err
		}
		if createCatalogSkipWait {
			operation, err := c.GetOperation(ctx, postgresv1.GetOperationRequest{
				Name: wait.Name(),
			})
			if err != nil {
				return err
			}
			return sdkgo.RenderOperation(ctx, operation)
		}
		response, err := sdkgo.WaitOperation(ctx, "create-catalog", createCatalogTimeout, wait.Wait)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createCatalogModularOverrides {
		fn(cmd, &createCatalogReq)
	}

	return cmd
}

// start create-cdf-config command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createCdfConfigOverrides []func(
	*cobra.Command,
	*postgres.CreateCdfConfigRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createCdfConfigModularOverrides []func(
	*cobra.Command,
	*postgresv1.CreateCdfConfigRequest,
)

func newCreateCdfConfig(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "postgres", newCreateCdfConfigLegacy, newCreateCdfConfigModular)
}

func newCreateCdfConfigLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var createCdfConfigReq postgres.CreateCdfConfigRequest
	createCdfConfigReq.CdfConfig = postgres.CdfConfig{}
	var createCdfConfigJson flags.JsonFlag

	var createCdfConfigSkipWait bool
	var createCdfConfigTimeout time.Duration

	cmd.Flags().BoolVar(&createCdfConfigSkipWait, "no-wait", createCdfConfigSkipWait, `do not wait to reach DONE state`)
	cmd.Flags().DurationVar(&createCdfConfigTimeout, "timeout", 0, `maximum amount of time to reach DONE state`)

	cmd.Flags().Var(&createCdfConfigJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().StringVar(&createCdfConfigReq.CdfConfigId, "cdf-config-id", createCdfConfigReq.CdfConfigId, `The user-specified id for the CdfConfig, forming the final segment of its resource name.`)
	cmd.Flags().StringVar(&createCdfConfigReq.CdfConfig.Name, "name", createCdfConfigReq.CdfConfig.Name, `Output only.`)
	cmd.Flags().StringVar(&createCdfConfigReq.CdfConfig.ServicePrincipal, "service-principal", createCdfConfigReq.CdfConfig.ServicePrincipal, `The service principal (application id) whose identity authorizes this change data feed's ongoing writes to Unity Catalog.`)

	cmd.Use = "create-cdf-config PARENT CATALOG SCHEMA POSTGRES_SCHEMA"
	cmd.Short = `*Beta* Create a change data feed configuration.`
	cmd.Long = `This command is in Beta and may change without notice.

Create a change data feed configuration.

  Create a CDF configuration that materializes the change data feed for all
  tables in a Postgres schema as open-format Delta tables in Unity Catalog. Once
  created, each table's change history is continuously written to its
  corresponding Lakehouse table. The creating identity, or the run-as service
  principal, needs USE CATALOG on the catalog and USE SCHEMA and CREATE TABLE on
  the schema. The returned operation is already done: it means the configuration
  was saved, not that the initial snapshot has finished. Track each table's
  progress with its CdfStatus.

  This is a long-running operation. By default, the command waits for the
  operation to complete. Use --no-wait to return immediately with the raw
  operation details. The operation's 'name' field can then be used to poll for
  completion using the get-operation command.

  Arguments:
    PARENT: The parent database under which to create the CdfConfig. Format:
      projects/{project}/branches/{branch}/databases/{database}
    CATALOG: The Unity Catalog catalog that replicated tables are written into. Set at
      creation; the CdfConfig is immutable.
    SCHEMA: The Unity Catalog schema that replicated tables are written into. Set at
      creation; the CdfConfig is immutable.
    POSTGRES_SCHEMA: The Postgres schema this CdfConfig replicates from. Unique within the
      parent database. Set at creation; the CdfConfig is immutable.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(1)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, provide only PARENT as positional arguments. Provide 'catalog', 'schema', 'postgres_schema' in your JSON input")
			}
			return nil
		}
		check := root.ExactArgs(4)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		if cmd.Flags().Changed("json") {
			diags := createCdfConfigJson.Unmarshal(&createCdfConfigReq.CdfConfig)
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
		createCdfConfigReq.Parent = args[0]
		if !cmd.Flags().Changed("json") {
			createCdfConfigReq.CdfConfig.Catalog = args[1]
		}
		if !cmd.Flags().Changed("json") {
			createCdfConfigReq.CdfConfig.Schema = args[2]
		}
		if !cmd.Flags().Changed("json") {
			createCdfConfigReq.CdfConfig.PostgresSchema = args[3]
		}

		// Determine which mode to execute based on flags.
		switch {
		case createCdfConfigSkipWait:
			wait, err := w.Postgres.CreateCdfConfig(ctx, createCdfConfigReq)
			if err != nil {
				return err
			}

			// Return operation immediately without waiting.
			operation, err := w.Postgres.GetOperation(ctx, postgres.GetOperationRequest{
				Name: wait.Name(),
			})
			if err != nil {
				return err
			}
			return cmdio.Render(ctx, operation)

		default:
			wait, err := w.Postgres.CreateCdfConfig(ctx, createCdfConfigReq)
			if err != nil {
				return err
			}

			// Show spinner while waiting for completion.
			sp := cmdio.NewSpinner(ctx)
			sp.Update("Waiting for create-cdf-config to complete...")

			// Wait for completion.
			opts := api.WithTimeout(createCdfConfigTimeout)
			response, err := wait.Wait(ctx, opts)
			if err != nil {
				return err
			}
			sp.Close()
			return cmdio.Render(ctx, response)
		}
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createCdfConfigOverrides {
		fn(cmd, &createCdfConfigReq)
	}

	return cmd
}

func newCreateCdfConfigModular() *cobra.Command {
	cmd := &cobra.Command{}

	var createCdfConfigReq postgresv1.CreateCdfConfigRequest
	createCdfConfigReq.CdfConfig = &postgresv1.CdfConfig{}
	var createCdfConfigJson flags.JsonFlag

	var createCdfConfigSkipWait bool
	var createCdfConfigTimeout time.Duration

	cmd.Flags().BoolVar(&createCdfConfigSkipWait, "no-wait", createCdfConfigSkipWait, `do not wait to reach DONE state`)
	cmd.Flags().DurationVar(&createCdfConfigTimeout, "timeout", 0, `maximum amount of time to reach DONE state`)

	cmd.Flags().Var(&createCdfConfigJson, "json", `either inline JSON string or @path/to/file.json with request body`)
	flags.PtrVar(cmd.Flags(), &createCdfConfigReq.CdfConfigId, "cdf-config-id", `The user-specified id for the CdfConfig, forming the final segment of its resource name.`)
	flags.PtrVar(cmd.Flags(), &createCdfConfigReq.CdfConfig.Name, "name", `Output only.`)
	flags.PtrVar(cmd.Flags(), &createCdfConfigReq.CdfConfig.ServicePrincipal, "service-principal", `The service principal (application id) whose identity authorizes this change data feed's ongoing writes to Unity Catalog.`)

	cmd.Use = "create-cdf-config PARENT CATALOG SCHEMA POSTGRES_SCHEMA"
	cmd.Short = `*Beta* Create a change data feed configuration.`
	cmd.Long = `This command is in Beta and may change without notice.

Create a change data feed configuration.

  Create a CDF configuration that materializes the change data feed for all
  tables in a Postgres schema as open-format Delta tables in Unity Catalog. Once
  created, each table's change history is continuously written to its
  corresponding Lakehouse table. The creating identity, or the run-as service
  principal, needs USE CATALOG on the catalog and USE SCHEMA and CREATE TABLE on
  the schema. The returned operation is already done: it means the configuration
  was saved, not that the initial snapshot has finished. Track each table's
  progress with its CdfStatus.

  This is a long-running operation. By default, the command waits for the
  operation to complete. Use --no-wait to return immediately with the raw
  operation details. The operation's 'name' field can then be used to poll for
  completion using the get-operation command.

  Arguments:
    PARENT: The parent database under which to create the CdfConfig. Format:
      projects/{project}/branches/{branch}/databases/{database}
    CATALOG: The Unity Catalog catalog that replicated tables are written into. Set at
      creation; the CdfConfig is immutable.
    SCHEMA: The Unity Catalog schema that replicated tables are written into. Set at
      creation; the CdfConfig is immutable.
    POSTGRES_SCHEMA: The Postgres schema this CdfConfig replicates from. Unique within the
      parent database. Set at creation; the CdfConfig is immutable.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(1)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, provide only PARENT as positional arguments. Provide 'catalog', 'schema', 'postgres_schema' in your JSON input")
			}
			return nil
		}
		check := root.ExactArgs(4)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, postgresv1.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&createCdfConfigJson, createCdfConfigReq.CdfConfig, &climodMapping, "postgres/v1.CdfConfig")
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
		createCdfConfigReq.Parent = &args[0]
		if !cmd.Flags().Changed("json") {
			createCdfConfigReq.CdfConfig.Catalog = &args[1]
		}
		if !cmd.Flags().Changed("json") {
			createCdfConfigReq.CdfConfig.Schema = &args[2]
		}
		if !cmd.Flags().Changed("json") {
			createCdfConfigReq.CdfConfig.PostgresSchema = &args[3]
		}

		// The classic SDK sends a required field that nothing sets as its zero value.
		if createCdfConfigReq.CdfConfig.Catalog == nil {
			createCdfConfigReq.CdfConfig.Catalog = new(string)
		}
		if createCdfConfigReq.CdfConfig.PostgresSchema == nil {
			createCdfConfigReq.CdfConfig.PostgresSchema = new(string)
		}
		if createCdfConfigReq.CdfConfig.Schema == nil {
			createCdfConfigReq.CdfConfig.Schema = new(string)
		}

		wait, err := c.CreateCdfConfig(ctx, createCdfConfigReq)
		if err != nil {
			return err
		}
		if createCdfConfigSkipWait {
			operation, err := c.GetOperation(ctx, postgresv1.GetOperationRequest{
				Name: wait.Name(),
			})
			if err != nil {
				return err
			}
			return sdkgo.RenderOperation(ctx, operation)
		}
		response, err := sdkgo.WaitOperation(ctx, "create-cdf-config", createCdfConfigTimeout, wait.Wait)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createCdfConfigModularOverrides {
		fn(cmd, &createCdfConfigReq)
	}

	return cmd
}

// start create-data-api command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createDataApiOverrides []func(
	*cobra.Command,
	*postgres.CreateDataApiRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createDataApiModularOverrides []func(
	*cobra.Command,
	*postgresv1.CreateDataApiRequest,
)

func newCreateDataApi(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "postgres", newCreateDataApiLegacy, newCreateDataApiModular)
}

func newCreateDataApiLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var createDataApiReq postgres.CreateDataApiRequest
	createDataApiReq.DataApi = postgres.DataApi{}
	var createDataApiJson flags.JsonFlag

	var createDataApiSkipWait bool
	var createDataApiTimeout time.Duration

	cmd.Flags().BoolVar(&createDataApiSkipWait, "no-wait", createDataApiSkipWait, `do not wait to reach DONE state`)
	cmd.Flags().DurationVar(&createDataApiTimeout, "timeout", 0, `maximum amount of time to reach DONE state`)

	cmd.Flags().Var(&createDataApiJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().StringVar(&createDataApiReq.DataApi.Name, "name", createDataApiReq.DataApi.Name, `Resource name: projects/{project_id}/branches/{branch_id}/databases/{database_id}/data-api.`)
	// TODO: complex arg: spec
	// TODO: complex arg: status

	cmd.Use = "create-data-api PARENT"
	cmd.Short = `Enable Data API for a database.`
	cmd.Long = `Enable Data API for a database.

  This is a long-running operation. By default, the command waits for the
  operation to complete. Use --no-wait to return immediately with the raw
  operation details. The operation's 'name' field can then be used to poll for
  completion using the get-operation command.

  Arguments:
    PARENT: Parent database:
      projects/{project_id}/branches/{branch_id}/databases/{database_id}`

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
			diags := createDataApiJson.Unmarshal(&createDataApiReq.DataApi)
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
		createDataApiReq.Parent = args[0]

		// Determine which mode to execute based on flags.
		switch {
		case createDataApiSkipWait:
			wait, err := w.Postgres.CreateDataApi(ctx, createDataApiReq)
			if err != nil {
				return err
			}

			// Return operation immediately without waiting.
			operation, err := w.Postgres.GetOperation(ctx, postgres.GetOperationRequest{
				Name: wait.Name(),
			})
			if err != nil {
				return err
			}
			return cmdio.Render(ctx, operation)

		default:
			wait, err := w.Postgres.CreateDataApi(ctx, createDataApiReq)
			if err != nil {
				return err
			}

			// Show spinner while waiting for completion.
			sp := cmdio.NewSpinner(ctx)
			sp.Update("Waiting for create-data-api to complete...")

			// Wait for completion.
			opts := api.WithTimeout(createDataApiTimeout)
			response, err := wait.Wait(ctx, opts)
			if err != nil {
				return err
			}
			sp.Close()
			return cmdio.Render(ctx, response)
		}
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createDataApiOverrides {
		fn(cmd, &createDataApiReq)
	}

	return cmd
}

func newCreateDataApiModular() *cobra.Command {
	cmd := &cobra.Command{}

	var createDataApiReq postgresv1.CreateDataApiRequest
	createDataApiReq.DataApi = &postgresv1.DataApi{}
	var createDataApiJson flags.JsonFlag

	var createDataApiSkipWait bool
	var createDataApiTimeout time.Duration

	cmd.Flags().BoolVar(&createDataApiSkipWait, "no-wait", createDataApiSkipWait, `do not wait to reach DONE state`)
	cmd.Flags().DurationVar(&createDataApiTimeout, "timeout", 0, `maximum amount of time to reach DONE state`)

	cmd.Flags().Var(&createDataApiJson, "json", `either inline JSON string or @path/to/file.json with request body`)
	flags.PtrVar(cmd.Flags(), &createDataApiReq.DataApi.Name, "name", `Resource name: projects/{project_id}/branches/{branch_id}/databases/{database_id}/data-api.`)

	cmd.Use = "create-data-api PARENT"
	cmd.Short = `Enable Data API for a database.`
	cmd.Long = `Enable Data API for a database.

  This is a long-running operation. By default, the command waits for the
  operation to complete. Use --no-wait to return immediately with the raw
  operation details. The operation's 'name' field can then be used to poll for
  completion using the get-operation command.

  Arguments:
    PARENT: Parent database:
      projects/{project_id}/branches/{branch_id}/databases/{database_id}`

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
		c, err := sdkgo.NewClient(ctx, w.Config, postgresv1.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&createDataApiJson, createDataApiReq.DataApi, &climodMapping, "postgres/v1.DataApi")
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
		createDataApiReq.Parent = &args[0]

		wait, err := c.CreateDataApi(ctx, createDataApiReq)
		if err != nil {
			return err
		}
		if createDataApiSkipWait {
			operation, err := c.GetOperation(ctx, postgresv1.GetOperationRequest{
				Name: wait.Name(),
			})
			if err != nil {
				return err
			}
			return sdkgo.RenderOperation(ctx, operation)
		}
		response, err := sdkgo.WaitOperation(ctx, "create-data-api", createDataApiTimeout, wait.Wait)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createDataApiModularOverrides {
		fn(cmd, &createDataApiReq)
	}

	return cmd
}

// start create-database command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createDatabaseOverrides []func(
	*cobra.Command,
	*postgres.CreateDatabaseRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createDatabaseModularOverrides []func(
	*cobra.Command,
	*postgresv1.CreateDatabaseRequest,
)

func newCreateDatabase(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "postgres", newCreateDatabaseLegacy, newCreateDatabaseModular)
}

func newCreateDatabaseLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var createDatabaseReq postgres.CreateDatabaseRequest
	createDatabaseReq.Database = postgres.Database{}
	var createDatabaseJson flags.JsonFlag

	var createDatabaseSkipWait bool
	var createDatabaseTimeout time.Duration

	cmd.Flags().BoolVar(&createDatabaseSkipWait, "no-wait", createDatabaseSkipWait, `do not wait to reach DONE state`)
	cmd.Flags().DurationVar(&createDatabaseTimeout, "timeout", 0, `maximum amount of time to reach DONE state`)

	cmd.Flags().Var(&createDatabaseJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().StringVar(&createDatabaseReq.DatabaseId, "database-id", createDatabaseReq.DatabaseId, `The ID used to identify and manage the Database resource through the API.`)
	cmd.Flags().BoolVar(&createDatabaseReq.ReplaceExisting, "replace-existing", createDatabaseReq.ReplaceExisting, `If true, update the database if it already exists instead of returning an error.`)
	cmd.Flags().StringVar(&createDatabaseReq.Database.Name, "name", createDatabaseReq.Database.Name, `The resource name of the database.`)
	// TODO: complex arg: spec
	// TODO: complex arg: status

	cmd.Use = "create-database PARENT"
	cmd.Short = `Create a Database.`
	cmd.Long = `Create a Database.

  Create a Database.

  Creates a database in the specified branch. A branch can have multiple
  databases.

  This is a long-running operation. By default, the command waits for the
  operation to complete. Use --no-wait to return immediately with the raw
  operation details. The operation's 'name' field can then be used to poll for
  completion using the get-operation command.

  Arguments:
    PARENT: The Branch where this Database will be created. Format:
      projects/{project_id}/branches/{branch_id}`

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
			diags := createDatabaseJson.Unmarshal(&createDatabaseReq.Database)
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
		createDatabaseReq.Parent = args[0]

		// Determine which mode to execute based on flags.
		switch {
		case createDatabaseSkipWait:
			wait, err := w.Postgres.CreateDatabase(ctx, createDatabaseReq)
			if err != nil {
				return err
			}

			// Return operation immediately without waiting.
			operation, err := w.Postgres.GetOperation(ctx, postgres.GetOperationRequest{
				Name: wait.Name(),
			})
			if err != nil {
				return err
			}
			return cmdio.Render(ctx, operation)

		default:
			wait, err := w.Postgres.CreateDatabase(ctx, createDatabaseReq)
			if err != nil {
				return err
			}

			// Show spinner while waiting for completion.
			sp := cmdio.NewSpinner(ctx)
			sp.Update("Waiting for create-database to complete...")

			// Wait for completion.
			opts := api.WithTimeout(createDatabaseTimeout)
			response, err := wait.Wait(ctx, opts)
			if err != nil {
				return err
			}
			sp.Close()
			return cmdio.Render(ctx, response)
		}
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createDatabaseOverrides {
		fn(cmd, &createDatabaseReq)
	}

	return cmd
}

func newCreateDatabaseModular() *cobra.Command {
	cmd := &cobra.Command{}

	var createDatabaseReq postgresv1.CreateDatabaseRequest
	createDatabaseReq.Database = &postgresv1.Database{}
	var createDatabaseJson flags.JsonFlag

	var createDatabaseSkipWait bool
	var createDatabaseTimeout time.Duration

	cmd.Flags().BoolVar(&createDatabaseSkipWait, "no-wait", createDatabaseSkipWait, `do not wait to reach DONE state`)
	cmd.Flags().DurationVar(&createDatabaseTimeout, "timeout", 0, `maximum amount of time to reach DONE state`)

	cmd.Flags().Var(&createDatabaseJson, "json", `either inline JSON string or @path/to/file.json with request body`)
	flags.PtrVar(cmd.Flags(), &createDatabaseReq.DatabaseId, "database-id", `The ID used to identify and manage the Database resource through the API.`)
	flags.PtrVar(cmd.Flags(), &createDatabaseReq.ReplaceExisting, "replace-existing", `If true, update the database if it already exists instead of returning an error.`)
	flags.PtrVar(cmd.Flags(), &createDatabaseReq.Database.Name, "name", `The resource name of the database.`)

	cmd.Use = "create-database PARENT"
	cmd.Short = `Create a Database.`
	cmd.Long = `Create a Database.

  Create a Database.

  Creates a database in the specified branch. A branch can have multiple
  databases.

  This is a long-running operation. By default, the command waits for the
  operation to complete. Use --no-wait to return immediately with the raw
  operation details. The operation's 'name' field can then be used to poll for
  completion using the get-operation command.

  Arguments:
    PARENT: The Branch where this Database will be created. Format:
      projects/{project_id}/branches/{branch_id}`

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
		c, err := sdkgo.NewClient(ctx, w.Config, postgresv1.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&createDatabaseJson, createDatabaseReq.Database, &climodMapping, "postgres/v1.Database")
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
		createDatabaseReq.Parent = &args[0]

		wait, err := c.CreateDatabase(ctx, createDatabaseReq)
		if err != nil {
			return err
		}
		if createDatabaseSkipWait {
			operation, err := c.GetOperation(ctx, postgresv1.GetOperationRequest{
				Name: wait.Name(),
			})
			if err != nil {
				return err
			}
			return sdkgo.RenderOperation(ctx, operation)
		}
		response, err := sdkgo.WaitOperation(ctx, "create-database", createDatabaseTimeout, wait.Wait)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createDatabaseModularOverrides {
		fn(cmd, &createDatabaseReq)
	}

	return cmd
}

// start create-endpoint command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createEndpointOverrides []func(
	*cobra.Command,
	*postgres.CreateEndpointRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createEndpointModularOverrides []func(
	*cobra.Command,
	*postgresv1.CreateEndpointRequest,
)

func newCreateEndpoint(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "postgres", newCreateEndpointLegacy, newCreateEndpointModular)
}

func newCreateEndpointLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var createEndpointReq postgres.CreateEndpointRequest
	createEndpointReq.Endpoint = postgres.Endpoint{}
	var createEndpointJson flags.JsonFlag

	var createEndpointSkipWait bool
	var createEndpointTimeout time.Duration

	cmd.Flags().BoolVar(&createEndpointSkipWait, "no-wait", createEndpointSkipWait, `do not wait to reach DONE state`)
	cmd.Flags().DurationVar(&createEndpointTimeout, "timeout", 0, `maximum amount of time to reach DONE state`)

	cmd.Flags().Var(&createEndpointJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().BoolVar(&createEndpointReq.ReplaceExisting, "replace-existing", createEndpointReq.ReplaceExisting, `If true, update the endpoint if it already exists instead of returning an error.`)
	cmd.Flags().StringVar(&createEndpointReq.Endpoint.Name, "name", createEndpointReq.Endpoint.Name, `Output only.`)
	// TODO: complex arg: spec
	// TODO: complex arg: status

	cmd.Use = "create-endpoint PARENT ENDPOINT_ID"
	cmd.Short = `Create an Endpoint.`
	cmd.Long = `Create an Endpoint.

  Creates a compute endpoint in the branch. Each branch gets its read-write
  endpoint when the branch is created, so use this method to add read-only
  endpoints (read replicas) or, with replace_existing, to reconfigure the
  existing read-write endpoint.

  This is a long-running operation. By default, the command waits for the
  operation to complete. Use --no-wait to return immediately with the raw
  operation details. The operation's 'name' field can then be used to poll for
  completion using the get-operation command.

  Arguments:
    PARENT: The Branch where this Endpoint will be created. Format:
      projects/{project_id}/branches/{branch_id}
    ENDPOINT_ID: The ID to use for the endpoint. It becomes the final segment of the
      endpoint's resource name,
      projects/{project_id}/branches/{branch_id}/endpoints/{endpoint_id}. The
      ID must be 3 to 63 characters long, start with a lowercase letter, end
      with a lowercase letter or digit, and contain only lowercase letters,
      digits, and hyphens.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(2)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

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
		createEndpointReq.EndpointId = args[1]

		// Determine which mode to execute based on flags.
		switch {
		case createEndpointSkipWait:
			wait, err := w.Postgres.CreateEndpoint(ctx, createEndpointReq)
			if err != nil {
				return err
			}

			// Return operation immediately without waiting.
			operation, err := w.Postgres.GetOperation(ctx, postgres.GetOperationRequest{
				Name: wait.Name(),
			})
			if err != nil {
				return err
			}
			return cmdio.Render(ctx, operation)

		default:
			wait, err := w.Postgres.CreateEndpoint(ctx, createEndpointReq)
			if err != nil {
				return err
			}

			// Show spinner while waiting for completion.
			sp := cmdio.NewSpinner(ctx)
			sp.Update("Waiting for create-endpoint to complete...")

			// Wait for completion.
			opts := api.WithTimeout(createEndpointTimeout)
			response, err := wait.Wait(ctx, opts)
			if err != nil {
				return err
			}
			sp.Close()
			return cmdio.Render(ctx, response)
		}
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

	var createEndpointReq postgresv1.CreateEndpointRequest
	createEndpointReq.Endpoint = &postgresv1.Endpoint{}
	var createEndpointJson flags.JsonFlag

	var createEndpointSkipWait bool
	var createEndpointTimeout time.Duration

	cmd.Flags().BoolVar(&createEndpointSkipWait, "no-wait", createEndpointSkipWait, `do not wait to reach DONE state`)
	cmd.Flags().DurationVar(&createEndpointTimeout, "timeout", 0, `maximum amount of time to reach DONE state`)

	cmd.Flags().Var(&createEndpointJson, "json", `either inline JSON string or @path/to/file.json with request body`)
	flags.PtrVar(cmd.Flags(), &createEndpointReq.ReplaceExisting, "replace-existing", `If true, update the endpoint if it already exists instead of returning an error.`)
	flags.PtrVar(cmd.Flags(), &createEndpointReq.Endpoint.Name, "name", `Output only.`)

	cmd.Use = "create-endpoint PARENT ENDPOINT_ID"
	cmd.Short = `Create an Endpoint.`
	cmd.Long = `Create an Endpoint.

  Creates a compute endpoint in the branch. Each branch gets its read-write
  endpoint when the branch is created, so use this method to add read-only
  endpoints (read replicas) or, with replace_existing, to reconfigure the
  existing read-write endpoint.

  This is a long-running operation. By default, the command waits for the
  operation to complete. Use --no-wait to return immediately with the raw
  operation details. The operation's 'name' field can then be used to poll for
  completion using the get-operation command.

  Arguments:
    PARENT: The Branch where this Endpoint will be created. Format:
      projects/{project_id}/branches/{branch_id}
    ENDPOINT_ID: The ID to use for the endpoint. It becomes the final segment of the
      endpoint's resource name,
      projects/{project_id}/branches/{branch_id}/endpoints/{endpoint_id}. The
      ID must be 3 to 63 characters long, start with a lowercase letter, end
      with a lowercase letter or digit, and contain only lowercase letters,
      digits, and hyphens.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(2)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, postgresv1.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&createEndpointJson, createEndpointReq.Endpoint, &climodMapping, "postgres/v1.Endpoint")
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
		createEndpointReq.EndpointId = &args[1]

		wait, err := c.CreateEndpoint(ctx, createEndpointReq)
		if err != nil {
			return err
		}
		if createEndpointSkipWait {
			operation, err := c.GetOperation(ctx, postgresv1.GetOperationRequest{
				Name: wait.Name(),
			})
			if err != nil {
				return err
			}
			return sdkgo.RenderOperation(ctx, operation)
		}
		response, err := sdkgo.WaitOperation(ctx, "create-endpoint", createEndpointTimeout, wait.Wait)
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

// start create-migration command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createMigrationOverrides []func(
	*cobra.Command,
	*postgres.CreateMigrationRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createMigrationModularOverrides []func(
	*cobra.Command,
	*postgresv1.CreateMigrationRequest,
)

func newCreateMigration(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "postgres", newCreateMigrationLegacy, newCreateMigrationModular)
}

func newCreateMigrationLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var createMigrationReq postgres.CreateMigrationRequest
	createMigrationReq.Migration = postgres.Migration{}
	var createMigrationJson flags.JsonFlag

	var createMigrationSkipWait bool
	var createMigrationTimeout time.Duration

	cmd.Flags().BoolVar(&createMigrationSkipWait, "no-wait", createMigrationSkipWait, `do not wait to reach DONE state`)
	cmd.Flags().DurationVar(&createMigrationTimeout, "timeout", 0, `maximum amount of time to reach DONE state`)

	cmd.Flags().Var(&createMigrationJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	// TODO: complex arg: error
	cmd.Flags().StringVar(&createMigrationReq.Migration.Name, "name", createMigrationReq.Migration.Name, `The migration resource name, in the format migrations/{migration}.`)
	cmd.Flags().StringVar(&createMigrationReq.Migration.TargetBranch, "target-branch", createMigrationReq.Migration.TargetBranch, `The Lakebase branch receiving the migrated databases, in the format projects/{project_id}/branches/{branch_id}.`)

	cmd.Use = "create-migration MIGRATION_ID SOURCE_CONNECTION DATABASE_MAPPINGS MIGRATION_TYPE"
	cmd.Short = `*Beta* Create a migration.`
	cmd.Long = `This command is in Beta and may change without notice.

Create a migration.

  Creates a migration.

  This is a long-running operation. By default, the command waits for the
  operation to complete. Use --no-wait to return immediately with the raw
  operation details. The operation's 'name' field can then be used to poll for
  completion using the get-operation command.

  Arguments:
    MIGRATION_ID: Required. The ID to use for the migration. It becomes the final component
      of the resource name (migrations/{migration_id}). It must be 1-63
      characters long, start with a lowercase letter, and contain only lowercase
      letters, numbers, and hyphens.
    SOURCE_CONNECTION: Required. The name of the Unity Catalog connection (a UC securable name,
      such as my_postgres_connection) used to connect to the source PostgreSQL
      server.
    DATABASE_MAPPINGS: Required. Mappings from source databases to target databases.
    MIGRATION_TYPE: Required. Immutable. The intended migration mode, selected when the
      migration is created.
      Supported values: [MIGRATION_TYPE_ONE_TIME_COPY]`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(1)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, provide only MIGRATION_ID as positional arguments. Provide 'source_connection', 'database_mappings', 'migration_type' in your JSON input")
			}
			return nil
		}
		check := root.ExactArgs(4)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		if cmd.Flags().Changed("json") {
			diags := createMigrationJson.Unmarshal(&createMigrationReq.Migration)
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
		createMigrationReq.MigrationId = args[0]
		if !cmd.Flags().Changed("json") {
			createMigrationReq.Migration.SourceConnection = args[1]
		}
		if !cmd.Flags().Changed("json") {
			_, err = fmt.Sscan(args[2], &createMigrationReq.Migration.DatabaseMappings)
			if err != nil {
				return fmt.Errorf("invalid DATABASE_MAPPINGS: %s", args[2])
			}

		}
		if !cmd.Flags().Changed("json") {
			_, err = fmt.Sscan(args[3], &createMigrationReq.Migration.MigrationType)
			if err != nil {
				return fmt.Errorf("invalid MIGRATION_TYPE: %s", args[3])
			}

		}

		// Determine which mode to execute based on flags.
		switch {
		case createMigrationSkipWait:
			wait, err := w.Postgres.CreateMigration(ctx, createMigrationReq)
			if err != nil {
				return err
			}

			// Return operation immediately without waiting.
			operation, err := w.Postgres.GetOperation(ctx, postgres.GetOperationRequest{
				Name: wait.Name(),
			})
			if err != nil {
				return err
			}
			return cmdio.Render(ctx, operation)

		default:
			wait, err := w.Postgres.CreateMigration(ctx, createMigrationReq)
			if err != nil {
				return err
			}

			// Show spinner while waiting for completion.
			sp := cmdio.NewSpinner(ctx)
			sp.Update("Waiting for create-migration to complete...")

			// Wait for completion.
			opts := api.WithTimeout(createMigrationTimeout)
			response, err := wait.Wait(ctx, opts)
			if err != nil {
				return err
			}
			sp.Close()
			return cmdio.Render(ctx, response)
		}
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createMigrationOverrides {
		fn(cmd, &createMigrationReq)
	}

	return cmd
}

func newCreateMigrationModular() *cobra.Command {
	cmd := &cobra.Command{}

	var createMigrationReq postgresv1.CreateMigrationRequest
	createMigrationReq.Migration = &postgresv1.Migration{}
	var createMigrationJson flags.JsonFlag

	var createMigrationSkipWait bool
	var createMigrationTimeout time.Duration

	cmd.Flags().BoolVar(&createMigrationSkipWait, "no-wait", createMigrationSkipWait, `do not wait to reach DONE state`)
	cmd.Flags().DurationVar(&createMigrationTimeout, "timeout", 0, `maximum amount of time to reach DONE state`)

	cmd.Flags().Var(&createMigrationJson, "json", `either inline JSON string or @path/to/file.json with request body`)
	flags.PtrVar(cmd.Flags(), &createMigrationReq.Migration.Name, "name", `The migration resource name, in the format migrations/{migration}.`)
	flags.PtrVar(cmd.Flags(), &createMigrationReq.Migration.TargetBranch, "target-branch", `The Lakebase branch receiving the migrated databases, in the format projects/{project_id}/branches/{branch_id}.`)

	cmd.Use = "create-migration MIGRATION_ID SOURCE_CONNECTION DATABASE_MAPPINGS MIGRATION_TYPE"
	cmd.Short = `*Beta* Create a migration.`
	cmd.Long = `This command is in Beta and may change without notice.

Create a migration.

  Creates a migration.

  This is a long-running operation. By default, the command waits for the
  operation to complete. Use --no-wait to return immediately with the raw
  operation details. The operation's 'name' field can then be used to poll for
  completion using the get-operation command.

  Arguments:
    MIGRATION_ID: Required. The ID to use for the migration. It becomes the final component
      of the resource name (migrations/{migration_id}). It must be 1-63
      characters long, start with a lowercase letter, and contain only lowercase
      letters, numbers, and hyphens.
    SOURCE_CONNECTION: Required. The name of the Unity Catalog connection (a UC securable name,
      such as my_postgres_connection) used to connect to the source PostgreSQL
      server.
    DATABASE_MAPPINGS: Required. Mappings from source databases to target databases.
    MIGRATION_TYPE: Required. Immutable. The intended migration mode, selected when the
      migration is created.
      Supported values: [MIGRATION_TYPE_ONE_TIME_COPY]`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(1)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, provide only MIGRATION_ID as positional arguments. Provide 'source_connection', 'database_mappings', 'migration_type' in your JSON input")
			}
			return nil
		}
		check := root.ExactArgs(4)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, postgresv1.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&createMigrationJson, createMigrationReq.Migration, &climodMapping, "postgres/v1.Migration")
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
		createMigrationReq.MigrationId = &args[0]
		if !cmd.Flags().Changed("json") {
			createMigrationReq.Migration.SourceConnection = &args[1]
		}
		if !cmd.Flags().Changed("json") {
			// The legacy command's fmt.Sscan fails on a message or a list.
			return fmt.Errorf("invalid DATABASE_MAPPINGS: %s", args[2])
		}
		if !cmd.Flags().Changed("json") {
			_, err = fmt.Sscan(args[3], &createMigrationReq.Migration.MigrationType)
			if err != nil {
				return fmt.Errorf("invalid MIGRATION_TYPE: %s", args[3])
			}
		}

		// The classic SDK sends a required field that nothing sets as its zero value.
		if createMigrationReq.Migration.SourceConnection == nil {
			createMigrationReq.Migration.SourceConnection = new(string)
		}

		wait, err := c.CreateMigration(ctx, createMigrationReq)
		if err != nil {
			return err
		}
		if createMigrationSkipWait {
			operation, err := c.GetOperation(ctx, postgresv1.GetOperationRequest{
				Name: wait.Name(),
			})
			if err != nil {
				return err
			}
			return sdkgo.RenderOperation(ctx, operation)
		}
		response, err := sdkgo.WaitOperation(ctx, "create-migration", createMigrationTimeout, wait.Wait)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createMigrationModularOverrides {
		fn(cmd, &createMigrationReq)
	}

	return cmd
}

// start create-project command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createProjectOverrides []func(
	*cobra.Command,
	*postgres.CreateProjectRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createProjectModularOverrides []func(
	*cobra.Command,
	*postgresv1.CreateProjectRequest,
)

func newCreateProject(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "postgres", newCreateProjectLegacy, newCreateProjectModular)
}

func newCreateProjectLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var createProjectReq postgres.CreateProjectRequest
	createProjectReq.Project = postgres.Project{}
	var createProjectJson flags.JsonFlag

	var createProjectSkipWait bool
	var createProjectTimeout time.Duration

	cmd.Flags().BoolVar(&createProjectSkipWait, "no-wait", createProjectSkipWait, `do not wait to reach DONE state`)
	cmd.Flags().DurationVar(&createProjectTimeout, "timeout", 0, `maximum amount of time to reach DONE state`)

	cmd.Flags().Var(&createProjectJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	// TODO: complex arg: initial_branch_spec
	// TODO: complex arg: initial_endpoint_spec
	cmd.Flags().StringVar(&createProjectReq.Project.Name, "name", createProjectReq.Project.Name, `Output only.`)
	// TODO: complex arg: spec
	// TODO: complex arg: status

	cmd.Use = "create-project PROJECT_ID"
	cmd.Short = `Create a Project.`
	cmd.Long = `Create a Project.

  Creates a new Lakebase Autoscaling Postgres database project, which contains
  branches and compute endpoints. The new project starts with a single branch, a
  read-write compute endpoint on that branch, a Postgres database named
  databricks_postgres, and a Postgres role for the calling identity.

  This is a long-running operation. By default, the command waits for the
  operation to complete. Use --no-wait to return immediately with the raw
  operation details. The operation's 'name' field can then be used to poll for
  completion using the get-operation command.

  Arguments:
    PROJECT_ID: The ID to use for the project. It becomes the final segment of the
      project's resource name, projects/{project_id}. The ID must be 3 to 63
      characters long, start with a lowercase letter, end with a lowercase
      letter or digit, and contain only lowercase letters, digits, and hyphens.
      The ID of a soft-deleted project stays reserved until that project is
      permanently deleted.`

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
			diags := createProjectJson.Unmarshal(&createProjectReq.Project)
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
		createProjectReq.ProjectId = args[0]

		// Determine which mode to execute based on flags.
		switch {
		case createProjectSkipWait:
			wait, err := w.Postgres.CreateProject(ctx, createProjectReq)
			if err != nil {
				return err
			}

			// Return operation immediately without waiting.
			operation, err := w.Postgres.GetOperation(ctx, postgres.GetOperationRequest{
				Name: wait.Name(),
			})
			if err != nil {
				return err
			}
			return cmdio.Render(ctx, operation)

		default:
			wait, err := w.Postgres.CreateProject(ctx, createProjectReq)
			if err != nil {
				return err
			}

			// Show spinner while waiting for completion.
			sp := cmdio.NewSpinner(ctx)
			sp.Update("Waiting for create-project to complete...")

			// Wait for completion.
			opts := api.WithTimeout(createProjectTimeout)
			response, err := wait.Wait(ctx, opts)
			if err != nil {
				return err
			}
			sp.Close()
			return cmdio.Render(ctx, response)
		}
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createProjectOverrides {
		fn(cmd, &createProjectReq)
	}

	return cmd
}

func newCreateProjectModular() *cobra.Command {
	cmd := &cobra.Command{}

	var createProjectReq postgresv1.CreateProjectRequest
	createProjectReq.Project = &postgresv1.Project{}
	var createProjectJson flags.JsonFlag

	var createProjectSkipWait bool
	var createProjectTimeout time.Duration

	cmd.Flags().BoolVar(&createProjectSkipWait, "no-wait", createProjectSkipWait, `do not wait to reach DONE state`)
	cmd.Flags().DurationVar(&createProjectTimeout, "timeout", 0, `maximum amount of time to reach DONE state`)

	cmd.Flags().Var(&createProjectJson, "json", `either inline JSON string or @path/to/file.json with request body`)
	flags.PtrVar(cmd.Flags(), &createProjectReq.Project.Name, "name", `Output only.`)

	cmd.Use = "create-project PROJECT_ID"
	cmd.Short = `Create a Project.`
	cmd.Long = `Create a Project.

  Creates a new Lakebase Autoscaling Postgres database project, which contains
  branches and compute endpoints. The new project starts with a single branch, a
  read-write compute endpoint on that branch, a Postgres database named
  databricks_postgres, and a Postgres role for the calling identity.

  This is a long-running operation. By default, the command waits for the
  operation to complete. Use --no-wait to return immediately with the raw
  operation details. The operation's 'name' field can then be used to poll for
  completion using the get-operation command.

  Arguments:
    PROJECT_ID: The ID to use for the project. It becomes the final segment of the
      project's resource name, projects/{project_id}. The ID must be 3 to 63
      characters long, start with a lowercase letter, end with a lowercase
      letter or digit, and contain only lowercase letters, digits, and hyphens.
      The ID of a soft-deleted project stays reserved until that project is
      permanently deleted.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, postgresv1.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&createProjectJson, createProjectReq.Project, &climodMapping, "postgres/v1.Project")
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
		createProjectReq.ProjectId = &args[0]

		wait, err := c.CreateProject(ctx, createProjectReq)
		if err != nil {
			return err
		}
		if createProjectSkipWait {
			operation, err := c.GetOperation(ctx, postgresv1.GetOperationRequest{
				Name: wait.Name(),
			})
			if err != nil {
				return err
			}
			return sdkgo.RenderOperation(ctx, operation)
		}
		response, err := sdkgo.WaitOperation(ctx, "create-project", createProjectTimeout, wait.Wait)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createProjectModularOverrides {
		fn(cmd, &createProjectReq)
	}

	return cmd
}

// start create-role command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createRoleOverrides []func(
	*cobra.Command,
	*postgres.CreateRoleRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createRoleModularOverrides []func(
	*cobra.Command,
	*postgresv1.CreateRoleRequest,
)

func newCreateRole() *cobra.Command {
	cmd := &cobra.Command{}

	var createRoleReq postgres.CreateRoleRequest
	createRoleReq.Role = postgres.Role{}
	var createRoleJson flags.JsonFlag

	var createRoleSkipWait bool
	var createRoleTimeout time.Duration

	cmd.Flags().BoolVar(&createRoleSkipWait, "no-wait", createRoleSkipWait, `do not wait to reach DONE state`)
	cmd.Flags().DurationVar(&createRoleTimeout, "timeout", 0, `maximum amount of time to reach DONE state`)

	cmd.Flags().Var(&createRoleJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().BoolVar(&createRoleReq.ReplaceExisting, "replace-existing", createRoleReq.ReplaceExisting, `If true, update the role if it already exists instead of returning an error.`)
	cmd.Flags().StringVar(&createRoleReq.RoleId, "role-id", createRoleReq.RoleId, `The ID used to identify and manage the Role resource through the API.`)
	cmd.Flags().StringVar(&createRoleReq.Role.Name, "name", createRoleReq.Role.Name, `Output only.`)
	// TODO: complex arg: spec
	// TODO: complex arg: status

	cmd.Use = "create-role PARENT"
	cmd.Short = `Create a Postgres Role for a Branch.`
	cmd.Long = `Create a Postgres Role for a Branch.

  Creates a new Postgres role in the branch.

  This is a long-running operation. By default, the command waits for the
  operation to complete. Use --no-wait to return immediately with the raw
  operation details. The operation's 'name' field can then be used to poll for
  completion using the get-operation command.

  Arguments:
    PARENT: The Branch where this Role is created. Format:
      projects/{project_id}/branches/{branch_id}`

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
			diags := createRoleJson.Unmarshal(&createRoleReq.Role)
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
		createRoleReq.Parent = args[0]

		// Determine which mode to execute based on flags.
		switch {
		case createRoleSkipWait:
			wait, err := w.Postgres.CreateRole(ctx, createRoleReq)
			if err != nil {
				return err
			}

			// Return operation immediately without waiting.
			operation, err := w.Postgres.GetOperation(ctx, postgres.GetOperationRequest{
				Name: wait.Name(),
			})
			if err != nil {
				return err
			}
			return cmdio.Render(ctx, operation)

		default:
			wait, err := w.Postgres.CreateRole(ctx, createRoleReq)
			if err != nil {
				return err
			}

			// Show spinner while waiting for completion.
			sp := cmdio.NewSpinner(ctx)
			sp.Update("Waiting for create-role to complete...")

			// Wait for completion.
			opts := api.WithTimeout(createRoleTimeout)
			response, err := wait.Wait(ctx, opts)
			if err != nil {
				return err
			}
			sp.Close()
			return cmdio.Render(ctx, response)
		}
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createRoleOverrides {
		fn(cmd, &createRoleReq)
	}

	return cmd
}

// start create-snapshot command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createSnapshotOverrides []func(
	*cobra.Command,
	*postgres.CreateSnapshotRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createSnapshotModularOverrides []func(
	*cobra.Command,
	*postgresv1.CreateSnapshotRequest,
)

func newCreateSnapshot(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "postgres", newCreateSnapshotLegacy, newCreateSnapshotModular)
}

func newCreateSnapshotLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var createSnapshotReq postgres.CreateSnapshotRequest
	createSnapshotReq.Snapshot = postgres.Snapshot{}
	var createSnapshotJson flags.JsonFlag

	var createSnapshotSkipWait bool
	var createSnapshotTimeout time.Duration

	cmd.Flags().BoolVar(&createSnapshotSkipWait, "no-wait", createSnapshotSkipWait, `do not wait to reach DONE state`)
	cmd.Flags().DurationVar(&createSnapshotTimeout, "timeout", 0, `maximum amount of time to reach DONE state`)

	cmd.Flags().Var(&createSnapshotJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().StringVar(&createSnapshotReq.Snapshot.Name, "name", createSnapshotReq.Snapshot.Name, `The resource name of the snapshot.`)
	// TODO: complex arg: spec
	// TODO: complex arg: status

	cmd.Use = "create-snapshot PARENT SNAPSHOT_ID"
	cmd.Short = `Create a Snapshot.`
	cmd.Long = `Create a Snapshot.

  Creates a snapshot, an immutable point-in-time copy of a branch's data, within
  the project. Returns a long-running operation. Poll it until done is true; its
  response holds the new snapshot.

  This is a long-running operation. By default, the command waits for the
  operation to complete. Use --no-wait to return immediately with the raw
  operation details. The operation's 'name' field can then be used to poll for
  completion using the get-operation command.

  Arguments:
    PARENT: The project in which to create the snapshot. Format: projects/{project_id}
    SNAPSHOT_ID: Client-chosen ID for the snapshot. It becomes the final segment of the
      snapshot resource name and cannot be changed after creation. The ID must
      be 3 to 63 characters long, start with a lowercase letter, end with a
      lowercase letter or digit, and contain only lowercase letters, digits, and
      hyphens.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(2)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		if cmd.Flags().Changed("json") {
			diags := createSnapshotJson.Unmarshal(&createSnapshotReq.Snapshot)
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
		createSnapshotReq.Parent = args[0]
		createSnapshotReq.SnapshotId = args[1]

		// Determine which mode to execute based on flags.
		switch {
		case createSnapshotSkipWait:
			wait, err := w.Postgres.CreateSnapshot(ctx, createSnapshotReq)
			if err != nil {
				return err
			}

			// Return operation immediately without waiting.
			operation, err := w.Postgres.GetOperation(ctx, postgres.GetOperationRequest{
				Name: wait.Name(),
			})
			if err != nil {
				return err
			}
			return cmdio.Render(ctx, operation)

		default:
			wait, err := w.Postgres.CreateSnapshot(ctx, createSnapshotReq)
			if err != nil {
				return err
			}

			// Show spinner while waiting for completion.
			sp := cmdio.NewSpinner(ctx)
			sp.Update("Waiting for create-snapshot to complete...")

			// Wait for completion.
			opts := api.WithTimeout(createSnapshotTimeout)
			response, err := wait.Wait(ctx, opts)
			if err != nil {
				return err
			}
			sp.Close()
			return cmdio.Render(ctx, response)
		}
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createSnapshotOverrides {
		fn(cmd, &createSnapshotReq)
	}

	return cmd
}

func newCreateSnapshotModular() *cobra.Command {
	cmd := &cobra.Command{}

	var createSnapshotReq postgresv1.CreateSnapshotRequest
	createSnapshotReq.Snapshot = &postgresv1.Snapshot{}
	var createSnapshotJson flags.JsonFlag

	var createSnapshotSkipWait bool
	var createSnapshotTimeout time.Duration

	cmd.Flags().BoolVar(&createSnapshotSkipWait, "no-wait", createSnapshotSkipWait, `do not wait to reach DONE state`)
	cmd.Flags().DurationVar(&createSnapshotTimeout, "timeout", 0, `maximum amount of time to reach DONE state`)

	cmd.Flags().Var(&createSnapshotJson, "json", `either inline JSON string or @path/to/file.json with request body`)
	flags.PtrVar(cmd.Flags(), &createSnapshotReq.Snapshot.Name, "name", `The resource name of the snapshot.`)

	cmd.Use = "create-snapshot PARENT SNAPSHOT_ID"
	cmd.Short = `Create a Snapshot.`
	cmd.Long = `Create a Snapshot.

  Creates a snapshot, an immutable point-in-time copy of a branch's data, within
  the project. Returns a long-running operation. Poll it until done is true; its
  response holds the new snapshot.

  This is a long-running operation. By default, the command waits for the
  operation to complete. Use --no-wait to return immediately with the raw
  operation details. The operation's 'name' field can then be used to poll for
  completion using the get-operation command.

  Arguments:
    PARENT: The project in which to create the snapshot. Format: projects/{project_id}
    SNAPSHOT_ID: Client-chosen ID for the snapshot. It becomes the final segment of the
      snapshot resource name and cannot be changed after creation. The ID must
      be 3 to 63 characters long, start with a lowercase letter, end with a
      lowercase letter or digit, and contain only lowercase letters, digits, and
      hyphens.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(2)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, postgresv1.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&createSnapshotJson, createSnapshotReq.Snapshot, &climodMapping, "postgres/v1.Snapshot")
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
		createSnapshotReq.Parent = &args[0]
		createSnapshotReq.SnapshotId = &args[1]

		wait, err := c.CreateSnapshot(ctx, createSnapshotReq)
		if err != nil {
			return err
		}
		if createSnapshotSkipWait {
			operation, err := c.GetOperation(ctx, postgresv1.GetOperationRequest{
				Name: wait.Name(),
			})
			if err != nil {
				return err
			}
			return sdkgo.RenderOperation(ctx, operation)
		}
		response, err := sdkgo.WaitOperation(ctx, "create-snapshot", createSnapshotTimeout, wait.Wait)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createSnapshotModularOverrides {
		fn(cmd, &createSnapshotReq)
	}

	return cmd
}

// start create-synced-table command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createSyncedTableOverrides []func(
	*cobra.Command,
	*postgres.CreateSyncedTableRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createSyncedTableModularOverrides []func(
	*cobra.Command,
	*postgresv1.CreateSyncedTableRequest,
)

func newCreateSyncedTable(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "postgres", newCreateSyncedTableLegacy, newCreateSyncedTableModular)
}

func newCreateSyncedTableLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var createSyncedTableReq postgres.CreateSyncedTableRequest
	createSyncedTableReq.SyncedTable = postgres.SyncedTable{}
	var createSyncedTableJson flags.JsonFlag

	var createSyncedTableSkipWait bool
	var createSyncedTableTimeout time.Duration

	cmd.Flags().BoolVar(&createSyncedTableSkipWait, "no-wait", createSyncedTableSkipWait, `do not wait to reach DONE state`)
	cmd.Flags().DurationVar(&createSyncedTableTimeout, "timeout", 0, `maximum amount of time to reach DONE state`)

	cmd.Flags().Var(&createSyncedTableJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().StringVar(&createSyncedTableReq.SyncedTable.Name, "name", createSyncedTableReq.SyncedTable.Name, `The full resource name of the synced table, where (catalog, schema, table) are the Unity Catalog names of the synced table.`)
	// TODO: complex arg: spec
	// TODO: complex arg: status

	cmd.Use = "create-synced-table SYNCED_TABLE_ID"
	cmd.Short = `Create a Synced Database Table.`
	cmd.Long = `Create a Synced Database Table.

  Create a Synced Table. Creates the synced table in Unity Catalog and the
  Postgres table on the branch, and starts the pipeline that loads the initial
  data from the source table.

  This is a long-running operation. By default, the command waits for the
  operation to complete. Use --no-wait to return immediately with the raw
  operation details. The operation's 'name' field can then be used to poll for
  completion using the get-operation command.

  Arguments:
    SYNCED_TABLE_ID: The ID to use for the Synced Table. This becomes the final component of
      the SyncedTable's resource name. ID is required and is the synced table
      name, containing (catalog, schema, table) tuple. Elements of the tuple are
      the UC entity names.

      Example: "{catalog}.{schema}.{table}"

      synced_table_id represents both of the following:

      1. An online VIEW virtual table in the Unity Catalog accessible via the
      Lakehouse Federation. 2. Postgres table named "{table}" in schema
      "{schema}" in the connected Postgres database`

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
			diags := createSyncedTableJson.Unmarshal(&createSyncedTableReq.SyncedTable)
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
		createSyncedTableReq.SyncedTableId = args[0]

		// Determine which mode to execute based on flags.
		switch {
		case createSyncedTableSkipWait:
			wait, err := w.Postgres.CreateSyncedTable(ctx, createSyncedTableReq)
			if err != nil {
				return err
			}

			// Return operation immediately without waiting.
			operation, err := w.Postgres.GetOperation(ctx, postgres.GetOperationRequest{
				Name: wait.Name(),
			})
			if err != nil {
				return err
			}
			return cmdio.Render(ctx, operation)

		default:
			wait, err := w.Postgres.CreateSyncedTable(ctx, createSyncedTableReq)
			if err != nil {
				return err
			}

			// Show spinner while waiting for completion.
			sp := cmdio.NewSpinner(ctx)
			sp.Update("Waiting for create-synced-table to complete...")

			// Wait for completion.
			opts := api.WithTimeout(createSyncedTableTimeout)
			response, err := wait.Wait(ctx, opts)
			if err != nil {
				return err
			}
			sp.Close()
			return cmdio.Render(ctx, response)
		}
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createSyncedTableOverrides {
		fn(cmd, &createSyncedTableReq)
	}

	return cmd
}

func newCreateSyncedTableModular() *cobra.Command {
	cmd := &cobra.Command{}

	var createSyncedTableReq postgresv1.CreateSyncedTableRequest
	createSyncedTableReq.SyncedTable = &postgresv1.SyncedTable{}
	var createSyncedTableJson flags.JsonFlag

	var createSyncedTableSkipWait bool
	var createSyncedTableTimeout time.Duration

	cmd.Flags().BoolVar(&createSyncedTableSkipWait, "no-wait", createSyncedTableSkipWait, `do not wait to reach DONE state`)
	cmd.Flags().DurationVar(&createSyncedTableTimeout, "timeout", 0, `maximum amount of time to reach DONE state`)

	cmd.Flags().Var(&createSyncedTableJson, "json", `either inline JSON string or @path/to/file.json with request body`)
	flags.PtrVar(cmd.Flags(), &createSyncedTableReq.SyncedTable.Name, "name", `The full resource name of the synced table, where (catalog, schema, table) are the Unity Catalog names of the synced table.`)

	cmd.Use = "create-synced-table SYNCED_TABLE_ID"
	cmd.Short = `Create a Synced Database Table.`
	cmd.Long = `Create a Synced Database Table.

  Create a Synced Table. Creates the synced table in Unity Catalog and the
  Postgres table on the branch, and starts the pipeline that loads the initial
  data from the source table.

  This is a long-running operation. By default, the command waits for the
  operation to complete. Use --no-wait to return immediately with the raw
  operation details. The operation's 'name' field can then be used to poll for
  completion using the get-operation command.

  Arguments:
    SYNCED_TABLE_ID: The ID to use for the Synced Table. This becomes the final component of
      the SyncedTable's resource name. ID is required and is the synced table
      name, containing (catalog, schema, table) tuple. Elements of the tuple are
      the UC entity names.

      Example: "{catalog}.{schema}.{table}"

      synced_table_id represents both of the following:

      1. An online VIEW virtual table in the Unity Catalog accessible via the
      Lakehouse Federation. 2. Postgres table named "{table}" in schema
      "{schema}" in the connected Postgres database`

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
		c, err := sdkgo.NewClient(ctx, w.Config, postgresv1.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&createSyncedTableJson, createSyncedTableReq.SyncedTable, &climodMapping, "postgres/v1.SyncedTable")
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
		createSyncedTableReq.SyncedTableId = &args[0]

		wait, err := c.CreateSyncedTable(ctx, createSyncedTableReq)
		if err != nil {
			return err
		}
		if createSyncedTableSkipWait {
			operation, err := c.GetOperation(ctx, postgresv1.GetOperationRequest{
				Name: wait.Name(),
			})
			if err != nil {
				return err
			}
			return sdkgo.RenderOperation(ctx, operation)
		}
		response, err := sdkgo.WaitOperation(ctx, "create-synced-table", createSyncedTableTimeout, wait.Wait)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createSyncedTableModularOverrides {
		fn(cmd, &createSyncedTableReq)
	}

	return cmd
}

// start delete-branch command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteBranchOverrides []func(
	*cobra.Command,
	*postgres.DeleteBranchRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteBranchModularOverrides []func(
	*cobra.Command,
	*postgresv1.DeleteBranchRequest,
)

func newDeleteBranch(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "postgres", newDeleteBranchLegacy, newDeleteBranchModular)
}

func newDeleteBranchLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteBranchReq postgres.DeleteBranchRequest

	var deleteBranchSkipWait bool
	var deleteBranchTimeout time.Duration

	cmd.Flags().BoolVar(&deleteBranchSkipWait, "no-wait", deleteBranchSkipWait, `do not wait to reach DONE state`)
	cmd.Flags().DurationVar(&deleteBranchTimeout, "timeout", 0, `maximum amount of time to reach DONE state`)

	cmd.Flags().BoolVar(&deleteBranchReq.Purge, "purge", deleteBranchReq.Purge, `If true, permanently delete the branch; if false, soft delete.`)

	cmd.Use = "delete-branch NAME"
	cmd.Short = `Delete a Branch.`
	cmd.Long = `Delete a Branch.

  Deletes the specified database branch.

  This is a long-running operation. By default, the command waits for the
  operation to complete. Use --no-wait to return immediately with the raw
  operation details. The operation's 'name' field can then be used to poll for
  completion using the get-operation command.

  Arguments:
    NAME: The full resource path of the branch to delete. Format:
      projects/{project_id}/branches/{branch_id}`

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

		deleteBranchReq.Name = args[0]

		// Determine which mode to execute based on flags.
		switch {
		case deleteBranchSkipWait:
			wait, err := w.Postgres.DeleteBranch(ctx, deleteBranchReq)
			if err != nil {
				return err
			}

			// Return operation immediately without waiting.
			operation, err := w.Postgres.GetOperation(ctx, postgres.GetOperationRequest{
				Name: wait.Name(),
			})
			if err != nil {
				return err
			}
			return cmdio.Render(ctx, operation)

		default:
			wait, err := w.Postgres.DeleteBranch(ctx, deleteBranchReq)
			if err != nil {
				return err
			}

			// Show spinner while waiting for completion.
			sp := cmdio.NewSpinner(ctx)
			sp.Update("Waiting for delete-branch to complete...")

			// Wait for completion.
			opts := api.WithTimeout(deleteBranchTimeout)

			err = wait.Wait(ctx, opts)
			if err != nil {
				return err
			}
			sp.Close()
			return nil
		}
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteBranchOverrides {
		fn(cmd, &deleteBranchReq)
	}

	return cmd
}

func newDeleteBranchModular() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteBranchReq postgresv1.DeleteBranchRequest

	var deleteBranchSkipWait bool
	var deleteBranchTimeout time.Duration

	cmd.Flags().BoolVar(&deleteBranchSkipWait, "no-wait", deleteBranchSkipWait, `do not wait to reach DONE state`)
	cmd.Flags().DurationVar(&deleteBranchTimeout, "timeout", 0, `maximum amount of time to reach DONE state`)
	flags.PtrVar(cmd.Flags(), &deleteBranchReq.Purge, "purge", `If true, permanently delete the branch; if false, soft delete.`)

	cmd.Use = "delete-branch NAME"
	cmd.Short = `Delete a Branch.`
	cmd.Long = `Delete a Branch.

  Deletes the specified database branch.

  This is a long-running operation. By default, the command waits for the
  operation to complete. Use --no-wait to return immediately with the raw
  operation details. The operation's 'name' field can then be used to poll for
  completion using the get-operation command.

  Arguments:
    NAME: The full resource path of the branch to delete. Format:
      projects/{project_id}/branches/{branch_id}`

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
		c, err := sdkgo.NewClient(ctx, w.Config, postgresv1.NewClient)
		if err != nil {
			return err
		}
		deleteBranchReq.Name = &args[0]

		wait, err := c.DeleteBranch(ctx, deleteBranchReq)
		if err != nil {
			return err
		}
		if deleteBranchSkipWait {
			operation, err := c.GetOperation(ctx, postgresv1.GetOperationRequest{
				Name: wait.Name(),
			})
			if err != nil {
				return err
			}
			return sdkgo.RenderOperation(ctx, operation)
		}
		return sdkgo.WaitOperationDone(ctx, "delete-branch", deleteBranchTimeout, wait.Wait)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteBranchModularOverrides {
		fn(cmd, &deleteBranchReq)
	}

	return cmd
}

// start delete-catalog command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteCatalogOverrides []func(
	*cobra.Command,
	*postgres.DeleteCatalogRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteCatalogModularOverrides []func(
	*cobra.Command,
	*postgresv1.DeleteCatalogRequest,
)

func newDeleteCatalog(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "postgres", newDeleteCatalogLegacy, newDeleteCatalogModular)
}

func newDeleteCatalogLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteCatalogReq postgres.DeleteCatalogRequest

	var deleteCatalogSkipWait bool
	var deleteCatalogTimeout time.Duration

	cmd.Flags().BoolVar(&deleteCatalogSkipWait, "no-wait", deleteCatalogSkipWait, `do not wait to reach DONE state`)
	cmd.Flags().DurationVar(&deleteCatalogTimeout, "timeout", 0, `maximum amount of time to reach DONE state`)

	cmd.Use = "delete-catalog NAME"
	cmd.Short = `Delete a Database Catalog.`
	cmd.Long = `Delete a Database Catalog.

  Deletes the catalog from Unity Catalog. The Postgres database and its tables
  remain in the branch, and the database can be registered again afterwards.
  Returns a long-running operation. Poll it until done is true.

  This is a long-running operation. By default, the command waits for the
  operation to complete. Use --no-wait to return immediately with the raw
  operation details. The operation's 'name' field can then be used to poll for
  completion using the get-operation command.

  Arguments:
    NAME: The full resource path of the catalog to delete.

      Format: "catalogs/{catalog_id}".`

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

		deleteCatalogReq.Name = args[0]

		// Determine which mode to execute based on flags.
		switch {
		case deleteCatalogSkipWait:
			wait, err := w.Postgres.DeleteCatalog(ctx, deleteCatalogReq)
			if err != nil {
				return err
			}

			// Return operation immediately without waiting.
			operation, err := w.Postgres.GetOperation(ctx, postgres.GetOperationRequest{
				Name: wait.Name(),
			})
			if err != nil {
				return err
			}
			return cmdio.Render(ctx, operation)

		default:
			wait, err := w.Postgres.DeleteCatalog(ctx, deleteCatalogReq)
			if err != nil {
				return err
			}

			// Show spinner while waiting for completion.
			sp := cmdio.NewSpinner(ctx)
			sp.Update("Waiting for delete-catalog to complete...")

			// Wait for completion.
			opts := api.WithTimeout(deleteCatalogTimeout)

			err = wait.Wait(ctx, opts)
			if err != nil {
				return err
			}
			sp.Close()
			return nil
		}
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteCatalogOverrides {
		fn(cmd, &deleteCatalogReq)
	}

	return cmd
}

func newDeleteCatalogModular() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteCatalogReq postgresv1.DeleteCatalogRequest

	var deleteCatalogSkipWait bool
	var deleteCatalogTimeout time.Duration

	cmd.Flags().BoolVar(&deleteCatalogSkipWait, "no-wait", deleteCatalogSkipWait, `do not wait to reach DONE state`)
	cmd.Flags().DurationVar(&deleteCatalogTimeout, "timeout", 0, `maximum amount of time to reach DONE state`)

	cmd.Use = "delete-catalog NAME"
	cmd.Short = `Delete a Database Catalog.`
	cmd.Long = `Delete a Database Catalog.

  Deletes the catalog from Unity Catalog. The Postgres database and its tables
  remain in the branch, and the database can be registered again afterwards.
  Returns a long-running operation. Poll it until done is true.

  This is a long-running operation. By default, the command waits for the
  operation to complete. Use --no-wait to return immediately with the raw
  operation details. The operation's 'name' field can then be used to poll for
  completion using the get-operation command.

  Arguments:
    NAME: The full resource path of the catalog to delete.

      Format: "catalogs/{catalog_id}".`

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
		c, err := sdkgo.NewClient(ctx, w.Config, postgresv1.NewClient)
		if err != nil {
			return err
		}
		deleteCatalogReq.Name = &args[0]

		wait, err := c.DeleteCatalog(ctx, deleteCatalogReq)
		if err != nil {
			return err
		}
		if deleteCatalogSkipWait {
			operation, err := c.GetOperation(ctx, postgresv1.GetOperationRequest{
				Name: wait.Name(),
			})
			if err != nil {
				return err
			}
			return sdkgo.RenderOperation(ctx, operation)
		}
		return sdkgo.WaitOperationDone(ctx, "delete-catalog", deleteCatalogTimeout, wait.Wait)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteCatalogModularOverrides {
		fn(cmd, &deleteCatalogReq)
	}

	return cmd
}

// start delete-cdf-config command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteCdfConfigOverrides []func(
	*cobra.Command,
	*postgres.DeleteCdfConfigRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteCdfConfigModularOverrides []func(
	*cobra.Command,
	*postgresv1.DeleteCdfConfigRequest,
)

func newDeleteCdfConfig(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "postgres", newDeleteCdfConfigLegacy, newDeleteCdfConfigModular)
}

func newDeleteCdfConfigLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteCdfConfigReq postgres.DeleteCdfConfigRequest

	var deleteCdfConfigSkipWait bool
	var deleteCdfConfigTimeout time.Duration

	cmd.Flags().BoolVar(&deleteCdfConfigSkipWait, "no-wait", deleteCdfConfigSkipWait, `do not wait to reach DONE state`)
	cmd.Flags().DurationVar(&deleteCdfConfigTimeout, "timeout", 0, `maximum amount of time to reach DONE state`)

	cmd.Flags().BoolVar(&deleteCdfConfigReq.Force, "force", deleteCdfConfigReq.Force, `When true, also drops the replicated Delta tables in Unity Catalog.`)

	cmd.Use = "delete-cdf-config NAME"
	cmd.Short = `*Beta* Delete a change data feed configuration.`
	cmd.Long = `This command is in Beta and may change without notice.

Delete a change data feed configuration.

  Delete a CDF configuration and stop materializing the change data feed. When
  force=true, also drops the Delta tables in Unity Catalog. When force=false
  (default), the existing tables are preserved at their last state. Returns
  NOT_FOUND if the configuration does not exist. The returned operation is
  already done.

  This is a long-running operation. By default, the command waits for the
  operation to complete. Use --no-wait to return immediately with the raw
  operation details. The operation's 'name' field can then be used to poll for
  completion using the get-operation command.

  Arguments:
    NAME: The resource name of the CdfConfig to delete. Format:
      projects/{project}/branches/{branch}/databases/{database}/cdf-configs/{cdf_config}`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		deleteCdfConfigReq.Name = args[0]

		// Determine which mode to execute based on flags.
		switch {
		case deleteCdfConfigSkipWait:
			wait, err := w.Postgres.DeleteCdfConfig(ctx, deleteCdfConfigReq)
			if err != nil {
				return err
			}

			// Return operation immediately without waiting.
			operation, err := w.Postgres.GetOperation(ctx, postgres.GetOperationRequest{
				Name: wait.Name(),
			})
			if err != nil {
				return err
			}
			return cmdio.Render(ctx, operation)

		default:
			wait, err := w.Postgres.DeleteCdfConfig(ctx, deleteCdfConfigReq)
			if err != nil {
				return err
			}

			// Show spinner while waiting for completion.
			sp := cmdio.NewSpinner(ctx)
			sp.Update("Waiting for delete-cdf-config to complete...")

			// Wait for completion.
			opts := api.WithTimeout(deleteCdfConfigTimeout)

			err = wait.Wait(ctx, opts)
			if err != nil {
				return err
			}
			sp.Close()
			return nil
		}
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteCdfConfigOverrides {
		fn(cmd, &deleteCdfConfigReq)
	}

	return cmd
}

func newDeleteCdfConfigModular() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteCdfConfigReq postgresv1.DeleteCdfConfigRequest

	var deleteCdfConfigSkipWait bool
	var deleteCdfConfigTimeout time.Duration

	cmd.Flags().BoolVar(&deleteCdfConfigSkipWait, "no-wait", deleteCdfConfigSkipWait, `do not wait to reach DONE state`)
	cmd.Flags().DurationVar(&deleteCdfConfigTimeout, "timeout", 0, `maximum amount of time to reach DONE state`)
	flags.PtrVar(cmd.Flags(), &deleteCdfConfigReq.Force, "force", `When true, also drops the replicated Delta tables in Unity Catalog.`)

	cmd.Use = "delete-cdf-config NAME"
	cmd.Short = `*Beta* Delete a change data feed configuration.`
	cmd.Long = `This command is in Beta and may change without notice.

Delete a change data feed configuration.

  Delete a CDF configuration and stop materializing the change data feed. When
  force=true, also drops the Delta tables in Unity Catalog. When force=false
  (default), the existing tables are preserved at their last state. Returns
  NOT_FOUND if the configuration does not exist. The returned operation is
  already done.

  This is a long-running operation. By default, the command waits for the
  operation to complete. Use --no-wait to return immediately with the raw
  operation details. The operation's 'name' field can then be used to poll for
  completion using the get-operation command.

  Arguments:
    NAME: The resource name of the CdfConfig to delete. Format:
      projects/{project}/branches/{branch}/databases/{database}/cdf-configs/{cdf_config}`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, postgresv1.NewClient)
		if err != nil {
			return err
		}
		deleteCdfConfigReq.Name = &args[0]

		wait, err := c.DeleteCdfConfig(ctx, deleteCdfConfigReq)
		if err != nil {
			return err
		}
		if deleteCdfConfigSkipWait {
			operation, err := c.GetOperation(ctx, postgresv1.GetOperationRequest{
				Name: wait.Name(),
			})
			if err != nil {
				return err
			}
			return sdkgo.RenderOperation(ctx, operation)
		}
		return sdkgo.WaitOperationDone(ctx, "delete-cdf-config", deleteCdfConfigTimeout, wait.Wait)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteCdfConfigModularOverrides {
		fn(cmd, &deleteCdfConfigReq)
	}

	return cmd
}

// start delete-data-api command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteDataApiOverrides []func(
	*cobra.Command,
	*postgres.DeleteDataApiRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteDataApiModularOverrides []func(
	*cobra.Command,
	*postgresv1.DeleteDataApiRequest,
)

func newDeleteDataApi(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "postgres", newDeleteDataApiLegacy, newDeleteDataApiModular)
}

func newDeleteDataApiLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteDataApiReq postgres.DeleteDataApiRequest

	var deleteDataApiSkipWait bool
	var deleteDataApiTimeout time.Duration

	cmd.Flags().BoolVar(&deleteDataApiSkipWait, "no-wait", deleteDataApiSkipWait, `do not wait to reach DONE state`)
	cmd.Flags().DurationVar(&deleteDataApiTimeout, "timeout", 0, `maximum amount of time to reach DONE state`)

	cmd.Use = "delete-data-api NAME"
	cmd.Short = `Disable Data API for a database.`
	cmd.Long = `Disable Data API for a database.

  This is a long-running operation. By default, the command waits for the
  operation to complete. Use --no-wait to return immediately with the raw
  operation details. The operation's 'name' field can then be used to poll for
  completion using the get-operation command.

  Arguments:
    NAME: Resource name:
      projects/{project_id}/branches/{branch_id}/databases/{database_id}/data-api`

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

		deleteDataApiReq.Name = args[0]

		// Determine which mode to execute based on flags.
		switch {
		case deleteDataApiSkipWait:
			wait, err := w.Postgres.DeleteDataApi(ctx, deleteDataApiReq)
			if err != nil {
				return err
			}

			// Return operation immediately without waiting.
			operation, err := w.Postgres.GetOperation(ctx, postgres.GetOperationRequest{
				Name: wait.Name(),
			})
			if err != nil {
				return err
			}
			return cmdio.Render(ctx, operation)

		default:
			wait, err := w.Postgres.DeleteDataApi(ctx, deleteDataApiReq)
			if err != nil {
				return err
			}

			// Show spinner while waiting for completion.
			sp := cmdio.NewSpinner(ctx)
			sp.Update("Waiting for delete-data-api to complete...")

			// Wait for completion.
			opts := api.WithTimeout(deleteDataApiTimeout)

			err = wait.Wait(ctx, opts)
			if err != nil {
				return err
			}
			sp.Close()
			return nil
		}
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteDataApiOverrides {
		fn(cmd, &deleteDataApiReq)
	}

	return cmd
}

func newDeleteDataApiModular() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteDataApiReq postgresv1.DeleteDataApiRequest

	var deleteDataApiSkipWait bool
	var deleteDataApiTimeout time.Duration

	cmd.Flags().BoolVar(&deleteDataApiSkipWait, "no-wait", deleteDataApiSkipWait, `do not wait to reach DONE state`)
	cmd.Flags().DurationVar(&deleteDataApiTimeout, "timeout", 0, `maximum amount of time to reach DONE state`)

	cmd.Use = "delete-data-api NAME"
	cmd.Short = `Disable Data API for a database.`
	cmd.Long = `Disable Data API for a database.

  This is a long-running operation. By default, the command waits for the
  operation to complete. Use --no-wait to return immediately with the raw
  operation details. The operation's 'name' field can then be used to poll for
  completion using the get-operation command.

  Arguments:
    NAME: Resource name:
      projects/{project_id}/branches/{branch_id}/databases/{database_id}/data-api`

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
		c, err := sdkgo.NewClient(ctx, w.Config, postgresv1.NewClient)
		if err != nil {
			return err
		}
		deleteDataApiReq.Name = &args[0]

		wait, err := c.DeleteDataApi(ctx, deleteDataApiReq)
		if err != nil {
			return err
		}
		if deleteDataApiSkipWait {
			operation, err := c.GetOperation(ctx, postgresv1.GetOperationRequest{
				Name: wait.Name(),
			})
			if err != nil {
				return err
			}
			return sdkgo.RenderOperation(ctx, operation)
		}
		return sdkgo.WaitOperationDone(ctx, "delete-data-api", deleteDataApiTimeout, wait.Wait)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteDataApiModularOverrides {
		fn(cmd, &deleteDataApiReq)
	}

	return cmd
}

// start delete-database command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteDatabaseOverrides []func(
	*cobra.Command,
	*postgres.DeleteDatabaseRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteDatabaseModularOverrides []func(
	*cobra.Command,
	*postgresv1.DeleteDatabaseRequest,
)

func newDeleteDatabase(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "postgres", newDeleteDatabaseLegacy, newDeleteDatabaseModular)
}

func newDeleteDatabaseLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteDatabaseReq postgres.DeleteDatabaseRequest

	var deleteDatabaseSkipWait bool
	var deleteDatabaseTimeout time.Duration

	cmd.Flags().BoolVar(&deleteDatabaseSkipWait, "no-wait", deleteDatabaseSkipWait, `do not wait to reach DONE state`)
	cmd.Flags().DurationVar(&deleteDatabaseTimeout, "timeout", 0, `maximum amount of time to reach DONE state`)

	cmd.Use = "delete-database NAME"
	cmd.Short = `Delete a Database.`
	cmd.Long = `Delete a Database.

  Deletes the specified Postgres database.

  This is a long-running operation. By default, the command waits for the
  operation to complete. Use --no-wait to return immediately with the raw
  operation details. The operation's 'name' field can then be used to poll for
  completion using the get-operation command.

  Arguments:
    NAME: The resource name of the postgres database. Format:
      projects/{project_id}/branches/{branch_id}/databases/{database_id}`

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

		deleteDatabaseReq.Name = args[0]

		// Determine which mode to execute based on flags.
		switch {
		case deleteDatabaseSkipWait:
			wait, err := w.Postgres.DeleteDatabase(ctx, deleteDatabaseReq)
			if err != nil {
				return err
			}

			// Return operation immediately without waiting.
			operation, err := w.Postgres.GetOperation(ctx, postgres.GetOperationRequest{
				Name: wait.Name(),
			})
			if err != nil {
				return err
			}
			return cmdio.Render(ctx, operation)

		default:
			wait, err := w.Postgres.DeleteDatabase(ctx, deleteDatabaseReq)
			if err != nil {
				return err
			}

			// Show spinner while waiting for completion.
			sp := cmdio.NewSpinner(ctx)
			sp.Update("Waiting for delete-database to complete...")

			// Wait for completion.
			opts := api.WithTimeout(deleteDatabaseTimeout)

			err = wait.Wait(ctx, opts)
			if err != nil {
				return err
			}
			sp.Close()
			return nil
		}
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteDatabaseOverrides {
		fn(cmd, &deleteDatabaseReq)
	}

	return cmd
}

func newDeleteDatabaseModular() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteDatabaseReq postgresv1.DeleteDatabaseRequest

	var deleteDatabaseSkipWait bool
	var deleteDatabaseTimeout time.Duration

	cmd.Flags().BoolVar(&deleteDatabaseSkipWait, "no-wait", deleteDatabaseSkipWait, `do not wait to reach DONE state`)
	cmd.Flags().DurationVar(&deleteDatabaseTimeout, "timeout", 0, `maximum amount of time to reach DONE state`)

	cmd.Use = "delete-database NAME"
	cmd.Short = `Delete a Database.`
	cmd.Long = `Delete a Database.

  Deletes the specified Postgres database.

  This is a long-running operation. By default, the command waits for the
  operation to complete. Use --no-wait to return immediately with the raw
  operation details. The operation's 'name' field can then be used to poll for
  completion using the get-operation command.

  Arguments:
    NAME: The resource name of the postgres database. Format:
      projects/{project_id}/branches/{branch_id}/databases/{database_id}`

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
		c, err := sdkgo.NewClient(ctx, w.Config, postgresv1.NewClient)
		if err != nil {
			return err
		}
		deleteDatabaseReq.Name = &args[0]

		wait, err := c.DeleteDatabase(ctx, deleteDatabaseReq)
		if err != nil {
			return err
		}
		if deleteDatabaseSkipWait {
			operation, err := c.GetOperation(ctx, postgresv1.GetOperationRequest{
				Name: wait.Name(),
			})
			if err != nil {
				return err
			}
			return sdkgo.RenderOperation(ctx, operation)
		}
		return sdkgo.WaitOperationDone(ctx, "delete-database", deleteDatabaseTimeout, wait.Wait)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteDatabaseModularOverrides {
		fn(cmd, &deleteDatabaseReq)
	}

	return cmd
}

// start delete-endpoint command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteEndpointOverrides []func(
	*cobra.Command,
	*postgres.DeleteEndpointRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteEndpointModularOverrides []func(
	*cobra.Command,
	*postgresv1.DeleteEndpointRequest,
)

func newDeleteEndpoint(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "postgres", newDeleteEndpointLegacy, newDeleteEndpointModular)
}

func newDeleteEndpointLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteEndpointReq postgres.DeleteEndpointRequest

	var deleteEndpointSkipWait bool
	var deleteEndpointTimeout time.Duration

	cmd.Flags().BoolVar(&deleteEndpointSkipWait, "no-wait", deleteEndpointSkipWait, `do not wait to reach DONE state`)
	cmd.Flags().DurationVar(&deleteEndpointTimeout, "timeout", 0, `maximum amount of time to reach DONE state`)

	cmd.Use = "delete-endpoint NAME"
	cmd.Short = `Delete an Endpoint.`
	cmd.Long = `Delete an Endpoint.

  Deletes the specified compute endpoint. Deletion is permanent. Only read-only
  endpoints can be deleted this way, because a branch's read-write endpoint is
  deleted together with the branch. To stop the compute costs of a read-write
  endpoint without deleting the branch, set spec.disabled to true.

  This is a long-running operation. By default, the command waits for the
  operation to complete. Use --no-wait to return immediately with the raw
  operation details. The operation's 'name' field can then be used to poll for
  completion using the get-operation command.

  Arguments:
    NAME: The full resource path of the endpoint to delete. Format:
      projects/{project_id}/branches/{branch_id}/endpoints/{endpoint_id}`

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

		deleteEndpointReq.Name = args[0]

		// Determine which mode to execute based on flags.
		switch {
		case deleteEndpointSkipWait:
			wait, err := w.Postgres.DeleteEndpoint(ctx, deleteEndpointReq)
			if err != nil {
				return err
			}

			// Return operation immediately without waiting.
			operation, err := w.Postgres.GetOperation(ctx, postgres.GetOperationRequest{
				Name: wait.Name(),
			})
			if err != nil {
				return err
			}
			return cmdio.Render(ctx, operation)

		default:
			wait, err := w.Postgres.DeleteEndpoint(ctx, deleteEndpointReq)
			if err != nil {
				return err
			}

			// Show spinner while waiting for completion.
			sp := cmdio.NewSpinner(ctx)
			sp.Update("Waiting for delete-endpoint to complete...")

			// Wait for completion.
			opts := api.WithTimeout(deleteEndpointTimeout)

			err = wait.Wait(ctx, opts)
			if err != nil {
				return err
			}
			sp.Close()
			return nil
		}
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

	var deleteEndpointReq postgresv1.DeleteEndpointRequest

	var deleteEndpointSkipWait bool
	var deleteEndpointTimeout time.Duration

	cmd.Flags().BoolVar(&deleteEndpointSkipWait, "no-wait", deleteEndpointSkipWait, `do not wait to reach DONE state`)
	cmd.Flags().DurationVar(&deleteEndpointTimeout, "timeout", 0, `maximum amount of time to reach DONE state`)

	cmd.Use = "delete-endpoint NAME"
	cmd.Short = `Delete an Endpoint.`
	cmd.Long = `Delete an Endpoint.

  Deletes the specified compute endpoint. Deletion is permanent. Only read-only
  endpoints can be deleted this way, because a branch's read-write endpoint is
  deleted together with the branch. To stop the compute costs of a read-write
  endpoint without deleting the branch, set spec.disabled to true.

  This is a long-running operation. By default, the command waits for the
  operation to complete. Use --no-wait to return immediately with the raw
  operation details. The operation's 'name' field can then be used to poll for
  completion using the get-operation command.

  Arguments:
    NAME: The full resource path of the endpoint to delete. Format:
      projects/{project_id}/branches/{branch_id}/endpoints/{endpoint_id}`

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
		c, err := sdkgo.NewClient(ctx, w.Config, postgresv1.NewClient)
		if err != nil {
			return err
		}
		deleteEndpointReq.Name = &args[0]

		wait, err := c.DeleteEndpoint(ctx, deleteEndpointReq)
		if err != nil {
			return err
		}
		if deleteEndpointSkipWait {
			operation, err := c.GetOperation(ctx, postgresv1.GetOperationRequest{
				Name: wait.Name(),
			})
			if err != nil {
				return err
			}
			return sdkgo.RenderOperation(ctx, operation)
		}
		return sdkgo.WaitOperationDone(ctx, "delete-endpoint", deleteEndpointTimeout, wait.Wait)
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

// start delete-migration command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteMigrationOverrides []func(
	*cobra.Command,
	*postgres.DeleteMigrationRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteMigrationModularOverrides []func(
	*cobra.Command,
	*postgresv1.DeleteMigrationRequest,
)

func newDeleteMigration(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "postgres", newDeleteMigrationLegacy, newDeleteMigrationModular)
}

func newDeleteMigrationLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteMigrationReq postgres.DeleteMigrationRequest

	var deleteMigrationSkipWait bool
	var deleteMigrationTimeout time.Duration

	cmd.Flags().BoolVar(&deleteMigrationSkipWait, "no-wait", deleteMigrationSkipWait, `do not wait to reach DONE state`)
	cmd.Flags().DurationVar(&deleteMigrationTimeout, "timeout", 0, `maximum amount of time to reach DONE state`)

	cmd.Use = "delete-migration NAME"
	cmd.Short = `*Beta* Delete a migration.`
	cmd.Long = `This command is in Beta and may change without notice.

Delete a migration.

  Soft-deletes a migration.

  This is a long-running operation. By default, the command waits for the
  operation to complete. Use --no-wait to return immediately with the raw
  operation details. The operation's 'name' field can then be used to poll for
  completion using the get-operation command.

  Arguments:
    NAME: Required. The migration resource name, in the format
      migrations/{migration}.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		deleteMigrationReq.Name = args[0]

		// Determine which mode to execute based on flags.
		switch {
		case deleteMigrationSkipWait:
			wait, err := w.Postgres.DeleteMigration(ctx, deleteMigrationReq)
			if err != nil {
				return err
			}

			// Return operation immediately without waiting.
			operation, err := w.Postgres.GetOperation(ctx, postgres.GetOperationRequest{
				Name: wait.Name(),
			})
			if err != nil {
				return err
			}
			return cmdio.Render(ctx, operation)

		default:
			wait, err := w.Postgres.DeleteMigration(ctx, deleteMigrationReq)
			if err != nil {
				return err
			}

			// Show spinner while waiting for completion.
			sp := cmdio.NewSpinner(ctx)
			sp.Update("Waiting for delete-migration to complete...")

			// Wait for completion.
			opts := api.WithTimeout(deleteMigrationTimeout)
			response, err := wait.Wait(ctx, opts)
			if err != nil {
				return err
			}
			sp.Close()
			return cmdio.Render(ctx, response)
		}
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteMigrationOverrides {
		fn(cmd, &deleteMigrationReq)
	}

	return cmd
}

func newDeleteMigrationModular() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteMigrationReq postgresv1.DeleteMigrationRequest

	var deleteMigrationSkipWait bool
	var deleteMigrationTimeout time.Duration

	cmd.Flags().BoolVar(&deleteMigrationSkipWait, "no-wait", deleteMigrationSkipWait, `do not wait to reach DONE state`)
	cmd.Flags().DurationVar(&deleteMigrationTimeout, "timeout", 0, `maximum amount of time to reach DONE state`)

	cmd.Use = "delete-migration NAME"
	cmd.Short = `*Beta* Delete a migration.`
	cmd.Long = `This command is in Beta and may change without notice.

Delete a migration.

  Soft-deletes a migration.

  This is a long-running operation. By default, the command waits for the
  operation to complete. Use --no-wait to return immediately with the raw
  operation details. The operation's 'name' field can then be used to poll for
  completion using the get-operation command.

  Arguments:
    NAME: Required. The migration resource name, in the format
      migrations/{migration}.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, postgresv1.NewClient)
		if err != nil {
			return err
		}
		deleteMigrationReq.Name = &args[0]

		wait, err := c.DeleteMigration(ctx, deleteMigrationReq)
		if err != nil {
			return err
		}
		if deleteMigrationSkipWait {
			operation, err := c.GetOperation(ctx, postgresv1.GetOperationRequest{
				Name: wait.Name(),
			})
			if err != nil {
				return err
			}
			return sdkgo.RenderOperation(ctx, operation)
		}
		response, err := sdkgo.WaitOperation(ctx, "delete-migration", deleteMigrationTimeout, wait.Wait)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteMigrationModularOverrides {
		fn(cmd, &deleteMigrationReq)
	}

	return cmd
}

// start delete-project command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteProjectOverrides []func(
	*cobra.Command,
	*postgres.DeleteProjectRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteProjectModularOverrides []func(
	*cobra.Command,
	*postgresv1.DeleteProjectRequest,
)

func newDeleteProject(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "postgres", newDeleteProjectLegacy, newDeleteProjectModular)
}

func newDeleteProjectLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteProjectReq postgres.DeleteProjectRequest

	var deleteProjectSkipWait bool
	var deleteProjectTimeout time.Duration

	cmd.Flags().BoolVar(&deleteProjectSkipWait, "no-wait", deleteProjectSkipWait, `do not wait to reach DONE state`)
	cmd.Flags().DurationVar(&deleteProjectTimeout, "timeout", 0, `maximum amount of time to reach DONE state`)

	cmd.Flags().BoolVar(&deleteProjectReq.Purge, "purge", deleteProjectReq.Purge, `If true, permanently deletes the project and all of its data immediately.`)

	cmd.Use = "delete-project NAME"
	cmd.Short = `Delete a Project.`
	cmd.Long = `Delete a Project.

  Deletes the specified database project. By default the project is soft-deleted
  and can be restored with Undelete during its retention period; set purge to
  delete it permanently.

  This is a long-running operation. By default, the command waits for the
  operation to complete. Use --no-wait to return immediately with the raw
  operation details. The operation's 'name' field can then be used to poll for
  completion using the get-operation command.

  Arguments:
    NAME: The full resource path of the project to delete. Format:
      projects/{project_id}`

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

		deleteProjectReq.Name = args[0]

		// Determine which mode to execute based on flags.
		switch {
		case deleteProjectSkipWait:
			wait, err := w.Postgres.DeleteProject(ctx, deleteProjectReq)
			if err != nil {
				return err
			}

			// Return operation immediately without waiting.
			operation, err := w.Postgres.GetOperation(ctx, postgres.GetOperationRequest{
				Name: wait.Name(),
			})
			if err != nil {
				return err
			}
			return cmdio.Render(ctx, operation)

		default:
			wait, err := w.Postgres.DeleteProject(ctx, deleteProjectReq)
			if err != nil {
				return err
			}

			// Show spinner while waiting for completion.
			sp := cmdio.NewSpinner(ctx)
			sp.Update("Waiting for delete-project to complete...")

			// Wait for completion.
			opts := api.WithTimeout(deleteProjectTimeout)

			err = wait.Wait(ctx, opts)
			if err != nil {
				return err
			}
			sp.Close()
			return nil
		}
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteProjectOverrides {
		fn(cmd, &deleteProjectReq)
	}

	return cmd
}

func newDeleteProjectModular() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteProjectReq postgresv1.DeleteProjectRequest

	var deleteProjectSkipWait bool
	var deleteProjectTimeout time.Duration

	cmd.Flags().BoolVar(&deleteProjectSkipWait, "no-wait", deleteProjectSkipWait, `do not wait to reach DONE state`)
	cmd.Flags().DurationVar(&deleteProjectTimeout, "timeout", 0, `maximum amount of time to reach DONE state`)
	flags.PtrVar(cmd.Flags(), &deleteProjectReq.Purge, "purge", `If true, permanently deletes the project and all of its data immediately.`)

	cmd.Use = "delete-project NAME"
	cmd.Short = `Delete a Project.`
	cmd.Long = `Delete a Project.

  Deletes the specified database project. By default the project is soft-deleted
  and can be restored with Undelete during its retention period; set purge to
  delete it permanently.

  This is a long-running operation. By default, the command waits for the
  operation to complete. Use --no-wait to return immediately with the raw
  operation details. The operation's 'name' field can then be used to poll for
  completion using the get-operation command.

  Arguments:
    NAME: The full resource path of the project to delete. Format:
      projects/{project_id}`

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
		c, err := sdkgo.NewClient(ctx, w.Config, postgresv1.NewClient)
		if err != nil {
			return err
		}
		deleteProjectReq.Name = &args[0]

		wait, err := c.DeleteProject(ctx, deleteProjectReq)
		if err != nil {
			return err
		}
		if deleteProjectSkipWait {
			operation, err := c.GetOperation(ctx, postgresv1.GetOperationRequest{
				Name: wait.Name(),
			})
			if err != nil {
				return err
			}
			return sdkgo.RenderOperation(ctx, operation)
		}
		return sdkgo.WaitOperationDone(ctx, "delete-project", deleteProjectTimeout, wait.Wait)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteProjectModularOverrides {
		fn(cmd, &deleteProjectReq)
	}

	return cmd
}

// start delete-role command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteRoleOverrides []func(
	*cobra.Command,
	*postgres.DeleteRoleRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteRoleModularOverrides []func(
	*cobra.Command,
	*postgresv1.DeleteRoleRequest,
)

func newDeleteRole(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "postgres", newDeleteRoleLegacy, newDeleteRoleModular)
}

func newDeleteRoleLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteRoleReq postgres.DeleteRoleRequest

	var deleteRoleSkipWait bool
	var deleteRoleTimeout time.Duration

	cmd.Flags().BoolVar(&deleteRoleSkipWait, "no-wait", deleteRoleSkipWait, `do not wait to reach DONE state`)
	cmd.Flags().DurationVar(&deleteRoleTimeout, "timeout", 0, `maximum amount of time to reach DONE state`)

	cmd.Flags().StringVar(&deleteRoleReq.ReassignOwnedTo, "reassign-owned-to", deleteRoleReq.ReassignOwnedTo, `Reassign objects.`)

	cmd.Use = "delete-role NAME"
	cmd.Short = `Delete a Postgres Role from a Branch.`
	cmd.Long = `Delete a Postgres Role from a Branch.

  Deletes the specified Postgres role.

  This is a long-running operation. By default, the command waits for the
  operation to complete. Use --no-wait to return immediately with the raw
  operation details. The operation's 'name' field can then be used to poll for
  completion using the get-operation command.

  Arguments:
    NAME: The full resource path of the role to delete. Format:
      projects/{project_id}/branches/{branch_id}/roles/{role_id}`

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

		deleteRoleReq.Name = args[0]

		// Determine which mode to execute based on flags.
		switch {
		case deleteRoleSkipWait:
			wait, err := w.Postgres.DeleteRole(ctx, deleteRoleReq)
			if err != nil {
				return err
			}

			// Return operation immediately without waiting.
			operation, err := w.Postgres.GetOperation(ctx, postgres.GetOperationRequest{
				Name: wait.Name(),
			})
			if err != nil {
				return err
			}
			return cmdio.Render(ctx, operation)

		default:
			wait, err := w.Postgres.DeleteRole(ctx, deleteRoleReq)
			if err != nil {
				return err
			}

			// Show spinner while waiting for completion.
			sp := cmdio.NewSpinner(ctx)
			sp.Update("Waiting for delete-role to complete...")

			// Wait for completion.
			opts := api.WithTimeout(deleteRoleTimeout)

			err = wait.Wait(ctx, opts)
			if err != nil {
				return err
			}
			sp.Close()
			return nil
		}
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteRoleOverrides {
		fn(cmd, &deleteRoleReq)
	}

	return cmd
}

func newDeleteRoleModular() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteRoleReq postgresv1.DeleteRoleRequest

	var deleteRoleSkipWait bool
	var deleteRoleTimeout time.Duration

	cmd.Flags().BoolVar(&deleteRoleSkipWait, "no-wait", deleteRoleSkipWait, `do not wait to reach DONE state`)
	cmd.Flags().DurationVar(&deleteRoleTimeout, "timeout", 0, `maximum amount of time to reach DONE state`)
	flags.PtrVar(cmd.Flags(), &deleteRoleReq.ReassignOwnedTo, "reassign-owned-to", `Reassign objects.`)

	cmd.Use = "delete-role NAME"
	cmd.Short = `Delete a Postgres Role from a Branch.`
	cmd.Long = `Delete a Postgres Role from a Branch.

  Deletes the specified Postgres role.

  This is a long-running operation. By default, the command waits for the
  operation to complete. Use --no-wait to return immediately with the raw
  operation details. The operation's 'name' field can then be used to poll for
  completion using the get-operation command.

  Arguments:
    NAME: The full resource path of the role to delete. Format:
      projects/{project_id}/branches/{branch_id}/roles/{role_id}`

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
		c, err := sdkgo.NewClient(ctx, w.Config, postgresv1.NewClient)
		if err != nil {
			return err
		}
		deleteRoleReq.Name = &args[0]

		wait, err := c.DeleteRole(ctx, deleteRoleReq)
		if err != nil {
			return err
		}
		if deleteRoleSkipWait {
			operation, err := c.GetOperation(ctx, postgresv1.GetOperationRequest{
				Name: wait.Name(),
			})
			if err != nil {
				return err
			}
			return sdkgo.RenderOperation(ctx, operation)
		}
		return sdkgo.WaitOperationDone(ctx, "delete-role", deleteRoleTimeout, wait.Wait)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteRoleModularOverrides {
		fn(cmd, &deleteRoleReq)
	}

	return cmd
}

// start delete-snapshot command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteSnapshotOverrides []func(
	*cobra.Command,
	*postgres.DeleteSnapshotRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteSnapshotModularOverrides []func(
	*cobra.Command,
	*postgresv1.DeleteSnapshotRequest,
)

func newDeleteSnapshot(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "postgres", newDeleteSnapshotLegacy, newDeleteSnapshotModular)
}

func newDeleteSnapshotLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteSnapshotReq postgres.DeleteSnapshotRequest

	var deleteSnapshotSkipWait bool
	var deleteSnapshotTimeout time.Duration

	cmd.Flags().BoolVar(&deleteSnapshotSkipWait, "no-wait", deleteSnapshotSkipWait, `do not wait to reach DONE state`)
	cmd.Flags().DurationVar(&deleteSnapshotTimeout, "timeout", 0, `maximum amount of time to reach DONE state`)

	cmd.Use = "delete-snapshot NAME"
	cmd.Short = `Delete a Snapshot.`
	cmd.Long = `Delete a Snapshot.

  Deletes the specified snapshot. A deleted snapshot cannot be recovered.
  Returns a long-running operation. Poll it until done is true.

  This is a long-running operation. By default, the command waits for the
  operation to complete. Use --no-wait to return immediately with the raw
  operation details. The operation's 'name' field can then be used to poll for
  completion using the get-operation command.

  Arguments:
    NAME: The resource name of the snapshot to delete. Format:
      projects/{project_id}/snapshots/{snapshot_id}`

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

		deleteSnapshotReq.Name = args[0]

		// Determine which mode to execute based on flags.
		switch {
		case deleteSnapshotSkipWait:
			wait, err := w.Postgres.DeleteSnapshot(ctx, deleteSnapshotReq)
			if err != nil {
				return err
			}

			// Return operation immediately without waiting.
			operation, err := w.Postgres.GetOperation(ctx, postgres.GetOperationRequest{
				Name: wait.Name(),
			})
			if err != nil {
				return err
			}
			return cmdio.Render(ctx, operation)

		default:
			wait, err := w.Postgres.DeleteSnapshot(ctx, deleteSnapshotReq)
			if err != nil {
				return err
			}

			// Show spinner while waiting for completion.
			sp := cmdio.NewSpinner(ctx)
			sp.Update("Waiting for delete-snapshot to complete...")

			// Wait for completion.
			opts := api.WithTimeout(deleteSnapshotTimeout)

			err = wait.Wait(ctx, opts)
			if err != nil {
				return err
			}
			sp.Close()
			return nil
		}
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteSnapshotOverrides {
		fn(cmd, &deleteSnapshotReq)
	}

	return cmd
}

func newDeleteSnapshotModular() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteSnapshotReq postgresv1.DeleteSnapshotRequest

	var deleteSnapshotSkipWait bool
	var deleteSnapshotTimeout time.Duration

	cmd.Flags().BoolVar(&deleteSnapshotSkipWait, "no-wait", deleteSnapshotSkipWait, `do not wait to reach DONE state`)
	cmd.Flags().DurationVar(&deleteSnapshotTimeout, "timeout", 0, `maximum amount of time to reach DONE state`)

	cmd.Use = "delete-snapshot NAME"
	cmd.Short = `Delete a Snapshot.`
	cmd.Long = `Delete a Snapshot.

  Deletes the specified snapshot. A deleted snapshot cannot be recovered.
  Returns a long-running operation. Poll it until done is true.

  This is a long-running operation. By default, the command waits for the
  operation to complete. Use --no-wait to return immediately with the raw
  operation details. The operation's 'name' field can then be used to poll for
  completion using the get-operation command.

  Arguments:
    NAME: The resource name of the snapshot to delete. Format:
      projects/{project_id}/snapshots/{snapshot_id}`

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
		c, err := sdkgo.NewClient(ctx, w.Config, postgresv1.NewClient)
		if err != nil {
			return err
		}
		deleteSnapshotReq.Name = &args[0]

		wait, err := c.DeleteSnapshot(ctx, deleteSnapshotReq)
		if err != nil {
			return err
		}
		if deleteSnapshotSkipWait {
			operation, err := c.GetOperation(ctx, postgresv1.GetOperationRequest{
				Name: wait.Name(),
			})
			if err != nil {
				return err
			}
			return sdkgo.RenderOperation(ctx, operation)
		}
		return sdkgo.WaitOperationDone(ctx, "delete-snapshot", deleteSnapshotTimeout, wait.Wait)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteSnapshotModularOverrides {
		fn(cmd, &deleteSnapshotReq)
	}

	return cmd
}

// start delete-synced-table command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteSyncedTableOverrides []func(
	*cobra.Command,
	*postgres.DeleteSyncedTableRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteSyncedTableModularOverrides []func(
	*cobra.Command,
	*postgresv1.DeleteSyncedTableRequest,
)

func newDeleteSyncedTable(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "postgres", newDeleteSyncedTableLegacy, newDeleteSyncedTableModular)
}

func newDeleteSyncedTableLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteSyncedTableReq postgres.DeleteSyncedTableRequest

	var deleteSyncedTableSkipWait bool
	var deleteSyncedTableTimeout time.Duration

	cmd.Flags().BoolVar(&deleteSyncedTableSkipWait, "no-wait", deleteSyncedTableSkipWait, `do not wait to reach DONE state`)
	cmd.Flags().DurationVar(&deleteSyncedTableTimeout, "timeout", 0, `maximum amount of time to reach DONE state`)

	cmd.Use = "delete-synced-table NAME"
	cmd.Short = `Delete a Synced Database Table.`
	cmd.Long = `Delete a Synced Database Table.

  Delete a Synced Table. Drops the Postgres table, removes the synced table from
  its pipeline, and deletes it from Unity Catalog. The pipeline itself is
  deleted when no other synced table uses it.

  This is a long-running operation. By default, the command waits for the
  operation to complete. Use --no-wait to return immediately with the raw
  operation details. The operation's 'name' field can then be used to poll for
  completion using the get-operation command.

  Arguments:
    NAME: The Full resource name of the synced table, of the format
      "synced_tables/{catalog}.{schema}.{table}", where (catalog, schema, table)
      are the UC entity names.`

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

		deleteSyncedTableReq.Name = args[0]

		// Determine which mode to execute based on flags.
		switch {
		case deleteSyncedTableSkipWait:
			wait, err := w.Postgres.DeleteSyncedTable(ctx, deleteSyncedTableReq)
			if err != nil {
				return err
			}

			// Return operation immediately without waiting.
			operation, err := w.Postgres.GetOperation(ctx, postgres.GetOperationRequest{
				Name: wait.Name(),
			})
			if err != nil {
				return err
			}
			return cmdio.Render(ctx, operation)

		default:
			wait, err := w.Postgres.DeleteSyncedTable(ctx, deleteSyncedTableReq)
			if err != nil {
				return err
			}

			// Show spinner while waiting for completion.
			sp := cmdio.NewSpinner(ctx)
			sp.Update("Waiting for delete-synced-table to complete...")

			// Wait for completion.
			opts := api.WithTimeout(deleteSyncedTableTimeout)

			err = wait.Wait(ctx, opts)
			if err != nil {
				return err
			}
			sp.Close()
			return nil
		}
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteSyncedTableOverrides {
		fn(cmd, &deleteSyncedTableReq)
	}

	return cmd
}

func newDeleteSyncedTableModular() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteSyncedTableReq postgresv1.DeleteSyncedTableRequest

	var deleteSyncedTableSkipWait bool
	var deleteSyncedTableTimeout time.Duration

	cmd.Flags().BoolVar(&deleteSyncedTableSkipWait, "no-wait", deleteSyncedTableSkipWait, `do not wait to reach DONE state`)
	cmd.Flags().DurationVar(&deleteSyncedTableTimeout, "timeout", 0, `maximum amount of time to reach DONE state`)

	cmd.Use = "delete-synced-table NAME"
	cmd.Short = `Delete a Synced Database Table.`
	cmd.Long = `Delete a Synced Database Table.

  Delete a Synced Table. Drops the Postgres table, removes the synced table from
  its pipeline, and deletes it from Unity Catalog. The pipeline itself is
  deleted when no other synced table uses it.

  This is a long-running operation. By default, the command waits for the
  operation to complete. Use --no-wait to return immediately with the raw
  operation details. The operation's 'name' field can then be used to poll for
  completion using the get-operation command.

  Arguments:
    NAME: The Full resource name of the synced table, of the format
      "synced_tables/{catalog}.{schema}.{table}", where (catalog, schema, table)
      are the UC entity names.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, postgresv1.NewClient)
		if err != nil {
			return err
		}
		deleteSyncedTableReq.Name = &args[0]

		wait, err := c.DeleteSyncedTable(ctx, deleteSyncedTableReq)
		if err != nil {
			return err
		}
		if deleteSyncedTableSkipWait {
			operation, err := c.GetOperation(ctx, postgresv1.GetOperationRequest{
				Name: wait.Name(),
			})
			if err != nil {
				return err
			}
			return sdkgo.RenderOperation(ctx, operation)
		}
		return sdkgo.WaitOperationDone(ctx, "delete-synced-table", deleteSyncedTableTimeout, wait.Wait)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteSyncedTableModularOverrides {
		fn(cmd, &deleteSyncedTableReq)
	}

	return cmd
}

// start generate-database-credential command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var generateDatabaseCredentialOverrides []func(
	*cobra.Command,
	*postgres.GenerateDatabaseCredentialRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var generateDatabaseCredentialModularOverrides []func(
	*cobra.Command,
	*postgresv1.GenerateDatabaseCredentialRequest,
)

func newGenerateDatabaseCredential() *cobra.Command {
	cmd := &cobra.Command{}

	var generateDatabaseCredentialReq postgres.GenerateDatabaseCredentialRequest
	var generateDatabaseCredentialJson flags.JsonFlag

	cmd.Flags().Var(&generateDatabaseCredentialJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	// TODO: array: claims
	var expireTimeParam string
	cmd.Flags().StringVar(&expireTimeParam, "expire-time", expireTimeParam, `Timestamp in UTC of when this credential should expire.`)
	cmd.Flags().StringVar(&generateDatabaseCredentialReq.GroupName, "group-name", generateDatabaseCredentialReq.GroupName, `The display name of a Databricks workspace group.`)
	var ttlParam string
	cmd.Flags().StringVar(&ttlParam, "ttl", ttlParam, `The requested time-to-live for the generated credential token.`)

	cmd.Use = "generate-database-credential ENDPOINT"
	cmd.Short = `Generate OAuth credentials for a Postgres database.`
	cmd.Long = `Generate OAuth credentials for a Postgres database.

  Generates a short-lived OAuth token for connecting to a Postgres endpoint. Use
  the token as the password and the caller's Databricks identity as the user
  name. The identity must have a corresponding Postgres role. When the request
  sets no expiration, the token expires after one hour. For connection steps,
  see https://docs.databricks.com/aws/en/oltp/projects/authentication.

  Arguments:
    ENDPOINT: The endpoint resource name for which this credential will be generated.
      Format: projects/{project_id}/branches/{branch_id}/endpoints/{endpoint_id}
      The endpoint must exist in the caller's workspace.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(0)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, no positional arguments are allowed. Provide 'endpoint' in your JSON input")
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
			diags := generateDatabaseCredentialJson.Unmarshal(&generateDatabaseCredentialReq)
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
			generateDatabaseCredentialReq.Endpoint = args[0]
		}

		if expireTimeParam != "" {
			expireTimeBytes := []byte(fmt.Sprintf("\"%s\"", expireTimeParam))
			var expireTimeField sdktime.Time
			err = json.Unmarshal(expireTimeBytes, &expireTimeField)
			if err != nil {
				return fmt.Errorf("invalid EXPIRE_TIME: %s", expireTimeParam)
			}
			generateDatabaseCredentialReq.ExpireTime = &expireTimeField
		}

		if ttlParam != "" {
			ttlBytes := []byte(fmt.Sprintf("\"%s\"", ttlParam))
			var ttlField duration.Duration
			err = json.Unmarshal(ttlBytes, &ttlField)
			if err != nil {
				return fmt.Errorf("invalid TTL: %s", ttlParam)
			}
			generateDatabaseCredentialReq.Ttl = &ttlField
		}

		response, err := w.Postgres.GenerateDatabaseCredential(ctx, generateDatabaseCredentialReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range generateDatabaseCredentialOverrides {
		fn(cmd, &generateDatabaseCredentialReq)
	}

	return cmd
}

// start get-assessment command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getAssessmentOverrides []func(
	*cobra.Command,
	*postgres.GetAssessmentRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getAssessmentModularOverrides []func(
	*cobra.Command,
	*postgresv1.GetAssessmentRequest,
)

func newGetAssessment(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "postgres", newGetAssessmentLegacy, newGetAssessmentModular)
}

func newGetAssessmentLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var getAssessmentReq postgres.GetAssessmentRequest

	cmd.Use = "get-assessment NAME"
	cmd.Short = `*Beta* Get a migration assessment.`
	cmd.Long = `This command is in Beta and may change without notice.

Get a migration assessment.

  Gets a migration assessment run.

  Arguments:
    NAME: Required. The assessment resource name, in the format
      migrations/{migration}/assessments/{assessment}.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		getAssessmentReq.Name = args[0]

		response, err := w.Postgres.GetAssessment(ctx, getAssessmentReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getAssessmentOverrides {
		fn(cmd, &getAssessmentReq)
	}

	return cmd
}

func newGetAssessmentModular() *cobra.Command {
	cmd := &cobra.Command{}

	var getAssessmentReq postgresv1.GetAssessmentRequest

	cmd.Use = "get-assessment NAME"
	cmd.Short = `*Beta* Get a migration assessment.`
	cmd.Long = `This command is in Beta and may change without notice.

Get a migration assessment.

  Gets a migration assessment run.

  Arguments:
    NAME: Required. The assessment resource name, in the format
      migrations/{migration}/assessments/{assessment}.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, postgresv1.NewClient)
		if err != nil {
			return err
		}
		getAssessmentReq.Name = &args[0]

		response, err := c.GetAssessment(ctx, getAssessmentReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getAssessmentModularOverrides {
		fn(cmd, &getAssessmentReq)
	}

	return cmd
}

// start get-branch command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getBranchOverrides []func(
	*cobra.Command,
	*postgres.GetBranchRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getBranchModularOverrides []func(
	*cobra.Command,
	*postgresv1.GetBranchRequest,
)

func newGetBranch(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "postgres", newGetBranchLegacy, newGetBranchModular)
}

func newGetBranchLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var getBranchReq postgres.GetBranchRequest

	cmd.Use = "get-branch NAME"
	cmd.Short = `Get a Branch.`
	cmd.Long = `Get a Branch.

  Retrieves information about the specified database branch.

  Arguments:
    NAME: The full resource path of the branch to retrieve. Format:
      projects/{project_id}/branches/{branch_id}`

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

		getBranchReq.Name = args[0]

		response, err := w.Postgres.GetBranch(ctx, getBranchReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getBranchOverrides {
		fn(cmd, &getBranchReq)
	}

	return cmd
}

func newGetBranchModular() *cobra.Command {
	cmd := &cobra.Command{}

	var getBranchReq postgresv1.GetBranchRequest

	cmd.Use = "get-branch NAME"
	cmd.Short = `Get a Branch.`
	cmd.Long = `Get a Branch.

  Retrieves information about the specified database branch.

  Arguments:
    NAME: The full resource path of the branch to retrieve. Format:
      projects/{project_id}/branches/{branch_id}`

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
		c, err := sdkgo.NewClient(ctx, w.Config, postgresv1.NewClient)
		if err != nil {
			return err
		}
		getBranchReq.Name = &args[0]

		response, err := c.GetBranch(ctx, getBranchReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getBranchModularOverrides {
		fn(cmd, &getBranchReq)
	}

	return cmd
}

// start get-catalog command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getCatalogOverrides []func(
	*cobra.Command,
	*postgres.GetCatalogRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getCatalogModularOverrides []func(
	*cobra.Command,
	*postgresv1.GetCatalogRequest,
)

func newGetCatalog(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "postgres", newGetCatalogLegacy, newGetCatalogModular)
}

func newGetCatalogLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var getCatalogReq postgres.GetCatalogRequest

	cmd.Use = "get-catalog NAME"
	cmd.Short = `Get a Database Catalog.`
	cmd.Long = `Get a Database Catalog.

  Gets the catalog with the given name. The status reports the Postgres
  database, project and branch that the catalog registers.

  Arguments:
    NAME: The full resource path of the catalog to retrieve.

      Format: "catalogs/{catalog_id}".`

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

		getCatalogReq.Name = args[0]

		response, err := w.Postgres.GetCatalog(ctx, getCatalogReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getCatalogOverrides {
		fn(cmd, &getCatalogReq)
	}

	return cmd
}

func newGetCatalogModular() *cobra.Command {
	cmd := &cobra.Command{}

	var getCatalogReq postgresv1.GetCatalogRequest

	cmd.Use = "get-catalog NAME"
	cmd.Short = `Get a Database Catalog.`
	cmd.Long = `Get a Database Catalog.

  Gets the catalog with the given name. The status reports the Postgres
  database, project and branch that the catalog registers.

  Arguments:
    NAME: The full resource path of the catalog to retrieve.

      Format: "catalogs/{catalog_id}".`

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
		c, err := sdkgo.NewClient(ctx, w.Config, postgresv1.NewClient)
		if err != nil {
			return err
		}
		getCatalogReq.Name = &args[0]

		response, err := c.GetCatalog(ctx, getCatalogReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getCatalogModularOverrides {
		fn(cmd, &getCatalogReq)
	}

	return cmd
}

// start get-cdf-config command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getCdfConfigOverrides []func(
	*cobra.Command,
	*postgres.GetCdfConfigRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getCdfConfigModularOverrides []func(
	*cobra.Command,
	*postgresv1.GetCdfConfigRequest,
)

func newGetCdfConfig(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "postgres", newGetCdfConfigLegacy, newGetCdfConfigModular)
}

func newGetCdfConfigLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var getCdfConfigReq postgres.GetCdfConfigRequest

	cmd.Use = "get-cdf-config NAME"
	cmd.Short = `*Beta* Get a change data feed configuration.`
	cmd.Long = `This command is in Beta and may change without notice.

Get a change data feed configuration.

  Get a single Lakebase CDF configuration, including the source Postgres schema
  and target Unity Catalog schema. Returns NOT_FOUND if the configuration does
  not exist.

  Arguments:
    NAME: The resource name of the CdfConfig to retrieve. Format:
      projects/{project}/branches/{branch}/databases/{database}/cdf-configs/{cdf_config}`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		getCdfConfigReq.Name = args[0]

		response, err := w.Postgres.GetCdfConfig(ctx, getCdfConfigReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getCdfConfigOverrides {
		fn(cmd, &getCdfConfigReq)
	}

	return cmd
}

func newGetCdfConfigModular() *cobra.Command {
	cmd := &cobra.Command{}

	var getCdfConfigReq postgresv1.GetCdfConfigRequest

	cmd.Use = "get-cdf-config NAME"
	cmd.Short = `*Beta* Get a change data feed configuration.`
	cmd.Long = `This command is in Beta and may change without notice.

Get a change data feed configuration.

  Get a single Lakebase CDF configuration, including the source Postgres schema
  and target Unity Catalog schema. Returns NOT_FOUND if the configuration does
  not exist.

  Arguments:
    NAME: The resource name of the CdfConfig to retrieve. Format:
      projects/{project}/branches/{branch}/databases/{database}/cdf-configs/{cdf_config}`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, postgresv1.NewClient)
		if err != nil {
			return err
		}
		getCdfConfigReq.Name = &args[0]

		response, err := c.GetCdfConfig(ctx, getCdfConfigReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getCdfConfigModularOverrides {
		fn(cmd, &getCdfConfigReq)
	}

	return cmd
}

// start get-cdf-status command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getCdfStatusOverrides []func(
	*cobra.Command,
	*postgres.GetCdfStatusRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getCdfStatusModularOverrides []func(
	*cobra.Command,
	*postgresv1.GetCdfStatusRequest,
)

func newGetCdfStatus(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "postgres", newGetCdfStatusLegacy, newGetCdfStatusModular)
}

func newGetCdfStatusLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var getCdfStatusReq postgres.GetCdfStatusRequest

	cmd.Use = "get-cdf-status NAME"
	cmd.Short = `*Beta* Get a change data feed status.`
	cmd.Long = `This command is in Beta and may change without notice.

Get a change data feed status.

  Get the CDF status of a single table within a Lakebase CDF configuration,
  including its current state and the last committed position in the feed.
  Returns RESOURCE_DOES_NOT_EXIST if the table is not currently replicated under
  the configuration.

  Arguments:
    NAME: The resource name of the CdfStatus to retrieve. Format:
      projects/{project}/branches/{branch}/databases/{database}/cdf-configs/{cdf_config}/cdf-statuses/{cdf_status}`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		getCdfStatusReq.Name = args[0]

		response, err := w.Postgres.GetCdfStatus(ctx, getCdfStatusReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getCdfStatusOverrides {
		fn(cmd, &getCdfStatusReq)
	}

	return cmd
}

func newGetCdfStatusModular() *cobra.Command {
	cmd := &cobra.Command{}

	var getCdfStatusReq postgresv1.GetCdfStatusRequest

	cmd.Use = "get-cdf-status NAME"
	cmd.Short = `*Beta* Get a change data feed status.`
	cmd.Long = `This command is in Beta and may change without notice.

Get a change data feed status.

  Get the CDF status of a single table within a Lakebase CDF configuration,
  including its current state and the last committed position in the feed.
  Returns RESOURCE_DOES_NOT_EXIST if the table is not currently replicated under
  the configuration.

  Arguments:
    NAME: The resource name of the CdfStatus to retrieve. Format:
      projects/{project}/branches/{branch}/databases/{database}/cdf-configs/{cdf_config}/cdf-statuses/{cdf_status}`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, postgresv1.NewClient)
		if err != nil {
			return err
		}
		getCdfStatusReq.Name = &args[0]

		response, err := c.GetCdfStatus(ctx, getCdfStatusReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getCdfStatusModularOverrides {
		fn(cmd, &getCdfStatusReq)
	}

	return cmd
}

// start get-data-api command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getDataApiOverrides []func(
	*cobra.Command,
	*postgres.GetDataApiRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getDataApiModularOverrides []func(
	*cobra.Command,
	*postgresv1.GetDataApiRequest,
)

func newGetDataApi(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "postgres", newGetDataApiLegacy, newGetDataApiModular)
}

func newGetDataApiLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var getDataApiReq postgres.GetDataApiRequest

	cmd.Use = "get-data-api NAME"
	cmd.Short = `Get Data API configuration.`
	cmd.Long = `Get Data API configuration.

  Get Data API configuration for a database.

  Arguments:
    NAME: Resource name:
      projects/{project_id}/branches/{branch_id}/databases/{database_id}/data-api`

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

		getDataApiReq.Name = args[0]

		response, err := w.Postgres.GetDataApi(ctx, getDataApiReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getDataApiOverrides {
		fn(cmd, &getDataApiReq)
	}

	return cmd
}

func newGetDataApiModular() *cobra.Command {
	cmd := &cobra.Command{}

	var getDataApiReq postgresv1.GetDataApiRequest

	cmd.Use = "get-data-api NAME"
	cmd.Short = `Get Data API configuration.`
	cmd.Long = `Get Data API configuration.

  Get Data API configuration for a database.

  Arguments:
    NAME: Resource name:
      projects/{project_id}/branches/{branch_id}/databases/{database_id}/data-api`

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
		c, err := sdkgo.NewClient(ctx, w.Config, postgresv1.NewClient)
		if err != nil {
			return err
		}
		getDataApiReq.Name = &args[0]

		response, err := c.GetDataApi(ctx, getDataApiReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getDataApiModularOverrides {
		fn(cmd, &getDataApiReq)
	}

	return cmd
}

// start get-database command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getDatabaseOverrides []func(
	*cobra.Command,
	*postgres.GetDatabaseRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getDatabaseModularOverrides []func(
	*cobra.Command,
	*postgresv1.GetDatabaseRequest,
)

func newGetDatabase(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "postgres", newGetDatabaseLegacy, newGetDatabaseModular)
}

func newGetDatabaseLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var getDatabaseReq postgres.GetDatabaseRequest

	cmd.Use = "get-database NAME"
	cmd.Short = `Get a Database.`
	cmd.Long = `Get a Database.

  Retrieves information about the specified Postgres database.

  Arguments:
    NAME: The name of the Database to retrieve. Format:
      projects/{project_id}/branches/{branch_id}/databases/{database_id}`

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

		getDatabaseReq.Name = args[0]

		response, err := w.Postgres.GetDatabase(ctx, getDatabaseReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getDatabaseOverrides {
		fn(cmd, &getDatabaseReq)
	}

	return cmd
}

func newGetDatabaseModular() *cobra.Command {
	cmd := &cobra.Command{}

	var getDatabaseReq postgresv1.GetDatabaseRequest

	cmd.Use = "get-database NAME"
	cmd.Short = `Get a Database.`
	cmd.Long = `Get a Database.

  Retrieves information about the specified Postgres database.

  Arguments:
    NAME: The name of the Database to retrieve. Format:
      projects/{project_id}/branches/{branch_id}/databases/{database_id}`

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
		c, err := sdkgo.NewClient(ctx, w.Config, postgresv1.NewClient)
		if err != nil {
			return err
		}
		getDatabaseReq.Name = &args[0]

		response, err := c.GetDatabase(ctx, getDatabaseReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getDatabaseModularOverrides {
		fn(cmd, &getDatabaseReq)
	}

	return cmd
}

// start get-endpoint command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getEndpointOverrides []func(
	*cobra.Command,
	*postgres.GetEndpointRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getEndpointModularOverrides []func(
	*cobra.Command,
	*postgresv1.GetEndpointRequest,
)

func newGetEndpoint(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "postgres", newGetEndpointLegacy, newGetEndpointModular)
}

func newGetEndpointLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var getEndpointReq postgres.GetEndpointRequest

	cmd.Use = "get-endpoint NAME"
	cmd.Short = `Get an Endpoint.`
	cmd.Long = `Get an Endpoint.

  Retrieves information about the specified compute endpoint, including its
  connection details and operational state.

  Arguments:
    NAME: The full resource path of the endpoint to retrieve. Format:
      projects/{project_id}/branches/{branch_id}/endpoints/{endpoint_id}`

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

		getEndpointReq.Name = args[0]

		response, err := w.Postgres.GetEndpoint(ctx, getEndpointReq)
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

	var getEndpointReq postgresv1.GetEndpointRequest

	cmd.Use = "get-endpoint NAME"
	cmd.Short = `Get an Endpoint.`
	cmd.Long = `Get an Endpoint.

  Retrieves information about the specified compute endpoint, including its
  connection details and operational state.

  Arguments:
    NAME: The full resource path of the endpoint to retrieve. Format:
      projects/{project_id}/branches/{branch_id}/endpoints/{endpoint_id}`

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
		c, err := sdkgo.NewClient(ctx, w.Config, postgresv1.NewClient)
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

// start get-migration command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getMigrationOverrides []func(
	*cobra.Command,
	*postgres.GetMigrationRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getMigrationModularOverrides []func(
	*cobra.Command,
	*postgresv1.GetMigrationRequest,
)

func newGetMigration(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "postgres", newGetMigrationLegacy, newGetMigrationModular)
}

func newGetMigrationLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var getMigrationReq postgres.GetMigrationRequest

	cmd.Use = "get-migration NAME"
	cmd.Short = `*Beta* Get a migration.`
	cmd.Long = `This command is in Beta and may change without notice.

Get a migration.

  Gets a migration.

  Arguments:
    NAME: Required. The migration resource name, in the format
      migrations/{migration}.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		getMigrationReq.Name = args[0]

		response, err := w.Postgres.GetMigration(ctx, getMigrationReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getMigrationOverrides {
		fn(cmd, &getMigrationReq)
	}

	return cmd
}

func newGetMigrationModular() *cobra.Command {
	cmd := &cobra.Command{}

	var getMigrationReq postgresv1.GetMigrationRequest

	cmd.Use = "get-migration NAME"
	cmd.Short = `*Beta* Get a migration.`
	cmd.Long = `This command is in Beta and may change without notice.

Get a migration.

  Gets a migration.

  Arguments:
    NAME: Required. The migration resource name, in the format
      migrations/{migration}.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, postgresv1.NewClient)
		if err != nil {
			return err
		}
		getMigrationReq.Name = &args[0]

		response, err := c.GetMigration(ctx, getMigrationReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getMigrationModularOverrides {
		fn(cmd, &getMigrationReq)
	}

	return cmd
}

// start get-operation command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getOperationOverrides []func(
	*cobra.Command,
	*postgres.GetOperationRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getOperationModularOverrides []func(
	*cobra.Command,
	*postgresv1.GetOperationRequest,
)

func newGetOperation(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "postgres", newGetOperationLegacy, newGetOperationModular)
}

func newGetOperationLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var getOperationReq postgres.GetOperationRequest

	cmd.Use = "get-operation NAME"
	cmd.Short = `Get an Operation.`
	cmd.Long = `Get an Operation.

  Retrieves the status of a long-running operation. Methods that create, update
  or delete Postgres resources, such as projects, branches and endpoints, return
  an operation. Pass the full operation name that such a call returned. While
  the operation runs, done is false. When it finishes, done is true and either
  response holds the result of the method or error explains why the operation
  failed or was cancelled.

  Arguments:
    NAME: The name of the operation resource.`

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

		getOperationReq.Name = args[0]

		response, err := w.Postgres.GetOperation(ctx, getOperationReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getOperationOverrides {
		fn(cmd, &getOperationReq)
	}

	return cmd
}

func newGetOperationModular() *cobra.Command {
	cmd := &cobra.Command{}

	var getOperationReq postgresv1.GetOperationRequest

	cmd.Use = "get-operation NAME"
	cmd.Short = `Get an Operation.`
	cmd.Long = `Get an Operation.

  Retrieves the status of a long-running operation. Methods that create, update
  or delete Postgres resources, such as projects, branches and endpoints, return
  an operation. Pass the full operation name that such a call returned. While
  the operation runs, done is false. When it finishes, done is true and either
  response holds the result of the method or error explains why the operation
  failed or was cancelled.

  Arguments:
    NAME: The name of the operation resource.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, postgresv1.NewClient)
		if err != nil {
			return err
		}
		getOperationReq.Name = &args[0]

		response, err := c.GetOperation(ctx, getOperationReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getOperationModularOverrides {
		fn(cmd, &getOperationReq)
	}

	return cmd
}

// start get-project command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getProjectOverrides []func(
	*cobra.Command,
	*postgres.GetProjectRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getProjectModularOverrides []func(
	*cobra.Command,
	*postgresv1.GetProjectRequest,
)

func newGetProject(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "postgres", newGetProjectLegacy, newGetProjectModular)
}

func newGetProjectLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var getProjectReq postgres.GetProjectRequest

	cmd.Use = "get-project NAME"
	cmd.Short = `Get a Project.`
	cmd.Long = `Get a Project.

  Retrieves information about the specified database project.

  Arguments:
    NAME: The full resource path of the project to retrieve. Format:
      projects/{project_id}`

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

		getProjectReq.Name = args[0]

		response, err := w.Postgres.GetProject(ctx, getProjectReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getProjectOverrides {
		fn(cmd, &getProjectReq)
	}

	return cmd
}

func newGetProjectModular() *cobra.Command {
	cmd := &cobra.Command{}

	var getProjectReq postgresv1.GetProjectRequest

	cmd.Use = "get-project NAME"
	cmd.Short = `Get a Project.`
	cmd.Long = `Get a Project.

  Retrieves information about the specified database project.

  Arguments:
    NAME: The full resource path of the project to retrieve. Format:
      projects/{project_id}`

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
		c, err := sdkgo.NewClient(ctx, w.Config, postgresv1.NewClient)
		if err != nil {
			return err
		}
		getProjectReq.Name = &args[0]

		response, err := c.GetProject(ctx, getProjectReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getProjectModularOverrides {
		fn(cmd, &getProjectReq)
	}

	return cmd
}

// start get-role command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getRoleOverrides []func(
	*cobra.Command,
	*postgres.GetRoleRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getRoleModularOverrides []func(
	*cobra.Command,
	*postgresv1.GetRoleRequest,
)

func newGetRole(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "postgres", newGetRoleLegacy, newGetRoleModular)
}

func newGetRoleLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var getRoleReq postgres.GetRoleRequest

	cmd.Use = "get-role NAME"
	cmd.Short = `Get a Postgres Role for a Branch.`
	cmd.Long = `Get a Postgres Role for a Branch.

  Retrieves information about the specified Postgres role, including its
  authentication method and permissions.

  Arguments:
    NAME: The full resource path of the role to retrieve. Format:
      projects/{project_id}/branches/{branch_id}/roles/{role_id}`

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

		getRoleReq.Name = args[0]

		response, err := w.Postgres.GetRole(ctx, getRoleReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getRoleOverrides {
		fn(cmd, &getRoleReq)
	}

	return cmd
}

func newGetRoleModular() *cobra.Command {
	cmd := &cobra.Command{}

	var getRoleReq postgresv1.GetRoleRequest

	cmd.Use = "get-role NAME"
	cmd.Short = `Get a Postgres Role for a Branch.`
	cmd.Long = `Get a Postgres Role for a Branch.

  Retrieves information about the specified Postgres role, including its
  authentication method and permissions.

  Arguments:
    NAME: The full resource path of the role to retrieve. Format:
      projects/{project_id}/branches/{branch_id}/roles/{role_id}`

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
		c, err := sdkgo.NewClient(ctx, w.Config, postgresv1.NewClient)
		if err != nil {
			return err
		}
		getRoleReq.Name = &args[0]

		response, err := c.GetRole(ctx, getRoleReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getRoleModularOverrides {
		fn(cmd, &getRoleReq)
	}

	return cmd
}

// start get-snapshot command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getSnapshotOverrides []func(
	*cobra.Command,
	*postgres.GetSnapshotRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getSnapshotModularOverrides []func(
	*cobra.Command,
	*postgresv1.GetSnapshotRequest,
)

func newGetSnapshot(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "postgres", newGetSnapshotLegacy, newGetSnapshotModular)
}

func newGetSnapshotLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var getSnapshotReq postgres.GetSnapshotRequest

	cmd.Use = "get-snapshot NAME"
	cmd.Short = `Get a Snapshot.`
	cmd.Long = `Get a Snapshot.

  Retrieves information about the specified snapshot.

  Arguments:
    NAME: The resource name of the snapshot to retrieve. Format:
      projects/{project_id}/snapshots/{snapshot_id}`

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

		getSnapshotReq.Name = args[0]

		response, err := w.Postgres.GetSnapshot(ctx, getSnapshotReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getSnapshotOverrides {
		fn(cmd, &getSnapshotReq)
	}

	return cmd
}

func newGetSnapshotModular() *cobra.Command {
	cmd := &cobra.Command{}

	var getSnapshotReq postgresv1.GetSnapshotRequest

	cmd.Use = "get-snapshot NAME"
	cmd.Short = `Get a Snapshot.`
	cmd.Long = `Get a Snapshot.

  Retrieves information about the specified snapshot.

  Arguments:
    NAME: The resource name of the snapshot to retrieve. Format:
      projects/{project_id}/snapshots/{snapshot_id}`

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
		c, err := sdkgo.NewClient(ctx, w.Config, postgresv1.NewClient)
		if err != nil {
			return err
		}
		getSnapshotReq.Name = &args[0]

		response, err := c.GetSnapshot(ctx, getSnapshotReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getSnapshotModularOverrides {
		fn(cmd, &getSnapshotReq)
	}

	return cmd
}

// start get-snapshot-schedule command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getSnapshotScheduleOverrides []func(
	*cobra.Command,
	*postgres.GetSnapshotScheduleRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getSnapshotScheduleModularOverrides []func(
	*cobra.Command,
	*postgresv1.GetSnapshotScheduleRequest,
)

func newGetSnapshotSchedule(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "postgres", newGetSnapshotScheduleLegacy, newGetSnapshotScheduleModular)
}

func newGetSnapshotScheduleLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var getSnapshotScheduleReq postgres.GetSnapshotScheduleRequest

	cmd.Use = "get-snapshot-schedule NAME"
	cmd.Short = `Get a Snapshot Schedule.`
	cmd.Long = `Get a Snapshot Schedule.

  Retrieves the snapshot schedule for a branch. A branch with no configured
  schedule returns an empty schedule (not NOT_FOUND). Snapshots that the
  schedule takes are returned by List Snapshots along with the project's other
  snapshots.

  Arguments:
    NAME: The resource name of the branch's snapshot schedule. Format:
      projects/{project_id}/branches/{branch_id}/snapshot-schedule`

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

		getSnapshotScheduleReq.Name = args[0]

		response, err := w.Postgres.GetSnapshotSchedule(ctx, getSnapshotScheduleReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getSnapshotScheduleOverrides {
		fn(cmd, &getSnapshotScheduleReq)
	}

	return cmd
}

func newGetSnapshotScheduleModular() *cobra.Command {
	cmd := &cobra.Command{}

	var getSnapshotScheduleReq postgresv1.GetSnapshotScheduleRequest

	cmd.Use = "get-snapshot-schedule NAME"
	cmd.Short = `Get a Snapshot Schedule.`
	cmd.Long = `Get a Snapshot Schedule.

  Retrieves the snapshot schedule for a branch. A branch with no configured
  schedule returns an empty schedule (not NOT_FOUND). Snapshots that the
  schedule takes are returned by List Snapshots along with the project's other
  snapshots.

  Arguments:
    NAME: The resource name of the branch's snapshot schedule. Format:
      projects/{project_id}/branches/{branch_id}/snapshot-schedule`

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
		c, err := sdkgo.NewClient(ctx, w.Config, postgresv1.NewClient)
		if err != nil {
			return err
		}
		getSnapshotScheduleReq.Name = &args[0]

		response, err := c.GetSnapshotSchedule(ctx, getSnapshotScheduleReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getSnapshotScheduleModularOverrides {
		fn(cmd, &getSnapshotScheduleReq)
	}

	return cmd
}

// start get-synced-table command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getSyncedTableOverrides []func(
	*cobra.Command,
	*postgres.GetSyncedTableRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getSyncedTableModularOverrides []func(
	*cobra.Command,
	*postgresv1.GetSyncedTableRequest,
)

func newGetSyncedTable(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "postgres", newGetSyncedTableLegacy, newGetSyncedTableModular)
}

func newGetSyncedTableLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var getSyncedTableReq postgres.GetSyncedTableRequest

	cmd.Use = "get-synced-table NAME"
	cmd.Short = `Get a Synced Database Table.`
	cmd.Long = `Get a Synced Database Table.

  Get a Synced Table.

  Arguments:
    NAME: The Full resource name of the synced table. Format:
      "synced_tables/{catalog}.{schema}.{table}", where (catalog, schema, table)
      are the entity names in the Unity Catalog.`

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

		getSyncedTableReq.Name = args[0]

		response, err := w.Postgres.GetSyncedTable(ctx, getSyncedTableReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getSyncedTableOverrides {
		fn(cmd, &getSyncedTableReq)
	}

	return cmd
}

func newGetSyncedTableModular() *cobra.Command {
	cmd := &cobra.Command{}

	var getSyncedTableReq postgresv1.GetSyncedTableRequest

	cmd.Use = "get-synced-table NAME"
	cmd.Short = `Get a Synced Database Table.`
	cmd.Long = `Get a Synced Database Table.

  Get a Synced Table.

  Arguments:
    NAME: The Full resource name of the synced table. Format:
      "synced_tables/{catalog}.{schema}.{table}", where (catalog, schema, table)
      are the entity names in the Unity Catalog.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, postgresv1.NewClient)
		if err != nil {
			return err
		}
		getSyncedTableReq.Name = &args[0]

		response, err := c.GetSyncedTable(ctx, getSyncedTableReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getSyncedTableModularOverrides {
		fn(cmd, &getSyncedTableReq)
	}

	return cmd
}

// start list-assessments command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listAssessmentsOverrides []func(
	*cobra.Command,
	*postgres.ListAssessmentsRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listAssessmentsModularOverrides []func(
	*cobra.Command,
	*postgresv1.ListAssessmentsRequest,
)

func newListAssessments(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "postgres", newListAssessmentsLegacy, newListAssessmentsModular)
}

func newListAssessmentsLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var listAssessmentsReq postgres.ListAssessmentsRequest
	// Registered for all paginated methods. Validated at call time in the
	// method-call template. Paginated list methods never have Wait or LRO
	// branches, so the method-call path is always reached.
	var listAssessmentsLimit int

	cmd.Flags().IntVar(&listAssessmentsReq.PageSize, "page-size", listAssessmentsReq.PageSize, `The maximum number of assessments to return.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listAssessmentsLimit, "limit", 0, `Maximum number of results to return.`)

	// Hidden pagination flags (internal API parameters).
	cmd.Flags().StringVar(&listAssessmentsReq.PageToken, "page-token", listAssessmentsReq.PageToken, `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-assessments PARENT"
	cmd.Short = `*Beta* List migration assessments.`
	cmd.Long = `This command is in Beta and may change without notice.

List migration assessments.

  Lists assessment runs for a migration.

  Arguments:
    PARENT: Required. The parent migration resource name, in the format
      migrations/{migration}.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		listAssessmentsReq.Parent = args[0]

		response := w.Postgres.ListAssessments(ctx, listAssessmentsReq)
		if listAssessmentsLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listAssessmentsLimit)
		}
		if listAssessmentsLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listAssessmentsLimit)
		}

		return cmdio.RenderIterator(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listAssessmentsOverrides {
		fn(cmd, &listAssessmentsReq)
	}

	return cmd
}

func newListAssessmentsModular() *cobra.Command {
	cmd := &cobra.Command{}

	var listAssessmentsReq postgresv1.ListAssessmentsRequest
	var listAssessmentsLimit int
	flags.PtrVar(cmd.Flags(), &listAssessmentsReq.PageSize, "page-size", `The maximum number of assessments to return.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listAssessmentsLimit, "limit", 0, `Maximum number of results to return.`)
	flags.PtrVar(cmd.Flags(), &listAssessmentsReq.PageToken, "page-token", `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-assessments PARENT"
	cmd.Short = `*Beta* List migration assessments.`
	cmd.Long = `This command is in Beta and may change without notice.

List migration assessments.

  Lists assessment runs for a migration.

  Arguments:
    PARENT: Required. The parent migration resource name, in the format
      migrations/{migration}.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, postgresv1.NewClient)
		if err != nil {
			return err
		}
		listAssessmentsReq.Parent = &args[0]

		if listAssessmentsLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listAssessmentsLimit)
		}
		if listAssessmentsLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listAssessmentsLimit)
		}
		items := c.ListAssessmentsIter(sdkgo.WithPaginationUserAgent(ctx), listAssessmentsReq)
		return cmdio.RenderSeq(cmdio.WithSortedKeys(ctx), items)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listAssessmentsModularOverrides {
		fn(cmd, &listAssessmentsReq)
	}

	return cmd
}

// start list-branches command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listBranchesOverrides []func(
	*cobra.Command,
	*postgres.ListBranchesRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listBranchesModularOverrides []func(
	*cobra.Command,
	*postgresv1.ListBranchesRequest,
)

func newListBranches(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "postgres", newListBranchesLegacy, newListBranchesModular)
}

func newListBranchesLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var listBranchesReq postgres.ListBranchesRequest
	// Registered for all paginated methods. Validated at call time in the
	// method-call template. Paginated list methods never have Wait or LRO
	// branches, so the method-call path is always reached.
	var listBranchesLimit int

	cmd.Flags().IntVar(&listBranchesReq.PageSize, "page-size", listBranchesReq.PageSize, `Upper bound for items returned.`)
	cmd.Flags().BoolVar(&listBranchesReq.ShowDeleted, "show-deleted", listBranchesReq.ShowDeleted, `Whether to include soft-deleted branches in the response.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listBranchesLimit, "limit", 0, `Maximum number of results to return.`)

	// Hidden pagination flags (internal API parameters).
	cmd.Flags().StringVar(&listBranchesReq.PageToken, "page-token", listBranchesReq.PageToken, `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-branches PARENT"
	cmd.Short = `List Branches.`
	cmd.Long = `List Branches.

  Returns a paginated list of database branches in the project.

  Arguments:
    PARENT: The Project that owns this collection of branches. Format:
      projects/{project_id}`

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

		listBranchesReq.Parent = args[0]

		response := w.Postgres.ListBranches(ctx, listBranchesReq)
		if listBranchesLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listBranchesLimit)
		}
		if listBranchesLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listBranchesLimit)
		}

		return cmdio.RenderIterator(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listBranchesOverrides {
		fn(cmd, &listBranchesReq)
	}

	return cmd
}

func newListBranchesModular() *cobra.Command {
	cmd := &cobra.Command{}

	var listBranchesReq postgresv1.ListBranchesRequest
	var listBranchesLimit int
	flags.PtrVar(cmd.Flags(), &listBranchesReq.PageSize, "page-size", `Upper bound for items returned.`)
	flags.PtrVar(cmd.Flags(), &listBranchesReq.ShowDeleted, "show-deleted", `Whether to include soft-deleted branches in the response.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listBranchesLimit, "limit", 0, `Maximum number of results to return.`)
	flags.PtrVar(cmd.Flags(), &listBranchesReq.PageToken, "page-token", `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-branches PARENT"
	cmd.Short = `List Branches.`
	cmd.Long = `List Branches.

  Returns a paginated list of database branches in the project.

  Arguments:
    PARENT: The Project that owns this collection of branches. Format:
      projects/{project_id}`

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
		c, err := sdkgo.NewClient(ctx, w.Config, postgresv1.NewClient)
		if err != nil {
			return err
		}
		listBranchesReq.Parent = &args[0]

		if listBranchesLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listBranchesLimit)
		}
		if listBranchesLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listBranchesLimit)
		}
		items := c.ListBranchesIter(sdkgo.WithPaginationUserAgent(ctx), listBranchesReq)
		return cmdio.RenderSeq(cmdio.WithSortedKeys(ctx), items)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listBranchesModularOverrides {
		fn(cmd, &listBranchesReq)
	}

	return cmd
}

// start list-cdf-configs command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listCdfConfigsOverrides []func(
	*cobra.Command,
	*postgres.ListCdfConfigsRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listCdfConfigsModularOverrides []func(
	*cobra.Command,
	*postgresv1.ListCdfConfigsRequest,
)

func newListCdfConfigs(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "postgres", newListCdfConfigsLegacy, newListCdfConfigsModular)
}

func newListCdfConfigsLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var listCdfConfigsReq postgres.ListCdfConfigsRequest
	// Registered for all paginated methods. Validated at call time in the
	// method-call template. Paginated list methods never have Wait or LRO
	// branches, so the method-call path is always reached.
	var listCdfConfigsLimit int

	cmd.Flags().IntVar(&listCdfConfigsReq.PageSize, "page-size", listCdfConfigsReq.PageSize, `Maximum number of CdfConfigs to return.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listCdfConfigsLimit, "limit", 0, `Maximum number of results to return.`)

	// Hidden pagination flags (internal API parameters).
	cmd.Flags().StringVar(&listCdfConfigsReq.PageToken, "page-token", listCdfConfigsReq.PageToken, `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-cdf-configs PARENT"
	cmd.Short = `*Beta* List change data feed configurations.`
	cmd.Long = `This command is in Beta and may change without notice.

List change data feed configurations.

  List all CDF configurations for a Lakebase database. Each configuration maps a
  Postgres schema to a Unity Catalog schema where the change data feed is
  materialized.

  Arguments:
    PARENT: The parent database to list CdfConfigs for. Format:
      projects/{project}/branches/{branch}/databases/{database}`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		listCdfConfigsReq.Parent = args[0]

		response := w.Postgres.ListCdfConfigs(ctx, listCdfConfigsReq)
		if listCdfConfigsLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listCdfConfigsLimit)
		}
		if listCdfConfigsLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listCdfConfigsLimit)
		}

		return cmdio.RenderIterator(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listCdfConfigsOverrides {
		fn(cmd, &listCdfConfigsReq)
	}

	return cmd
}

func newListCdfConfigsModular() *cobra.Command {
	cmd := &cobra.Command{}

	var listCdfConfigsReq postgresv1.ListCdfConfigsRequest
	var listCdfConfigsLimit int
	flags.PtrVar(cmd.Flags(), &listCdfConfigsReq.PageSize, "page-size", `Maximum number of CdfConfigs to return.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listCdfConfigsLimit, "limit", 0, `Maximum number of results to return.`)
	flags.PtrVar(cmd.Flags(), &listCdfConfigsReq.PageToken, "page-token", `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-cdf-configs PARENT"
	cmd.Short = `*Beta* List change data feed configurations.`
	cmd.Long = `This command is in Beta and may change without notice.

List change data feed configurations.

  List all CDF configurations for a Lakebase database. Each configuration maps a
  Postgres schema to a Unity Catalog schema where the change data feed is
  materialized.

  Arguments:
    PARENT: The parent database to list CdfConfigs for. Format:
      projects/{project}/branches/{branch}/databases/{database}`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, postgresv1.NewClient)
		if err != nil {
			return err
		}
		listCdfConfigsReq.Parent = &args[0]

		if listCdfConfigsLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listCdfConfigsLimit)
		}
		if listCdfConfigsLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listCdfConfigsLimit)
		}
		items := c.ListCdfConfigsIter(sdkgo.WithPaginationUserAgent(ctx), listCdfConfigsReq)
		return cmdio.RenderSeq(cmdio.WithSortedKeys(ctx), items)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listCdfConfigsModularOverrides {
		fn(cmd, &listCdfConfigsReq)
	}

	return cmd
}

// start list-cdf-statuses command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listCdfStatusesOverrides []func(
	*cobra.Command,
	*postgres.ListCdfStatusesRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listCdfStatusesModularOverrides []func(
	*cobra.Command,
	*postgresv1.ListCdfStatusesRequest,
)

func newListCdfStatuses(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "postgres", newListCdfStatusesLegacy, newListCdfStatusesModular)
}

func newListCdfStatusesLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var listCdfStatusesReq postgres.ListCdfStatusesRequest
	// Registered for all paginated methods. Validated at call time in the
	// method-call template. Paginated list methods never have Wait or LRO
	// branches, so the method-call path is always reached.
	var listCdfStatusesLimit int

	cmd.Flags().IntVar(&listCdfStatusesReq.PageSize, "page-size", listCdfStatusesReq.PageSize, `Maximum number of CdfStatuses to return.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listCdfStatusesLimit, "limit", 0, `Maximum number of results to return.`)

	// Hidden pagination flags (internal API parameters).
	cmd.Flags().StringVar(&listCdfStatusesReq.PageToken, "page-token", listCdfStatusesReq.PageToken, `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-cdf-statuses PARENT"
	cmd.Short = `*Beta* List change data feed statuses.`
	cmd.Long = `This command is in Beta and may change without notice.

List change data feed statuses.

  List the per-table CDF statuses within a Lakebase CDF configuration. Each
  status shows whether a table's change data feed is snapshotting, streaming, or
  skipped.

  Arguments:
    PARENT: The parent CdfConfig to list CdfStatuses for. Format:
      projects/{project}/branches/{branch}/databases/{database}/cdf-configs/{cdf_config}`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		listCdfStatusesReq.Parent = args[0]

		response := w.Postgres.ListCdfStatuses(ctx, listCdfStatusesReq)
		if listCdfStatusesLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listCdfStatusesLimit)
		}
		if listCdfStatusesLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listCdfStatusesLimit)
		}

		return cmdio.RenderIterator(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listCdfStatusesOverrides {
		fn(cmd, &listCdfStatusesReq)
	}

	return cmd
}

func newListCdfStatusesModular() *cobra.Command {
	cmd := &cobra.Command{}

	var listCdfStatusesReq postgresv1.ListCdfStatusesRequest
	var listCdfStatusesLimit int
	flags.PtrVar(cmd.Flags(), &listCdfStatusesReq.PageSize, "page-size", `Maximum number of CdfStatuses to return.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listCdfStatusesLimit, "limit", 0, `Maximum number of results to return.`)
	flags.PtrVar(cmd.Flags(), &listCdfStatusesReq.PageToken, "page-token", `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-cdf-statuses PARENT"
	cmd.Short = `*Beta* List change data feed statuses.`
	cmd.Long = `This command is in Beta and may change without notice.

List change data feed statuses.

  List the per-table CDF statuses within a Lakebase CDF configuration. Each
  status shows whether a table's change data feed is snapshotting, streaming, or
  skipped.

  Arguments:
    PARENT: The parent CdfConfig to list CdfStatuses for. Format:
      projects/{project}/branches/{branch}/databases/{database}/cdf-configs/{cdf_config}`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, postgresv1.NewClient)
		if err != nil {
			return err
		}
		listCdfStatusesReq.Parent = &args[0]

		if listCdfStatusesLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listCdfStatusesLimit)
		}
		if listCdfStatusesLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listCdfStatusesLimit)
		}
		items := c.ListCdfStatusesIter(sdkgo.WithPaginationUserAgent(ctx), listCdfStatusesReq)
		return cmdio.RenderSeq(cmdio.WithSortedKeys(ctx), items)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listCdfStatusesModularOverrides {
		fn(cmd, &listCdfStatusesReq)
	}

	return cmd
}

// start list-databases command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listDatabasesOverrides []func(
	*cobra.Command,
	*postgres.ListDatabasesRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listDatabasesModularOverrides []func(
	*cobra.Command,
	*postgresv1.ListDatabasesRequest,
)

func newListDatabases(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "postgres", newListDatabasesLegacy, newListDatabasesModular)
}

func newListDatabasesLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var listDatabasesReq postgres.ListDatabasesRequest
	// Registered for all paginated methods. Validated at call time in the
	// method-call template. Paginated list methods never have Wait or LRO
	// branches, so the method-call path is always reached.
	var listDatabasesLimit int

	cmd.Flags().IntVar(&listDatabasesReq.PageSize, "page-size", listDatabasesReq.PageSize, `Upper bound for items returned.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listDatabasesLimit, "limit", 0, `Maximum number of results to return.`)

	// Hidden pagination flags (internal API parameters).
	cmd.Flags().StringVar(&listDatabasesReq.PageToken, "page-token", listDatabasesReq.PageToken, `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-databases PARENT"
	cmd.Short = `List postgres databases in a branch.`
	cmd.Long = `List postgres databases in a branch.

  Returns a list of Postgres databases in the branch.

  Arguments:
    PARENT: The Branch that owns this collection of databases. Format:
      projects/{project_id}/branches/{branch_id}`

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

		listDatabasesReq.Parent = args[0]

		response := w.Postgres.ListDatabases(ctx, listDatabasesReq)
		if listDatabasesLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listDatabasesLimit)
		}
		if listDatabasesLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listDatabasesLimit)
		}

		return cmdio.RenderIterator(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listDatabasesOverrides {
		fn(cmd, &listDatabasesReq)
	}

	return cmd
}

func newListDatabasesModular() *cobra.Command {
	cmd := &cobra.Command{}

	var listDatabasesReq postgresv1.ListDatabasesRequest
	var listDatabasesLimit int
	flags.PtrVar(cmd.Flags(), &listDatabasesReq.PageSize, "page-size", `Upper bound for items returned.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listDatabasesLimit, "limit", 0, `Maximum number of results to return.`)
	flags.PtrVar(cmd.Flags(), &listDatabasesReq.PageToken, "page-token", `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-databases PARENT"
	cmd.Short = `List postgres databases in a branch.`
	cmd.Long = `List postgres databases in a branch.

  Returns a list of Postgres databases in the branch.

  Arguments:
    PARENT: The Branch that owns this collection of databases. Format:
      projects/{project_id}/branches/{branch_id}`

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
		c, err := sdkgo.NewClient(ctx, w.Config, postgresv1.NewClient)
		if err != nil {
			return err
		}
		listDatabasesReq.Parent = &args[0]

		if listDatabasesLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listDatabasesLimit)
		}
		if listDatabasesLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listDatabasesLimit)
		}
		items := c.ListDatabasesIter(sdkgo.WithPaginationUserAgent(ctx), listDatabasesReq)
		return cmdio.RenderSeq(cmdio.WithSortedKeys(ctx), items)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listDatabasesModularOverrides {
		fn(cmd, &listDatabasesReq)
	}

	return cmd
}

// start list-endpoints command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listEndpointsOverrides []func(
	*cobra.Command,
	*postgres.ListEndpointsRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listEndpointsModularOverrides []func(
	*cobra.Command,
	*postgresv1.ListEndpointsRequest,
)

func newListEndpoints(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "postgres", newListEndpointsLegacy, newListEndpointsModular)
}

func newListEndpointsLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var listEndpointsReq postgres.ListEndpointsRequest
	// Registered for all paginated methods. Validated at call time in the
	// method-call template. Paginated list methods never have Wait or LRO
	// branches, so the method-call path is always reached.
	var listEndpointsLimit int

	cmd.Flags().IntVar(&listEndpointsReq.PageSize, "page-size", listEndpointsReq.PageSize, `Upper bound for the number of endpoints returned.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listEndpointsLimit, "limit", 0, `Maximum number of results to return.`)

	// Hidden pagination flags (internal API parameters).
	cmd.Flags().StringVar(&listEndpointsReq.PageToken, "page-token", listEndpointsReq.PageToken, `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-endpoints PARENT"
	cmd.Short = `List Endpoints.`
	cmd.Long = `List Endpoints.

  Lists the compute endpoints in the branch, including its read-write endpoint
  and any read-only endpoints.

  Arguments:
    PARENT: The Branch that owns this collection of endpoints. Format:
      projects/{project_id}/branches/{branch_id}`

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

		listEndpointsReq.Parent = args[0]

		response := w.Postgres.ListEndpoints(ctx, listEndpointsReq)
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

	var listEndpointsReq postgresv1.ListEndpointsRequest
	var listEndpointsLimit int
	flags.PtrVar(cmd.Flags(), &listEndpointsReq.PageSize, "page-size", `Upper bound for the number of endpoints returned.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listEndpointsLimit, "limit", 0, `Maximum number of results to return.`)
	flags.PtrVar(cmd.Flags(), &listEndpointsReq.PageToken, "page-token", `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-endpoints PARENT"
	cmd.Short = `List Endpoints.`
	cmd.Long = `List Endpoints.

  Lists the compute endpoints in the branch, including its read-write endpoint
  and any read-only endpoints.

  Arguments:
    PARENT: The Branch that owns this collection of endpoints. Format:
      projects/{project_id}/branches/{branch_id}`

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
		c, err := sdkgo.NewClient(ctx, w.Config, postgresv1.NewClient)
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

// start list-migrations command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listMigrationsOverrides []func(
	*cobra.Command,
	*postgres.ListMigrationsRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listMigrationsModularOverrides []func(
	*cobra.Command,
	*postgresv1.ListMigrationsRequest,
)

func newListMigrations(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "postgres", newListMigrationsLegacy, newListMigrationsModular)
}

func newListMigrationsLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var listMigrationsReq postgres.ListMigrationsRequest
	// Registered for all paginated methods. Validated at call time in the
	// method-call template. Paginated list methods never have Wait or LRO
	// branches, so the method-call path is always reached.
	var listMigrationsLimit int

	cmd.Flags().IntVar(&listMigrationsReq.PageSize, "page-size", listMigrationsReq.PageSize, `The maximum number of migrations to return.`)
	cmd.Flags().BoolVar(&listMigrationsReq.ShowDeleted, "show-deleted", listMigrationsReq.ShowDeleted, `Whether to include soft-deleted migrations in the response.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listMigrationsLimit, "limit", 0, `Maximum number of results to return.`)

	// Hidden pagination flags (internal API parameters).
	cmd.Flags().StringVar(&listMigrationsReq.PageToken, "page-token", listMigrationsReq.PageToken, `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-migrations"
	cmd.Short = `*Beta* List migrations.`
	cmd.Long = `This command is in Beta and may change without notice.

List migrations.

  Lists migrations in the workspace.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(0)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		response := w.Postgres.ListMigrations(ctx, listMigrationsReq)
		if listMigrationsLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listMigrationsLimit)
		}
		if listMigrationsLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listMigrationsLimit)
		}

		return cmdio.RenderIterator(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listMigrationsOverrides {
		fn(cmd, &listMigrationsReq)
	}

	return cmd
}

func newListMigrationsModular() *cobra.Command {
	cmd := &cobra.Command{}

	var listMigrationsReq postgresv1.ListMigrationsRequest
	var listMigrationsLimit int
	flags.PtrVar(cmd.Flags(), &listMigrationsReq.PageSize, "page-size", `The maximum number of migrations to return.`)
	flags.PtrVar(cmd.Flags(), &listMigrationsReq.ShowDeleted, "show-deleted", `Whether to include soft-deleted migrations in the response.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listMigrationsLimit, "limit", 0, `Maximum number of results to return.`)
	flags.PtrVar(cmd.Flags(), &listMigrationsReq.PageToken, "page-token", `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-migrations"
	cmd.Short = `*Beta* List migrations.`
	cmd.Long = `This command is in Beta and may change without notice.

List migrations.

  Lists migrations in the workspace.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(0)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, postgresv1.NewClient)
		if err != nil {
			return err
		}

		if listMigrationsLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listMigrationsLimit)
		}
		if listMigrationsLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listMigrationsLimit)
		}
		items := c.ListMigrationsIter(sdkgo.WithPaginationUserAgent(ctx), listMigrationsReq)
		return cmdio.RenderSeq(cmdio.WithSortedKeys(ctx), items)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listMigrationsModularOverrides {
		fn(cmd, &listMigrationsReq)
	}

	return cmd
}

// start list-projects command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listProjectsOverrides []func(
	*cobra.Command,
	*postgres.ListProjectsRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listProjectsModularOverrides []func(
	*cobra.Command,
	*postgresv1.ListProjectsRequest,
)

func newListProjects(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "postgres", newListProjectsLegacy, newListProjectsModular)
}

func newListProjectsLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var listProjectsReq postgres.ListProjectsRequest
	// Registered for all paginated methods. Validated at call time in the
	// method-call template. Paginated list methods never have Wait or LRO
	// branches, so the method-call path is always reached.
	var listProjectsLimit int

	cmd.Flags().IntVar(&listProjectsReq.PageSize, "page-size", listProjectsReq.PageSize, `The requested number of projects in one page.`)
	cmd.Flags().BoolVar(&listProjectsReq.ShowDeleted, "show-deleted", listProjectsReq.ShowDeleted, `Whether to include soft-deleted projects in the response.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listProjectsLimit, "limit", 0, `Maximum number of results to return.`)

	// Hidden pagination flags (internal API parameters).
	cmd.Flags().StringVar(&listProjectsReq.PageToken, "page-token", listProjectsReq.PageToken, `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-projects"
	cmd.Short = `List Projects.`
	cmd.Long = `List Projects.

  Returns a paginated list of database projects in the workspace that the user
  has permission to access.`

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

		response := w.Postgres.ListProjects(ctx, listProjectsReq)
		if listProjectsLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listProjectsLimit)
		}
		if listProjectsLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listProjectsLimit)
		}

		return cmdio.RenderIterator(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listProjectsOverrides {
		fn(cmd, &listProjectsReq)
	}

	return cmd
}

func newListProjectsModular() *cobra.Command {
	cmd := &cobra.Command{}

	var listProjectsReq postgresv1.ListProjectsRequest
	var listProjectsLimit int
	flags.PtrVar(cmd.Flags(), &listProjectsReq.PageSize, "page-size", `The requested number of projects in one page.`)
	flags.PtrVar(cmd.Flags(), &listProjectsReq.ShowDeleted, "show-deleted", `Whether to include soft-deleted projects in the response.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listProjectsLimit, "limit", 0, `Maximum number of results to return.`)
	flags.PtrVar(cmd.Flags(), &listProjectsReq.PageToken, "page-token", `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-projects"
	cmd.Short = `List Projects.`
	cmd.Long = `List Projects.

  Returns a paginated list of database projects in the workspace that the user
  has permission to access.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, postgresv1.NewClient)
		if err != nil {
			return err
		}

		if listProjectsLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listProjectsLimit)
		}
		if listProjectsLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listProjectsLimit)
		}
		items := c.ListProjectsIter(sdkgo.WithPaginationUserAgent(ctx), listProjectsReq)
		return cmdio.RenderSeq(cmdio.WithSortedKeys(ctx), items)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listProjectsModularOverrides {
		fn(cmd, &listProjectsReq)
	}

	return cmd
}

// start list-roles command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listRolesOverrides []func(
	*cobra.Command,
	*postgres.ListRolesRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listRolesModularOverrides []func(
	*cobra.Command,
	*postgresv1.ListRolesRequest,
)

func newListRoles(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "postgres", newListRolesLegacy, newListRolesModular)
}

func newListRolesLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var listRolesReq postgres.ListRolesRequest
	// Registered for all paginated methods. Validated at call time in the
	// method-call template. Paginated list methods never have Wait or LRO
	// branches, so the method-call path is always reached.
	var listRolesLimit int

	cmd.Flags().IntVar(&listRolesReq.PageSize, "page-size", listRolesReq.PageSize, `Upper bound for items returned.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listRolesLimit, "limit", 0, `Maximum number of results to return.`)

	// Hidden pagination flags (internal API parameters).
	cmd.Flags().StringVar(&listRolesReq.PageToken, "page-token", listRolesReq.PageToken, `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-roles PARENT"
	cmd.Short = `List Postgres Roles for a Branch.`
	cmd.Long = `List Postgres Roles for a Branch.

  Returns a paginated list of Postgres roles in the branch.

  Arguments:
    PARENT: The Branch that owns this collection of roles. Format:
      projects/{project_id}/branches/{branch_id}`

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

		listRolesReq.Parent = args[0]

		response := w.Postgres.ListRoles(ctx, listRolesReq)
		if listRolesLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listRolesLimit)
		}
		if listRolesLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listRolesLimit)
		}

		return cmdio.RenderIterator(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listRolesOverrides {
		fn(cmd, &listRolesReq)
	}

	return cmd
}

func newListRolesModular() *cobra.Command {
	cmd := &cobra.Command{}

	var listRolesReq postgresv1.ListRolesRequest
	var listRolesLimit int
	flags.PtrVar(cmd.Flags(), &listRolesReq.PageSize, "page-size", `Upper bound for items returned.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listRolesLimit, "limit", 0, `Maximum number of results to return.`)
	flags.PtrVar(cmd.Flags(), &listRolesReq.PageToken, "page-token", `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-roles PARENT"
	cmd.Short = `List Postgres Roles for a Branch.`
	cmd.Long = `List Postgres Roles for a Branch.

  Returns a paginated list of Postgres roles in the branch.

  Arguments:
    PARENT: The Branch that owns this collection of roles. Format:
      projects/{project_id}/branches/{branch_id}`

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
		c, err := sdkgo.NewClient(ctx, w.Config, postgresv1.NewClient)
		if err != nil {
			return err
		}
		listRolesReq.Parent = &args[0]

		if listRolesLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listRolesLimit)
		}
		if listRolesLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listRolesLimit)
		}
		items := c.ListRolesIter(sdkgo.WithPaginationUserAgent(ctx), listRolesReq)
		return cmdio.RenderSeq(cmdio.WithSortedKeys(ctx), items)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listRolesModularOverrides {
		fn(cmd, &listRolesReq)
	}

	return cmd
}

// start list-snapshots command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listSnapshotsOverrides []func(
	*cobra.Command,
	*postgres.ListSnapshotsRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listSnapshotsModularOverrides []func(
	*cobra.Command,
	*postgresv1.ListSnapshotsRequest,
)

func newListSnapshots(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "postgres", newListSnapshotsLegacy, newListSnapshotsModular)
}

func newListSnapshotsLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var listSnapshotsReq postgres.ListSnapshotsRequest
	// Registered for all paginated methods. Validated at call time in the
	// method-call template. Paginated list methods never have Wait or LRO
	// branches, so the method-call path is always reached.
	var listSnapshotsLimit int

	cmd.Flags().IntVar(&listSnapshotsReq.PageSize, "page-size", listSnapshotsReq.PageSize, `Maximum number of snapshots to return per page.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listSnapshotsLimit, "limit", 0, `Maximum number of results to return.`)

	// Hidden pagination flags (internal API parameters).
	cmd.Flags().StringVar(&listSnapshotsReq.PageToken, "page-token", listSnapshotsReq.PageToken, `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-snapshots PARENT"
	cmd.Short = `List Snapshots.`
	cmd.Long = `List Snapshots.

  Returns a paginated list of snapshots in the project.

  Arguments:
    PARENT: The project that owns the snapshots. Format: projects/{project_id}`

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

		listSnapshotsReq.Parent = args[0]

		response := w.Postgres.ListSnapshots(ctx, listSnapshotsReq)
		if listSnapshotsLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listSnapshotsLimit)
		}
		if listSnapshotsLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listSnapshotsLimit)
		}

		return cmdio.RenderIterator(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listSnapshotsOverrides {
		fn(cmd, &listSnapshotsReq)
	}

	return cmd
}

func newListSnapshotsModular() *cobra.Command {
	cmd := &cobra.Command{}

	var listSnapshotsReq postgresv1.ListSnapshotsRequest
	var listSnapshotsLimit int
	flags.PtrVar(cmd.Flags(), &listSnapshotsReq.PageSize, "page-size", `Maximum number of snapshots to return per page.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listSnapshotsLimit, "limit", 0, `Maximum number of results to return.`)
	flags.PtrVar(cmd.Flags(), &listSnapshotsReq.PageToken, "page-token", `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-snapshots PARENT"
	cmd.Short = `List Snapshots.`
	cmd.Long = `List Snapshots.

  Returns a paginated list of snapshots in the project.

  Arguments:
    PARENT: The project that owns the snapshots. Format: projects/{project_id}`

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
		c, err := sdkgo.NewClient(ctx, w.Config, postgresv1.NewClient)
		if err != nil {
			return err
		}
		listSnapshotsReq.Parent = &args[0]

		if listSnapshotsLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listSnapshotsLimit)
		}
		if listSnapshotsLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listSnapshotsLimit)
		}
		items := c.ListSnapshotsIter(sdkgo.WithPaginationUserAgent(ctx), listSnapshotsReq)
		return cmdio.RenderSeq(cmdio.WithSortedKeys(ctx), items)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listSnapshotsModularOverrides {
		fn(cmd, &listSnapshotsReq)
	}

	return cmd
}

// start reveal-role-password command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var revealRolePasswordOverrides []func(
	*cobra.Command,
	*postgres.RevealRolePasswordRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var revealRolePasswordModularOverrides []func(
	*cobra.Command,
	*postgresv1.RevealRolePasswordRequest,
)

func newRevealRolePassword(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "postgres", newRevealRolePasswordLegacy, newRevealRolePasswordModular)
}

func newRevealRolePasswordLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var revealRolePasswordReq postgres.RevealRolePasswordRequest

	cmd.Use = "reveal-role-password NAME"
	cmd.Short = `Reveal a Postgres Role password.`
	cmd.Long = `Reveal a Postgres Role password.

  Reveals the current password for a password-authenticated Postgres role.

  Arguments:
    NAME: The full resource path of the role whose password should be revealed.
      Format: projects/{project_id}/branches/{branch_id}/roles/{role_id}`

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

		revealRolePasswordReq.Name = args[0]

		response, err := w.Postgres.RevealRolePassword(ctx, revealRolePasswordReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range revealRolePasswordOverrides {
		fn(cmd, &revealRolePasswordReq)
	}

	return cmd
}

func newRevealRolePasswordModular() *cobra.Command {
	cmd := &cobra.Command{}

	var revealRolePasswordReq postgresv1.RevealRolePasswordRequest

	cmd.Use = "reveal-role-password NAME"
	cmd.Short = `Reveal a Postgres Role password.`
	cmd.Long = `Reveal a Postgres Role password.

  Reveals the current password for a password-authenticated Postgres role.

  Arguments:
    NAME: The full resource path of the role whose password should be revealed.
      Format: projects/{project_id}/branches/{branch_id}/roles/{role_id}`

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
		c, err := sdkgo.NewClient(ctx, w.Config, postgresv1.NewClient)
		if err != nil {
			return err
		}
		revealRolePasswordReq.Name = &args[0]

		response, err := c.RevealRolePassword(ctx, revealRolePasswordReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range revealRolePasswordModularOverrides {
		fn(cmd, &revealRolePasswordReq)
	}

	return cmd
}

// start start-migration command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var startMigrationOverrides []func(
	*cobra.Command,
	*postgres.StartMigrationRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var startMigrationModularOverrides []func(
	*cobra.Command,
	*postgresv1.StartMigrationRequest,
)

func newStartMigration(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "postgres", newStartMigrationLegacy, newStartMigrationModular)
}

func newStartMigrationLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var startMigrationReq postgres.StartMigrationRequest

	var startMigrationSkipWait bool
	var startMigrationTimeout time.Duration

	cmd.Flags().BoolVar(&startMigrationSkipWait, "no-wait", startMigrationSkipWait, `do not wait to reach DONE state`)
	cmd.Flags().DurationVar(&startMigrationTimeout, "timeout", 0, `maximum amount of time to reach DONE state`)

	cmd.Use = "start-migration NAME"
	cmd.Short = `*Beta* Start a migration.`
	cmd.Long = `This command is in Beta and may change without notice.

Start a migration.

  Starts the assessed migration named in the request, moving it from
  READY_TO_START into execution. Its first phase, SCHEMA_LOAD, creates the
  target databases, roles, and schema on the migration's target Lakebase branch
  without copying any table data, ahead of INITIAL_DATA_LOAD.

  This is a long-running operation. By default, the command waits for the
  operation to complete. Use --no-wait to return immediately with the raw
  operation details. The operation's 'name' field can then be used to poll for
  completion using the get-operation command.

  Arguments:
    NAME: Required. The migration resource name, in the format
      migrations/{migration}.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		startMigrationReq.Name = args[0]

		// Determine which mode to execute based on flags.
		switch {
		case startMigrationSkipWait:
			wait, err := w.Postgres.StartMigration(ctx, startMigrationReq)
			if err != nil {
				return err
			}

			// Return operation immediately without waiting.
			operation, err := w.Postgres.GetOperation(ctx, postgres.GetOperationRequest{
				Name: wait.Name(),
			})
			if err != nil {
				return err
			}
			return cmdio.Render(ctx, operation)

		default:
			wait, err := w.Postgres.StartMigration(ctx, startMigrationReq)
			if err != nil {
				return err
			}

			// Show spinner while waiting for completion.
			sp := cmdio.NewSpinner(ctx)
			sp.Update("Waiting for start-migration to complete...")

			// Wait for completion.
			opts := api.WithTimeout(startMigrationTimeout)
			response, err := wait.Wait(ctx, opts)
			if err != nil {
				return err
			}
			sp.Close()
			return cmdio.Render(ctx, response)
		}
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range startMigrationOverrides {
		fn(cmd, &startMigrationReq)
	}

	return cmd
}

func newStartMigrationModular() *cobra.Command {
	cmd := &cobra.Command{}

	var startMigrationReq postgresv1.StartMigrationRequest

	var startMigrationSkipWait bool
	var startMigrationTimeout time.Duration

	cmd.Flags().BoolVar(&startMigrationSkipWait, "no-wait", startMigrationSkipWait, `do not wait to reach DONE state`)
	cmd.Flags().DurationVar(&startMigrationTimeout, "timeout", 0, `maximum amount of time to reach DONE state`)

	cmd.Use = "start-migration NAME"
	cmd.Short = `*Beta* Start a migration.`
	cmd.Long = `This command is in Beta and may change without notice.

Start a migration.

  Starts the assessed migration named in the request, moving it from
  READY_TO_START into execution. Its first phase, SCHEMA_LOAD, creates the
  target databases, roles, and schema on the migration's target Lakebase branch
  without copying any table data, ahead of INITIAL_DATA_LOAD.

  This is a long-running operation. By default, the command waits for the
  operation to complete. Use --no-wait to return immediately with the raw
  operation details. The operation's 'name' field can then be used to poll for
  completion using the get-operation command.

  Arguments:
    NAME: Required. The migration resource name, in the format
      migrations/{migration}.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, postgresv1.NewClient)
		if err != nil {
			return err
		}
		startMigrationReq.Name = &args[0]

		wait, err := c.StartMigration(ctx, startMigrationReq)
		if err != nil {
			return err
		}
		if startMigrationSkipWait {
			operation, err := c.GetOperation(ctx, postgresv1.GetOperationRequest{
				Name: wait.Name(),
			})
			if err != nil {
				return err
			}
			return sdkgo.RenderOperation(ctx, operation)
		}
		response, err := sdkgo.WaitOperation(ctx, "start-migration", startMigrationTimeout, wait.Wait)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range startMigrationModularOverrides {
		fn(cmd, &startMigrationReq)
	}

	return cmd
}

// start undelete-branch command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var undeleteBranchOverrides []func(
	*cobra.Command,
	*postgres.UndeleteBranchRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var undeleteBranchModularOverrides []func(
	*cobra.Command,
	*postgresv1.UndeleteBranchRequest,
)

func newUndeleteBranch(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "postgres", newUndeleteBranchLegacy, newUndeleteBranchModular)
}

func newUndeleteBranchLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var undeleteBranchReq postgres.UndeleteBranchRequest

	var undeleteBranchSkipWait bool
	var undeleteBranchTimeout time.Duration

	cmd.Flags().BoolVar(&undeleteBranchSkipWait, "no-wait", undeleteBranchSkipWait, `do not wait to reach DONE state`)
	cmd.Flags().DurationVar(&undeleteBranchTimeout, "timeout", 0, `maximum amount of time to reach DONE state`)

	cmd.Use = "undelete-branch NAME"
	cmd.Short = `Undelete a Branch.`
	cmd.Long = `Undelete a Branch.

  Undeletes the specified database branch.

  This is a long-running operation. By default, the command waits for the
  operation to complete. Use --no-wait to return immediately with the raw
  operation details. The operation's 'name' field can then be used to poll for
  completion using the get-operation command.

  Arguments:
    NAME: The full resource path of the branch to undelete. Format:
      projects/{project_id}/branches/{branch_id}`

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

		undeleteBranchReq.Name = args[0]

		// Determine which mode to execute based on flags.
		switch {
		case undeleteBranchSkipWait:
			wait, err := w.Postgres.UndeleteBranch(ctx, undeleteBranchReq)
			if err != nil {
				return err
			}

			// Return operation immediately without waiting.
			operation, err := w.Postgres.GetOperation(ctx, postgres.GetOperationRequest{
				Name: wait.Name(),
			})
			if err != nil {
				return err
			}
			return cmdio.Render(ctx, operation)

		default:
			wait, err := w.Postgres.UndeleteBranch(ctx, undeleteBranchReq)
			if err != nil {
				return err
			}

			// Show spinner while waiting for completion.
			sp := cmdio.NewSpinner(ctx)
			sp.Update("Waiting for undelete-branch to complete...")

			// Wait for completion.
			opts := api.WithTimeout(undeleteBranchTimeout)

			err = wait.Wait(ctx, opts)
			if err != nil {
				return err
			}
			sp.Close()
			return nil
		}
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range undeleteBranchOverrides {
		fn(cmd, &undeleteBranchReq)
	}

	return cmd
}

func newUndeleteBranchModular() *cobra.Command {
	cmd := &cobra.Command{}

	var undeleteBranchReq postgresv1.UndeleteBranchRequest

	var undeleteBranchSkipWait bool
	var undeleteBranchTimeout time.Duration

	cmd.Flags().BoolVar(&undeleteBranchSkipWait, "no-wait", undeleteBranchSkipWait, `do not wait to reach DONE state`)
	cmd.Flags().DurationVar(&undeleteBranchTimeout, "timeout", 0, `maximum amount of time to reach DONE state`)

	cmd.Use = "undelete-branch NAME"
	cmd.Short = `Undelete a Branch.`
	cmd.Long = `Undelete a Branch.

  Undeletes the specified database branch.

  This is a long-running operation. By default, the command waits for the
  operation to complete. Use --no-wait to return immediately with the raw
  operation details. The operation's 'name' field can then be used to poll for
  completion using the get-operation command.

  Arguments:
    NAME: The full resource path of the branch to undelete. Format:
      projects/{project_id}/branches/{branch_id}`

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
		c, err := sdkgo.NewClient(ctx, w.Config, postgresv1.NewClient)
		if err != nil {
			return err
		}
		undeleteBranchReq.Name = &args[0]

		wait, err := c.UndeleteBranch(ctx, undeleteBranchReq)
		if err != nil {
			return err
		}
		if undeleteBranchSkipWait {
			operation, err := c.GetOperation(ctx, postgresv1.GetOperationRequest{
				Name: wait.Name(),
			})
			if err != nil {
				return err
			}
			return sdkgo.RenderOperation(ctx, operation)
		}
		return sdkgo.WaitOperationDone(ctx, "undelete-branch", undeleteBranchTimeout, wait.Wait)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range undeleteBranchModularOverrides {
		fn(cmd, &undeleteBranchReq)
	}

	return cmd
}

// start undelete-migration command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var undeleteMigrationOverrides []func(
	*cobra.Command,
	*postgres.UndeleteMigrationRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var undeleteMigrationModularOverrides []func(
	*cobra.Command,
	*postgresv1.UndeleteMigrationRequest,
)

func newUndeleteMigration(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "postgres", newUndeleteMigrationLegacy, newUndeleteMigrationModular)
}

func newUndeleteMigrationLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var undeleteMigrationReq postgres.UndeleteMigrationRequest

	var undeleteMigrationSkipWait bool
	var undeleteMigrationTimeout time.Duration

	cmd.Flags().BoolVar(&undeleteMigrationSkipWait, "no-wait", undeleteMigrationSkipWait, `do not wait to reach DONE state`)
	cmd.Flags().DurationVar(&undeleteMigrationTimeout, "timeout", 0, `maximum amount of time to reach DONE state`)

	cmd.Use = "undelete-migration NAME"
	cmd.Short = `*Beta* Undelete a migration.`
	cmd.Long = `This command is in Beta and may change without notice.

Undelete a migration.

  Restores a soft-deleted migration before it is permanently purged.

  This is a long-running operation. By default, the command waits for the
  operation to complete. Use --no-wait to return immediately with the raw
  operation details. The operation's 'name' field can then be used to poll for
  completion using the get-operation command.

  Arguments:
    NAME: Required. The migration resource name, in the format
      migrations/{migration}.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		undeleteMigrationReq.Name = args[0]

		// Determine which mode to execute based on flags.
		switch {
		case undeleteMigrationSkipWait:
			wait, err := w.Postgres.UndeleteMigration(ctx, undeleteMigrationReq)
			if err != nil {
				return err
			}

			// Return operation immediately without waiting.
			operation, err := w.Postgres.GetOperation(ctx, postgres.GetOperationRequest{
				Name: wait.Name(),
			})
			if err != nil {
				return err
			}
			return cmdio.Render(ctx, operation)

		default:
			wait, err := w.Postgres.UndeleteMigration(ctx, undeleteMigrationReq)
			if err != nil {
				return err
			}

			// Show spinner while waiting for completion.
			sp := cmdio.NewSpinner(ctx)
			sp.Update("Waiting for undelete-migration to complete...")

			// Wait for completion.
			opts := api.WithTimeout(undeleteMigrationTimeout)
			response, err := wait.Wait(ctx, opts)
			if err != nil {
				return err
			}
			sp.Close()
			return cmdio.Render(ctx, response)
		}
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range undeleteMigrationOverrides {
		fn(cmd, &undeleteMigrationReq)
	}

	return cmd
}

func newUndeleteMigrationModular() *cobra.Command {
	cmd := &cobra.Command{}

	var undeleteMigrationReq postgresv1.UndeleteMigrationRequest

	var undeleteMigrationSkipWait bool
	var undeleteMigrationTimeout time.Duration

	cmd.Flags().BoolVar(&undeleteMigrationSkipWait, "no-wait", undeleteMigrationSkipWait, `do not wait to reach DONE state`)
	cmd.Flags().DurationVar(&undeleteMigrationTimeout, "timeout", 0, `maximum amount of time to reach DONE state`)

	cmd.Use = "undelete-migration NAME"
	cmd.Short = `*Beta* Undelete a migration.`
	cmd.Long = `This command is in Beta and may change without notice.

Undelete a migration.

  Restores a soft-deleted migration before it is permanently purged.

  This is a long-running operation. By default, the command waits for the
  operation to complete. Use --no-wait to return immediately with the raw
  operation details. The operation's 'name' field can then be used to poll for
  completion using the get-operation command.

  Arguments:
    NAME: Required. The migration resource name, in the format
      migrations/{migration}.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, postgresv1.NewClient)
		if err != nil {
			return err
		}
		undeleteMigrationReq.Name = &args[0]

		wait, err := c.UndeleteMigration(ctx, undeleteMigrationReq)
		if err != nil {
			return err
		}
		if undeleteMigrationSkipWait {
			operation, err := c.GetOperation(ctx, postgresv1.GetOperationRequest{
				Name: wait.Name(),
			})
			if err != nil {
				return err
			}
			return sdkgo.RenderOperation(ctx, operation)
		}
		response, err := sdkgo.WaitOperation(ctx, "undelete-migration", undeleteMigrationTimeout, wait.Wait)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range undeleteMigrationModularOverrides {
		fn(cmd, &undeleteMigrationReq)
	}

	return cmd
}

// start undelete-project command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var undeleteProjectOverrides []func(
	*cobra.Command,
	*postgres.UndeleteProjectRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var undeleteProjectModularOverrides []func(
	*cobra.Command,
	*postgresv1.UndeleteProjectRequest,
)

func newUndeleteProject(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "postgres", newUndeleteProjectLegacy, newUndeleteProjectModular)
}

func newUndeleteProjectLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var undeleteProjectReq postgres.UndeleteProjectRequest

	var undeleteProjectSkipWait bool
	var undeleteProjectTimeout time.Duration

	cmd.Flags().BoolVar(&undeleteProjectSkipWait, "no-wait", undeleteProjectSkipWait, `do not wait to reach DONE state`)
	cmd.Flags().DurationVar(&undeleteProjectTimeout, "timeout", 0, `maximum amount of time to reach DONE state`)

	cmd.Use = "undelete-project NAME"
	cmd.Short = `*Beta* Undelete a Project.`
	cmd.Long = `This command is in Beta and may change without notice.

Undelete a Project.

  Restores a soft-deleted project together with its branches and their data,
  compute endpoints, Postgres databases and roles, project settings, and
  permissions. A project can be restored until its purge_time; after that it
  is permanently deleted and cannot be recovered.

  This is a long-running operation. By default, the command waits for the
  operation to complete. Use --no-wait to return immediately with the raw
  operation details. The operation's 'name' field can then be used to poll for
  completion using the get-operation command.

  Arguments:
    NAME: The full resource path of the project to undelete. Format:
      projects/{project_id}`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		undeleteProjectReq.Name = args[0]

		// Determine which mode to execute based on flags.
		switch {
		case undeleteProjectSkipWait:
			wait, err := w.Postgres.UndeleteProject(ctx, undeleteProjectReq)
			if err != nil {
				return err
			}

			// Return operation immediately without waiting.
			operation, err := w.Postgres.GetOperation(ctx, postgres.GetOperationRequest{
				Name: wait.Name(),
			})
			if err != nil {
				return err
			}
			return cmdio.Render(ctx, operation)

		default:
			wait, err := w.Postgres.UndeleteProject(ctx, undeleteProjectReq)
			if err != nil {
				return err
			}

			// Show spinner while waiting for completion.
			sp := cmdio.NewSpinner(ctx)
			sp.Update("Waiting for undelete-project to complete...")

			// Wait for completion.
			opts := api.WithTimeout(undeleteProjectTimeout)

			err = wait.Wait(ctx, opts)
			if err != nil {
				return err
			}
			sp.Close()
			return nil
		}
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range undeleteProjectOverrides {
		fn(cmd, &undeleteProjectReq)
	}

	return cmd
}

func newUndeleteProjectModular() *cobra.Command {
	cmd := &cobra.Command{}

	var undeleteProjectReq postgresv1.UndeleteProjectRequest

	var undeleteProjectSkipWait bool
	var undeleteProjectTimeout time.Duration

	cmd.Flags().BoolVar(&undeleteProjectSkipWait, "no-wait", undeleteProjectSkipWait, `do not wait to reach DONE state`)
	cmd.Flags().DurationVar(&undeleteProjectTimeout, "timeout", 0, `maximum amount of time to reach DONE state`)

	cmd.Use = "undelete-project NAME"
	cmd.Short = `*Beta* Undelete a Project.`
	cmd.Long = `This command is in Beta and may change without notice.

Undelete a Project.

  Restores a soft-deleted project together with its branches and their data,
  compute endpoints, Postgres databases and roles, project settings, and
  permissions. A project can be restored until its purge_time; after that it
  is permanently deleted and cannot be recovered.

  This is a long-running operation. By default, the command waits for the
  operation to complete. Use --no-wait to return immediately with the raw
  operation details. The operation's 'name' field can then be used to poll for
  completion using the get-operation command.

  Arguments:
    NAME: The full resource path of the project to undelete. Format:
      projects/{project_id}`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, postgresv1.NewClient)
		if err != nil {
			return err
		}
		undeleteProjectReq.Name = &args[0]

		wait, err := c.UndeleteProject(ctx, undeleteProjectReq)
		if err != nil {
			return err
		}
		if undeleteProjectSkipWait {
			operation, err := c.GetOperation(ctx, postgresv1.GetOperationRequest{
				Name: wait.Name(),
			})
			if err != nil {
				return err
			}
			return sdkgo.RenderOperation(ctx, operation)
		}
		return sdkgo.WaitOperationDone(ctx, "undelete-project", undeleteProjectTimeout, wait.Wait)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range undeleteProjectModularOverrides {
		fn(cmd, &undeleteProjectReq)
	}

	return cmd
}

// start update-branch command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateBranchOverrides []func(
	*cobra.Command,
	*postgres.UpdateBranchRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateBranchModularOverrides []func(
	*cobra.Command,
	*postgresv1.UpdateBranchRequest,
)

func newUpdateBranch() *cobra.Command {
	cmd := &cobra.Command{}

	var updateBranchReq postgres.UpdateBranchRequest
	updateBranchReq.Branch = postgres.Branch{}
	var updateBranchJson flags.JsonFlag

	var updateBranchSkipWait bool
	var updateBranchTimeout time.Duration

	cmd.Flags().BoolVar(&updateBranchSkipWait, "no-wait", updateBranchSkipWait, `do not wait to reach DONE state`)
	cmd.Flags().DurationVar(&updateBranchTimeout, "timeout", 0, `maximum amount of time to reach DONE state`)

	cmd.Flags().Var(&updateBranchJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().StringVar(&updateBranchReq.Branch.Name, "name", updateBranchReq.Branch.Name, `Output only.`)
	// TODO: complex arg: spec
	// TODO: complex arg: status

	cmd.Use = "update-branch NAME UPDATE_MASK"
	cmd.Short = `Update a Branch.`
	cmd.Long = `Update a Branch.

  Updates the specified database branch. You can set this branch as the
  project's default branch, or protect/unprotect it.

  This is a long-running operation. By default, the command waits for the
  operation to complete. Use --no-wait to return immediately with the raw
  operation details. The operation's 'name' field can then be used to poll for
  completion using the get-operation command.

  Arguments:
    NAME: Output only. The full resource path of the branch. Format:
      projects/{project_id}/branches/{branch_id}
    UPDATE_MASK: The list of fields to update.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(2)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		if cmd.Flags().Changed("json") {
			diags := updateBranchJson.Unmarshal(&updateBranchReq.Branch)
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
		updateBranchReq.Name = args[0]
		if args[1] != "" {
			updateMaskArray := strings.Split(args[1], ",")
			updateBranchReq.UpdateMask = *fieldmask.New(updateMaskArray)
		}

		// Determine which mode to execute based on flags.
		switch {
		case updateBranchSkipWait:
			wait, err := w.Postgres.UpdateBranch(ctx, updateBranchReq)
			if err != nil {
				return err
			}

			// Return operation immediately without waiting.
			operation, err := w.Postgres.GetOperation(ctx, postgres.GetOperationRequest{
				Name: wait.Name(),
			})
			if err != nil {
				return err
			}
			return cmdio.Render(ctx, operation)

		default:
			wait, err := w.Postgres.UpdateBranch(ctx, updateBranchReq)
			if err != nil {
				return err
			}

			// Show spinner while waiting for completion.
			sp := cmdio.NewSpinner(ctx)
			sp.Update("Waiting for update-branch to complete...")

			// Wait for completion.
			opts := api.WithTimeout(updateBranchTimeout)
			response, err := wait.Wait(ctx, opts)
			if err != nil {
				return err
			}
			sp.Close()
			return cmdio.Render(ctx, response)
		}
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range updateBranchOverrides {
		fn(cmd, &updateBranchReq)
	}

	return cmd
}

// start update-data-api command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateDataApiOverrides []func(
	*cobra.Command,
	*postgres.UpdateDataApiRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateDataApiModularOverrides []func(
	*cobra.Command,
	*postgresv1.UpdateDataApiRequest,
)

func newUpdateDataApi() *cobra.Command {
	cmd := &cobra.Command{}

	var updateDataApiReq postgres.UpdateDataApiRequest
	updateDataApiReq.DataApi = postgres.DataApi{}
	var updateDataApiJson flags.JsonFlag

	var updateDataApiSkipWait bool
	var updateDataApiTimeout time.Duration

	cmd.Flags().BoolVar(&updateDataApiSkipWait, "no-wait", updateDataApiSkipWait, `do not wait to reach DONE state`)
	cmd.Flags().DurationVar(&updateDataApiTimeout, "timeout", 0, `maximum amount of time to reach DONE state`)

	cmd.Flags().Var(&updateDataApiJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().StringVar(&updateDataApiReq.DataApi.Name, "name", updateDataApiReq.DataApi.Name, `Resource name: projects/{project_id}/branches/{branch_id}/databases/{database_id}/data-api.`)
	// TODO: complex arg: spec
	// TODO: complex arg: status

	cmd.Use = "update-data-api NAME UPDATE_MASK"
	cmd.Short = `Update Data API configuration.`
	cmd.Long = `Update Data API configuration.

  Update Data API configuration for a database.

  This is a long-running operation. By default, the command waits for the
  operation to complete. Use --no-wait to return immediately with the raw
  operation details. The operation's 'name' field can then be used to poll for
  completion using the get-operation command.

  Arguments:
    NAME: Resource name:
      projects/{project_id}/branches/{branch_id}/databases/{database_id}/data-api
    UPDATE_MASK: The list of fields to update.`

	// This command is being previewed; hide from help output.
	cmd.Hidden = true

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PRIVATE_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Private Preview"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(2)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		if cmd.Flags().Changed("json") {
			diags := updateDataApiJson.Unmarshal(&updateDataApiReq.DataApi)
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
		updateDataApiReq.Name = args[0]
		if args[1] != "" {
			updateMaskArray := strings.Split(args[1], ",")
			updateDataApiReq.UpdateMask = *fieldmask.New(updateMaskArray)
		}

		// Determine which mode to execute based on flags.
		switch {
		case updateDataApiSkipWait:
			wait, err := w.Postgres.UpdateDataApi(ctx, updateDataApiReq)
			if err != nil {
				return err
			}

			// Return operation immediately without waiting.
			operation, err := w.Postgres.GetOperation(ctx, postgres.GetOperationRequest{
				Name: wait.Name(),
			})
			if err != nil {
				return err
			}
			return cmdio.Render(ctx, operation)

		default:
			wait, err := w.Postgres.UpdateDataApi(ctx, updateDataApiReq)
			if err != nil {
				return err
			}

			// Show spinner while waiting for completion.
			sp := cmdio.NewSpinner(ctx)
			sp.Update("Waiting for update-data-api to complete...")

			// Wait for completion.
			opts := api.WithTimeout(updateDataApiTimeout)
			response, err := wait.Wait(ctx, opts)
			if err != nil {
				return err
			}
			sp.Close()
			return cmdio.Render(ctx, response)
		}
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range updateDataApiOverrides {
		fn(cmd, &updateDataApiReq)
	}

	return cmd
}

// start update-database command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateDatabaseOverrides []func(
	*cobra.Command,
	*postgres.UpdateDatabaseRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateDatabaseModularOverrides []func(
	*cobra.Command,
	*postgresv1.UpdateDatabaseRequest,
)

func newUpdateDatabase() *cobra.Command {
	cmd := &cobra.Command{}

	var updateDatabaseReq postgres.UpdateDatabaseRequest
	updateDatabaseReq.Database = postgres.Database{}
	var updateDatabaseJson flags.JsonFlag

	var updateDatabaseSkipWait bool
	var updateDatabaseTimeout time.Duration

	cmd.Flags().BoolVar(&updateDatabaseSkipWait, "no-wait", updateDatabaseSkipWait, `do not wait to reach DONE state`)
	cmd.Flags().DurationVar(&updateDatabaseTimeout, "timeout", 0, `maximum amount of time to reach DONE state`)

	cmd.Flags().Var(&updateDatabaseJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().StringVar(&updateDatabaseReq.Database.Name, "name", updateDatabaseReq.Database.Name, `The resource name of the database.`)
	// TODO: complex arg: spec
	// TODO: complex arg: status

	cmd.Use = "update-database NAME UPDATE_MASK"
	cmd.Short = `Update a Database.`
	cmd.Long = `Update a Database.

  Updates the specified Postgres database. Only the fields named in
  update_mask change.

  This is a long-running operation. By default, the command waits for the
  operation to complete. Use --no-wait to return immediately with the raw
  operation details. The operation's 'name' field can then be used to poll for
  completion using the get-operation command.

  Arguments:
    NAME: The resource name of the database. Format:
      projects/{project_id}/branches/{branch_id}/databases/{database_id}
    UPDATE_MASK: The list of fields to update. The updatable fields are spec.role and
      spec.postgres_database.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(2)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		if cmd.Flags().Changed("json") {
			diags := updateDatabaseJson.Unmarshal(&updateDatabaseReq.Database)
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
		updateDatabaseReq.Name = args[0]
		if args[1] != "" {
			updateMaskArray := strings.Split(args[1], ",")
			updateDatabaseReq.UpdateMask = *fieldmask.New(updateMaskArray)
		}

		// Determine which mode to execute based on flags.
		switch {
		case updateDatabaseSkipWait:
			wait, err := w.Postgres.UpdateDatabase(ctx, updateDatabaseReq)
			if err != nil {
				return err
			}

			// Return operation immediately without waiting.
			operation, err := w.Postgres.GetOperation(ctx, postgres.GetOperationRequest{
				Name: wait.Name(),
			})
			if err != nil {
				return err
			}
			return cmdio.Render(ctx, operation)

		default:
			wait, err := w.Postgres.UpdateDatabase(ctx, updateDatabaseReq)
			if err != nil {
				return err
			}

			// Show spinner while waiting for completion.
			sp := cmdio.NewSpinner(ctx)
			sp.Update("Waiting for update-database to complete...")

			// Wait for completion.
			opts := api.WithTimeout(updateDatabaseTimeout)
			response, err := wait.Wait(ctx, opts)
			if err != nil {
				return err
			}
			sp.Close()
			return cmdio.Render(ctx, response)
		}
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range updateDatabaseOverrides {
		fn(cmd, &updateDatabaseReq)
	}

	return cmd
}

// start update-endpoint command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateEndpointOverrides []func(
	*cobra.Command,
	*postgres.UpdateEndpointRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateEndpointModularOverrides []func(
	*cobra.Command,
	*postgresv1.UpdateEndpointRequest,
)

func newUpdateEndpoint() *cobra.Command {
	cmd := &cobra.Command{}

	var updateEndpointReq postgres.UpdateEndpointRequest
	updateEndpointReq.Endpoint = postgres.Endpoint{}
	var updateEndpointJson flags.JsonFlag

	var updateEndpointSkipWait bool
	var updateEndpointTimeout time.Duration

	cmd.Flags().BoolVar(&updateEndpointSkipWait, "no-wait", updateEndpointSkipWait, `do not wait to reach DONE state`)
	cmd.Flags().DurationVar(&updateEndpointTimeout, "timeout", 0, `maximum amount of time to reach DONE state`)

	cmd.Flags().Var(&updateEndpointJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().StringVar(&updateEndpointReq.Endpoint.Name, "name", updateEndpointReq.Endpoint.Name, `Output only.`)
	// TODO: complex arg: spec
	// TODO: complex arg: status

	cmd.Use = "update-endpoint NAME UPDATE_MASK"
	cmd.Short = `Update an Endpoint.`
	cmd.Long = `Update an Endpoint.

  Updates the configuration of the specified compute endpoint. Only the spec
  fields named in update_mask change, and spec.endpoint_type cannot be
  changed. The endpoint keeps its hostnames across updates, so existing
  connection strings stay valid.

  This is a long-running operation. By default, the command waits for the
  operation to complete. Use --no-wait to return immediately with the raw
  operation details. The operation's 'name' field can then be used to poll for
  completion using the get-operation command.

  Arguments:
    NAME: Output only. The full resource path of the endpoint. Format:
      projects/{project_id}/branches/{branch_id}/endpoints/{endpoint_id}
    UPDATE_MASK: The fields to update, as paths relative to the endpoint, for example
      spec.autoscaling_limit_max_cu. Pass spec to update every field that is
      set in spec. Only fields under spec can be updated. To change the
      suspension setting, include spec.suspension or the specific suspension
      field.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(2)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		if cmd.Flags().Changed("json") {
			diags := updateEndpointJson.Unmarshal(&updateEndpointReq.Endpoint)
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
		updateEndpointReq.Name = args[0]
		if args[1] != "" {
			updateMaskArray := strings.Split(args[1], ",")
			updateEndpointReq.UpdateMask = *fieldmask.New(updateMaskArray)
		}

		// Determine which mode to execute based on flags.
		switch {
		case updateEndpointSkipWait:
			wait, err := w.Postgres.UpdateEndpoint(ctx, updateEndpointReq)
			if err != nil {
				return err
			}

			// Return operation immediately without waiting.
			operation, err := w.Postgres.GetOperation(ctx, postgres.GetOperationRequest{
				Name: wait.Name(),
			})
			if err != nil {
				return err
			}
			return cmdio.Render(ctx, operation)

		default:
			wait, err := w.Postgres.UpdateEndpoint(ctx, updateEndpointReq)
			if err != nil {
				return err
			}

			// Show spinner while waiting for completion.
			sp := cmdio.NewSpinner(ctx)
			sp.Update("Waiting for update-endpoint to complete...")

			// Wait for completion.
			opts := api.WithTimeout(updateEndpointTimeout)
			response, err := wait.Wait(ctx, opts)
			if err != nil {
				return err
			}
			sp.Close()
			return cmdio.Render(ctx, response)
		}
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range updateEndpointOverrides {
		fn(cmd, &updateEndpointReq)
	}

	return cmd
}

// start update-migration command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateMigrationOverrides []func(
	*cobra.Command,
	*postgres.UpdateMigrationRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateMigrationModularOverrides []func(
	*cobra.Command,
	*postgresv1.UpdateMigrationRequest,
)

func newUpdateMigration() *cobra.Command {
	cmd := &cobra.Command{}

	var updateMigrationReq postgres.UpdateMigrationRequest
	updateMigrationReq.Migration = postgres.Migration{}
	var updateMigrationJson flags.JsonFlag

	var updateMigrationSkipWait bool
	var updateMigrationTimeout time.Duration

	cmd.Flags().BoolVar(&updateMigrationSkipWait, "no-wait", updateMigrationSkipWait, `do not wait to reach DONE state`)
	cmd.Flags().DurationVar(&updateMigrationTimeout, "timeout", 0, `maximum amount of time to reach DONE state`)

	cmd.Flags().Var(&updateMigrationJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	// TODO: complex arg: error
	cmd.Flags().StringVar(&updateMigrationReq.Migration.Name, "name", updateMigrationReq.Migration.Name, `The migration resource name, in the format migrations/{migration}.`)
	cmd.Flags().StringVar(&updateMigrationReq.Migration.TargetBranch, "target-branch", updateMigrationReq.Migration.TargetBranch, `The Lakebase branch receiving the migrated databases, in the format projects/{project_id}/branches/{branch_id}.`)

	cmd.Use = "update-migration NAME UPDATE_MASK SOURCE_CONNECTION DATABASE_MAPPINGS MIGRATION_TYPE"
	cmd.Short = `*Beta* Update a migration.`
	cmd.Long = `This command is in Beta and may change without notice.

Update a migration.

  Updates user-owned migration configuration.

  This is a long-running operation. By default, the command waits for the
  operation to complete. Use --no-wait to return immediately with the raw
  operation details. The operation's 'name' field can then be used to poll for
  completion using the get-operation command.

  Arguments:
    NAME: The migration resource name, in the format migrations/{migration}.
    UPDATE_MASK: Required. The fields to update.
    SOURCE_CONNECTION: Required. The name of the Unity Catalog connection (a UC securable name,
      such as my_postgres_connection) used to connect to the source PostgreSQL
      server.
    DATABASE_MAPPINGS: Required. Mappings from source databases to target databases.
    MIGRATION_TYPE: Required. Immutable. The intended migration mode, selected when the
      migration is created.
      Supported values: [MIGRATION_TYPE_ONE_TIME_COPY]`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(2)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, provide only NAME, UPDATE_MASK as positional arguments. Provide 'source_connection', 'database_mappings', 'migration_type' in your JSON input")
			}
			return nil
		}
		check := root.ExactArgs(5)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		if cmd.Flags().Changed("json") {
			diags := updateMigrationJson.Unmarshal(&updateMigrationReq.Migration)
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
		updateMigrationReq.Name = args[0]
		if args[1] != "" {
			updateMaskArray := strings.Split(args[1], ",")
			updateMigrationReq.UpdateMask = *fieldmask.New(updateMaskArray)
		}
		if !cmd.Flags().Changed("json") {
			updateMigrationReq.Migration.SourceConnection = args[2]
		}
		if !cmd.Flags().Changed("json") {
			_, err = fmt.Sscan(args[3], &updateMigrationReq.Migration.DatabaseMappings)
			if err != nil {
				return fmt.Errorf("invalid DATABASE_MAPPINGS: %s", args[3])
			}

		}
		if !cmd.Flags().Changed("json") {
			_, err = fmt.Sscan(args[4], &updateMigrationReq.Migration.MigrationType)
			if err != nil {
				return fmt.Errorf("invalid MIGRATION_TYPE: %s", args[4])
			}

		}

		// Determine which mode to execute based on flags.
		switch {
		case updateMigrationSkipWait:
			wait, err := w.Postgres.UpdateMigration(ctx, updateMigrationReq)
			if err != nil {
				return err
			}

			// Return operation immediately without waiting.
			operation, err := w.Postgres.GetOperation(ctx, postgres.GetOperationRequest{
				Name: wait.Name(),
			})
			if err != nil {
				return err
			}
			return cmdio.Render(ctx, operation)

		default:
			wait, err := w.Postgres.UpdateMigration(ctx, updateMigrationReq)
			if err != nil {
				return err
			}

			// Show spinner while waiting for completion.
			sp := cmdio.NewSpinner(ctx)
			sp.Update("Waiting for update-migration to complete...")

			// Wait for completion.
			opts := api.WithTimeout(updateMigrationTimeout)
			response, err := wait.Wait(ctx, opts)
			if err != nil {
				return err
			}
			sp.Close()
			return cmdio.Render(ctx, response)
		}
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range updateMigrationOverrides {
		fn(cmd, &updateMigrationReq)
	}

	return cmd
}

// start update-project command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateProjectOverrides []func(
	*cobra.Command,
	*postgres.UpdateProjectRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateProjectModularOverrides []func(
	*cobra.Command,
	*postgresv1.UpdateProjectRequest,
)

func newUpdateProject() *cobra.Command {
	cmd := &cobra.Command{}

	var updateProjectReq postgres.UpdateProjectRequest
	updateProjectReq.Project = postgres.Project{}
	var updateProjectJson flags.JsonFlag

	var updateProjectSkipWait bool
	var updateProjectTimeout time.Duration

	cmd.Flags().BoolVar(&updateProjectSkipWait, "no-wait", updateProjectSkipWait, `do not wait to reach DONE state`)
	cmd.Flags().DurationVar(&updateProjectTimeout, "timeout", 0, `maximum amount of time to reach DONE state`)

	cmd.Flags().Var(&updateProjectJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	// TODO: complex arg: initial_branch_spec
	// TODO: complex arg: initial_endpoint_spec
	cmd.Flags().StringVar(&updateProjectReq.Project.Name, "name", updateProjectReq.Project.Name, `Output only.`)
	// TODO: complex arg: spec
	// TODO: complex arg: status

	cmd.Use = "update-project NAME UPDATE_MASK"
	cmd.Short = `Update a Project.`
	cmd.Long = `Update a Project.

  Updates the configuration of the specified database project. Only the fields
  named in update_mask change.

  This is a long-running operation. By default, the command waits for the
  operation to complete. Use --no-wait to return immediately with the raw
  operation details. The operation's 'name' field can then be used to poll for
  completion using the get-operation command.

  Arguments:
    NAME: Output only. The full resource path of the project. Format:
      projects/{project_id}
    UPDATE_MASK: The fields to update, as paths relative to the project, for example
      spec.display_name. Pass * to update every field that is set in the
      request. Only fields under spec can be updated.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(2)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		if cmd.Flags().Changed("json") {
			diags := updateProjectJson.Unmarshal(&updateProjectReq.Project)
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
		updateProjectReq.Name = args[0]
		if args[1] != "" {
			updateMaskArray := strings.Split(args[1], ",")
			updateProjectReq.UpdateMask = *fieldmask.New(updateMaskArray)
		}

		// Determine which mode to execute based on flags.
		switch {
		case updateProjectSkipWait:
			wait, err := w.Postgres.UpdateProject(ctx, updateProjectReq)
			if err != nil {
				return err
			}

			// Return operation immediately without waiting.
			operation, err := w.Postgres.GetOperation(ctx, postgres.GetOperationRequest{
				Name: wait.Name(),
			})
			if err != nil {
				return err
			}
			return cmdio.Render(ctx, operation)

		default:
			wait, err := w.Postgres.UpdateProject(ctx, updateProjectReq)
			if err != nil {
				return err
			}

			// Show spinner while waiting for completion.
			sp := cmdio.NewSpinner(ctx)
			sp.Update("Waiting for update-project to complete...")

			// Wait for completion.
			opts := api.WithTimeout(updateProjectTimeout)
			response, err := wait.Wait(ctx, opts)
			if err != nil {
				return err
			}
			sp.Close()
			return cmdio.Render(ctx, response)
		}
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range updateProjectOverrides {
		fn(cmd, &updateProjectReq)
	}

	return cmd
}

// start update-role command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateRoleOverrides []func(
	*cobra.Command,
	*postgres.UpdateRoleRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateRoleModularOverrides []func(
	*cobra.Command,
	*postgresv1.UpdateRoleRequest,
)

func newUpdateRole() *cobra.Command {
	cmd := &cobra.Command{}

	var updateRoleReq postgres.UpdateRoleRequest
	updateRoleReq.Role = postgres.Role{}
	var updateRoleJson flags.JsonFlag

	var updateRoleSkipWait bool
	var updateRoleTimeout time.Duration

	cmd.Flags().BoolVar(&updateRoleSkipWait, "no-wait", updateRoleSkipWait, `do not wait to reach DONE state`)
	cmd.Flags().DurationVar(&updateRoleTimeout, "timeout", 0, `maximum amount of time to reach DONE state`)

	cmd.Flags().Var(&updateRoleJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().StringVar(&updateRoleReq.Role.Name, "name", updateRoleReq.Role.Name, `Output only.`)
	// TODO: complex arg: spec
	// TODO: complex arg: status

	cmd.Use = "update-role NAME UPDATE_MASK"
	cmd.Short = `Update a Postgres Role for a Branch.`
	cmd.Long = `Update a Postgres Role for a Branch.

  Updates the mutable fields of a Postgres role for a branch.

  The fields spec.identity_type, spec.auth_method, and spec.postgres_role
  are fixed when the role is created. UpdateRole ignores values supplied for
  these fields in the request body and retains their existing values. Explicitly
  naming one of these fields in update_mask returns an INVALID_PARAMETER_VALUE
  error.

  This is a long-running operation. By default, the command waits for the
  operation to complete. Use --no-wait to return immediately with the raw
  operation details. The operation's 'name' field can then be used to poll for
  completion using the get-operation command.

  Arguments:
    NAME: Output only. The full resource path of the role. Format:
      projects/{project_id}/branches/{branch_id}/roles/{role_id}
    UPDATE_MASK: The list of fields to update. Supported fields are
      spec.membership_roles, spec.attributes.createdb,
      spec.attributes.createrole, and spec.attributes.bypassrls.

      spec.identity_type, spec.auth_method, and spec.postgres_role cannot
      be changed. Including an immutable field as an explicit path in
      update_mask returns INVALID_PARAMETER_VALUE. With * or masks containing
      only mutable fields, supplied values for these immutable fields are
      ignored. * by itself selects all supported mutable fields. For this
      mask, all three attributes (createdb, createrole, and bypassrls)
      must be supplied; omitting any returns an INVALID_PARAMETER_VALUE error.
      The * mask replaces membership_roles. Omitting it or supplying an
      empty list clears all memberships, including DATABRICKS_SUPERUSER.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(2)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		if cmd.Flags().Changed("json") {
			diags := updateRoleJson.Unmarshal(&updateRoleReq.Role)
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
		updateRoleReq.Name = args[0]
		if args[1] != "" {
			updateMaskArray := strings.Split(args[1], ",")
			updateRoleReq.UpdateMask = *fieldmask.New(updateMaskArray)
		}

		// Determine which mode to execute based on flags.
		switch {
		case updateRoleSkipWait:
			wait, err := w.Postgres.UpdateRole(ctx, updateRoleReq)
			if err != nil {
				return err
			}

			// Return operation immediately without waiting.
			operation, err := w.Postgres.GetOperation(ctx, postgres.GetOperationRequest{
				Name: wait.Name(),
			})
			if err != nil {
				return err
			}
			return cmdio.Render(ctx, operation)

		default:
			wait, err := w.Postgres.UpdateRole(ctx, updateRoleReq)
			if err != nil {
				return err
			}

			// Show spinner while waiting for completion.
			sp := cmdio.NewSpinner(ctx)
			sp.Update("Waiting for update-role to complete...")

			// Wait for completion.
			opts := api.WithTimeout(updateRoleTimeout)
			response, err := wait.Wait(ctx, opts)
			if err != nil {
				return err
			}
			sp.Close()
			return cmdio.Render(ctx, response)
		}
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range updateRoleOverrides {
		fn(cmd, &updateRoleReq)
	}

	return cmd
}

// start update-snapshot-schedule command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateSnapshotScheduleOverrides []func(
	*cobra.Command,
	*postgres.UpdateSnapshotScheduleRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateSnapshotScheduleModularOverrides []func(
	*cobra.Command,
	*postgresv1.UpdateSnapshotScheduleRequest,
)

func newUpdateSnapshotSchedule() *cobra.Command {
	cmd := &cobra.Command{}

	var updateSnapshotScheduleReq postgres.UpdateSnapshotScheduleRequest
	updateSnapshotScheduleReq.SnapshotSchedule = postgres.SnapshotSchedule{}
	var updateSnapshotScheduleJson flags.JsonFlag

	var updateSnapshotScheduleSkipWait bool
	var updateSnapshotScheduleTimeout time.Duration

	cmd.Flags().BoolVar(&updateSnapshotScheduleSkipWait, "no-wait", updateSnapshotScheduleSkipWait, `do not wait to reach DONE state`)
	cmd.Flags().DurationVar(&updateSnapshotScheduleTimeout, "timeout", 0, `maximum amount of time to reach DONE state`)

	cmd.Flags().Var(&updateSnapshotScheduleJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().StringVar(&updateSnapshotScheduleReq.SnapshotSchedule.Name, "name", updateSnapshotScheduleReq.SnapshotSchedule.Name, `The resource name of the branch's snapshot schedule.`)
	// TODO: array: schedule

	cmd.Use = "update-snapshot-schedule NAME UPDATE_MASK"
	cmd.Short = `Update a Snapshot Schedule.`
	cmd.Long = `Update a Snapshot Schedule.

  Sets the snapshot schedule for a branch. The schedule field is replaced
  wholesale; an empty schedule disables automatic snapshots. The caller needs
  CAN_MANAGE permission on the project.

  This is a long-running operation. By default, the command waits for the
  operation to complete. Use --no-wait to return immediately with the raw
  operation details. The operation's 'name' field can then be used to poll for
  completion using the get-operation command.

  Arguments:
    NAME: The resource name of the branch's snapshot schedule. Format:
      projects/{project_id}/branches/{branch_id}/snapshot-schedule
    UPDATE_MASK: Fields to update. The only updatable path is schedule, which replaces
      the entire set of cadences.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(2)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		if cmd.Flags().Changed("json") {
			diags := updateSnapshotScheduleJson.Unmarshal(&updateSnapshotScheduleReq.SnapshotSchedule)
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
		updateSnapshotScheduleReq.Name = args[0]
		if args[1] != "" {
			updateMaskArray := strings.Split(args[1], ",")
			updateSnapshotScheduleReq.UpdateMask = *fieldmask.New(updateMaskArray)
		}

		// Determine which mode to execute based on flags.
		switch {
		case updateSnapshotScheduleSkipWait:
			wait, err := w.Postgres.UpdateSnapshotSchedule(ctx, updateSnapshotScheduleReq)
			if err != nil {
				return err
			}

			// Return operation immediately without waiting.
			operation, err := w.Postgres.GetOperation(ctx, postgres.GetOperationRequest{
				Name: wait.Name(),
			})
			if err != nil {
				return err
			}
			return cmdio.Render(ctx, operation)

		default:
			wait, err := w.Postgres.UpdateSnapshotSchedule(ctx, updateSnapshotScheduleReq)
			if err != nil {
				return err
			}

			// Show spinner while waiting for completion.
			sp := cmdio.NewSpinner(ctx)
			sp.Update("Waiting for update-snapshot-schedule to complete...")

			// Wait for completion.
			opts := api.WithTimeout(updateSnapshotScheduleTimeout)
			response, err := wait.Wait(ctx, opts)
			if err != nil {
				return err
			}
			sp.Close()
			return cmdio.Render(ctx, response)
		}
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range updateSnapshotScheduleOverrides {
		fn(cmd, &updateSnapshotScheduleReq)
	}

	return cmd
}

// start update-synced-table command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateSyncedTableOverrides []func(
	*cobra.Command,
	*postgres.UpdateSyncedTableRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateSyncedTableModularOverrides []func(
	*cobra.Command,
	*postgresv1.UpdateSyncedTableRequest,
)

func newUpdateSyncedTable() *cobra.Command {
	cmd := &cobra.Command{}

	var updateSyncedTableReq postgres.UpdateSyncedTableRequest
	updateSyncedTableReq.SyncedTable = postgres.SyncedTable{}
	var updateSyncedTableJson flags.JsonFlag

	var updateSyncedTableSkipWait bool
	var updateSyncedTableTimeout time.Duration

	cmd.Flags().BoolVar(&updateSyncedTableSkipWait, "no-wait", updateSyncedTableSkipWait, `do not wait to reach DONE state`)
	cmd.Flags().DurationVar(&updateSyncedTableTimeout, "timeout", 0, `maximum amount of time to reach DONE state`)

	cmd.Flags().Var(&updateSyncedTableJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().StringVar(&updateSyncedTableReq.SyncedTable.Name, "name", updateSyncedTableReq.SyncedTable.Name, `The full resource name of the synced table, where (catalog, schema, table) are the Unity Catalog names of the synced table.`)
	// TODO: complex arg: spec
	// TODO: complex arg: status

	cmd.Use = "update-synced-table NAME UPDATE_MASK"
	cmd.Short = `Update a Synced Table.`
	cmd.Long = `Update a Synced Table.

  This is a long-running operation. By default, the command waits for the
  operation to complete. Use --no-wait to return immediately with the raw
  operation details. The operation's 'name' field can then be used to poll for
  completion using the get-operation command.

  Arguments:
    NAME: The full resource name of the synced table, where (catalog, schema, table)
      are the Unity Catalog names of the synced table.

      Format: "synced_tables/{catalog}.{schema}.{table}".

      For the corresponding source table in Unity Catalog, look for the
      "source_table_full_name" attribute.
    UPDATE_MASK: The list of fields to update. Updatable paths include
      spec.accelerated_sync and *.`

	// This command is being previewed; hide from help output.
	cmd.Hidden = true

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PRIVATE_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Private Preview"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(2)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		if cmd.Flags().Changed("json") {
			diags := updateSyncedTableJson.Unmarshal(&updateSyncedTableReq.SyncedTable)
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
		updateSyncedTableReq.Name = args[0]
		if args[1] != "" {
			updateMaskArray := strings.Split(args[1], ",")
			updateSyncedTableReq.UpdateMask = *fieldmask.New(updateMaskArray)
		}

		// Determine which mode to execute based on flags.
		switch {
		case updateSyncedTableSkipWait:
			wait, err := w.Postgres.UpdateSyncedTable(ctx, updateSyncedTableReq)
			if err != nil {
				return err
			}

			// Return operation immediately without waiting.
			operation, err := w.Postgres.GetOperation(ctx, postgres.GetOperationRequest{
				Name: wait.Name(),
			})
			if err != nil {
				return err
			}
			return cmdio.Render(ctx, operation)

		default:
			wait, err := w.Postgres.UpdateSyncedTable(ctx, updateSyncedTableReq)
			if err != nil {
				return err
			}

			// Show spinner while waiting for completion.
			sp := cmdio.NewSpinner(ctx)
			sp.Update("Waiting for update-synced-table to complete...")

			// Wait for completion.
			opts := api.WithTimeout(updateSyncedTableTimeout)
			response, err := wait.Wait(ctx, opts)
			if err != nil {
				return err
			}
			sp.Close()
			return cmdio.Render(ctx, response)
		}
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range updateSyncedTableOverrides {
		fn(cmd, &updateSyncedTableReq)
	}

	return cmd
}

// end service Postgres
