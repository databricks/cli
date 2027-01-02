// Code generated from OpenAPI specs by Databricks SDK Generator. DO NOT EDIT.

package experiments

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/cli/libs/sdkgo"
	"github.com/databricks/databricks-sdk-go/common/types/fieldmask"
	sdktime "github.com/databricks/databricks-sdk-go/common/types/time"
	"github.com/databricks/databricks-sdk-go/service/ml"
	accessmanagement "github.com/databricks/sdk-go/accessmanagement/v1"
	types "github.com/databricks/sdk-go/core/types"
	experiments "github.com/databricks/sdk-go/experiments/v1"
	"github.com/spf13/cobra"
)

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var cmdOverrides []func(*cobra.Command)

// Spec declares the command for this service.
var Spec = root.CommandSpec{
	Use:     "experiments",
	Short:   `Experiments are the primary unit of organization in MLflow; all MLflow runs belong to an experiment.`,
	GroupID: "ml",
	Build:   buildCommand,
}

func buildCommand(ctx context.Context, cmd *cobra.Command) {
	cmd.Long = `Experiments are the primary unit of organization in MLflow; all MLflow runs
  belong to an experiment. Each experiment lets you visualize, search, and
  compare runs, as well as download run artifacts or metadata for analysis in
  other tools. Experiments are maintained in a Databricks hosted MLflow tracking
  server.

  Experiments are located in the workspace file tree. You manage experiments
  using the same tools you use to manage other workspace objects such as
  folders, notebooks, and libraries.`
	cmd.RunE = root.ReportUnknownSubcommand

	cmd.Annotations = map[string]string{
		"launch_stage":         "GA",
		"launch_stage_display": "GA",
	}

	// Add methods
	cmd.AddCommand(newCancelIssueDetectionRun(ctx))
	cmd.AddCommand(newCreateExperiment(ctx))
	cmd.AddCommand(newCreateIssue(ctx))
	cmd.AddCommand(newCreateLoggedModel(ctx))
	cmd.AddCommand(newCreateRun(ctx))
	cmd.AddCommand(newDeleteExperiment(ctx))
	cmd.AddCommand(newDeleteIssue(ctx))
	cmd.AddCommand(newDeleteLoggedModel(ctx))
	cmd.AddCommand(newDeleteLoggedModelTag(ctx))
	cmd.AddCommand(newDeleteRun(ctx))
	cmd.AddCommand(newDeleteRuns(ctx))
	cmd.AddCommand(newDeleteTag(ctx))
	cmd.AddCommand(newDetectIssues(ctx))
	cmd.AddCommand(newFinalizeLoggedModel(ctx))
	cmd.AddCommand(newGetByName(ctx))
	cmd.AddCommand(newGetExperiment(ctx))
	cmd.AddCommand(newGetHistory(ctx))
	cmd.AddCommand(newGetIssue(ctx))
	cmd.AddCommand(newGetIssueDetectionRun(ctx))
	cmd.AddCommand(newGetLoggedModel(ctx))
	cmd.AddCommand(newGetPermissionLevels(ctx))
	cmd.AddCommand(newGetPermissions(ctx))
	cmd.AddCommand(newGetRun(ctx))
	cmd.AddCommand(newListArtifacts(ctx))
	cmd.AddCommand(newListExperiments(ctx))
	cmd.AddCommand(newLogBatch(ctx))
	cmd.AddCommand(newLogInputs(ctx))
	cmd.AddCommand(newLogLoggedModelParams(ctx))
	cmd.AddCommand(newLogMetric(ctx))
	cmd.AddCommand(newLogModel(ctx))
	cmd.AddCommand(newLogOutputs(ctx))
	cmd.AddCommand(newLogParam(ctx))
	cmd.AddCommand(newRestoreExperiment(ctx))
	cmd.AddCommand(newRestoreRun(ctx))
	cmd.AddCommand(newRestoreRuns(ctx))
	cmd.AddCommand(newSearchExperiments(ctx))
	cmd.AddCommand(newSearchIssues(ctx))
	cmd.AddCommand(newSearchLoggedModels(ctx))
	cmd.AddCommand(newSearchRuns(ctx))
	cmd.AddCommand(newSetExperimentTag(ctx))
	cmd.AddCommand(newSetLoggedModelTags(ctx))
	cmd.AddCommand(newSetPermissions(ctx))
	cmd.AddCommand(newSetTag(ctx))
	cmd.AddCommand(newUpdateExperiment(ctx))
	cmd.AddCommand(newUpdateIssue())
	cmd.AddCommand(newUpdatePermissions(ctx))
	cmd.AddCommand(newUpdateRun(ctx))

	// Apply optional overrides to this command.
	for _, fn := range cmdOverrides {
		fn(cmd)
	}
}

// start cancel-issue-detection-run command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var cancelIssueDetectionRunOverrides []func(
	*cobra.Command,
	*ml.CancelIssueDetectionRunRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var cancelIssueDetectionRunModularOverrides []func(
	*cobra.Command,
	*experiments.CancelIssueDetectionRunRequest,
)

func newCancelIssueDetectionRun(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "experiments", newCancelIssueDetectionRunLegacy, newCancelIssueDetectionRunModular)
}

func newCancelIssueDetectionRunLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var cancelIssueDetectionRunReq ml.CancelIssueDetectionRunRequest

	cmd.Use = "cancel-issue-detection-run NAME"
	cmd.Short = `*Beta* Cancel an issue detection run.`
	cmd.Long = `This command is in Beta and may change without notice.

Cancel an issue detection run.

  Cancels an issue detection run that is running, whoever started it, and
  returns the run. The caller needs CAN_EDIT on the experiment. The run stops
  once its agent's session ends, which can take a moment; Issues it filed before
  then are kept. Cancelling a run that has already ended returns it unchanged.

  Arguments:
    NAME: The run to cancel, as
      experiments/{experiment}/issue-detection-runs/{job_run_id}, where
      {experiment} is the experiment ID and {job_run_id} is the run's Jobs
      run ID. For example,
      experiments/1234567890/issue-detection-runs/987654321.`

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

		cancelIssueDetectionRunReq.Name = args[0]

		response, err := w.Experiments.CancelIssueDetectionRun(ctx, cancelIssueDetectionRunReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range cancelIssueDetectionRunOverrides {
		fn(cmd, &cancelIssueDetectionRunReq)
	}

	return cmd
}

func newCancelIssueDetectionRunModular() *cobra.Command {
	cmd := &cobra.Command{}

	var cancelIssueDetectionRunReq experiments.CancelIssueDetectionRunRequest

	cmd.Use = "cancel-issue-detection-run NAME"
	cmd.Short = `*Beta* Cancel an issue detection run.`
	cmd.Long = `This command is in Beta and may change without notice.

Cancel an issue detection run.

  Cancels an issue detection run that is running, whoever started it, and
  returns the run. The caller needs CAN_EDIT on the experiment. The run stops
  once its agent's session ends, which can take a moment; Issues it filed before
  then are kept. Cancelling a run that has already ended returns it unchanged.

  Arguments:
    NAME: The run to cancel, as
      experiments/{experiment}/issue-detection-runs/{job_run_id}, where
      {experiment} is the experiment ID and {job_run_id} is the run's Jobs
      run ID. For example,
      experiments/1234567890/issue-detection-runs/987654321.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, experiments.NewClient)
		if err != nil {
			return err
		}
		cancelIssueDetectionRunReq.Name = &args[0]

		response, err := c.CancelIssueDetectionRun(ctx, cancelIssueDetectionRunReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range cancelIssueDetectionRunModularOverrides {
		fn(cmd, &cancelIssueDetectionRunReq)
	}

	return cmd
}

// start create-experiment command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createExperimentOverrides []func(
	*cobra.Command,
	*ml.CreateExperiment,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createExperimentModularOverrides []func(
	*cobra.Command,
	*experiments.CreateExperimentRequest,
)

func newCreateExperiment(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "experiments", newCreateExperimentLegacy, newCreateExperimentModular)
}

func newCreateExperimentLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var createExperimentReq ml.CreateExperiment
	var createExperimentJson flags.JsonFlag

	cmd.Flags().Var(&createExperimentJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().StringVar(&createExperimentReq.ArtifactLocation, "artifact-location", createExperimentReq.ArtifactLocation, `URI of the location where the artifacts of the experiment's runs are stored, such as a Unity Catalog volume path of the form dbfs:/Volumes/<catalog>/<schema>/<volume>/<path>.`)
	// TODO: array: tags
	// TODO: complex arg: trace_location

	cmd.Use = "create-experiment NAME"
	cmd.Short = `Create experiment.`
	cmd.Long = `Create experiment.

  Creates an experiment with a name. Returns the ID of the newly created
  experiment. Validates that another experiment with the same name does not
  already exist and fails if another experiment with the same name already
  exists.

  Throws RESOURCE_ALREADY_EXISTS if an experiment with the given name exists.
  Note: In some contexts, this error may be remapped to ALREADY_EXISTS. To be
  safe, clients should check for both error codes.

  Arguments:
    NAME: Name of the experiment, as an absolute path in the workspace. Experiments
      cannot be created under /Repos.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(0)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, no positional arguments are allowed. Provide 'name' in your JSON input")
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
			diags := createExperimentJson.Unmarshal(&createExperimentReq)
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
			createExperimentReq.Name = args[0]
		}

		response, err := w.Experiments.CreateExperiment(ctx, createExperimentReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createExperimentOverrides {
		fn(cmd, &createExperimentReq)
	}

	return cmd
}

func newCreateExperimentModular() *cobra.Command {
	cmd := &cobra.Command{}

	var createExperimentReq experiments.CreateExperimentRequest
	var createExperimentJson flags.JsonFlag

	cmd.Flags().Var(&createExperimentJson, "json", `either inline JSON string or @path/to/file.json with request body`)
	flags.PtrVar(cmd.Flags(), &createExperimentReq.ArtifactLocation, "artifact-location", `URI of the location where the artifacts of the experiment's runs are stored, such as a Unity Catalog volume path of the form dbfs:/Volumes/<catalog>/<schema>/<volume>/<path>.`)

	cmd.Use = "create-experiment NAME"
	cmd.Short = `Create experiment.`
	cmd.Long = `Create experiment.

  Creates an experiment with a name. Returns the ID of the newly created
  experiment. Validates that another experiment with the same name does not
  already exist and fails if another experiment with the same name already
  exists.

  Throws RESOURCE_ALREADY_EXISTS if an experiment with the given name exists.
  Note: In some contexts, this error may be remapped to ALREADY_EXISTS. To be
  safe, clients should check for both error codes.

  Arguments:
    NAME: Name of the experiment, as an absolute path in the workspace. Experiments
      cannot be created under /Repos.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(0)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, no positional arguments are allowed. Provide 'name' in your JSON input")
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
		c, err := sdkgo.NewClient(ctx, w.Config, experiments.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&createExperimentJson, &createExperimentReq, &climodMapping, "experiments/v1.CreateExperimentRequest")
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
			createExperimentReq.Name = &args[0]
		}

		// The classic SDK sends a required field that nothing sets as its zero value.
		if createExperimentReq.Name == nil {
			createExperimentReq.Name = new(string)
		}

		response, err := c.CreateExperiment(ctx, createExperimentReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createExperimentModularOverrides {
		fn(cmd, &createExperimentReq)
	}

	return cmd
}

// start create-issue command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createIssueOverrides []func(
	*cobra.Command,
	*ml.CreateIssueRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createIssueModularOverrides []func(
	*cobra.Command,
	*experiments.CreateIssueRequest,
)

func newCreateIssue(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "experiments", newCreateIssueLegacy, newCreateIssueModular)
}

func newCreateIssueLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var createIssueReq ml.CreateIssueRequest
	createIssueReq.Issue = ml.Issue{}
	var createIssueJson flags.JsonFlag

	cmd.Flags().Var(&createIssueJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().StringVar(&createIssueReq.IssueId, "issue-id", createIssueReq.IssueId, `Optional client-chosen ID: iss- followed by 32 lowercase hex digits.`)
	// TODO: array: categories
	cmd.Flags().StringVar(&createIssueReq.Issue.Description, "description", createIssueReq.Issue.Description, `Markdown, at most 32 KiB.`)
	var lastSeenTimeParam string
	cmd.Flags().StringVar(&lastSeenTimeParam, "last-seen-time", lastSeenTimeParam, `The request time of the latest trace the Issue affects.`)
	// TODO: map via StringToStringVar: metadata
	cmd.Flags().StringVar(&createIssueReq.Issue.Name, "name", createIssueReq.Issue.Name, `The Issue's resource name, as experiments/{experiment}/issues/{issue}, where {experiment} is the experiment ID and {issue} is the Issue ID: iss- followed by 32 lowercase hex digits.`)
	cmd.Flags().StringVar(&createIssueReq.Issue.SourceId, "source-id", createIssueReq.Issue.SourceId, `Set once at create.`)
	cmd.Flags().Var(&createIssueReq.Issue.SourceType, "source-type", `Set once at create. Supported values: [ADHOC_RUN, MANUAL, SCHEDULED_RUN, SINGLE_TRACE_ANALYSIS]`)
	cmd.Flags().Var(&createIssueReq.Issue.Status, "status", `Defaults to PENDING on create, and can't be cleared. Supported values: [PENDING, REJECTED, RESOLVED]`)
	// TODO: map via StringToStringVar: tags

	cmd.Use = "create-issue PARENT TITLE SEVERITY"
	cmd.Short = `*Beta* Create an issue.`
	cmd.Long = `This command is in Beta and may change without notice.

Create an issue.

  Creates an issue in an experiment. An experiment can have at most 500 Issues,
  of any status; creating one more fails with RESOURCE_EXHAUSTED, and deleting
  Issues makes room.

  Arguments:
    PARENT: The experiment to create the Issue in, as experiments/{experiment},
      where {experiment} is the experiment ID. For example,
      experiments/1234567890.
    TITLE: Non-empty, at most 250 UTF-8 bytes.
    SEVERITY: Cannot be cleared: an Issue without a severity would match no severity
      filter.
      Supported values: [HIGH, LOW, MEDIUM]`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(1)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, provide only PARENT as positional arguments. Provide 'title', 'severity' in your JSON input")
			}
			return nil
		}
		check := root.ExactArgs(3)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		if cmd.Flags().Changed("json") {
			diags := createIssueJson.Unmarshal(&createIssueReq.Issue)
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
		createIssueReq.Parent = args[0]
		if !cmd.Flags().Changed("json") {
			createIssueReq.Issue.Title = args[1]
		}
		if !cmd.Flags().Changed("json") {
			_, err = fmt.Sscan(args[2], &createIssueReq.Issue.Severity)
			if err != nil {
				return fmt.Errorf("invalid SEVERITY: %s", args[2])
			}

		}

		if lastSeenTimeParam != "" {
			lastSeenTimeBytes := []byte(fmt.Sprintf("\"%s\"", lastSeenTimeParam))
			var lastSeenTimeField sdktime.Time
			err = json.Unmarshal(lastSeenTimeBytes, &lastSeenTimeField)
			if err != nil {
				return fmt.Errorf("invalid LAST_SEEN_TIME: %s", lastSeenTimeParam)
			}
			createIssueReq.Issue.LastSeenTime = &lastSeenTimeField
		}

		response, err := w.Experiments.CreateIssue(ctx, createIssueReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createIssueOverrides {
		fn(cmd, &createIssueReq)
	}

	return cmd
}

func newCreateIssueModular() *cobra.Command {
	cmd := &cobra.Command{}

	var createIssueReq experiments.CreateIssueRequest
	createIssueReq.Issue = &experiments.Issue{}
	var createIssueJson flags.JsonFlag

	cmd.Flags().Var(&createIssueJson, "json", `either inline JSON string or @path/to/file.json with request body`)
	flags.PtrVar(cmd.Flags(), &createIssueReq.IssueId, "issue-id", `Optional client-chosen ID: iss- followed by 32 lowercase hex digits.`)
	flags.PtrVar(cmd.Flags(), &createIssueReq.Issue.Description, "description", `Markdown, at most 32 KiB.`)
	var lastSeenTimeParam string
	cmd.Flags().StringVar(&lastSeenTimeParam, "last-seen-time", lastSeenTimeParam, `The request time of the latest trace the Issue affects.`)
	flags.PtrVar(cmd.Flags(), &createIssueReq.Issue.Name, "name", `The Issue's resource name, as experiments/{experiment}/issues/{issue}, where {experiment} is the experiment ID and {issue} is the Issue ID: iss- followed by 32 lowercase hex digits.`)
	flags.PtrVar(cmd.Flags(), &createIssueReq.Issue.SourceId, "source-id", `Set once at create.`)
	flags.EnumVar(cmd.Flags(), &createIssueReq.Issue.SourceType, "source-type", "IssueSourceType", `Set once at create. Supported values: [ADHOC_RUN, MANUAL, SCHEDULED_RUN, SINGLE_TRACE_ANALYSIS]`, "ADHOC_RUN", "MANUAL", "SCHEDULED_RUN", "SINGLE_TRACE_ANALYSIS")
	flags.EnumVar(cmd.Flags(), &createIssueReq.Issue.Status, "status", "IssueStatus", `Defaults to PENDING on create, and can't be cleared. Supported values: [PENDING, REJECTED, RESOLVED]`, "PENDING", "REJECTED", "RESOLVED")

	cmd.Use = "create-issue PARENT TITLE SEVERITY"
	cmd.Short = `*Beta* Create an issue.`
	cmd.Long = `This command is in Beta and may change without notice.

Create an issue.

  Creates an issue in an experiment. An experiment can have at most 500 Issues,
  of any status; creating one more fails with RESOURCE_EXHAUSTED, and deleting
  Issues makes room.

  Arguments:
    PARENT: The experiment to create the Issue in, as experiments/{experiment},
      where {experiment} is the experiment ID. For example,
      experiments/1234567890.
    TITLE: Non-empty, at most 250 UTF-8 bytes.
    SEVERITY: Cannot be cleared: an Issue without a severity would match no severity
      filter.
      Supported values: [HIGH, LOW, MEDIUM]`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(1)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, provide only PARENT as positional arguments. Provide 'title', 'severity' in your JSON input")
			}
			return nil
		}
		check := root.ExactArgs(3)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, experiments.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&createIssueJson, createIssueReq.Issue, &climodMapping, "experiments/v1.Issue")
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
		createIssueReq.Parent = &args[0]
		if !cmd.Flags().Changed("json") {
			createIssueReq.Issue.Title = &args[1]
		}
		if !cmd.Flags().Changed("json") {
			_, err = fmt.Sscan(args[2], &createIssueReq.Issue.Severity)
			if err != nil {
				return fmt.Errorf("invalid SEVERITY: %s", args[2])
			}
		}
		if lastSeenTimeParam != "" {
			lastSeenTimeBytes := []byte(fmt.Sprintf("\"%s\"", lastSeenTimeParam))
			var lastSeenTimeField types.Time
			err = json.Unmarshal(lastSeenTimeBytes, &lastSeenTimeField)
			if err != nil {
				return fmt.Errorf("invalid LAST_SEEN_TIME: %s", lastSeenTimeParam)
			}
			createIssueReq.Issue.LastSeenTime = &lastSeenTimeField
		}

		// The classic SDK sends a required field that nothing sets as its zero value.
		if createIssueReq.Issue.Title == nil {
			createIssueReq.Issue.Title = new(string)
		}

		response, err := c.CreateIssue(ctx, createIssueReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createIssueModularOverrides {
		fn(cmd, &createIssueReq)
	}

	return cmd
}

// start create-logged-model command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createLoggedModelOverrides []func(
	*cobra.Command,
	*ml.CreateLoggedModelRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createLoggedModelModularOverrides []func(
	*cobra.Command,
	*experiments.CreateLoggedModelRequest,
)

func newCreateLoggedModel(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "experiments", newCreateLoggedModelLegacy, newCreateLoggedModelModular)
}

func newCreateLoggedModelLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var createLoggedModelReq ml.CreateLoggedModelRequest
	var createLoggedModelJson flags.JsonFlag

	cmd.Flags().Var(&createLoggedModelJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().StringVar(&createLoggedModelReq.ModelType, "model-type", createLoggedModelReq.ModelType, `The type of the model, such as "Agent", "Classifier", "LLM".`)
	cmd.Flags().StringVar(&createLoggedModelReq.Name, "name", createLoggedModelReq.Name, `The name of the model (optional).`)
	// TODO: array: params
	cmd.Flags().StringVar(&createLoggedModelReq.SourceRunId, "source-run-id", createLoggedModelReq.SourceRunId, `The ID of the run that created the model.`)
	// TODO: array: tags

	cmd.Use = "create-logged-model EXPERIMENT_ID"
	cmd.Short = `Create a logged model.`
	cmd.Long = `Create a logged model.

  Arguments:
    EXPERIMENT_ID: The ID of the experiment that owns the model.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(0)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, no positional arguments are allowed. Provide 'experiment_id' in your JSON input")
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
			diags := createLoggedModelJson.Unmarshal(&createLoggedModelReq)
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
			createLoggedModelReq.ExperimentId = args[0]
		}

		response, err := w.Experiments.CreateLoggedModel(ctx, createLoggedModelReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createLoggedModelOverrides {
		fn(cmd, &createLoggedModelReq)
	}

	return cmd
}

func newCreateLoggedModelModular() *cobra.Command {
	cmd := &cobra.Command{}

	var createLoggedModelReq experiments.CreateLoggedModelRequest
	var createLoggedModelJson flags.JsonFlag

	cmd.Flags().Var(&createLoggedModelJson, "json", `either inline JSON string or @path/to/file.json with request body`)
	flags.PtrVar(cmd.Flags(), &createLoggedModelReq.ModelType, "model-type", `The type of the model, such as "Agent", "Classifier", "LLM".`)
	flags.PtrVar(cmd.Flags(), &createLoggedModelReq.Name, "name", `The name of the model (optional).`)
	flags.PtrVar(cmd.Flags(), &createLoggedModelReq.SourceRunId, "source-run-id", `The ID of the run that created the model.`)

	cmd.Use = "create-logged-model EXPERIMENT_ID"
	cmd.Short = `Create a logged model.`
	cmd.Long = `Create a logged model.

  Arguments:
    EXPERIMENT_ID: The ID of the experiment that owns the model.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(0)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, no positional arguments are allowed. Provide 'experiment_id' in your JSON input")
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
		c, err := sdkgo.NewClient(ctx, w.Config, experiments.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&createLoggedModelJson, &createLoggedModelReq, &climodMapping, "experiments/v1.CreateLoggedModelRequest")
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
			createLoggedModelReq.ExperimentId = &args[0]
		}

		// The classic SDK sends a required field that nothing sets as its zero value.
		if createLoggedModelReq.ExperimentId == nil {
			createLoggedModelReq.ExperimentId = new(string)
		}

		response, err := c.CreateLoggedModel(ctx, createLoggedModelReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createLoggedModelModularOverrides {
		fn(cmd, &createLoggedModelReq)
	}

	return cmd
}

// start create-run command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createRunOverrides []func(
	*cobra.Command,
	*ml.CreateRun,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createRunModularOverrides []func(
	*cobra.Command,
	*experiments.CreateRunRequest,
)

func newCreateRun(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "experiments", newCreateRunLegacy, newCreateRunModular)
}

func newCreateRunLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var createRunReq ml.CreateRun
	var createRunJson flags.JsonFlag

	cmd.Flags().Var(&createRunJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().StringVar(&createRunReq.ExperimentId, "experiment-id", createRunReq.ExperimentId, `ID of the associated experiment.`)
	cmd.Flags().StringVar(&createRunReq.RunName, "run-name", createRunReq.RunName, `The name of the run.`)
	cmd.Flags().Int64Var(&createRunReq.StartTime, "start-time", createRunReq.StartTime, `Unix timestamp in milliseconds of when the run started.`)
	// TODO: array: tags
	cmd.Flags().StringVar(&createRunReq.UserId, "user-id", createRunReq.UserId, `ID of the user executing the run.`)

	cmd.Use = "create-run"
	cmd.Short = `Create a run.`
	cmd.Long = `Create a run.

  Creates a new run within an experiment. A run is usually a single execution of
  a machine learning or data ETL pipeline. MLflow uses runs to track the params,
  metrics, and tags associated with a single execution.`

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
			diags := createRunJson.Unmarshal(&createRunReq)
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

		response, err := w.Experiments.CreateRun(ctx, createRunReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createRunOverrides {
		fn(cmd, &createRunReq)
	}

	return cmd
}

func newCreateRunModular() *cobra.Command {
	cmd := &cobra.Command{}

	var createRunReq experiments.CreateRunRequest
	var createRunJson flags.JsonFlag

	cmd.Flags().Var(&createRunJson, "json", `either inline JSON string or @path/to/file.json with request body`)
	flags.PtrVar(cmd.Flags(), &createRunReq.ExperimentId, "experiment-id", `ID of the associated experiment.`)
	flags.PtrVar(cmd.Flags(), &createRunReq.RunName, "run-name", `The name of the run.`)
	flags.PtrVar(cmd.Flags(), &createRunReq.StartTime, "start-time", `Unix timestamp in milliseconds of when the run started.`)
	flags.PtrVar(cmd.Flags(), &createRunReq.UserId, "user-id", `ID of the user executing the run.`)

	cmd.Use = "create-run"
	cmd.Short = `Create a run.`
	cmd.Long = `Create a run.

  Creates a new run within an experiment. A run is usually a single execution of
  a machine learning or data ETL pipeline. MLflow uses runs to track the params,
  metrics, and tags associated with a single execution.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, experiments.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&createRunJson, &createRunReq, &climodMapping, "experiments/v1.CreateRunRequest")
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

		response, err := c.CreateRun(ctx, createRunReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createRunModularOverrides {
		fn(cmd, &createRunReq)
	}

	return cmd
}

// start delete-experiment command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteExperimentOverrides []func(
	*cobra.Command,
	*ml.DeleteExperiment,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteExperimentModularOverrides []func(
	*cobra.Command,
	*experiments.DeleteExperimentRequest,
)

func newDeleteExperiment(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "experiments", newDeleteExperimentLegacy, newDeleteExperimentModular)
}

func newDeleteExperimentLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteExperimentReq ml.DeleteExperiment
	var deleteExperimentJson flags.JsonFlag

	cmd.Flags().Var(&deleteExperimentJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Use = "delete-experiment EXPERIMENT_ID"
	cmd.Short = `Delete an experiment.`
	cmd.Long = `Delete an experiment.

  Marks an experiment and associated metadata, runs, metrics, params, and tags
  for deletion. If the experiment uses FileStore, artifacts associated with the
  experiment are also deleted. Only workspace experiments can be deleted through
  this method.

  Arguments:
    EXPERIMENT_ID: ID of the associated experiment.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(0)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, no positional arguments are allowed. Provide 'experiment_id' in your JSON input")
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
			diags := deleteExperimentJson.Unmarshal(&deleteExperimentReq)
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
			deleteExperimentReq.ExperimentId = args[0]
		}

		err = w.Experiments.DeleteExperiment(ctx, deleteExperimentReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteExperimentOverrides {
		fn(cmd, &deleteExperimentReq)
	}

	return cmd
}

func newDeleteExperimentModular() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteExperimentReq experiments.DeleteExperimentRequest
	var deleteExperimentJson flags.JsonFlag

	cmd.Flags().Var(&deleteExperimentJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Use = "delete-experiment EXPERIMENT_ID"
	cmd.Short = `Delete an experiment.`
	cmd.Long = `Delete an experiment.

  Marks an experiment and associated metadata, runs, metrics, params, and tags
  for deletion. If the experiment uses FileStore, artifacts associated with the
  experiment are also deleted. Only workspace experiments can be deleted through
  this method.

  Arguments:
    EXPERIMENT_ID: ID of the associated experiment.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(0)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, no positional arguments are allowed. Provide 'experiment_id' in your JSON input")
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
		c, err := sdkgo.NewClient(ctx, w.Config, experiments.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&deleteExperimentJson, &deleteExperimentReq, &climodMapping, "experiments/v1.DeleteExperimentRequest")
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
			deleteExperimentReq.ExperimentId = &args[0]
		}

		// The classic SDK sends a required field that nothing sets as its zero value.
		if deleteExperimentReq.ExperimentId == nil {
			deleteExperimentReq.ExperimentId = new(string)
		}

		_, err = c.DeleteExperiment(ctx, deleteExperimentReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteExperimentModularOverrides {
		fn(cmd, &deleteExperimentReq)
	}

	return cmd
}

// start delete-issue command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteIssueOverrides []func(
	*cobra.Command,
	*ml.DeleteIssueRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteIssueModularOverrides []func(
	*cobra.Command,
	*experiments.DeleteIssueRequest,
)

func newDeleteIssue(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "experiments", newDeleteIssueLegacy, newDeleteIssueModular)
}

func newDeleteIssueLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteIssueReq ml.DeleteIssueRequest

	cmd.Flags().BoolVar(&deleteIssueReq.Force, "force", deleteIssueReq.Force, `Whether to also delete the assessments that reference the Issue on the experiment's Unity Catalog traces.`)
	cmd.Flags().StringVar(&deleteIssueReq.SqlWarehouseId, "sql-warehouse-id", deleteIssueReq.SqlWarehouseId, `The SQL warehouse that searches and deletes the Issue's assessments.`)

	cmd.Use = "delete-issue NAME"
	cmd.Short = `*Beta* Delete an issue.`
	cmd.Long = `This command is in Beta and may change without notice.

Delete an issue.

  Deletes an issue. Fails if assessments on the experiment's Unity Catalog
  traces reference it, unless force is set to delete them too. An assessment
  written shortly before the request might not be found yet, so it is neither
  checked nor deleted.

  Arguments:
    NAME: The Issue to delete, as experiments/{experiment}/issues/{issue}, where
      {experiment} is the experiment ID and {issue} is the Issue ID: iss-
      followed by 32 lowercase hex digits. For example,
      experiments/1234567890/issues/iss-0123456789abcdef0123456789abcdef.`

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

		deleteIssueReq.Name = args[0]

		err = w.Experiments.DeleteIssue(ctx, deleteIssueReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteIssueOverrides {
		fn(cmd, &deleteIssueReq)
	}

	return cmd
}

func newDeleteIssueModular() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteIssueReq experiments.DeleteIssueRequest
	flags.PtrVar(cmd.Flags(), &deleteIssueReq.Force, "force", `Whether to also delete the assessments that reference the Issue on the experiment's Unity Catalog traces.`)
	flags.PtrVar(cmd.Flags(), &deleteIssueReq.SqlWarehouseId, "sql-warehouse-id", `The SQL warehouse that searches and deletes the Issue's assessments.`)

	cmd.Use = "delete-issue NAME"
	cmd.Short = `*Beta* Delete an issue.`
	cmd.Long = `This command is in Beta and may change without notice.

Delete an issue.

  Deletes an issue. Fails if assessments on the experiment's Unity Catalog
  traces reference it, unless force is set to delete them too. An assessment
  written shortly before the request might not be found yet, so it is neither
  checked nor deleted.

  Arguments:
    NAME: The Issue to delete, as experiments/{experiment}/issues/{issue}, where
      {experiment} is the experiment ID and {issue} is the Issue ID: iss-
      followed by 32 lowercase hex digits. For example,
      experiments/1234567890/issues/iss-0123456789abcdef0123456789abcdef.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, experiments.NewClient)
		if err != nil {
			return err
		}
		deleteIssueReq.Name = &args[0]

		err = c.DeleteIssue(ctx, deleteIssueReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteIssueModularOverrides {
		fn(cmd, &deleteIssueReq)
	}

	return cmd
}

// start delete-logged-model command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteLoggedModelOverrides []func(
	*cobra.Command,
	*ml.DeleteLoggedModelRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteLoggedModelModularOverrides []func(
	*cobra.Command,
	*experiments.DeleteLoggedModelRequest,
)

func newDeleteLoggedModel(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "experiments", newDeleteLoggedModelLegacy, newDeleteLoggedModelModular)
}

func newDeleteLoggedModelLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteLoggedModelReq ml.DeleteLoggedModelRequest

	cmd.Use = "delete-logged-model MODEL_ID"
	cmd.Short = `Delete a logged model.`
	cmd.Long = `Delete a logged model.

  Arguments:
    MODEL_ID: The ID of the logged model to delete.`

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

		deleteLoggedModelReq.ModelId = args[0]

		err = w.Experiments.DeleteLoggedModel(ctx, deleteLoggedModelReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteLoggedModelOverrides {
		fn(cmd, &deleteLoggedModelReq)
	}

	return cmd
}

func newDeleteLoggedModelModular() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteLoggedModelReq experiments.DeleteLoggedModelRequest

	cmd.Use = "delete-logged-model MODEL_ID"
	cmd.Short = `Delete a logged model.`
	cmd.Long = `Delete a logged model.

  Arguments:
    MODEL_ID: The ID of the logged model to delete.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, experiments.NewClient)
		if err != nil {
			return err
		}
		deleteLoggedModelReq.ModelId = &args[0]

		_, err = c.DeleteLoggedModel(ctx, deleteLoggedModelReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteLoggedModelModularOverrides {
		fn(cmd, &deleteLoggedModelReq)
	}

	return cmd
}

// start delete-logged-model-tag command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteLoggedModelTagOverrides []func(
	*cobra.Command,
	*ml.DeleteLoggedModelTagRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteLoggedModelTagModularOverrides []func(
	*cobra.Command,
	*experiments.DeleteLoggedModelTagRequest,
)

func newDeleteLoggedModelTag(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "experiments", newDeleteLoggedModelTagLegacy, newDeleteLoggedModelTagModular)
}

func newDeleteLoggedModelTagLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteLoggedModelTagReq ml.DeleteLoggedModelTagRequest

	cmd.Use = "delete-logged-model-tag MODEL_ID TAG_KEY"
	cmd.Short = `Delete a tag on a logged model.`
	cmd.Long = `Delete a tag on a logged model.

  Arguments:
    MODEL_ID: The ID of the logged model to delete the tag from.
    TAG_KEY: The tag key.`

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

		deleteLoggedModelTagReq.ModelId = args[0]
		deleteLoggedModelTagReq.TagKey = args[1]

		err = w.Experiments.DeleteLoggedModelTag(ctx, deleteLoggedModelTagReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteLoggedModelTagOverrides {
		fn(cmd, &deleteLoggedModelTagReq)
	}

	return cmd
}

func newDeleteLoggedModelTagModular() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteLoggedModelTagReq experiments.DeleteLoggedModelTagRequest

	cmd.Use = "delete-logged-model-tag MODEL_ID TAG_KEY"
	cmd.Short = `Delete a tag on a logged model.`
	cmd.Long = `Delete a tag on a logged model.

  Arguments:
    MODEL_ID: The ID of the logged model to delete the tag from.
    TAG_KEY: The tag key.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, experiments.NewClient)
		if err != nil {
			return err
		}
		deleteLoggedModelTagReq.ModelId = &args[0]
		deleteLoggedModelTagReq.TagKey = &args[1]

		_, err = c.DeleteLoggedModelTag(ctx, deleteLoggedModelTagReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteLoggedModelTagModularOverrides {
		fn(cmd, &deleteLoggedModelTagReq)
	}

	return cmd
}

// start delete-run command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteRunOverrides []func(
	*cobra.Command,
	*ml.DeleteRun,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteRunModularOverrides []func(
	*cobra.Command,
	*experiments.DeleteRunRequest,
)

func newDeleteRun(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "experiments", newDeleteRunLegacy, newDeleteRunModular)
}

func newDeleteRunLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteRunReq ml.DeleteRun
	var deleteRunJson flags.JsonFlag

	cmd.Flags().Var(&deleteRunJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Use = "delete-run RUN_ID"
	cmd.Short = `Delete a run.`
	cmd.Long = `Delete a run.

  Marks a run for deletion.

  Arguments:
    RUN_ID: ID of the run to delete.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(0)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, no positional arguments are allowed. Provide 'run_id' in your JSON input")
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
			diags := deleteRunJson.Unmarshal(&deleteRunReq)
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
			deleteRunReq.RunId = args[0]
		}

		err = w.Experiments.DeleteRun(ctx, deleteRunReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteRunOverrides {
		fn(cmd, &deleteRunReq)
	}

	return cmd
}

func newDeleteRunModular() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteRunReq experiments.DeleteRunRequest
	var deleteRunJson flags.JsonFlag

	cmd.Flags().Var(&deleteRunJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Use = "delete-run RUN_ID"
	cmd.Short = `Delete a run.`
	cmd.Long = `Delete a run.

  Marks a run for deletion.

  Arguments:
    RUN_ID: ID of the run to delete.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(0)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, no positional arguments are allowed. Provide 'run_id' in your JSON input")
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
		c, err := sdkgo.NewClient(ctx, w.Config, experiments.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&deleteRunJson, &deleteRunReq, &climodMapping, "experiments/v1.DeleteRunRequest")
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
			deleteRunReq.RunId = &args[0]
		}

		// The classic SDK sends a required field that nothing sets as its zero value.
		if deleteRunReq.RunId == nil {
			deleteRunReq.RunId = new(string)
		}

		_, err = c.DeleteRun(ctx, deleteRunReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteRunModularOverrides {
		fn(cmd, &deleteRunReq)
	}

	return cmd
}

// start delete-runs command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteRunsOverrides []func(
	*cobra.Command,
	*ml.DeleteRuns,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteRunsModularOverrides []func(
	*cobra.Command,
	*experiments.DeleteRunsRequest,
)

func newDeleteRuns(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "experiments", newDeleteRunsLegacy, newDeleteRunsModular)
}

func newDeleteRunsLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteRunsReq ml.DeleteRuns
	var deleteRunsJson flags.JsonFlag

	cmd.Flags().Var(&deleteRunsJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().IntVar(&deleteRunsReq.MaxRuns, "max-runs", deleteRunsReq.MaxRuns, `An optional positive integer indicating the maximum number of runs to delete.`)

	cmd.Use = "delete-runs EXPERIMENT_ID MAX_TIMESTAMP_MILLIS"
	cmd.Short = `Delete runs by creation time.`
	cmd.Long = `Delete runs by creation time.

  Bulk delete runs in an experiment that were created prior to or at the
  specified timestamp. Deletes at most max_runs per request. See the
  cloud-specific MLflow runs documentation for a Python client example.

  Arguments:
    EXPERIMENT_ID: The ID of the experiment containing the runs to delete.
    MAX_TIMESTAMP_MILLIS: The maximum creation timestamp in milliseconds since the UNIX epoch for
      deleting runs. Only runs created prior to or at this timestamp are
      deleted.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(0)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, no positional arguments are allowed. Provide 'experiment_id', 'max_timestamp_millis' in your JSON input")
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
			diags := deleteRunsJson.Unmarshal(&deleteRunsReq)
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
			deleteRunsReq.ExperimentId = args[0]
		}
		if !cmd.Flags().Changed("json") {
			_, err = fmt.Sscan(args[1], &deleteRunsReq.MaxTimestampMillis)
			if err != nil {
				return fmt.Errorf("invalid MAX_TIMESTAMP_MILLIS: %s", args[1])
			}

		}

		response, err := w.Experiments.DeleteRuns(ctx, deleteRunsReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteRunsOverrides {
		fn(cmd, &deleteRunsReq)
	}

	return cmd
}

func newDeleteRunsModular() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteRunsReq experiments.DeleteRunsRequest
	var deleteRunsJson flags.JsonFlag

	cmd.Flags().Var(&deleteRunsJson, "json", `either inline JSON string or @path/to/file.json with request body`)
	flags.PtrVar(cmd.Flags(), &deleteRunsReq.MaxRuns, "max-runs", `An optional positive integer indicating the maximum number of runs to delete.`)

	cmd.Use = "delete-runs EXPERIMENT_ID MAX_TIMESTAMP_MILLIS"
	cmd.Short = `Delete runs by creation time.`
	cmd.Long = `Delete runs by creation time.

  Bulk delete runs in an experiment that were created prior to or at the
  specified timestamp. Deletes at most max_runs per request. See the
  cloud-specific MLflow runs documentation for a Python client example.

  Arguments:
    EXPERIMENT_ID: The ID of the experiment containing the runs to delete.
    MAX_TIMESTAMP_MILLIS: The maximum creation timestamp in milliseconds since the UNIX epoch for
      deleting runs. Only runs created prior to or at this timestamp are
      deleted.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(0)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, no positional arguments are allowed. Provide 'experiment_id', 'max_timestamp_millis' in your JSON input")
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
		c, err := sdkgo.NewClient(ctx, w.Config, experiments.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&deleteRunsJson, &deleteRunsReq, &climodMapping, "experiments/v1.DeleteRunsRequest")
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
			deleteRunsReq.ExperimentId = &args[0]
		}
		if !cmd.Flags().Changed("json") {
			var maxTimestampMillisArg int64
			_, err = fmt.Sscan(args[1], &maxTimestampMillisArg)
			if err != nil {
				return fmt.Errorf("invalid MAX_TIMESTAMP_MILLIS: %s", args[1])
			}
			deleteRunsReq.MaxTimestampMillis = &maxTimestampMillisArg
		}

		// The classic SDK sends a required field that nothing sets as its zero value.
		if deleteRunsReq.ExperimentId == nil {
			deleteRunsReq.ExperimentId = new(string)
		}
		if deleteRunsReq.MaxTimestampMillis == nil {
			deleteRunsReq.MaxTimestampMillis = new(int64)
		}

		response, err := c.DeleteRuns(ctx, deleteRunsReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteRunsModularOverrides {
		fn(cmd, &deleteRunsReq)
	}

	return cmd
}

// start delete-tag command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteTagOverrides []func(
	*cobra.Command,
	*ml.DeleteTag,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteTagModularOverrides []func(
	*cobra.Command,
	*experiments.DeleteTagRequest,
)

func newDeleteTag(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "experiments", newDeleteTagLegacy, newDeleteTagModular)
}

func newDeleteTagLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteTagReq ml.DeleteTag
	var deleteTagJson flags.JsonFlag

	cmd.Flags().Var(&deleteTagJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Use = "delete-tag RUN_ID KEY"
	cmd.Short = `Delete a tag on a run.`
	cmd.Long = `Delete a tag on a run.

  Deletes a tag on a run. Tags are run metadata that can be updated during a run
  and after a run completes.

  Arguments:
    RUN_ID: ID of the run that the tag was logged under. Must be provided.
    KEY: Name of the tag. Maximum size is 255 bytes. Must be provided.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(0)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, no positional arguments are allowed. Provide 'run_id', 'key' in your JSON input")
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
			diags := deleteTagJson.Unmarshal(&deleteTagReq)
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
			deleteTagReq.RunId = args[0]
		}
		if !cmd.Flags().Changed("json") {
			deleteTagReq.Key = args[1]
		}

		err = w.Experiments.DeleteTag(ctx, deleteTagReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteTagOverrides {
		fn(cmd, &deleteTagReq)
	}

	return cmd
}

func newDeleteTagModular() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteTagReq experiments.DeleteTagRequest
	var deleteTagJson flags.JsonFlag

	cmd.Flags().Var(&deleteTagJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Use = "delete-tag RUN_ID KEY"
	cmd.Short = `Delete a tag on a run.`
	cmd.Long = `Delete a tag on a run.

  Deletes a tag on a run. Tags are run metadata that can be updated during a run
  and after a run completes.

  Arguments:
    RUN_ID: ID of the run that the tag was logged under. Must be provided.
    KEY: Name of the tag. Maximum size is 255 bytes. Must be provided.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(0)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, no positional arguments are allowed. Provide 'run_id', 'key' in your JSON input")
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
		c, err := sdkgo.NewClient(ctx, w.Config, experiments.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&deleteTagJson, &deleteTagReq, &climodMapping, "experiments/v1.DeleteTagRequest")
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
			deleteTagReq.RunId = &args[0]
		}
		if !cmd.Flags().Changed("json") {
			deleteTagReq.Key = &args[1]
		}

		// The classic SDK sends a required field that nothing sets as its zero value.
		if deleteTagReq.Key == nil {
			deleteTagReq.Key = new(string)
		}
		if deleteTagReq.RunId == nil {
			deleteTagReq.RunId = new(string)
		}

		_, err = c.DeleteTag(ctx, deleteTagReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteTagModularOverrides {
		fn(cmd, &deleteTagReq)
	}

	return cmd
}

// start detect-issues command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var detectIssuesOverrides []func(
	*cobra.Command,
	*ml.DetectIssuesRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var detectIssuesModularOverrides []func(
	*cobra.Command,
	*experiments.DetectIssuesRequest,
)

func newDetectIssues(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "experiments", newDetectIssuesLegacy, newDetectIssuesModular)
}

func newDetectIssuesLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var detectIssuesReq ml.DetectIssuesRequest
	var detectIssuesJson flags.JsonFlag

	cmd.Flags().Var(&detectIssuesJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().StringVar(&detectIssuesReq.FilterString, "filter-string", detectIssuesReq.FilterString, `Restricts the run to traces that match this filter, written in MLflow's trace search syntax: conditions joined with AND, on fields such as trace.status, trace.name, trace.timestamp_ms, trace.execution_time_ms, tags.<key> and metadata.<key>.`)
	cmd.Flags().StringVar(&detectIssuesReq.IdempotencyToken, "idempotency-token", detectIssuesReq.IdempotencyToken, `A token the caller generates to make the request safe to retry.`)
	cmd.Flags().StringVar(&detectIssuesReq.SqlWarehouseId, "sql-warehouse-id", detectIssuesReq.SqlWarehouseId, `The SQL warehouse the run reads the experiment's traces through.`)
	// TODO: array: trace_ids

	cmd.Use = "detect-issues PARENT"
	cmd.Short = `*Beta* Detect issues in an experiment.`
	cmd.Long = `This command is in Beta and may change without notice.

Detect issues in an experiment.

  Starts an issue detection run over the experiment's traces, and returns the
  run as soon as it starts, before its analysis finishes. A Genie Code agent
  analyzes the traces as the caller, which might take a long time. The run is a
  Jobs run, and files its findings as Issues. The caller needs CAN_EDIT on the
  experiment, which must store its traces in Unity Catalog; otherwise this fails
  with BAD_REQUEST. The caller also needs SELECT on the trace tables and MODIFY
  on the table that stores the traces' assessments, plus USE CATALOG and USE
  SCHEMA on their catalogs and schemas; otherwise this fails with
  PERMISSION_DENIED before any run starts. An experiment can have several runs
  at once. Retrying a request with the same idempotency_token returns the run
  the first request started.

  Arguments:
    PARENT: The experiment whose traces the run analyzes, as
      experiments/{experiment}, where {experiment} is the experiment ID. For
      example, experiments/1234567890.`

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

		if cmd.Flags().Changed("json") {
			diags := detectIssuesJson.Unmarshal(&detectIssuesReq)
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
		detectIssuesReq.Parent = args[0]

		response, err := w.Experiments.DetectIssues(ctx, detectIssuesReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range detectIssuesOverrides {
		fn(cmd, &detectIssuesReq)
	}

	return cmd
}

func newDetectIssuesModular() *cobra.Command {
	cmd := &cobra.Command{}

	var detectIssuesReq experiments.DetectIssuesRequest
	var detectIssuesJson flags.JsonFlag

	cmd.Flags().Var(&detectIssuesJson, "json", `either inline JSON string or @path/to/file.json with request body`)
	flags.PtrVar(cmd.Flags(), &detectIssuesReq.FilterString, "filter-string", `Restricts the run to traces that match this filter, written in MLflow's trace search syntax: conditions joined with AND, on fields such as trace.status, trace.name, trace.timestamp_ms, trace.execution_time_ms, tags.<key> and metadata.<key>.`)
	flags.PtrVar(cmd.Flags(), &detectIssuesReq.IdempotencyToken, "idempotency-token", `A token the caller generates to make the request safe to retry.`)
	flags.PtrVar(cmd.Flags(), &detectIssuesReq.SqlWarehouseId, "sql-warehouse-id", `The SQL warehouse the run reads the experiment's traces through.`)

	cmd.Use = "detect-issues PARENT"
	cmd.Short = `*Beta* Detect issues in an experiment.`
	cmd.Long = `This command is in Beta and may change without notice.

Detect issues in an experiment.

  Starts an issue detection run over the experiment's traces, and returns the
  run as soon as it starts, before its analysis finishes. A Genie Code agent
  analyzes the traces as the caller, which might take a long time. The run is a
  Jobs run, and files its findings as Issues. The caller needs CAN_EDIT on the
  experiment, which must store its traces in Unity Catalog; otherwise this fails
  with BAD_REQUEST. The caller also needs SELECT on the trace tables and MODIFY
  on the table that stores the traces' assessments, plus USE CATALOG and USE
  SCHEMA on their catalogs and schemas; otherwise this fails with
  PERMISSION_DENIED before any run starts. An experiment can have several runs
  at once. Retrying a request with the same idempotency_token returns the run
  the first request started.

  Arguments:
    PARENT: The experiment whose traces the run analyzes, as
      experiments/{experiment}, where {experiment} is the experiment ID. For
      example, experiments/1234567890.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, experiments.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&detectIssuesJson, &detectIssuesReq, &climodMapping, "experiments/v1.DetectIssuesRequest")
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
		detectIssuesReq.Parent = &args[0]

		response, err := c.DetectIssues(ctx, detectIssuesReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range detectIssuesModularOverrides {
		fn(cmd, &detectIssuesReq)
	}

	return cmd
}

// start finalize-logged-model command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var finalizeLoggedModelOverrides []func(
	*cobra.Command,
	*ml.FinalizeLoggedModelRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var finalizeLoggedModelModularOverrides []func(
	*cobra.Command,
	*experiments.FinalizeLoggedModelRequest,
)

func newFinalizeLoggedModel(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "experiments", newFinalizeLoggedModelLegacy, newFinalizeLoggedModelModular)
}

func newFinalizeLoggedModelLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var finalizeLoggedModelReq ml.FinalizeLoggedModelRequest
	var finalizeLoggedModelJson flags.JsonFlag

	cmd.Flags().Var(&finalizeLoggedModelJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Use = "finalize-logged-model MODEL_ID STATUS"
	cmd.Short = `Finalize a logged model.`
	cmd.Long = `Finalize a logged model.

  Arguments:
    MODEL_ID: The ID of the logged model to finalize.
    STATUS: Whether or not the model is ready for use.
      "LOGGED_MODEL_UPLOAD_FAILED" indicates that something went wrong when
      logging the model weights / agent code.
      Supported values: [LOGGED_MODEL_PENDING, LOGGED_MODEL_READY, LOGGED_MODEL_UPLOAD_FAILED]`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(1)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, provide only MODEL_ID as positional arguments. Provide 'status' in your JSON input")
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
			diags := finalizeLoggedModelJson.Unmarshal(&finalizeLoggedModelReq)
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
		finalizeLoggedModelReq.ModelId = args[0]
		if !cmd.Flags().Changed("json") {
			_, err = fmt.Sscan(args[1], &finalizeLoggedModelReq.Status)
			if err != nil {
				return fmt.Errorf("invalid STATUS: %s", args[1])
			}

		}

		response, err := w.Experiments.FinalizeLoggedModel(ctx, finalizeLoggedModelReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range finalizeLoggedModelOverrides {
		fn(cmd, &finalizeLoggedModelReq)
	}

	return cmd
}

func newFinalizeLoggedModelModular() *cobra.Command {
	cmd := &cobra.Command{}

	var finalizeLoggedModelReq experiments.FinalizeLoggedModelRequest
	var finalizeLoggedModelJson flags.JsonFlag

	cmd.Flags().Var(&finalizeLoggedModelJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Use = "finalize-logged-model MODEL_ID STATUS"
	cmd.Short = `Finalize a logged model.`
	cmd.Long = `Finalize a logged model.

  Arguments:
    MODEL_ID: The ID of the logged model to finalize.
    STATUS: Whether or not the model is ready for use.
      "LOGGED_MODEL_UPLOAD_FAILED" indicates that something went wrong when
      logging the model weights / agent code.
      Supported values: [LOGGED_MODEL_PENDING, LOGGED_MODEL_READY, LOGGED_MODEL_UPLOAD_FAILED]`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(1)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, provide only MODEL_ID as positional arguments. Provide 'status' in your JSON input")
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
		c, err := sdkgo.NewClient(ctx, w.Config, experiments.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&finalizeLoggedModelJson, &finalizeLoggedModelReq, &climodMapping, "experiments/v1.FinalizeLoggedModelRequest")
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
		finalizeLoggedModelReq.ModelId = &args[0]
		if !cmd.Flags().Changed("json") {
			_, err = fmt.Sscan(args[1], &finalizeLoggedModelReq.Status)
			if err != nil {
				return fmt.Errorf("invalid STATUS: %s", args[1])
			}
		}

		response, err := c.FinalizeLoggedModel(ctx, finalizeLoggedModelReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range finalizeLoggedModelModularOverrides {
		fn(cmd, &finalizeLoggedModelReq)
	}

	return cmd
}

// start get-by-name command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getByNameOverrides []func(
	*cobra.Command,
	*ml.GetByNameRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getByNameModularOverrides []func(
	*cobra.Command,
	*experiments.GetExperimentByNameRequest,
)

func newGetByName(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "experiments", newGetByNameLegacy, newGetByNameModular)
}

func newGetByNameLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var getByNameReq ml.GetByNameRequest

	cmd.Use = "get-by-name EXPERIMENT_NAME"
	cmd.Short = `Get an experiment by name.`
	cmd.Long = `Get an experiment by name.

  Gets metadata for an experiment.

  This endpoint will return deleted experiments, but prefers the active
  experiment if an active and deleted experiment share the same name. If
  multiple deleted experiments share the same name, the API will return one of
  them.

  Throws RESOURCE_DOES_NOT_EXIST if no experiment with the specified name
  exists.

  Arguments:
    EXPERIMENT_NAME: Name of the associated experiment.`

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

		getByNameReq.ExperimentName = args[0]

		response, err := w.Experiments.GetByName(ctx, getByNameReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getByNameOverrides {
		fn(cmd, &getByNameReq)
	}

	return cmd
}

func newGetByNameModular() *cobra.Command {
	cmd := &cobra.Command{}

	var getByNameReq experiments.GetExperimentByNameRequest

	cmd.Use = "get-by-name EXPERIMENT_NAME"
	cmd.Short = `Get an experiment by name.`
	cmd.Long = `Get an experiment by name.

  Gets metadata for an experiment.

  This endpoint will return deleted experiments, but prefers the active
  experiment if an active and deleted experiment share the same name. If
  multiple deleted experiments share the same name, the API will return one of
  them.

  Throws RESOURCE_DOES_NOT_EXIST if no experiment with the specified name
  exists.

  Arguments:
    EXPERIMENT_NAME: Name of the associated experiment.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, experiments.NewClient)
		if err != nil {
			return err
		}
		getByNameReq.ExperimentName = &args[0]

		response, err := c.GetExperimentByName(ctx, getByNameReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getByNameModularOverrides {
		fn(cmd, &getByNameReq)
	}

	return cmd
}

// start get-experiment command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getExperimentOverrides []func(
	*cobra.Command,
	*ml.GetExperimentRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getExperimentModularOverrides []func(
	*cobra.Command,
	*experiments.GetExperimentRequest,
)

func newGetExperiment(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "experiments", newGetExperimentLegacy, newGetExperimentModular)
}

func newGetExperimentLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var getExperimentReq ml.GetExperimentRequest

	cmd.Use = "get-experiment EXPERIMENT_ID"
	cmd.Short = `Get an experiment.`
	cmd.Long = `Get an experiment.

  Gets metadata for an experiment. This method works on deleted experiments.

  Arguments:
    EXPERIMENT_ID: ID of the associated experiment.`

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

		getExperimentReq.ExperimentId = args[0]

		response, err := w.Experiments.GetExperiment(ctx, getExperimentReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getExperimentOverrides {
		fn(cmd, &getExperimentReq)
	}

	return cmd
}

func newGetExperimentModular() *cobra.Command {
	cmd := &cobra.Command{}

	var getExperimentReq experiments.GetExperimentRequest

	cmd.Use = "get-experiment EXPERIMENT_ID"
	cmd.Short = `Get an experiment.`
	cmd.Long = `Get an experiment.

  Gets metadata for an experiment. This method works on deleted experiments.

  Arguments:
    EXPERIMENT_ID: ID of the associated experiment.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, experiments.NewClient)
		if err != nil {
			return err
		}
		getExperimentReq.ExperimentId = &args[0]

		response, err := c.GetExperiment(ctx, getExperimentReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getExperimentModularOverrides {
		fn(cmd, &getExperimentReq)
	}

	return cmd
}

// start get-history command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getHistoryOverrides []func(
	*cobra.Command,
	*ml.GetHistoryRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getHistoryModularOverrides []func(
	*cobra.Command,
	*experiments.ListMetricHistoryRequest,
)

func newGetHistory(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "experiments", newGetHistoryLegacy, newGetHistoryModular)
}

func newGetHistoryLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var getHistoryReq ml.GetHistoryRequest
	// Registered for all paginated methods. Validated at call time in the
	// method-call template. Paginated list methods never have Wait or LRO
	// branches, so the method-call path is always reached.
	var getHistoryLimit int

	cmd.Flags().IntVar(&getHistoryReq.MaxResults, "max-results", getHistoryReq.MaxResults, `Maximum number of Metric records to return per paginated request.`)
	cmd.Flags().StringVar(&getHistoryReq.RunId, "run-id", getHistoryReq.RunId, `ID of the run from which to fetch metric values.`)
	cmd.Flags().StringVar(&getHistoryReq.RunUuid, "run-uuid", getHistoryReq.RunUuid, `[Deprecated, use run_id instead] ID of the run from which to fetch metric values.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&getHistoryLimit, "limit", 0, `Maximum number of results to return.`)

	// Hidden pagination flags (internal API parameters).
	cmd.Flags().StringVar(&getHistoryReq.PageToken, "page-token", getHistoryReq.PageToken, `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "get-history METRIC_KEY"
	cmd.Short = `Get metric history for a run.`
	cmd.Long = `Get metric history for a run.

  Gets a list of all values for the specified metric for a given run.

  Arguments:
    METRIC_KEY: Name of the metric.`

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

		getHistoryReq.MetricKey = args[0]

		response := w.Experiments.GetHistory(ctx, getHistoryReq)
		if getHistoryLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", getHistoryLimit)
		}
		if getHistoryLimit > 0 {
			ctx = cmdio.WithLimit(ctx, getHistoryLimit)
		}

		return cmdio.RenderIterator(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getHistoryOverrides {
		fn(cmd, &getHistoryReq)
	}

	return cmd
}

func newGetHistoryModular() *cobra.Command {
	cmd := &cobra.Command{}

	var getHistoryReq experiments.ListMetricHistoryRequest
	var getHistoryLimit int
	flags.PtrVar(cmd.Flags(), &getHistoryReq.MaxResults, "max-results", `Maximum number of Metric records to return per paginated request.`)
	flags.PtrVar(cmd.Flags(), &getHistoryReq.RunId, "run-id", `ID of the run from which to fetch metric values.`)
	flags.PtrVar(cmd.Flags(), &getHistoryReq.RunUuid, "run-uuid", `[Deprecated, use run_id instead] ID of the run from which to fetch metric values.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&getHistoryLimit, "limit", 0, `Maximum number of results to return.`)
	flags.PtrVar(cmd.Flags(), &getHistoryReq.PageToken, "page-token", `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "get-history METRIC_KEY"
	cmd.Short = `Get metric history for a run.`
	cmd.Long = `Get metric history for a run.

  Gets a list of all values for the specified metric for a given run.

  Arguments:
    METRIC_KEY: Name of the metric.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, experiments.NewClient)
		if err != nil {
			return err
		}
		getHistoryReq.MetricKey = &args[0]

		if getHistoryLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", getHistoryLimit)
		}
		if getHistoryLimit > 0 {
			ctx = cmdio.WithLimit(ctx, getHistoryLimit)
		}
		items := c.ListMetricHistoryIter(sdkgo.WithPaginationUserAgent(ctx), getHistoryReq)
		return cmdio.RenderSeq(cmdio.WithSortedKeys(ctx), items)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getHistoryModularOverrides {
		fn(cmd, &getHistoryReq)
	}

	return cmd
}

// start get-issue command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getIssueOverrides []func(
	*cobra.Command,
	*ml.GetIssueRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getIssueModularOverrides []func(
	*cobra.Command,
	*experiments.GetIssueRequest,
)

func newGetIssue(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "experiments", newGetIssueLegacy, newGetIssueModular)
}

func newGetIssueLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var getIssueReq ml.GetIssueRequest

	cmd.Use = "get-issue NAME"
	cmd.Short = `*Beta* Get an issue.`
	cmd.Long = `This command is in Beta and may change without notice.

Get an issue.

  Gets an issue.

  Arguments:
    NAME: The Issue to get, as experiments/{experiment}/issues/{issue}, where
      {experiment} is the experiment ID and {issue} is the Issue ID: iss-
      followed by 32 lowercase hex digits. For example,
      experiments/1234567890/issues/iss-0123456789abcdef0123456789abcdef.`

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

		getIssueReq.Name = args[0]

		response, err := w.Experiments.GetIssue(ctx, getIssueReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getIssueOverrides {
		fn(cmd, &getIssueReq)
	}

	return cmd
}

func newGetIssueModular() *cobra.Command {
	cmd := &cobra.Command{}

	var getIssueReq experiments.GetIssueRequest

	cmd.Use = "get-issue NAME"
	cmd.Short = `*Beta* Get an issue.`
	cmd.Long = `This command is in Beta and may change without notice.

Get an issue.

  Gets an issue.

  Arguments:
    NAME: The Issue to get, as experiments/{experiment}/issues/{issue}, where
      {experiment} is the experiment ID and {issue} is the Issue ID: iss-
      followed by 32 lowercase hex digits. For example,
      experiments/1234567890/issues/iss-0123456789abcdef0123456789abcdef.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, experiments.NewClient)
		if err != nil {
			return err
		}
		getIssueReq.Name = &args[0]

		response, err := c.GetIssue(ctx, getIssueReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getIssueModularOverrides {
		fn(cmd, &getIssueReq)
	}

	return cmd
}

// start get-issue-detection-run command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getIssueDetectionRunOverrides []func(
	*cobra.Command,
	*ml.GetIssueDetectionRunRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getIssueDetectionRunModularOverrides []func(
	*cobra.Command,
	*experiments.GetIssueDetectionRunRequest,
)

func newGetIssueDetectionRun(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "experiments", newGetIssueDetectionRunLegacy, newGetIssueDetectionRunModular)
}

func newGetIssueDetectionRunLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var getIssueDetectionRunReq ml.GetIssueDetectionRunRequest

	cmd.Use = "get-issue-detection-run NAME"
	cmd.Short = `*Beta* Get an issue detection run.`
	cmd.Long = `This command is in Beta and may change without notice.

Get an issue detection run.

  Gets an issue detection run, which anyone who can read the experiment can see,
  whoever started it.

  Arguments:
    NAME: The run to get, as
      experiments/{experiment}/issue-detection-runs/{job_run_id}, where
      {experiment} is the experiment ID and {job_run_id} is the run's Jobs
      run ID. For example,
      experiments/1234567890/issue-detection-runs/987654321.`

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

		getIssueDetectionRunReq.Name = args[0]

		response, err := w.Experiments.GetIssueDetectionRun(ctx, getIssueDetectionRunReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getIssueDetectionRunOverrides {
		fn(cmd, &getIssueDetectionRunReq)
	}

	return cmd
}

func newGetIssueDetectionRunModular() *cobra.Command {
	cmd := &cobra.Command{}

	var getIssueDetectionRunReq experiments.GetIssueDetectionRunRequest

	cmd.Use = "get-issue-detection-run NAME"
	cmd.Short = `*Beta* Get an issue detection run.`
	cmd.Long = `This command is in Beta and may change without notice.

Get an issue detection run.

  Gets an issue detection run, which anyone who can read the experiment can see,
  whoever started it.

  Arguments:
    NAME: The run to get, as
      experiments/{experiment}/issue-detection-runs/{job_run_id}, where
      {experiment} is the experiment ID and {job_run_id} is the run's Jobs
      run ID. For example,
      experiments/1234567890/issue-detection-runs/987654321.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, experiments.NewClient)
		if err != nil {
			return err
		}
		getIssueDetectionRunReq.Name = &args[0]

		response, err := c.GetIssueDetectionRun(ctx, getIssueDetectionRunReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getIssueDetectionRunModularOverrides {
		fn(cmd, &getIssueDetectionRunReq)
	}

	return cmd
}

// start get-logged-model command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getLoggedModelOverrides []func(
	*cobra.Command,
	*ml.GetLoggedModelRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getLoggedModelModularOverrides []func(
	*cobra.Command,
	*experiments.GetLoggedModelRequest,
)

func newGetLoggedModel(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "experiments", newGetLoggedModelLegacy, newGetLoggedModelModular)
}

func newGetLoggedModelLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var getLoggedModelReq ml.GetLoggedModelRequest

	cmd.Use = "get-logged-model MODEL_ID"
	cmd.Short = `Get a logged model.`
	cmd.Long = `Get a logged model.

  Arguments:
    MODEL_ID: The ID of the logged model to retrieve.`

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

		getLoggedModelReq.ModelId = args[0]

		response, err := w.Experiments.GetLoggedModel(ctx, getLoggedModelReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getLoggedModelOverrides {
		fn(cmd, &getLoggedModelReq)
	}

	return cmd
}

func newGetLoggedModelModular() *cobra.Command {
	cmd := &cobra.Command{}

	var getLoggedModelReq experiments.GetLoggedModelRequest

	cmd.Use = "get-logged-model MODEL_ID"
	cmd.Short = `Get a logged model.`
	cmd.Long = `Get a logged model.

  Arguments:
    MODEL_ID: The ID of the logged model to retrieve.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, experiments.NewClient)
		if err != nil {
			return err
		}
		getLoggedModelReq.ModelId = &args[0]

		response, err := c.GetLoggedModel(ctx, getLoggedModelReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getLoggedModelModularOverrides {
		fn(cmd, &getLoggedModelReq)
	}

	return cmd
}

// start get-permission-levels command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getPermissionLevelsOverrides []func(
	*cobra.Command,
	*ml.GetExperimentPermissionLevelsRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getPermissionLevelsModularOverrides []func(
	*cobra.Command,
	*accessmanagement.ListPermissionLevelsRequest,
)

func newGetPermissionLevels(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "experiments", newGetPermissionLevelsLegacy, newGetPermissionLevelsModular)
}

func newGetPermissionLevelsLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var getPermissionLevelsReq ml.GetExperimentPermissionLevelsRequest

	cmd.Use = "get-permission-levels EXPERIMENT_ID"
	cmd.Short = `Get experiment permission levels.`
	cmd.Long = `Get experiment permission levels.

  Gets the permission levels that a user can have on an object.

  Arguments:
    EXPERIMENT_ID: The experiment for which to get or manage permissions.`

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

		getPermissionLevelsReq.ExperimentId = args[0]

		response, err := w.Experiments.GetPermissionLevels(ctx, getPermissionLevelsReq)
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

func newGetPermissionLevelsModular() *cobra.Command {
	cmd := &cobra.Command{}

	var getPermissionLevelsReq accessmanagement.ListPermissionLevelsRequest

	cmd.Use = "get-permission-levels EXPERIMENT_ID"
	cmd.Short = `Get experiment permission levels.`
	cmd.Long = `Get experiment permission levels.

  Gets the permission levels that a user can have on an object.

  Arguments:
    EXPERIMENT_ID: The experiment for which to get or manage permissions.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, accessmanagement.NewClient)
		if err != nil {
			return err
		}
		getPermissionLevelsReq.RequestObjectId = &args[0]

		// sdk-go's generic permissions method takes the object type that this path fixes.
		getPermissionLevelsReq.RequestObjectType = new("experiments")

		response, err := c.ListPermissionLevels(ctx, getPermissionLevelsReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getPermissionLevelsModularOverrides {
		fn(cmd, &getPermissionLevelsReq)
	}

	return cmd
}

// start get-permissions command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getPermissionsOverrides []func(
	*cobra.Command,
	*ml.GetExperimentPermissionsRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getPermissionsModularOverrides []func(
	*cobra.Command,
	*accessmanagement.GetObjectPermissionsRequest,
)

func newGetPermissions(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "experiments", newGetPermissionsLegacy, newGetPermissionsModular)
}

func newGetPermissionsLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var getPermissionsReq ml.GetExperimentPermissionsRequest

	cmd.Use = "get-permissions EXPERIMENT_ID"
	cmd.Short = `Get experiment permissions.`
	cmd.Long = `Get experiment permissions.

  Gets the permissions of an experiment. Experiments can inherit permissions
  from their root object.

  Arguments:
    EXPERIMENT_ID: The experiment for which to get or manage permissions.`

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

		getPermissionsReq.ExperimentId = args[0]

		response, err := w.Experiments.GetPermissions(ctx, getPermissionsReq)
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

func newGetPermissionsModular() *cobra.Command {
	cmd := &cobra.Command{}

	var getPermissionsReq accessmanagement.GetObjectPermissionsRequest

	cmd.Use = "get-permissions EXPERIMENT_ID"
	cmd.Short = `Get experiment permissions.`
	cmd.Long = `Get experiment permissions.

  Gets the permissions of an experiment. Experiments can inherit permissions
  from their root object.

  Arguments:
    EXPERIMENT_ID: The experiment for which to get or manage permissions.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, accessmanagement.NewClient)
		if err != nil {
			return err
		}
		getPermissionsReq.RequestObjectId = &args[0]

		// sdk-go's generic permissions method takes the object type that this path fixes.
		getPermissionsReq.RequestObjectType = new("experiments")

		response, err := c.GetObjectPermissions(ctx, getPermissionsReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getPermissionsModularOverrides {
		fn(cmd, &getPermissionsReq)
	}

	return cmd
}

// start get-run command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getRunOverrides []func(
	*cobra.Command,
	*ml.GetRunRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getRunModularOverrides []func(
	*cobra.Command,
	*experiments.GetRunRequest,
)

func newGetRun(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "experiments", newGetRunLegacy, newGetRunModular)
}

func newGetRunLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var getRunReq ml.GetRunRequest

	cmd.Flags().StringVar(&getRunReq.RunUuid, "run-uuid", getRunReq.RunUuid, `[Deprecated, use run_id instead] ID of the run to fetch.`)

	cmd.Use = "get-run RUN_ID"
	cmd.Short = `Get a run.`
	cmd.Long = `Get a run.

  Gets the metadata, metrics, params, and tags for a run. In the case where
  multiple metrics with the same key are logged for a run, return only the value
  with the latest timestamp.

  If there are multiple values with the latest timestamp, return the maximum of
  these values.

  Arguments:
    RUN_ID: ID of the run to fetch. Must be provided.`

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

		getRunReq.RunId = args[0]

		response, err := w.Experiments.GetRun(ctx, getRunReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getRunOverrides {
		fn(cmd, &getRunReq)
	}

	return cmd
}

func newGetRunModular() *cobra.Command {
	cmd := &cobra.Command{}

	var getRunReq experiments.GetRunRequest
	flags.PtrVar(cmd.Flags(), &getRunReq.RunUuid, "run-uuid", `[Deprecated, use run_id instead] ID of the run to fetch.`)

	cmd.Use = "get-run RUN_ID"
	cmd.Short = `Get a run.`
	cmd.Long = `Get a run.

  Gets the metadata, metrics, params, and tags for a run. In the case where
  multiple metrics with the same key are logged for a run, return only the value
  with the latest timestamp.

  If there are multiple values with the latest timestamp, return the maximum of
  these values.

  Arguments:
    RUN_ID: ID of the run to fetch. Must be provided.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, experiments.NewClient)
		if err != nil {
			return err
		}
		getRunReq.RunId = &args[0]

		response, err := c.GetRun(ctx, getRunReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getRunModularOverrides {
		fn(cmd, &getRunReq)
	}

	return cmd
}

// start list-artifacts command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listArtifactsOverrides []func(
	*cobra.Command,
	*ml.ListArtifactsRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listArtifactsModularOverrides []func(
	*cobra.Command,
	*experiments.ListArtifactsRequest,
)

func newListArtifacts(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "experiments", newListArtifactsLegacy, newListArtifactsModular)
}

func newListArtifactsLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var listArtifactsReq ml.ListArtifactsRequest
	// Registered for all paginated methods. Validated at call time in the
	// method-call template. Paginated list methods never have Wait or LRO
	// branches, so the method-call path is always reached.
	var listArtifactsLimit int

	cmd.Flags().StringVar(&listArtifactsReq.Path, "path", listArtifactsReq.Path, `Filter artifacts matching this path (a relative path from the root artifact directory).`)
	cmd.Flags().StringVar(&listArtifactsReq.RunId, "run-id", listArtifactsReq.RunId, `ID of the run whose artifacts to list.`)
	cmd.Flags().StringVar(&listArtifactsReq.RunUuid, "run-uuid", listArtifactsReq.RunUuid, `[Deprecated, use run_id instead] ID of the run whose artifacts to list.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listArtifactsLimit, "limit", 0, `Maximum number of results to return.`)

	// Hidden pagination flags (internal API parameters).
	cmd.Flags().StringVar(&listArtifactsReq.PageToken, "page-token", listArtifactsReq.PageToken, `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-artifacts"
	cmd.Short = `List artifacts.`
	cmd.Long = `List artifacts.

  List artifacts for a run. Takes an optional artifact_path prefix which if
  specified, the response contains only artifacts with the specified prefix. A
  maximum of 1000 artifacts will be retrieved for UC Volumes. Please call
  /api/2.0/fs/directories{directory_path} for listing artifacts in UC Volumes,
  which supports pagination. See [List directory contents | Files
  API](/api/workspace/files/listdirectorycontents).`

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

		response := w.Experiments.ListArtifacts(ctx, listArtifactsReq)
		if listArtifactsLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listArtifactsLimit)
		}
		if listArtifactsLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listArtifactsLimit)
		}

		return cmdio.RenderIterator(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listArtifactsOverrides {
		fn(cmd, &listArtifactsReq)
	}

	return cmd
}

func newListArtifactsModular() *cobra.Command {
	cmd := &cobra.Command{}

	var listArtifactsReq experiments.ListArtifactsRequest
	var listArtifactsLimit int
	flags.PtrVar(cmd.Flags(), &listArtifactsReq.Path, "path", `Filter artifacts matching this path (a relative path from the root artifact directory).`)
	flags.PtrVar(cmd.Flags(), &listArtifactsReq.RunId, "run-id", `ID of the run whose artifacts to list.`)
	flags.PtrVar(cmd.Flags(), &listArtifactsReq.RunUuid, "run-uuid", `[Deprecated, use run_id instead] ID of the run whose artifacts to list.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listArtifactsLimit, "limit", 0, `Maximum number of results to return.`)
	flags.PtrVar(cmd.Flags(), &listArtifactsReq.PageToken, "page-token", `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-artifacts"
	cmd.Short = `List artifacts.`
	cmd.Long = `List artifacts.

  List artifacts for a run. Takes an optional artifact_path prefix which if
  specified, the response contains only artifacts with the specified prefix. A
  maximum of 1000 artifacts will be retrieved for UC Volumes. Please call
  /api/2.0/fs/directories{directory_path} for listing artifacts in UC Volumes,
  which supports pagination. See [List directory contents | Files
  API](/api/workspace/files/listdirectorycontents).`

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
		c, err := sdkgo.NewClient(ctx, w.Config, experiments.NewClient)
		if err != nil {
			return err
		}

		if listArtifactsLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listArtifactsLimit)
		}
		if listArtifactsLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listArtifactsLimit)
		}
		items := c.ListArtifactsIter(sdkgo.WithPaginationUserAgent(ctx), listArtifactsReq)
		return cmdio.RenderSeq(cmdio.WithSortedKeys(ctx), items)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listArtifactsModularOverrides {
		fn(cmd, &listArtifactsReq)
	}

	return cmd
}

// start list-experiments command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listExperimentsOverrides []func(
	*cobra.Command,
	*ml.ListExperimentsRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listExperimentsModularOverrides []func(
	*cobra.Command,
	*experiments.ListExperimentsRequest,
)

func newListExperiments(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "experiments", newListExperimentsLegacy, newListExperimentsModular)
}

func newListExperimentsLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var listExperimentsReq ml.ListExperimentsRequest
	// Registered for all paginated methods. Validated at call time in the
	// method-call template. Paginated list methods never have Wait or LRO
	// branches, so the method-call path is always reached.
	var listExperimentsLimit int

	cmd.Flags().Int64Var(&listExperimentsReq.MaxResults, "max-results", listExperimentsReq.MaxResults, `Maximum number of experiments desired.`)
	cmd.Flags().Var(&listExperimentsReq.ViewType, "view-type", `Qualifier for type of experiments to be returned. Supported values: [ACTIVE_ONLY, ALL, DELETED_ONLY]`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listExperimentsLimit, "limit", 0, `Maximum number of results to return.`)

	// Hidden pagination flags (internal API parameters).
	cmd.Flags().StringVar(&listExperimentsReq.PageToken, "page-token", listExperimentsReq.PageToken, `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-experiments"
	cmd.Short = `List experiments.`
	cmd.Long = `List experiments.

  Gets a list of all experiments, ordered by creation time with the newest
  first.`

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

		response := w.Experiments.ListExperiments(ctx, listExperimentsReq)
		if listExperimentsLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listExperimentsLimit)
		}
		if listExperimentsLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listExperimentsLimit)
		}

		return cmdio.RenderIterator(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listExperimentsOverrides {
		fn(cmd, &listExperimentsReq)
	}

	return cmd
}

func newListExperimentsModular() *cobra.Command {
	cmd := &cobra.Command{}

	var listExperimentsReq experiments.ListExperimentsRequest
	var listExperimentsLimit int
	flags.PtrVar(cmd.Flags(), &listExperimentsReq.MaxResults, "max-results", `Maximum number of experiments desired.`)
	flags.EnumVar(cmd.Flags(), &listExperimentsReq.ViewType, "view-type", "ViewType", `Qualifier for type of experiments to be returned. Supported values: [ACTIVE_ONLY, ALL, DELETED_ONLY]`, "ACTIVE_ONLY", "ALL", "DELETED_ONLY")

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listExperimentsLimit, "limit", 0, `Maximum number of results to return.`)
	flags.PtrVar(cmd.Flags(), &listExperimentsReq.PageToken, "page-token", `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-experiments"
	cmd.Short = `List experiments.`
	cmd.Long = `List experiments.

  Gets a list of all experiments, ordered by creation time with the newest
  first.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, experiments.NewClient)
		if err != nil {
			return err
		}

		if listExperimentsLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listExperimentsLimit)
		}
		if listExperimentsLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listExperimentsLimit)
		}
		items := c.ListExperimentsIter(sdkgo.WithPaginationUserAgent(ctx), listExperimentsReq)
		return cmdio.RenderSeq(cmdio.WithSortedKeys(ctx), items)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listExperimentsModularOverrides {
		fn(cmd, &listExperimentsReq)
	}

	return cmd
}

// start log-batch command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var logBatchOverrides []func(
	*cobra.Command,
	*ml.LogBatch,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var logBatchModularOverrides []func(
	*cobra.Command,
	*experiments.LogBatchRequest,
)

func newLogBatch(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "experiments", newLogBatchLegacy, newLogBatchModular)
}

func newLogBatchLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var logBatchReq ml.LogBatch
	var logBatchJson flags.JsonFlag

	cmd.Flags().Var(&logBatchJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	// TODO: array: metrics
	// TODO: array: params
	cmd.Flags().StringVar(&logBatchReq.RunId, "run-id", logBatchReq.RunId, `ID of the run to log under.`)
	// TODO: array: tags

	cmd.Use = "log-batch"
	cmd.Short = `Log a batch of metrics/params/tags for a run.`
	cmd.Long = `Log a batch of metrics/params/tags for a run.

  Logs a batch of metrics, params, and tags for a run. If any data failed to be
  persisted, the server will respond with an error (non-200 status code).

  In case of error (due to internal server error or an invalid request), partial
  data may be written.

  You can write metrics, params, and tags in interleaving fashion, but within a
  given entity type are guaranteed to follow the order specified in the request
  body.

  The overwrite behavior for metrics, params, and tags is as follows:

  * Metrics: metric values are never overwritten. Logging a metric (key, value,
  timestamp) appends to the set of values for the metric with the provided key.

  * Tags: tag values can be overwritten by successive writes to the same tag
  key. That is, if multiple tag values with the same key are provided in the
  same API request, the last-provided tag value is written. Logging the same tag
  (key, value) is permitted. Specifically, logging a tag is idempotent.

  * Parameters: once written, param values cannot be changed (attempting to
  overwrite a param value will result in an error). However, logging the same
  param (key, value) is permitted. Specifically, logging a param is idempotent.

  Request Limits ------------------------------- A single JSON-serialized API
  request may be up to 1 MB in size and contain:

  * No more than 1000 metrics, params, and tags in total

  * Up to 1000 metrics

  * Up to 100 params

  * Up to 100 tags

  For example, a valid request might contain 900 metrics, 50 params, and 50
  tags, but logging 900 metrics, 50 params, and 51 tags is invalid.

  The following limits also apply to metric, param, and tag keys and values:

  * Metric keys, param keys, and tag keys can be up to 250 characters in length

  * Parameter and tag values can be up to 250 characters in length`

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
			diags := logBatchJson.Unmarshal(&logBatchReq)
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

		err = w.Experiments.LogBatch(ctx, logBatchReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range logBatchOverrides {
		fn(cmd, &logBatchReq)
	}

	return cmd
}

func newLogBatchModular() *cobra.Command {
	cmd := &cobra.Command{}

	var logBatchReq experiments.LogBatchRequest
	var logBatchJson flags.JsonFlag

	cmd.Flags().Var(&logBatchJson, "json", `either inline JSON string or @path/to/file.json with request body`)
	flags.PtrVar(cmd.Flags(), &logBatchReq.RunId, "run-id", `ID of the run to log under.`)

	cmd.Use = "log-batch"
	cmd.Short = `Log a batch of metrics/params/tags for a run.`
	cmd.Long = `Log a batch of metrics/params/tags for a run.

  Logs a batch of metrics, params, and tags for a run. If any data failed to be
  persisted, the server will respond with an error (non-200 status code).

  In case of error (due to internal server error or an invalid request), partial
  data may be written.

  You can write metrics, params, and tags in interleaving fashion, but within a
  given entity type are guaranteed to follow the order specified in the request
  body.

  The overwrite behavior for metrics, params, and tags is as follows:

  * Metrics: metric values are never overwritten. Logging a metric (key, value,
  timestamp) appends to the set of values for the metric with the provided key.

  * Tags: tag values can be overwritten by successive writes to the same tag
  key. That is, if multiple tag values with the same key are provided in the
  same API request, the last-provided tag value is written. Logging the same tag
  (key, value) is permitted. Specifically, logging a tag is idempotent.

  * Parameters: once written, param values cannot be changed (attempting to
  overwrite a param value will result in an error). However, logging the same
  param (key, value) is permitted. Specifically, logging a param is idempotent.

  Request Limits ------------------------------- A single JSON-serialized API
  request may be up to 1 MB in size and contain:

  * No more than 1000 metrics, params, and tags in total

  * Up to 1000 metrics

  * Up to 100 params

  * Up to 100 tags

  For example, a valid request might contain 900 metrics, 50 params, and 50
  tags, but logging 900 metrics, 50 params, and 51 tags is invalid.

  The following limits also apply to metric, param, and tag keys and values:

  * Metric keys, param keys, and tag keys can be up to 250 characters in length

  * Parameter and tag values can be up to 250 characters in length`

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
		c, err := sdkgo.NewClient(ctx, w.Config, experiments.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&logBatchJson, &logBatchReq, &climodMapping, "experiments/v1.LogBatchRequest")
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

		_, err = c.LogBatch(ctx, logBatchReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range logBatchModularOverrides {
		fn(cmd, &logBatchReq)
	}

	return cmd
}

// start log-inputs command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var logInputsOverrides []func(
	*cobra.Command,
	*ml.LogInputs,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var logInputsModularOverrides []func(
	*cobra.Command,
	*experiments.LogInputsRequest,
)

func newLogInputs(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "experiments", newLogInputsLegacy, newLogInputsModular)
}

func newLogInputsLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var logInputsReq ml.LogInputs
	var logInputsJson flags.JsonFlag

	cmd.Flags().Var(&logInputsJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	// TODO: array: datasets
	// TODO: array: models

	cmd.Use = "log-inputs RUN_ID"
	cmd.Short = `Log inputs to a run.`
	cmd.Long = `Log inputs to a run.

  Logs inputs, such as datasets and models, to an MLflow Run.

  Arguments:
    RUN_ID: ID of the run to log under`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(0)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, no positional arguments are allowed. Provide 'run_id' in your JSON input")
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
			diags := logInputsJson.Unmarshal(&logInputsReq)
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
			logInputsReq.RunId = args[0]
		}

		err = w.Experiments.LogInputs(ctx, logInputsReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range logInputsOverrides {
		fn(cmd, &logInputsReq)
	}

	return cmd
}

func newLogInputsModular() *cobra.Command {
	cmd := &cobra.Command{}

	var logInputsReq experiments.LogInputsRequest
	var logInputsJson flags.JsonFlag

	cmd.Flags().Var(&logInputsJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Use = "log-inputs RUN_ID"
	cmd.Short = `Log inputs to a run.`
	cmd.Long = `Log inputs to a run.

  Logs inputs, such as datasets and models, to an MLflow Run.

  Arguments:
    RUN_ID: ID of the run to log under`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(0)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, no positional arguments are allowed. Provide 'run_id' in your JSON input")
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
		c, err := sdkgo.NewClient(ctx, w.Config, experiments.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&logInputsJson, &logInputsReq, &climodMapping, "experiments/v1.LogInputsRequest")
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
			logInputsReq.RunId = &args[0]
		}

		// The classic SDK sends a required field that nothing sets as its zero value.
		if logInputsReq.RunId == nil {
			logInputsReq.RunId = new(string)
		}

		_, err = c.LogInputs(ctx, logInputsReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range logInputsModularOverrides {
		fn(cmd, &logInputsReq)
	}

	return cmd
}

// start log-logged-model-params command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var logLoggedModelParamsOverrides []func(
	*cobra.Command,
	*ml.LogLoggedModelParamsRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var logLoggedModelParamsModularOverrides []func(
	*cobra.Command,
	*experiments.LogLoggedModelParamsRequest,
)

func newLogLoggedModelParams(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "experiments", newLogLoggedModelParamsLegacy, newLogLoggedModelParamsModular)
}

func newLogLoggedModelParamsLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var logLoggedModelParamsReq ml.LogLoggedModelParamsRequest
	var logLoggedModelParamsJson flags.JsonFlag

	cmd.Flags().Var(&logLoggedModelParamsJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	// TODO: array: params

	cmd.Use = "log-logged-model-params MODEL_ID"
	cmd.Short = `Log params for a logged model.`
	cmd.Long = `Log params for a logged model.

  Logs params for a logged model. A param is a key-value pair (string key,
  string value). Examples include hyperparameters used for ML model training. A
  param can be logged only once for a logged model, and attempting to overwrite
  an existing param with a different value will result in an error.

  Arguments:
    MODEL_ID: The ID of the logged model to log params for.`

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
			diags := logLoggedModelParamsJson.Unmarshal(&logLoggedModelParamsReq)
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
		logLoggedModelParamsReq.ModelId = args[0]

		err = w.Experiments.LogLoggedModelParams(ctx, logLoggedModelParamsReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range logLoggedModelParamsOverrides {
		fn(cmd, &logLoggedModelParamsReq)
	}

	return cmd
}

func newLogLoggedModelParamsModular() *cobra.Command {
	cmd := &cobra.Command{}

	var logLoggedModelParamsReq experiments.LogLoggedModelParamsRequest
	var logLoggedModelParamsJson flags.JsonFlag

	cmd.Flags().Var(&logLoggedModelParamsJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Use = "log-logged-model-params MODEL_ID"
	cmd.Short = `Log params for a logged model.`
	cmd.Long = `Log params for a logged model.

  Logs params for a logged model. A param is a key-value pair (string key,
  string value). Examples include hyperparameters used for ML model training. A
  param can be logged only once for a logged model, and attempting to overwrite
  an existing param with a different value will result in an error.

  Arguments:
    MODEL_ID: The ID of the logged model to log params for.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, experiments.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&logLoggedModelParamsJson, &logLoggedModelParamsReq, &climodMapping, "experiments/v1.LogLoggedModelParamsRequest")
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
		logLoggedModelParamsReq.ModelId = &args[0]

		_, err = c.LogLoggedModelParams(ctx, logLoggedModelParamsReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range logLoggedModelParamsModularOverrides {
		fn(cmd, &logLoggedModelParamsReq)
	}

	return cmd
}

// start log-metric command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var logMetricOverrides []func(
	*cobra.Command,
	*ml.LogMetric,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var logMetricModularOverrides []func(
	*cobra.Command,
	*experiments.LogMetricRequest,
)

func newLogMetric(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "experiments", newLogMetricLegacy, newLogMetricModular)
}

func newLogMetricLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var logMetricReq ml.LogMetric
	var logMetricJson flags.JsonFlag

	cmd.Flags().Var(&logMetricJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().StringVar(&logMetricReq.DatasetDigest, "dataset-digest", logMetricReq.DatasetDigest, `Dataset digest of the dataset associated with the metric, e.g.`)
	cmd.Flags().StringVar(&logMetricReq.DatasetName, "dataset-name", logMetricReq.DatasetName, `The name of the dataset associated with the metric.`)
	cmd.Flags().StringVar(&logMetricReq.ModelId, "model-id", logMetricReq.ModelId, `ID of the logged model associated with the metric, if applicable.`)
	cmd.Flags().StringVar(&logMetricReq.RunId, "run-id", logMetricReq.RunId, `ID of the run under which to log the metric.`)
	cmd.Flags().StringVar(&logMetricReq.RunUuid, "run-uuid", logMetricReq.RunUuid, `[Deprecated, use run_id instead] ID of the run under which to log the metric.`)
	cmd.Flags().Int64Var(&logMetricReq.Step, "step", logMetricReq.Step, `Step at which to log the metric.`)

	cmd.Use = "log-metric KEY VALUE TIMESTAMP"
	cmd.Short = `Log a metric for a run.`
	cmd.Long = `Log a metric for a run.

  Log a metric for a run. A metric is a key-value pair (string key, float value)
  with an associated timestamp. Examples include the various metrics that
  represent ML model accuracy. A metric can be logged multiple times.

  Arguments:
    KEY: Name of the metric.
    VALUE: Double value of the metric being logged.
    TIMESTAMP: Unix timestamp in milliseconds at the time metric was logged.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(0)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, no positional arguments are allowed. Provide 'key', 'value', 'timestamp' in your JSON input")
			}
			return nil
		}
		check := root.ExactArgs(3)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		if cmd.Flags().Changed("json") {
			diags := logMetricJson.Unmarshal(&logMetricReq)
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
			logMetricReq.Key = args[0]
		}
		if !cmd.Flags().Changed("json") {
			_, err = fmt.Sscan(args[1], &logMetricReq.Value)
			if err != nil {
				return fmt.Errorf("invalid VALUE: %s", args[1])
			}

		}
		if !cmd.Flags().Changed("json") {
			_, err = fmt.Sscan(args[2], &logMetricReq.Timestamp)
			if err != nil {
				return fmt.Errorf("invalid TIMESTAMP: %s", args[2])
			}

		}

		err = w.Experiments.LogMetric(ctx, logMetricReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range logMetricOverrides {
		fn(cmd, &logMetricReq)
	}

	return cmd
}

func newLogMetricModular() *cobra.Command {
	cmd := &cobra.Command{}

	var logMetricReq experiments.LogMetricRequest
	var logMetricJson flags.JsonFlag

	cmd.Flags().Var(&logMetricJson, "json", `either inline JSON string or @path/to/file.json with request body`)
	flags.PtrVar(cmd.Flags(), &logMetricReq.DatasetDigest, "dataset-digest", `Dataset digest of the dataset associated with the metric, e.g.`)
	flags.PtrVar(cmd.Flags(), &logMetricReq.DatasetName, "dataset-name", `The name of the dataset associated with the metric.`)
	flags.PtrVar(cmd.Flags(), &logMetricReq.ModelId, "model-id", `ID of the logged model associated with the metric, if applicable.`)
	flags.PtrVar(cmd.Flags(), &logMetricReq.RunId, "run-id", `ID of the run under which to log the metric.`)
	flags.PtrVar(cmd.Flags(), &logMetricReq.RunUuid, "run-uuid", `[Deprecated, use run_id instead] ID of the run under which to log the metric.`)
	flags.PtrVar(cmd.Flags(), &logMetricReq.Step, "step", `Step at which to log the metric.`)

	cmd.Use = "log-metric KEY VALUE TIMESTAMP"
	cmd.Short = `Log a metric for a run.`
	cmd.Long = `Log a metric for a run.

  Log a metric for a run. A metric is a key-value pair (string key, float value)
  with an associated timestamp. Examples include the various metrics that
  represent ML model accuracy. A metric can be logged multiple times.

  Arguments:
    KEY: Name of the metric.
    VALUE: Double value of the metric being logged.
    TIMESTAMP: Unix timestamp in milliseconds at the time metric was logged.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(0)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, no positional arguments are allowed. Provide 'key', 'value', 'timestamp' in your JSON input")
			}
			return nil
		}
		check := root.ExactArgs(3)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, experiments.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&logMetricJson, &logMetricReq, &climodMapping, "experiments/v1.LogMetricRequest")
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
			logMetricReq.Key = &args[0]
		}
		if !cmd.Flags().Changed("json") {
			var valueArg float64
			_, err = fmt.Sscan(args[1], &valueArg)
			if err != nil {
				return fmt.Errorf("invalid VALUE: %s", args[1])
			}
			logMetricReq.Value = &valueArg
		}
		if !cmd.Flags().Changed("json") {
			var timestampArg int64
			_, err = fmt.Sscan(args[2], &timestampArg)
			if err != nil {
				return fmt.Errorf("invalid TIMESTAMP: %s", args[2])
			}
			logMetricReq.Timestamp = &timestampArg
		}

		// The classic SDK sends a required field that nothing sets as its zero value.
		if logMetricReq.Key == nil {
			logMetricReq.Key = new(string)
		}
		if logMetricReq.Timestamp == nil {
			logMetricReq.Timestamp = new(int64)
		}
		if logMetricReq.Value == nil {
			logMetricReq.Value = new(float64)
		}

		_, err = c.LogMetric(ctx, logMetricReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range logMetricModularOverrides {
		fn(cmd, &logMetricReq)
	}

	return cmd
}

// start log-model command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var logModelOverrides []func(
	*cobra.Command,
	*ml.LogModel,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var logModelModularOverrides []func(
	*cobra.Command,
	*experiments.LogModelRequest,
)

func newLogModel(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "experiments", newLogModelLegacy, newLogModelModular)
}

func newLogModelLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var logModelReq ml.LogModel
	var logModelJson flags.JsonFlag

	cmd.Flags().Var(&logModelJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().StringVar(&logModelReq.ModelJson, "model-json", logModelReq.ModelJson, `MLmodel file in json format.`)
	cmd.Flags().StringVar(&logModelReq.RunId, "run-id", logModelReq.RunId, `ID of the run to log under.`)

	cmd.Use = "log-model"
	cmd.Short = `Log a model.`
	cmd.Long = `Log a model.

  **Note:** the [Create a logged
  model](/api/workspace/experiments/createloggedmodel) API replaces this
  endpoint.

  Log a model to an MLflow Run.`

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
			diags := logModelJson.Unmarshal(&logModelReq)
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

		err = w.Experiments.LogModel(ctx, logModelReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range logModelOverrides {
		fn(cmd, &logModelReq)
	}

	return cmd
}

func newLogModelModular() *cobra.Command {
	cmd := &cobra.Command{}

	var logModelReq experiments.LogModelRequest
	var logModelJson flags.JsonFlag

	cmd.Flags().Var(&logModelJson, "json", `either inline JSON string or @path/to/file.json with request body`)
	flags.PtrVar(cmd.Flags(), &logModelReq.ModelJson, "model-json", `MLmodel file in json format.`)
	flags.PtrVar(cmd.Flags(), &logModelReq.RunId, "run-id", `ID of the run to log under.`)

	cmd.Use = "log-model"
	cmd.Short = `Log a model.`
	cmd.Long = `Log a model.

  **Note:** the [Create a logged
  model](/api/workspace/experiments/createloggedmodel) API replaces this
  endpoint.

  Log a model to an MLflow Run.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, experiments.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&logModelJson, &logModelReq, &climodMapping, "experiments/v1.LogModelRequest")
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

		_, err = c.LogModel(ctx, logModelReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range logModelModularOverrides {
		fn(cmd, &logModelReq)
	}

	return cmd
}

// start log-outputs command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var logOutputsOverrides []func(
	*cobra.Command,
	*ml.LogOutputsRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var logOutputsModularOverrides []func(
	*cobra.Command,
	*experiments.LogOutputsRequest,
)

func newLogOutputs(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "experiments", newLogOutputsLegacy, newLogOutputsModular)
}

func newLogOutputsLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var logOutputsReq ml.LogOutputsRequest
	var logOutputsJson flags.JsonFlag

	cmd.Flags().Var(&logOutputsJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	// TODO: array: models

	cmd.Use = "log-outputs RUN_ID"
	cmd.Short = `Log outputs from a run.`
	cmd.Long = `Log outputs from a run.

  Logs outputs, such as models, from an MLflow Run.

  Arguments:
    RUN_ID: The ID of the Run from which to log outputs.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(0)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, no positional arguments are allowed. Provide 'run_id' in your JSON input")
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
			diags := logOutputsJson.Unmarshal(&logOutputsReq)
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
			logOutputsReq.RunId = args[0]
		}

		err = w.Experiments.LogOutputs(ctx, logOutputsReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range logOutputsOverrides {
		fn(cmd, &logOutputsReq)
	}

	return cmd
}

func newLogOutputsModular() *cobra.Command {
	cmd := &cobra.Command{}

	var logOutputsReq experiments.LogOutputsRequest
	var logOutputsJson flags.JsonFlag

	cmd.Flags().Var(&logOutputsJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Use = "log-outputs RUN_ID"
	cmd.Short = `Log outputs from a run.`
	cmd.Long = `Log outputs from a run.

  Logs outputs, such as models, from an MLflow Run.

  Arguments:
    RUN_ID: The ID of the Run from which to log outputs.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(0)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, no positional arguments are allowed. Provide 'run_id' in your JSON input")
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
		c, err := sdkgo.NewClient(ctx, w.Config, experiments.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&logOutputsJson, &logOutputsReq, &climodMapping, "experiments/v1.LogOutputsRequest")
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
			logOutputsReq.RunId = &args[0]
		}

		// The classic SDK sends a required field that nothing sets as its zero value.
		if logOutputsReq.RunId == nil {
			logOutputsReq.RunId = new(string)
		}

		_, err = c.LogOutputs(ctx, logOutputsReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range logOutputsModularOverrides {
		fn(cmd, &logOutputsReq)
	}

	return cmd
}

// start log-param command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var logParamOverrides []func(
	*cobra.Command,
	*ml.LogParam,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var logParamModularOverrides []func(
	*cobra.Command,
	*experiments.LogParamRequest,
)

func newLogParam(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "experiments", newLogParamLegacy, newLogParamModular)
}

func newLogParamLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var logParamReq ml.LogParam
	var logParamJson flags.JsonFlag

	cmd.Flags().Var(&logParamJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().StringVar(&logParamReq.RunId, "run-id", logParamReq.RunId, `ID of the run under which to log the param.`)
	cmd.Flags().StringVar(&logParamReq.RunUuid, "run-uuid", logParamReq.RunUuid, `[Deprecated, use run_id instead] ID of the run under which to log the param.`)

	cmd.Use = "log-param KEY VALUE"
	cmd.Short = `Log a param for a run.`
	cmd.Long = `Log a param for a run.

  Logs a param used for a run. A param is a key-value pair (string key, string
  value). Examples include hyperparameters used for ML model training and
  constant dates and values used in an ETL pipeline. A param can be logged only
  once for a run.

  Arguments:
    KEY: Name of the param. Maximum size is 255 bytes.
    VALUE: String value of the param being logged. Maximum size is 500 bytes.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(0)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, no positional arguments are allowed. Provide 'key', 'value' in your JSON input")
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
			diags := logParamJson.Unmarshal(&logParamReq)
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
			logParamReq.Key = args[0]
		}
		if !cmd.Flags().Changed("json") {
			logParamReq.Value = args[1]
		}

		err = w.Experiments.LogParam(ctx, logParamReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range logParamOverrides {
		fn(cmd, &logParamReq)
	}

	return cmd
}

func newLogParamModular() *cobra.Command {
	cmd := &cobra.Command{}

	var logParamReq experiments.LogParamRequest
	var logParamJson flags.JsonFlag

	cmd.Flags().Var(&logParamJson, "json", `either inline JSON string or @path/to/file.json with request body`)
	flags.PtrVar(cmd.Flags(), &logParamReq.RunId, "run-id", `ID of the run under which to log the param.`)
	flags.PtrVar(cmd.Flags(), &logParamReq.RunUuid, "run-uuid", `[Deprecated, use run_id instead] ID of the run under which to log the param.`)

	cmd.Use = "log-param KEY VALUE"
	cmd.Short = `Log a param for a run.`
	cmd.Long = `Log a param for a run.

  Logs a param used for a run. A param is a key-value pair (string key, string
  value). Examples include hyperparameters used for ML model training and
  constant dates and values used in an ETL pipeline. A param can be logged only
  once for a run.

  Arguments:
    KEY: Name of the param. Maximum size is 255 bytes.
    VALUE: String value of the param being logged. Maximum size is 500 bytes.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(0)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, no positional arguments are allowed. Provide 'key', 'value' in your JSON input")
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
		c, err := sdkgo.NewClient(ctx, w.Config, experiments.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&logParamJson, &logParamReq, &climodMapping, "experiments/v1.LogParamRequest")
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
			logParamReq.Key = &args[0]
		}
		if !cmd.Flags().Changed("json") {
			logParamReq.Value = &args[1]
		}

		// The classic SDK sends a required field that nothing sets as its zero value.
		if logParamReq.Key == nil {
			logParamReq.Key = new(string)
		}
		if logParamReq.Value == nil {
			logParamReq.Value = new(string)
		}

		_, err = c.LogParam(ctx, logParamReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range logParamModularOverrides {
		fn(cmd, &logParamReq)
	}

	return cmd
}

// start restore-experiment command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var restoreExperimentOverrides []func(
	*cobra.Command,
	*ml.RestoreExperiment,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var restoreExperimentModularOverrides []func(
	*cobra.Command,
	*experiments.RestoreExperimentRequest,
)

func newRestoreExperiment(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "experiments", newRestoreExperimentLegacy, newRestoreExperimentModular)
}

func newRestoreExperimentLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var restoreExperimentReq ml.RestoreExperiment
	var restoreExperimentJson flags.JsonFlag

	cmd.Flags().Var(&restoreExperimentJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Use = "restore-experiment EXPERIMENT_ID"
	cmd.Short = `Restore an experiment.`
	cmd.Long = `Restore an experiment.

  Restore an experiment marked for deletion. This also restores associated
  metadata, runs, metrics, params, and tags. If experiment uses FileStore,
  underlying artifacts associated with experiment are also restored.

  Only workspace experiments can be restored through this method.

  Throws RESOURCE_DOES_NOT_EXIST if experiment was never created or was
  permanently deleted.

  Arguments:
    EXPERIMENT_ID: ID of the associated experiment.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(0)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, no positional arguments are allowed. Provide 'experiment_id' in your JSON input")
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
			diags := restoreExperimentJson.Unmarshal(&restoreExperimentReq)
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
			restoreExperimentReq.ExperimentId = args[0]
		}

		err = w.Experiments.RestoreExperiment(ctx, restoreExperimentReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range restoreExperimentOverrides {
		fn(cmd, &restoreExperimentReq)
	}

	return cmd
}

func newRestoreExperimentModular() *cobra.Command {
	cmd := &cobra.Command{}

	var restoreExperimentReq experiments.RestoreExperimentRequest
	var restoreExperimentJson flags.JsonFlag

	cmd.Flags().Var(&restoreExperimentJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Use = "restore-experiment EXPERIMENT_ID"
	cmd.Short = `Restore an experiment.`
	cmd.Long = `Restore an experiment.

  Restore an experiment marked for deletion. This also restores associated
  metadata, runs, metrics, params, and tags. If experiment uses FileStore,
  underlying artifacts associated with experiment are also restored.

  Only workspace experiments can be restored through this method.

  Throws RESOURCE_DOES_NOT_EXIST if experiment was never created or was
  permanently deleted.

  Arguments:
    EXPERIMENT_ID: ID of the associated experiment.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(0)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, no positional arguments are allowed. Provide 'experiment_id' in your JSON input")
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
		c, err := sdkgo.NewClient(ctx, w.Config, experiments.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&restoreExperimentJson, &restoreExperimentReq, &climodMapping, "experiments/v1.RestoreExperimentRequest")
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
			restoreExperimentReq.ExperimentId = &args[0]
		}

		// The classic SDK sends a required field that nothing sets as its zero value.
		if restoreExperimentReq.ExperimentId == nil {
			restoreExperimentReq.ExperimentId = new(string)
		}

		_, err = c.RestoreExperiment(ctx, restoreExperimentReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range restoreExperimentModularOverrides {
		fn(cmd, &restoreExperimentReq)
	}

	return cmd
}

// start restore-run command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var restoreRunOverrides []func(
	*cobra.Command,
	*ml.RestoreRun,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var restoreRunModularOverrides []func(
	*cobra.Command,
	*experiments.RestoreRunRequest,
)

func newRestoreRun(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "experiments", newRestoreRunLegacy, newRestoreRunModular)
}

func newRestoreRunLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var restoreRunReq ml.RestoreRun
	var restoreRunJson flags.JsonFlag

	cmd.Flags().Var(&restoreRunJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Use = "restore-run RUN_ID"
	cmd.Short = `Restore a run.`
	cmd.Long = `Restore a run.

  Restores a deleted run. This also restores associated metadata, runs, metrics,
  params, and tags.

  Throws RESOURCE_DOES_NOT_EXIST if the run was never created or was
  permanently deleted.

  Arguments:
    RUN_ID: ID of the run to restore.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(0)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, no positional arguments are allowed. Provide 'run_id' in your JSON input")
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
			diags := restoreRunJson.Unmarshal(&restoreRunReq)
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
			restoreRunReq.RunId = args[0]
		}

		err = w.Experiments.RestoreRun(ctx, restoreRunReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range restoreRunOverrides {
		fn(cmd, &restoreRunReq)
	}

	return cmd
}

func newRestoreRunModular() *cobra.Command {
	cmd := &cobra.Command{}

	var restoreRunReq experiments.RestoreRunRequest
	var restoreRunJson flags.JsonFlag

	cmd.Flags().Var(&restoreRunJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Use = "restore-run RUN_ID"
	cmd.Short = `Restore a run.`
	cmd.Long = `Restore a run.

  Restores a deleted run. This also restores associated metadata, runs, metrics,
  params, and tags.

  Throws RESOURCE_DOES_NOT_EXIST if the run was never created or was
  permanently deleted.

  Arguments:
    RUN_ID: ID of the run to restore.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(0)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, no positional arguments are allowed. Provide 'run_id' in your JSON input")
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
		c, err := sdkgo.NewClient(ctx, w.Config, experiments.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&restoreRunJson, &restoreRunReq, &climodMapping, "experiments/v1.RestoreRunRequest")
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
			restoreRunReq.RunId = &args[0]
		}

		// The classic SDK sends a required field that nothing sets as its zero value.
		if restoreRunReq.RunId == nil {
			restoreRunReq.RunId = new(string)
		}

		_, err = c.RestoreRun(ctx, restoreRunReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range restoreRunModularOverrides {
		fn(cmd, &restoreRunReq)
	}

	return cmd
}

// start restore-runs command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var restoreRunsOverrides []func(
	*cobra.Command,
	*ml.RestoreRuns,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var restoreRunsModularOverrides []func(
	*cobra.Command,
	*experiments.RestoreRunsRequest,
)

func newRestoreRuns(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "experiments", newRestoreRunsLegacy, newRestoreRunsModular)
}

func newRestoreRunsLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var restoreRunsReq ml.RestoreRuns
	var restoreRunsJson flags.JsonFlag

	cmd.Flags().Var(&restoreRunsJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().IntVar(&restoreRunsReq.MaxRuns, "max-runs", restoreRunsReq.MaxRuns, `An optional positive integer indicating the maximum number of runs to restore.`)

	cmd.Use = "restore-runs EXPERIMENT_ID MIN_TIMESTAMP_MILLIS"
	cmd.Short = `Restore runs by deletion time.`
	cmd.Long = `Restore runs by deletion time.

  Bulk restore runs in an experiment that were deleted no earlier than the
  specified timestamp. Restores at most max_runs per request. See the
  cloud-specific MLflow runs documentation for a Python client example.

  Arguments:
    EXPERIMENT_ID: The ID of the experiment containing the runs to restore.
    MIN_TIMESTAMP_MILLIS: The minimum deletion timestamp in milliseconds since the UNIX epoch for
      restoring runs. Only runs deleted no earlier than this timestamp are
      restored.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(0)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, no positional arguments are allowed. Provide 'experiment_id', 'min_timestamp_millis' in your JSON input")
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
			diags := restoreRunsJson.Unmarshal(&restoreRunsReq)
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
			restoreRunsReq.ExperimentId = args[0]
		}
		if !cmd.Flags().Changed("json") {
			_, err = fmt.Sscan(args[1], &restoreRunsReq.MinTimestampMillis)
			if err != nil {
				return fmt.Errorf("invalid MIN_TIMESTAMP_MILLIS: %s", args[1])
			}

		}

		response, err := w.Experiments.RestoreRuns(ctx, restoreRunsReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range restoreRunsOverrides {
		fn(cmd, &restoreRunsReq)
	}

	return cmd
}

func newRestoreRunsModular() *cobra.Command {
	cmd := &cobra.Command{}

	var restoreRunsReq experiments.RestoreRunsRequest
	var restoreRunsJson flags.JsonFlag

	cmd.Flags().Var(&restoreRunsJson, "json", `either inline JSON string or @path/to/file.json with request body`)
	flags.PtrVar(cmd.Flags(), &restoreRunsReq.MaxRuns, "max-runs", `An optional positive integer indicating the maximum number of runs to restore.`)

	cmd.Use = "restore-runs EXPERIMENT_ID MIN_TIMESTAMP_MILLIS"
	cmd.Short = `Restore runs by deletion time.`
	cmd.Long = `Restore runs by deletion time.

  Bulk restore runs in an experiment that were deleted no earlier than the
  specified timestamp. Restores at most max_runs per request. See the
  cloud-specific MLflow runs documentation for a Python client example.

  Arguments:
    EXPERIMENT_ID: The ID of the experiment containing the runs to restore.
    MIN_TIMESTAMP_MILLIS: The minimum deletion timestamp in milliseconds since the UNIX epoch for
      restoring runs. Only runs deleted no earlier than this timestamp are
      restored.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(0)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, no positional arguments are allowed. Provide 'experiment_id', 'min_timestamp_millis' in your JSON input")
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
		c, err := sdkgo.NewClient(ctx, w.Config, experiments.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&restoreRunsJson, &restoreRunsReq, &climodMapping, "experiments/v1.RestoreRunsRequest")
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
			restoreRunsReq.ExperimentId = &args[0]
		}
		if !cmd.Flags().Changed("json") {
			var minTimestampMillisArg int64
			_, err = fmt.Sscan(args[1], &minTimestampMillisArg)
			if err != nil {
				return fmt.Errorf("invalid MIN_TIMESTAMP_MILLIS: %s", args[1])
			}
			restoreRunsReq.MinTimestampMillis = &minTimestampMillisArg
		}

		// The classic SDK sends a required field that nothing sets as its zero value.
		if restoreRunsReq.ExperimentId == nil {
			restoreRunsReq.ExperimentId = new(string)
		}
		if restoreRunsReq.MinTimestampMillis == nil {
			restoreRunsReq.MinTimestampMillis = new(int64)
		}

		response, err := c.RestoreRuns(ctx, restoreRunsReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range restoreRunsModularOverrides {
		fn(cmd, &restoreRunsReq)
	}

	return cmd
}

// start search-experiments command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var searchExperimentsOverrides []func(
	*cobra.Command,
	*ml.SearchExperiments,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var searchExperimentsModularOverrides []func(
	*cobra.Command,
	*experiments.SearchExperimentsRequest,
)

func newSearchExperiments(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "experiments", newSearchExperimentsLegacy, newSearchExperimentsModular)
}

func newSearchExperimentsLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var searchExperimentsReq ml.SearchExperiments
	var searchExperimentsJson flags.JsonFlag
	// Registered for all paginated methods. Validated at call time in the
	// method-call template. Paginated list methods never have Wait or LRO
	// branches, so the method-call path is always reached.
	var searchExperimentsLimit int

	cmd.Flags().Var(&searchExperimentsJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().StringVar(&searchExperimentsReq.Filter, "filter", searchExperimentsReq.Filter, `Filter condition on the experiment name and tags.`)
	cmd.Flags().Int64Var(&searchExperimentsReq.MaxResults, "max-results", searchExperimentsReq.MaxResults, `Maximum number of experiments to return per page.`)
	// TODO: array: order_by
	cmd.Flags().Var(&searchExperimentsReq.ViewType, "view-type", `Qualifier for type of experiments to be returned. Supported values: [ACTIVE_ONLY, ALL, DELETED_ONLY]`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&searchExperimentsLimit, "limit", 0, `Maximum number of results to return.`)

	// Hidden pagination flags (internal API parameters).
	cmd.Flags().StringVar(&searchExperimentsReq.PageToken, "page-token", searchExperimentsReq.PageToken, `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "search-experiments"
	cmd.Short = `Search experiments.`
	cmd.Long = `Search experiments.

  Searches for experiments that satisfy specified search criteria.`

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
			diags := searchExperimentsJson.Unmarshal(&searchExperimentsReq)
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

		response := w.Experiments.SearchExperiments(ctx, searchExperimentsReq)
		if searchExperimentsLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", searchExperimentsLimit)
		}
		if searchExperimentsLimit > 0 {
			ctx = cmdio.WithLimit(ctx, searchExperimentsLimit)
		}

		return cmdio.RenderIterator(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range searchExperimentsOverrides {
		fn(cmd, &searchExperimentsReq)
	}

	return cmd
}

func newSearchExperimentsModular() *cobra.Command {
	cmd := &cobra.Command{}

	var searchExperimentsReq experiments.SearchExperimentsRequest
	var searchExperimentsJson flags.JsonFlag
	var searchExperimentsLimit int

	cmd.Flags().Var(&searchExperimentsJson, "json", `either inline JSON string or @path/to/file.json with request body`)
	flags.PtrVar(cmd.Flags(), &searchExperimentsReq.Filter, "filter", `Filter condition on the experiment name and tags.`)
	flags.PtrVar(cmd.Flags(), &searchExperimentsReq.MaxResults, "max-results", `Maximum number of experiments to return per page.`)
	flags.EnumVar(cmd.Flags(), &searchExperimentsReq.ViewType, "view-type", "ViewType", `Qualifier for type of experiments to be returned. Supported values: [ACTIVE_ONLY, ALL, DELETED_ONLY]`, "ACTIVE_ONLY", "ALL", "DELETED_ONLY")

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&searchExperimentsLimit, "limit", 0, `Maximum number of results to return.`)
	flags.PtrVar(cmd.Flags(), &searchExperimentsReq.PageToken, "page-token", `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "search-experiments"
	cmd.Short = `Search experiments.`
	cmd.Long = `Search experiments.

  Searches for experiments that satisfy specified search criteria.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, experiments.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&searchExperimentsJson, &searchExperimentsReq, &climodMapping, "experiments/v1.SearchExperimentsRequest")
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

		if searchExperimentsLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", searchExperimentsLimit)
		}
		if searchExperimentsLimit > 0 {
			ctx = cmdio.WithLimit(ctx, searchExperimentsLimit)
		}
		items := c.SearchExperimentsIter(sdkgo.WithPaginationUserAgent(ctx), searchExperimentsReq)
		return cmdio.RenderSeq(cmdio.WithSortedKeys(ctx), items)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range searchExperimentsModularOverrides {
		fn(cmd, &searchExperimentsReq)
	}

	return cmd
}

// start search-issues command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var searchIssuesOverrides []func(
	*cobra.Command,
	*ml.SearchIssuesRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var searchIssuesModularOverrides []func(
	*cobra.Command,
	*experiments.SearchIssuesRequest,
)

func newSearchIssues(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "experiments", newSearchIssuesLegacy, newSearchIssuesModular)
}

func newSearchIssuesLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var searchIssuesReq ml.SearchIssuesRequest
	var searchIssuesJson flags.JsonFlag
	// Registered for all paginated methods. Validated at call time in the
	// method-call template. Paginated list methods never have Wait or LRO
	// branches, so the method-call path is always reached.
	var searchIssuesLimit int

	cmd.Flags().Var(&searchIssuesJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	// TODO: array: categories
	cmd.Flags().IntVar(&searchIssuesReq.PageSize, "page-size", searchIssuesReq.PageSize, `Defaults to 20; values above 100 are clamped.`)
	cmd.Flags().StringVar(&searchIssuesReq.Query, "query", searchIssuesReq.Query, `Case-insensitive substring match on title.`)
	// TODO: array: severities
	cmd.Flags().Var(&searchIssuesReq.SortKey, "sort-key", `Defaults to SEVERITY. Supported values: [CREATE_TIME, LAST_SEEN_TIME, SEVERITY, UPDATE_TIME]`)
	cmd.Flags().Var(&searchIssuesReq.SortOrder, "sort-order", `Defaults to DESCENDING. Supported values: [ASCENDING, DESCENDING]`)
	// TODO: array: statuses
	// TODO: array: tag_filters
	cmd.Flags().Var(&searchIssuesReq.View, "view", `Defaults to BASIC. Supported values: [BASIC, FULL]`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&searchIssuesLimit, "limit", 0, `Maximum number of results to return.`)

	// Hidden pagination flags (internal API parameters).
	cmd.Flags().StringVar(&searchIssuesReq.PageToken, "page-token", searchIssuesReq.PageToken, `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "search-issues PARENT"
	cmd.Short = `*Beta* Search issues in an experiment.`
	cmd.Long = `This command is in Beta and may change without notice.

Search issues in an experiment.

  Searches the issues in an experiment, filtered and sorted.

  Arguments:
    PARENT: The experiment to search, as experiments/{experiment}, where
      {experiment} is the experiment ID. For example,
      experiments/1234567890.`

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

		if cmd.Flags().Changed("json") {
			diags := searchIssuesJson.Unmarshal(&searchIssuesReq)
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
		searchIssuesReq.Parent = args[0]

		response := w.Experiments.SearchIssues(ctx, searchIssuesReq)
		if searchIssuesLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", searchIssuesLimit)
		}
		if searchIssuesLimit > 0 {
			ctx = cmdio.WithLimit(ctx, searchIssuesLimit)
		}

		return cmdio.RenderIterator(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range searchIssuesOverrides {
		fn(cmd, &searchIssuesReq)
	}

	return cmd
}

func newSearchIssuesModular() *cobra.Command {
	cmd := &cobra.Command{}

	var searchIssuesReq experiments.SearchIssuesRequest
	var searchIssuesJson flags.JsonFlag
	var searchIssuesLimit int

	cmd.Flags().Var(&searchIssuesJson, "json", `either inline JSON string or @path/to/file.json with request body`)
	flags.PtrVar(cmd.Flags(), &searchIssuesReq.PageSize, "page-size", `Defaults to 20; values above 100 are clamped.`)
	flags.PtrVar(cmd.Flags(), &searchIssuesReq.Query, "query", `Case-insensitive substring match on title.`)
	flags.EnumVar(cmd.Flags(), &searchIssuesReq.SortKey, "sort-key", "IssueSortKey", `Defaults to SEVERITY. Supported values: [CREATE_TIME, LAST_SEEN_TIME, SEVERITY, UPDATE_TIME]`, "CREATE_TIME", "LAST_SEEN_TIME", "SEVERITY", "UPDATE_TIME")
	flags.EnumVar(cmd.Flags(), &searchIssuesReq.SortOrder, "sort-order", "SortOrder", `Defaults to DESCENDING. Supported values: [ASCENDING, DESCENDING]`, "ASCENDING", "DESCENDING")
	flags.EnumVar(cmd.Flags(), &searchIssuesReq.View, "view", "IssueView", `Defaults to BASIC. Supported values: [BASIC, FULL]`, "BASIC", "FULL")

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&searchIssuesLimit, "limit", 0, `Maximum number of results to return.`)
	flags.PtrVar(cmd.Flags(), &searchIssuesReq.PageToken, "page-token", `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "search-issues PARENT"
	cmd.Short = `*Beta* Search issues in an experiment.`
	cmd.Long = `This command is in Beta and may change without notice.

Search issues in an experiment.

  Searches the issues in an experiment, filtered and sorted.

  Arguments:
    PARENT: The experiment to search, as experiments/{experiment}, where
      {experiment} is the experiment ID. For example,
      experiments/1234567890.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, experiments.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&searchIssuesJson, &searchIssuesReq, &climodMapping, "experiments/v1.SearchIssuesRequest")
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
		searchIssuesReq.Parent = &args[0]

		if searchIssuesLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", searchIssuesLimit)
		}
		if searchIssuesLimit > 0 {
			ctx = cmdio.WithLimit(ctx, searchIssuesLimit)
		}
		items := c.SearchIssuesIter(sdkgo.WithPaginationUserAgent(ctx), searchIssuesReq)
		return cmdio.RenderSeq(cmdio.WithSortedKeys(ctx), items)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range searchIssuesModularOverrides {
		fn(cmd, &searchIssuesReq)
	}

	return cmd
}

// start search-logged-models command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var searchLoggedModelsOverrides []func(
	*cobra.Command,
	*ml.SearchLoggedModelsRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var searchLoggedModelsModularOverrides []func(
	*cobra.Command,
	*experiments.SearchLoggedModelsRequest,
)

func newSearchLoggedModels(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "experiments", newSearchLoggedModelsLegacy, newSearchLoggedModelsModular)
}

func newSearchLoggedModelsLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var searchLoggedModelsReq ml.SearchLoggedModelsRequest
	var searchLoggedModelsJson flags.JsonFlag

	cmd.Flags().Var(&searchLoggedModelsJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	// TODO: array: datasets
	// TODO: array: experiment_ids
	cmd.Flags().StringVar(&searchLoggedModelsReq.Filter, "filter", searchLoggedModelsReq.Filter, `A filter expression over logged model info and data that allows returning a subset of logged models.`)
	cmd.Flags().IntVar(&searchLoggedModelsReq.MaxResults, "max-results", searchLoggedModelsReq.MaxResults, `The maximum number of Logged Models to return.`)
	// TODO: array: order_by
	cmd.Flags().StringVar(&searchLoggedModelsReq.PageToken, "page-token", searchLoggedModelsReq.PageToken, `The token indicating the page of logged models to fetch.`)

	cmd.Use = "search-logged-models"
	cmd.Short = `Search logged models.`
	cmd.Long = `Search logged models.

  Search for Logged Models that satisfy specified search criteria.`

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
			diags := searchLoggedModelsJson.Unmarshal(&searchLoggedModelsReq)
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

		response, err := w.Experiments.SearchLoggedModels(ctx, searchLoggedModelsReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range searchLoggedModelsOverrides {
		fn(cmd, &searchLoggedModelsReq)
	}

	return cmd
}

func newSearchLoggedModelsModular() *cobra.Command {
	cmd := &cobra.Command{}

	var searchLoggedModelsReq experiments.SearchLoggedModelsRequest
	var searchLoggedModelsJson flags.JsonFlag

	cmd.Flags().Var(&searchLoggedModelsJson, "json", `either inline JSON string or @path/to/file.json with request body`)
	flags.PtrVar(cmd.Flags(), &searchLoggedModelsReq.Filter, "filter", `A filter expression over logged model info and data that allows returning a subset of logged models.`)
	flags.PtrVar(cmd.Flags(), &searchLoggedModelsReq.MaxResults, "max-results", `The maximum number of Logged Models to return.`)
	flags.PtrVar(cmd.Flags(), &searchLoggedModelsReq.PageToken, "page-token", `The token indicating the page of logged models to fetch.`)

	cmd.Use = "search-logged-models"
	cmd.Short = `Search logged models.`
	cmd.Long = `Search logged models.

  Search for Logged Models that satisfy specified search criteria.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, experiments.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&searchLoggedModelsJson, &searchLoggedModelsReq, &climodMapping, "experiments/v1.SearchLoggedModelsRequest")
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

		response, err := c.SearchLoggedModels(ctx, searchLoggedModelsReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range searchLoggedModelsModularOverrides {
		fn(cmd, &searchLoggedModelsReq)
	}

	return cmd
}

// start search-runs command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var searchRunsOverrides []func(
	*cobra.Command,
	*ml.SearchRuns,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var searchRunsModularOverrides []func(
	*cobra.Command,
	*experiments.SearchRunsRequest,
)

func newSearchRuns(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "experiments", newSearchRunsLegacy, newSearchRunsModular)
}

func newSearchRunsLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var searchRunsReq ml.SearchRuns
	var searchRunsJson flags.JsonFlag
	// Registered for all paginated methods. Validated at call time in the
	// method-call template. Paginated list methods never have Wait or LRO
	// branches, so the method-call path is always reached.
	var searchRunsLimit int

	cmd.Flags().Var(&searchRunsJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	// TODO: array: experiment_ids
	cmd.Flags().StringVar(&searchRunsReq.Filter, "filter", searchRunsReq.Filter, `A filter expression over params, metrics, and tags, that allows returning a subset of runs.`)
	cmd.Flags().IntVar(&searchRunsReq.MaxResults, "max-results", searchRunsReq.MaxResults, `Maximum number of runs desired.`)
	// TODO: array: order_by
	cmd.Flags().Var(&searchRunsReq.RunViewType, "run-view-type", `Whether to display only active, only deleted, or all runs. Supported values: [ACTIVE_ONLY, ALL, DELETED_ONLY]`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&searchRunsLimit, "limit", 0, `Maximum number of results to return.`)

	// Hidden pagination flags (internal API parameters).
	cmd.Flags().StringVar(&searchRunsReq.PageToken, "page-token", searchRunsReq.PageToken, `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "search-runs"
	cmd.Short = `Search for runs.`
	cmd.Long = `Search for runs.

  Searches for runs that satisfy expressions.

  Search expressions can use metric, param, and tag keys.`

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
			diags := searchRunsJson.Unmarshal(&searchRunsReq)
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

		response := w.Experiments.SearchRuns(ctx, searchRunsReq)
		if searchRunsLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", searchRunsLimit)
		}
		if searchRunsLimit > 0 {
			ctx = cmdio.WithLimit(ctx, searchRunsLimit)
		}

		return cmdio.RenderIterator(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range searchRunsOverrides {
		fn(cmd, &searchRunsReq)
	}

	return cmd
}

func newSearchRunsModular() *cobra.Command {
	cmd := &cobra.Command{}

	var searchRunsReq experiments.SearchRunsRequest
	var searchRunsJson flags.JsonFlag
	var searchRunsLimit int

	cmd.Flags().Var(&searchRunsJson, "json", `either inline JSON string or @path/to/file.json with request body`)
	flags.PtrVar(cmd.Flags(), &searchRunsReq.Filter, "filter", `A filter expression over params, metrics, and tags, that allows returning a subset of runs.`)
	flags.PtrVar(cmd.Flags(), &searchRunsReq.MaxResults, "max-results", `Maximum number of runs desired.`)
	flags.EnumVar(cmd.Flags(), &searchRunsReq.RunViewType, "run-view-type", "ViewType", `Whether to display only active, only deleted, or all runs. Supported values: [ACTIVE_ONLY, ALL, DELETED_ONLY]`, "ACTIVE_ONLY", "ALL", "DELETED_ONLY")

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&searchRunsLimit, "limit", 0, `Maximum number of results to return.`)
	flags.PtrVar(cmd.Flags(), &searchRunsReq.PageToken, "page-token", `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "search-runs"
	cmd.Short = `Search for runs.`
	cmd.Long = `Search for runs.

  Searches for runs that satisfy expressions.

  Search expressions can use metric, param, and tag keys.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, experiments.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&searchRunsJson, &searchRunsReq, &climodMapping, "experiments/v1.SearchRunsRequest")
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

		if searchRunsLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", searchRunsLimit)
		}
		if searchRunsLimit > 0 {
			ctx = cmdio.WithLimit(ctx, searchRunsLimit)
		}
		items := c.SearchRunsIter(sdkgo.WithPaginationUserAgent(ctx), searchRunsReq)
		return cmdio.RenderSeq(cmdio.WithSortedKeys(ctx), items)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range searchRunsModularOverrides {
		fn(cmd, &searchRunsReq)
	}

	return cmd
}

// start set-experiment-tag command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var setExperimentTagOverrides []func(
	*cobra.Command,
	*ml.SetExperimentTag,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var setExperimentTagModularOverrides []func(
	*cobra.Command,
	*experiments.SetExperimentTagRequest,
)

func newSetExperimentTag(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "experiments", newSetExperimentTagLegacy, newSetExperimentTagModular)
}

func newSetExperimentTagLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var setExperimentTagReq ml.SetExperimentTag
	var setExperimentTagJson flags.JsonFlag

	cmd.Flags().Var(&setExperimentTagJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Use = "set-experiment-tag EXPERIMENT_ID KEY VALUE"
	cmd.Short = `Set a tag for an experiment.`
	cmd.Long = `Set a tag for an experiment.

  Sets a tag on an experiment. Experiment tags are metadata that can be updated.

  Arguments:
    EXPERIMENT_ID: ID of the experiment under which to log the tag. Must be provided.
    KEY: Key of the tag. Keys are at most 255 characters long. Setting a key that
      already exists replaces its value. System tags such as mlflow.ownerId,
      mlflow.ownerEmail and mlflow.experimentType cannot be set.
    VALUE: Value of the tag. Values are at most 65535 characters long.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(0)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, no positional arguments are allowed. Provide 'experiment_id', 'key', 'value' in your JSON input")
			}
			return nil
		}
		check := root.ExactArgs(3)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		if cmd.Flags().Changed("json") {
			diags := setExperimentTagJson.Unmarshal(&setExperimentTagReq)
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
			setExperimentTagReq.ExperimentId = args[0]
		}
		if !cmd.Flags().Changed("json") {
			setExperimentTagReq.Key = args[1]
		}
		if !cmd.Flags().Changed("json") {
			setExperimentTagReq.Value = args[2]
		}

		err = w.Experiments.SetExperimentTag(ctx, setExperimentTagReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range setExperimentTagOverrides {
		fn(cmd, &setExperimentTagReq)
	}

	return cmd
}

func newSetExperimentTagModular() *cobra.Command {
	cmd := &cobra.Command{}

	var setExperimentTagReq experiments.SetExperimentTagRequest
	var setExperimentTagJson flags.JsonFlag

	cmd.Flags().Var(&setExperimentTagJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Use = "set-experiment-tag EXPERIMENT_ID KEY VALUE"
	cmd.Short = `Set a tag for an experiment.`
	cmd.Long = `Set a tag for an experiment.

  Sets a tag on an experiment. Experiment tags are metadata that can be updated.

  Arguments:
    EXPERIMENT_ID: ID of the experiment under which to log the tag. Must be provided.
    KEY: Key of the tag. Keys are at most 255 characters long. Setting a key that
      already exists replaces its value. System tags such as mlflow.ownerId,
      mlflow.ownerEmail and mlflow.experimentType cannot be set.
    VALUE: Value of the tag. Values are at most 65535 characters long.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(0)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, no positional arguments are allowed. Provide 'experiment_id', 'key', 'value' in your JSON input")
			}
			return nil
		}
		check := root.ExactArgs(3)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, experiments.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&setExperimentTagJson, &setExperimentTagReq, &climodMapping, "experiments/v1.SetExperimentTagRequest")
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
			setExperimentTagReq.ExperimentId = &args[0]
		}
		if !cmd.Flags().Changed("json") {
			setExperimentTagReq.Key = &args[1]
		}
		if !cmd.Flags().Changed("json") {
			setExperimentTagReq.Value = &args[2]
		}

		// The classic SDK sends a required field that nothing sets as its zero value.
		if setExperimentTagReq.ExperimentId == nil {
			setExperimentTagReq.ExperimentId = new(string)
		}
		if setExperimentTagReq.Key == nil {
			setExperimentTagReq.Key = new(string)
		}
		if setExperimentTagReq.Value == nil {
			setExperimentTagReq.Value = new(string)
		}

		_, err = c.SetExperimentTag(ctx, setExperimentTagReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range setExperimentTagModularOverrides {
		fn(cmd, &setExperimentTagReq)
	}

	return cmd
}

// start set-logged-model-tags command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var setLoggedModelTagsOverrides []func(
	*cobra.Command,
	*ml.SetLoggedModelTagsRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var setLoggedModelTagsModularOverrides []func(
	*cobra.Command,
	*experiments.SetLoggedModelTagsRequest,
)

func newSetLoggedModelTags(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "experiments", newSetLoggedModelTagsLegacy, newSetLoggedModelTagsModular)
}

func newSetLoggedModelTagsLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var setLoggedModelTagsReq ml.SetLoggedModelTagsRequest
	var setLoggedModelTagsJson flags.JsonFlag

	cmd.Flags().Var(&setLoggedModelTagsJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	// TODO: array: tags

	cmd.Use = "set-logged-model-tags MODEL_ID"
	cmd.Short = `Set tags for a logged model.`
	cmd.Long = `Set tags for a logged model.

  Arguments:
    MODEL_ID: The ID of the logged model to set the tags on.`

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
			diags := setLoggedModelTagsJson.Unmarshal(&setLoggedModelTagsReq)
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
		setLoggedModelTagsReq.ModelId = args[0]

		err = w.Experiments.SetLoggedModelTags(ctx, setLoggedModelTagsReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range setLoggedModelTagsOverrides {
		fn(cmd, &setLoggedModelTagsReq)
	}

	return cmd
}

func newSetLoggedModelTagsModular() *cobra.Command {
	cmd := &cobra.Command{}

	var setLoggedModelTagsReq experiments.SetLoggedModelTagsRequest
	var setLoggedModelTagsJson flags.JsonFlag

	cmd.Flags().Var(&setLoggedModelTagsJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Use = "set-logged-model-tags MODEL_ID"
	cmd.Short = `Set tags for a logged model.`
	cmd.Long = `Set tags for a logged model.

  Arguments:
    MODEL_ID: The ID of the logged model to set the tags on.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, experiments.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&setLoggedModelTagsJson, &setLoggedModelTagsReq, &climodMapping, "experiments/v1.SetLoggedModelTagsRequest")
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
		setLoggedModelTagsReq.ModelId = &args[0]

		_, err = c.SetLoggedModelTags(ctx, setLoggedModelTagsReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range setLoggedModelTagsModularOverrides {
		fn(cmd, &setLoggedModelTagsReq)
	}

	return cmd
}

// start set-permissions command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var setPermissionsOverrides []func(
	*cobra.Command,
	*ml.ExperimentPermissionsRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var setPermissionsModularOverrides []func(
	*cobra.Command,
	*accessmanagement.SetObjectPermissionsRequest,
)

func newSetPermissions(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "experiments", newSetPermissionsLegacy, newSetPermissionsModular)
}

func newSetPermissionsLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var setPermissionsReq ml.ExperimentPermissionsRequest
	var setPermissionsJson flags.JsonFlag

	cmd.Flags().Var(&setPermissionsJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	// TODO: array: access_control_list

	cmd.Use = "set-permissions EXPERIMENT_ID"
	cmd.Short = `Set experiment permissions.`
	cmd.Long = `Set experiment permissions.

  Sets permissions on an object, replacing existing permissions if they exist.
  Deletes all direct permissions if none are specified. Objects can inherit
  permissions from their root object.

  Arguments:
    EXPERIMENT_ID: The experiment for which to get or manage permissions.`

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
		setPermissionsReq.ExperimentId = args[0]

		response, err := w.Experiments.SetPermissions(ctx, setPermissionsReq)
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

func newSetPermissionsModular() *cobra.Command {
	cmd := &cobra.Command{}

	var setPermissionsReq accessmanagement.SetObjectPermissionsRequest
	var setPermissionsJson flags.JsonFlag

	cmd.Flags().Var(&setPermissionsJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Use = "set-permissions EXPERIMENT_ID"
	cmd.Short = `Set experiment permissions.`
	cmd.Long = `Set experiment permissions.

  Sets permissions on an object, replacing existing permissions if they exist.
  Deletes all direct permissions if none are specified. Objects can inherit
  permissions from their root object.

  Arguments:
    EXPERIMENT_ID: The experiment for which to get or manage permissions.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, accessmanagement.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&setPermissionsJson, &setPermissionsReq, &climodMapping, "accessmanagement/v1.SetObjectPermissionsRequest")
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
		setPermissionsReq.RequestObjectId = &args[0]

		// sdk-go's generic permissions method takes the object type that this path fixes.
		setPermissionsReq.RequestObjectType = new("experiments")

		response, err := c.SetObjectPermissions(ctx, setPermissionsReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range setPermissionsModularOverrides {
		fn(cmd, &setPermissionsReq)
	}

	return cmd
}

// start set-tag command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var setTagOverrides []func(
	*cobra.Command,
	*ml.SetTag,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var setTagModularOverrides []func(
	*cobra.Command,
	*experiments.SetTagRequest,
)

func newSetTag(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "experiments", newSetTagLegacy, newSetTagModular)
}

func newSetTagLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var setTagReq ml.SetTag
	var setTagJson flags.JsonFlag

	cmd.Flags().Var(&setTagJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().StringVar(&setTagReq.RunId, "run-id", setTagReq.RunId, `ID of the run under which to log the tag.`)
	cmd.Flags().StringVar(&setTagReq.RunUuid, "run-uuid", setTagReq.RunUuid, `[Deprecated, use run_id instead] ID of the run under which to log the tag.`)

	cmd.Use = "set-tag KEY VALUE"
	cmd.Short = `Set a tag for a run.`
	cmd.Long = `Set a tag for a run.

  Sets a tag on a run. Tags are run metadata that can be updated during a run
  and after a run completes.

  Arguments:
    KEY: Name of the tag. Keys up to 250 bytes in size are supported.
    VALUE: String value of the tag being logged. Values up to 64KB in size are
      supported.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(0)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, no positional arguments are allowed. Provide 'key', 'value' in your JSON input")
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
			diags := setTagJson.Unmarshal(&setTagReq)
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
			setTagReq.Key = args[0]
		}
		if !cmd.Flags().Changed("json") {
			setTagReq.Value = args[1]
		}

		err = w.Experiments.SetTag(ctx, setTagReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range setTagOverrides {
		fn(cmd, &setTagReq)
	}

	return cmd
}

func newSetTagModular() *cobra.Command {
	cmd := &cobra.Command{}

	var setTagReq experiments.SetTagRequest
	var setTagJson flags.JsonFlag

	cmd.Flags().Var(&setTagJson, "json", `either inline JSON string or @path/to/file.json with request body`)
	flags.PtrVar(cmd.Flags(), &setTagReq.RunId, "run-id", `ID of the run under which to log the tag.`)
	flags.PtrVar(cmd.Flags(), &setTagReq.RunUuid, "run-uuid", `[Deprecated, use run_id instead] ID of the run under which to log the tag.`)

	cmd.Use = "set-tag KEY VALUE"
	cmd.Short = `Set a tag for a run.`
	cmd.Long = `Set a tag for a run.

  Sets a tag on a run. Tags are run metadata that can be updated during a run
  and after a run completes.

  Arguments:
    KEY: Name of the tag. Keys up to 250 bytes in size are supported.
    VALUE: String value of the tag being logged. Values up to 64KB in size are
      supported.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(0)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, no positional arguments are allowed. Provide 'key', 'value' in your JSON input")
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
		c, err := sdkgo.NewClient(ctx, w.Config, experiments.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&setTagJson, &setTagReq, &climodMapping, "experiments/v1.SetTagRequest")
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
			setTagReq.Key = &args[0]
		}
		if !cmd.Flags().Changed("json") {
			setTagReq.Value = &args[1]
		}

		// The classic SDK sends a required field that nothing sets as its zero value.
		if setTagReq.Key == nil {
			setTagReq.Key = new(string)
		}
		if setTagReq.Value == nil {
			setTagReq.Value = new(string)
		}

		_, err = c.SetTag(ctx, setTagReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range setTagModularOverrides {
		fn(cmd, &setTagReq)
	}

	return cmd
}

// start update-experiment command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateExperimentOverrides []func(
	*cobra.Command,
	*ml.UpdateExperiment,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateExperimentModularOverrides []func(
	*cobra.Command,
	*experiments.UpdateExperimentRequest,
)

func newUpdateExperiment(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "experiments", newUpdateExperimentLegacy, newUpdateExperimentModular)
}

func newUpdateExperimentLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var updateExperimentReq ml.UpdateExperiment
	var updateExperimentJson flags.JsonFlag

	cmd.Flags().Var(&updateExperimentJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().StringVar(&updateExperimentReq.NewName, "new-name", updateExperimentReq.NewName, `New name for the experiment, as an absolute path in the workspace.`)

	cmd.Use = "update-experiment EXPERIMENT_ID"
	cmd.Short = `Update an experiment.`
	cmd.Long = `Update an experiment.

  Updates experiment metadata. Only workspace experiments can be updated; a
  notebook experiment takes its name from its notebook.

  Arguments:
    EXPERIMENT_ID: ID of the associated experiment.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(0)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, no positional arguments are allowed. Provide 'experiment_id' in your JSON input")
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
			diags := updateExperimentJson.Unmarshal(&updateExperimentReq)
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
			updateExperimentReq.ExperimentId = args[0]
		}

		err = w.Experiments.UpdateExperiment(ctx, updateExperimentReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range updateExperimentOverrides {
		fn(cmd, &updateExperimentReq)
	}

	return cmd
}

func newUpdateExperimentModular() *cobra.Command {
	cmd := &cobra.Command{}

	var updateExperimentReq experiments.UpdateExperimentRequest
	var updateExperimentJson flags.JsonFlag

	cmd.Flags().Var(&updateExperimentJson, "json", `either inline JSON string or @path/to/file.json with request body`)
	flags.PtrVar(cmd.Flags(), &updateExperimentReq.NewName, "new-name", `New name for the experiment, as an absolute path in the workspace.`)

	cmd.Use = "update-experiment EXPERIMENT_ID"
	cmd.Short = `Update an experiment.`
	cmd.Long = `Update an experiment.

  Updates experiment metadata. Only workspace experiments can be updated; a
  notebook experiment takes its name from its notebook.

  Arguments:
    EXPERIMENT_ID: ID of the associated experiment.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(0)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, no positional arguments are allowed. Provide 'experiment_id' in your JSON input")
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
		c, err := sdkgo.NewClient(ctx, w.Config, experiments.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&updateExperimentJson, &updateExperimentReq, &climodMapping, "experiments/v1.UpdateExperimentRequest")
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
			updateExperimentReq.ExperimentId = &args[0]
		}

		// The classic SDK sends a required field that nothing sets as its zero value.
		if updateExperimentReq.ExperimentId == nil {
			updateExperimentReq.ExperimentId = new(string)
		}

		_, err = c.UpdateExperiment(ctx, updateExperimentReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range updateExperimentModularOverrides {
		fn(cmd, &updateExperimentReq)
	}

	return cmd
}

// start update-issue command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateIssueOverrides []func(
	*cobra.Command,
	*ml.UpdateIssueRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateIssueModularOverrides []func(
	*cobra.Command,
	*experiments.UpdateIssueRequest,
)

func newUpdateIssue() *cobra.Command {
	cmd := &cobra.Command{}

	var updateIssueReq ml.UpdateIssueRequest
	updateIssueReq.Issue = ml.Issue{}
	var updateIssueJson flags.JsonFlag

	cmd.Flags().Var(&updateIssueJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	// TODO: array: categories
	cmd.Flags().StringVar(&updateIssueReq.Issue.Description, "description", updateIssueReq.Issue.Description, `Markdown, at most 32 KiB.`)
	var lastSeenTimeParam string
	cmd.Flags().StringVar(&lastSeenTimeParam, "last-seen-time", lastSeenTimeParam, `The request time of the latest trace the Issue affects.`)
	// TODO: map via StringToStringVar: metadata
	cmd.Flags().StringVar(&updateIssueReq.Issue.Name, "name", updateIssueReq.Issue.Name, `The Issue's resource name, as experiments/{experiment}/issues/{issue}, where {experiment} is the experiment ID and {issue} is the Issue ID: iss- followed by 32 lowercase hex digits.`)
	cmd.Flags().StringVar(&updateIssueReq.Issue.SourceId, "source-id", updateIssueReq.Issue.SourceId, `Set once at create.`)
	cmd.Flags().Var(&updateIssueReq.Issue.SourceType, "source-type", `Set once at create. Supported values: [ADHOC_RUN, MANUAL, SCHEDULED_RUN, SINGLE_TRACE_ANALYSIS]`)
	cmd.Flags().Var(&updateIssueReq.Issue.Status, "status", `Defaults to PENDING on create, and can't be cleared. Supported values: [PENDING, REJECTED, RESOLVED]`)
	// TODO: map via StringToStringVar: tags

	cmd.Use = "update-issue NAME UPDATE_MASK TITLE SEVERITY"
	cmd.Short = `*Beta* Update an issue.`
	cmd.Long = `This command is in Beta and may change without notice.

Update an issue.

  Updates the fields of an issue named in update_mask.

  Arguments:
    NAME: The Issue's resource name, as experiments/{experiment}/issues/{issue},
      where {experiment} is the experiment ID and {issue} is the Issue ID:
      iss- followed by 32 lowercase hex digits. For example,
      experiments/1234567890/issues/iss-0123456789abcdef0123456789abcdef.
    UPDATE_MASK: Accepts title, description, status, severity, categories, tags,
      last_seen_time, and metadata.<key>. A path with an empty value clears the
      field, except that title, status, and severity can't be cleared, and
      last_seen_time can be cleared only when source_type is MANUAL. categories
      and tags are replaced whole. metadata is updated per key: a metadata.<key>
      path sets that key from issue.metadata, or removes it when issue.metadata
      lacks it, and leaves the other keys alone. A bare metadata path is
      rejected.
    TITLE: Non-empty, at most 250 UTF-8 bytes.
    SEVERITY: Cannot be cleared: an Issue without a severity would match no severity
      filter.
      Supported values: [HIGH, LOW, MEDIUM]`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(2)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, provide only NAME, UPDATE_MASK as positional arguments. Provide 'title', 'severity' in your JSON input")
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
			diags := updateIssueJson.Unmarshal(&updateIssueReq.Issue)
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
		updateIssueReq.Name = args[0]
		if args[1] != "" {
			updateMaskArray := strings.Split(args[1], ",")
			updateIssueReq.UpdateMask = *fieldmask.New(updateMaskArray)
		}
		if !cmd.Flags().Changed("json") {
			updateIssueReq.Issue.Title = args[2]
		}
		if !cmd.Flags().Changed("json") {
			_, err = fmt.Sscan(args[3], &updateIssueReq.Issue.Severity)
			if err != nil {
				return fmt.Errorf("invalid SEVERITY: %s", args[3])
			}

		}

		if lastSeenTimeParam != "" {
			lastSeenTimeBytes := []byte(fmt.Sprintf("\"%s\"", lastSeenTimeParam))
			var lastSeenTimeField sdktime.Time
			err = json.Unmarshal(lastSeenTimeBytes, &lastSeenTimeField)
			if err != nil {
				return fmt.Errorf("invalid LAST_SEEN_TIME: %s", lastSeenTimeParam)
			}
			updateIssueReq.Issue.LastSeenTime = &lastSeenTimeField
		}

		response, err := w.Experiments.UpdateIssue(ctx, updateIssueReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range updateIssueOverrides {
		fn(cmd, &updateIssueReq)
	}

	return cmd
}

// start update-permissions command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updatePermissionsOverrides []func(
	*cobra.Command,
	*ml.ExperimentPermissionsRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updatePermissionsModularOverrides []func(
	*cobra.Command,
	*accessmanagement.UpdateObjectPermissionsRequest,
)

func newUpdatePermissions(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "experiments", newUpdatePermissionsLegacy, newUpdatePermissionsModular)
}

func newUpdatePermissionsLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var updatePermissionsReq ml.ExperimentPermissionsRequest
	var updatePermissionsJson flags.JsonFlag

	cmd.Flags().Var(&updatePermissionsJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	// TODO: array: access_control_list

	cmd.Use = "update-permissions EXPERIMENT_ID"
	cmd.Short = `Update experiment permissions.`
	cmd.Long = `Update experiment permissions.

  Updates the permissions on an experiment. Experiments can inherit permissions
  from their root object.

  Arguments:
    EXPERIMENT_ID: The experiment for which to get or manage permissions.`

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
		updatePermissionsReq.ExperimentId = args[0]

		response, err := w.Experiments.UpdatePermissions(ctx, updatePermissionsReq)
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

func newUpdatePermissionsModular() *cobra.Command {
	cmd := &cobra.Command{}

	var updatePermissionsReq accessmanagement.UpdateObjectPermissionsRequest
	var updatePermissionsJson flags.JsonFlag

	cmd.Flags().Var(&updatePermissionsJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Use = "update-permissions EXPERIMENT_ID"
	cmd.Short = `Update experiment permissions.`
	cmd.Long = `Update experiment permissions.

  Updates the permissions on an experiment. Experiments can inherit permissions
  from their root object.

  Arguments:
    EXPERIMENT_ID: The experiment for which to get or manage permissions.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, accessmanagement.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&updatePermissionsJson, &updatePermissionsReq, &climodMapping, "accessmanagement/v1.UpdateObjectPermissionsRequest")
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
		updatePermissionsReq.RequestObjectId = &args[0]

		// sdk-go's generic permissions method takes the object type that this path fixes.
		updatePermissionsReq.RequestObjectType = new("experiments")

		response, err := c.UpdateObjectPermissions(ctx, updatePermissionsReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range updatePermissionsModularOverrides {
		fn(cmd, &updatePermissionsReq)
	}

	return cmd
}

// start update-run command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateRunOverrides []func(
	*cobra.Command,
	*ml.UpdateRun,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateRunModularOverrides []func(
	*cobra.Command,
	*experiments.UpdateRunRequest,
)

func newUpdateRun(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "experiments", newUpdateRunLegacy, newUpdateRunModular)
}

func newUpdateRunLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var updateRunReq ml.UpdateRun
	var updateRunJson flags.JsonFlag

	cmd.Flags().Var(&updateRunJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().Int64Var(&updateRunReq.EndTime, "end-time", updateRunReq.EndTime, `Unix timestamp in milliseconds of when the run ended.`)
	cmd.Flags().StringVar(&updateRunReq.RunId, "run-id", updateRunReq.RunId, `ID of the run to update.`)
	cmd.Flags().StringVar(&updateRunReq.RunName, "run-name", updateRunReq.RunName, `Updated name of the run.`)
	cmd.Flags().StringVar(&updateRunReq.RunUuid, "run-uuid", updateRunReq.RunUuid, `[Deprecated, use run_id instead] ID of the run to update.`)
	cmd.Flags().Var(&updateRunReq.Status, "status", `Updated status of the run. Supported values: [FAILED, FINISHED, KILLED, RUNNING, SCHEDULED]`)

	cmd.Use = "update-run"
	cmd.Short = `Update a run.`
	cmd.Long = `Update a run.

  Updates run metadata.`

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
			diags := updateRunJson.Unmarshal(&updateRunReq)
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

		response, err := w.Experiments.UpdateRun(ctx, updateRunReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range updateRunOverrides {
		fn(cmd, &updateRunReq)
	}

	return cmd
}

func newUpdateRunModular() *cobra.Command {
	cmd := &cobra.Command{}

	var updateRunReq experiments.UpdateRunRequest
	var updateRunJson flags.JsonFlag

	cmd.Flags().Var(&updateRunJson, "json", `either inline JSON string or @path/to/file.json with request body`)
	flags.PtrVar(cmd.Flags(), &updateRunReq.EndTime, "end-time", `Unix timestamp in milliseconds of when the run ended.`)
	flags.PtrVar(cmd.Flags(), &updateRunReq.RunId, "run-id", `ID of the run to update.`)
	flags.PtrVar(cmd.Flags(), &updateRunReq.RunName, "run-name", `Updated name of the run.`)
	flags.PtrVar(cmd.Flags(), &updateRunReq.RunUuid, "run-uuid", `[Deprecated, use run_id instead] ID of the run to update.`)
	flags.EnumVar(cmd.Flags(), &updateRunReq.Status, "status", "UpdateRunStatus", `Updated status of the run. Supported values: [FAILED, FINISHED, KILLED, RUNNING, SCHEDULED]`, "FAILED", "FINISHED", "KILLED", "RUNNING", "SCHEDULED")

	cmd.Use = "update-run"
	cmd.Short = `Update a run.`
	cmd.Long = `Update a run.

  Updates run metadata.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, experiments.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&updateRunJson, &updateRunReq, &climodMapping, "experiments/v1.UpdateRunRequest")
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

		response, err := c.UpdateRun(ctx, updateRunReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range updateRunModularOverrides {
		fn(cmd, &updateRunReq)
	}

	return cmd
}

// end service Experiments
