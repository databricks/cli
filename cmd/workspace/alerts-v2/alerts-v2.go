// Code generated from OpenAPI specs by Databricks SDK Generator. DO NOT EDIT.

package alerts_v2

import (
	"context"
	"errors"
	"fmt"
	"iter"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/cli/libs/sdkgo"
	"github.com/databricks/databricks-sdk-go/service/sql"
	alerts "github.com/databricks/sdk-go/alerts/v2"
	"github.com/spf13/cobra"
)

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var cmdOverrides []func(*cobra.Command)

// Spec declares the command for this service.
var Spec = root.CommandSpec{
	Use:     "alerts-v2",
	Short:   `New version of SQL Alerts.`,
	GroupID: "sql",
	Build:   buildCommand,
}

func buildCommand(ctx context.Context, cmd *cobra.Command) {
	cmd.Long = `New version of SQL Alerts`
	cmd.RunE = root.ReportUnknownSubcommand

	cmd.Annotations = map[string]string{
		"launch_stage":         "GA",
		"launch_stage_display": "GA",
	}

	// Add methods
	cmd.AddCommand(newCreateAlert(ctx))
	cmd.AddCommand(newGetAlert(ctx))
	cmd.AddCommand(newListAlerts(ctx))
	cmd.AddCommand(newTrashAlert(ctx))
	cmd.AddCommand(newUpdateAlert())

	// Apply optional overrides to this command.
	for _, fn := range cmdOverrides {
		fn(cmd)
	}
}

// start create-alert command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createAlertOverrides []func(
	*cobra.Command,
	*sql.CreateAlertV2Request,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createAlertModularOverrides []func(
	*cobra.Command,
	*alerts.CreateAlertRequest,
)

func newCreateAlert(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "alerts-v2", newCreateAlertLegacy, newCreateAlertModular)
}

func newCreateAlertLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var createAlertReq sql.CreateAlertV2Request
	createAlertReq.Alert = sql.AlertV2{}
	var createAlertJson flags.JsonFlag

	cmd.Flags().Var(&createAlertJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().StringVar(&createAlertReq.Alert.CustomDescription, "custom-description", createAlertReq.Alert.CustomDescription, `Custom description for the alert, used as the notification body.`)
	cmd.Flags().StringVar(&createAlertReq.Alert.CustomSummary, "custom-summary", createAlertReq.Alert.CustomSummary, `Custom summary for the alert, used as the notification subject.`)
	cmd.Flags().Var(&createAlertReq.Alert.CustomTemplateFormat, "custom-template-format", `The format used to interpret the custom_summary and custom_description templates. Supported values: [HTML, MARKDOWN]`)
	// TODO: complex arg: effective_run_as
	// TODO: array: parameters
	cmd.Flags().StringVar(&createAlertReq.Alert.ParentPath, "parent-path", createAlertReq.Alert.ParentPath, `The workspace path of the folder containing the alert.`)
	// TODO: complex arg: run_as
	cmd.Flags().StringVar(&createAlertReq.Alert.RunAsUserName, "run-as-user-name", createAlertReq.Alert.RunAsUserName, `Deprecated: Use run_as field instead.`)

	cmd.Use = "create-alert DISPLAY_NAME QUERY_TEXT WAREHOUSE_ID EVALUATION SCHEDULE"
	cmd.Short = `Create an alert.`
	cmd.Long = `Create an alert.

  Creates an alert that runs query_text on the given schedule and evaluates
  the result against the configured condition.

  Arguments:
    DISPLAY_NAME: The display name of the alert.
    QUERY_TEXT: Text of the query to be run.
    WAREHOUSE_ID: ID of the SQL warehouse attached to the alert.
    EVALUATION: Condition evaluated against the query result, and who is notified when it
      is met.
    SCHEDULE: Schedule on which the alert runs its query and evaluates the condition.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(0)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, no positional arguments are allowed. Provide 'display_name', 'query_text', 'warehouse_id', 'evaluation', 'schedule' in your JSON input")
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
			diags := createAlertJson.Unmarshal(&createAlertReq.Alert)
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
			createAlertReq.Alert.DisplayName = args[0]
		}
		if !cmd.Flags().Changed("json") {
			createAlertReq.Alert.QueryText = args[1]
		}
		if !cmd.Flags().Changed("json") {
			createAlertReq.Alert.WarehouseId = args[2]
		}
		if !cmd.Flags().Changed("json") {
			_, err = fmt.Sscan(args[3], &createAlertReq.Alert.Evaluation)
			if err != nil {
				return fmt.Errorf("invalid EVALUATION: %s", args[3])
			}

		}
		if !cmd.Flags().Changed("json") {
			_, err = fmt.Sscan(args[4], &createAlertReq.Alert.Schedule)
			if err != nil {
				return fmt.Errorf("invalid SCHEDULE: %s", args[4])
			}

		}

		response, err := w.AlertsV2.CreateAlert(ctx, createAlertReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createAlertOverrides {
		fn(cmd, &createAlertReq)
	}

	return cmd
}

func newCreateAlertModular() *cobra.Command {
	cmd := &cobra.Command{}

	var createAlertReq alerts.CreateAlertRequest
	createAlertReq.Alert = &alerts.Alert{}
	var createAlertJson flags.JsonFlag

	cmd.Flags().Var(&createAlertJson, "json", `either inline JSON string or @path/to/file.json with request body`)
	flags.PtrVar(cmd.Flags(), &createAlertReq.Alert.CustomDescription, "custom-description", `Custom description for the alert, used as the notification body.`)
	flags.PtrVar(cmd.Flags(), &createAlertReq.Alert.CustomSummary, "custom-summary", `Custom summary for the alert, used as the notification subject.`)
	flags.EnumVar(cmd.Flags(), &createAlertReq.Alert.CustomTemplateFormat, "custom-template-format", "CustomTemplateFormat", `The format used to interpret the custom_summary and custom_description templates. Supported values: [HTML, MARKDOWN]`, "HTML", "MARKDOWN")
	flags.PtrVar(cmd.Flags(), &createAlertReq.Alert.ParentPath, "parent-path", `The workspace path of the folder containing the alert.`)
	flags.PtrVar(cmd.Flags(), &createAlertReq.Alert.RunAsUserName, "run-as-user-name", `Deprecated: Use run_as field instead.`)

	cmd.Use = "create-alert DISPLAY_NAME QUERY_TEXT WAREHOUSE_ID EVALUATION SCHEDULE"
	cmd.Short = `Create an alert.`
	cmd.Long = `Create an alert.

  Creates an alert that runs query_text on the given schedule and evaluates
  the result against the configured condition.

  Arguments:
    DISPLAY_NAME: The display name of the alert.
    QUERY_TEXT: Text of the query to be run.
    WAREHOUSE_ID: ID of the SQL warehouse attached to the alert.
    EVALUATION: Condition evaluated against the query result, and who is notified when it
      is met.
    SCHEDULE: Schedule on which the alert runs its query and evaluates the condition.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(0)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, no positional arguments are allowed. Provide 'display_name', 'query_text', 'warehouse_id', 'evaluation', 'schedule' in your JSON input")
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
		c, err := sdkgo.NewClient(ctx, w.Config, alerts.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&createAlertJson, createAlertReq.Alert, &climodMapping, "alerts/v2.Alert")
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
			createAlertReq.Alert.DisplayName = &args[0]
		}
		if !cmd.Flags().Changed("json") {
			createAlertReq.Alert.QueryText = &args[1]
		}
		if !cmd.Flags().Changed("json") {
			createAlertReq.Alert.WarehouseId = &args[2]
		}
		if !cmd.Flags().Changed("json") {
			// The legacy command's fmt.Sscan fails on a message or a list.
			return fmt.Errorf("invalid EVALUATION: %s", args[3])
		}
		if !cmd.Flags().Changed("json") {
			// The legacy command's fmt.Sscan fails on a message or a list.
			return fmt.Errorf("invalid SCHEDULE: %s", args[4])
		}

		// The classic SDK sends a required field that nothing sets as its zero value.
		if createAlertReq.Alert.DisplayName == nil {
			createAlertReq.Alert.DisplayName = new(string)
		}
		// A required message gets an empty one, whose own fields stay unset.
		if createAlertReq.Alert.Evaluation == nil {
			createAlertReq.Alert.Evaluation = new(alerts.AlertEvaluation)
		}
		if createAlertReq.Alert.QueryText == nil {
			createAlertReq.Alert.QueryText = new(string)
		}
		// A required message gets an empty one, whose own fields stay unset.
		if createAlertReq.Alert.Schedule == nil {
			createAlertReq.Alert.Schedule = new(alerts.CronSchedule)
		}
		if createAlertReq.Alert.WarehouseId == nil {
			createAlertReq.Alert.WarehouseId = new(string)
		}

		response, err := c.CreateAlert(ctx, createAlertReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createAlertModularOverrides {
		fn(cmd, &createAlertReq)
	}

	return cmd
}

// start get-alert command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getAlertOverrides []func(
	*cobra.Command,
	*sql.GetAlertV2Request,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getAlertModularOverrides []func(
	*cobra.Command,
	*alerts.GetAlertRequest,
)

func newGetAlert(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "alerts-v2", newGetAlertLegacy, newGetAlertModular)
}

func newGetAlertLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var getAlertReq sql.GetAlertV2Request

	cmd.Use = "get-alert ID"
	cmd.Short = `Get an alert.`
	cmd.Long = `Get an alert.

  Gets an alert.

  Arguments:
    ID: ID of the alert to retrieve, as returned in the alert's id field.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		if len(args) == 0 {
			sp := cmdio.NewSpinner(ctx)
			sp.Update("No ID argument specified. Loading names for Alerts V2 drop-down.")
			names, err := w.AlertsV2.AlertV2DisplayNameToIdMap(ctx, sql.ListAlertsV2Request{})
			sp.Close()
			if err != nil {
				return fmt.Errorf("failed to load names for Alerts V2 drop-down. Please manually specify required arguments. Original error: %w", err)
			}
			id, err := cmdio.Select(ctx, names, "ID of the alert to retrieve, as returned in the alert's `id` field")
			if err != nil {
				return err
			}
			args = append(args, id)
		}
		if len(args) != 1 {
			return errors.New("expected to have id of the alert to retrieve, as returned in the alert's `id` field")
		}
		getAlertReq.Id = args[0]

		response, err := w.AlertsV2.GetAlert(ctx, getAlertReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getAlertOverrides {
		fn(cmd, &getAlertReq)
	}

	return cmd
}

func newGetAlertModular() *cobra.Command {
	cmd := &cobra.Command{}

	var getAlertReq alerts.GetAlertRequest

	cmd.Use = "get-alert ID"
	cmd.Short = `Get an alert.`
	cmd.Long = `Get an alert.

  Gets an alert.

  Arguments:
    ID: ID of the alert to retrieve, as returned in the alert's id field.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, alerts.NewClient)
		if err != nil {
			return err
		}
		if len(args) == 0 {
			sp := cmdio.NewSpinner(ctx)
			sp.Update("No ID argument specified. Loading names for Alerts V2 drop-down.")
			list := func(ctx context.Context) iter.Seq2[*alerts.Alert, error] {
				ctx = sdkgo.WithPaginationUserAgent(ctx)
				return c.ListAlertsIter(ctx, alerts.ListAlertsRequest{})
			}
			name := func(item *alerts.Alert) *string { return item.DisplayName }
			id := func(item *alerts.Alert) *string { return item.Id }
			names, err := sdkgo.NameToIDMap(ctx, list, name, id, "DisplayName")
			sp.Close()
			if err != nil {
				return fmt.Errorf("failed to load names for Alerts V2 drop-down. Please manually specify required arguments. Original error: %w", err)
			}
			selected, err := cmdio.Select(ctx, names, "ID of the alert to retrieve, as returned in the alert's `id` field")
			if err != nil {
				return err
			}
			args = append(args, selected)
		}
		if len(args) != 1 {
			return errors.New("expected to have id of the alert to retrieve, as returned in the alert's `id` field")
		}
		getAlertReq.Id = &args[0]

		response, err := c.GetAlert(ctx, getAlertReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getAlertModularOverrides {
		fn(cmd, &getAlertReq)
	}

	return cmd
}

// start list-alerts command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listAlertsOverrides []func(
	*cobra.Command,
	*sql.ListAlertsV2Request,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listAlertsModularOverrides []func(
	*cobra.Command,
	*alerts.ListAlertsRequest,
)

func newListAlerts(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "alerts-v2", newListAlertsLegacy, newListAlertsModular)
}

func newListAlertsLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var listAlertsReq sql.ListAlertsV2Request
	// Registered for all paginated methods. Validated at call time in the
	// method-call template. Paginated list methods never have Wait or LRO
	// branches, so the method-call path is always reached.
	var listAlertsLimit int

	cmd.Flags().IntVar(&listAlertsReq.PageSize, "page-size", listAlertsReq.PageSize, `Maximum number of alerts to return per page.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listAlertsLimit, "limit", 0, `Maximum number of results to return.`)

	// Hidden pagination flags (internal API parameters).
	cmd.Flags().StringVar(&listAlertsReq.PageToken, "page-token", listAlertsReq.PageToken, `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-alerts"
	cmd.Short = `List alerts.`
	cmd.Long = `List alerts.

  Gets a list of alerts accessible to the user, ordered by creation time.`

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

		response := w.AlertsV2.ListAlerts(ctx, listAlertsReq)
		if listAlertsLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listAlertsLimit)
		}
		if listAlertsLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listAlertsLimit)
		}

		return cmdio.RenderIterator(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listAlertsOverrides {
		fn(cmd, &listAlertsReq)
	}

	return cmd
}

func newListAlertsModular() *cobra.Command {
	cmd := &cobra.Command{}

	var listAlertsReq alerts.ListAlertsRequest
	var listAlertsLimit int
	flags.PtrVar(cmd.Flags(), &listAlertsReq.PageSize, "page-size", `Maximum number of alerts to return per page.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listAlertsLimit, "limit", 0, `Maximum number of results to return.`)
	flags.PtrVar(cmd.Flags(), &listAlertsReq.PageToken, "page-token", `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-alerts"
	cmd.Short = `List alerts.`
	cmd.Long = `List alerts.

  Gets a list of alerts accessible to the user, ordered by creation time.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, alerts.NewClient)
		if err != nil {
			return err
		}

		if listAlertsLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listAlertsLimit)
		}
		if listAlertsLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listAlertsLimit)
		}
		items := c.ListAlertsIter(sdkgo.WithPaginationUserAgent(ctx), listAlertsReq)
		return cmdio.RenderSeq(cmdio.WithSortedKeys(ctx), items)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listAlertsModularOverrides {
		fn(cmd, &listAlertsReq)
	}

	return cmd
}

// start trash-alert command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var trashAlertOverrides []func(
	*cobra.Command,
	*sql.TrashAlertV2Request,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var trashAlertModularOverrides []func(
	*cobra.Command,
	*alerts.TrashAlertRequest,
)

func newTrashAlert(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "alerts-v2", newTrashAlertLegacy, newTrashAlertModular)
}

func newTrashAlertLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var trashAlertReq sql.TrashAlertV2Request

	cmd.Flags().BoolVar(&trashAlertReq.Purge, "purge", trashAlertReq.Purge, `Whether to permanently delete the alert.`)

	cmd.Use = "trash-alert ID"
	cmd.Short = `Delete an alert (legacy TrashAlert).`
	cmd.Long = `Delete an alert (legacy TrashAlert).

  Moves an alert to the trash. Trashed alerts immediately disappear from list
  views, and can no longer trigger. You can restore a trashed alert through the
  UI. A trashed alert is permanently deleted after 30 days.

  Arguments:
    ID: ID of the alert to move to the trash.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		if len(args) == 0 {
			sp := cmdio.NewSpinner(ctx)
			sp.Update("No ID argument specified. Loading names for Alerts V2 drop-down.")
			names, err := w.AlertsV2.AlertV2DisplayNameToIdMap(ctx, sql.ListAlertsV2Request{})
			sp.Close()
			if err != nil {
				return fmt.Errorf("failed to load names for Alerts V2 drop-down. Please manually specify required arguments. Original error: %w", err)
			}
			id, err := cmdio.Select(ctx, names, "ID of the alert to move to the trash")
			if err != nil {
				return err
			}
			args = append(args, id)
		}
		if len(args) != 1 {
			return errors.New("expected to have id of the alert to move to the trash")
		}
		trashAlertReq.Id = args[0]

		err = w.AlertsV2.TrashAlert(ctx, trashAlertReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range trashAlertOverrides {
		fn(cmd, &trashAlertReq)
	}

	return cmd
}

func newTrashAlertModular() *cobra.Command {
	cmd := &cobra.Command{}

	var trashAlertReq alerts.TrashAlertRequest
	flags.PtrVar(cmd.Flags(), &trashAlertReq.Purge, "purge", `Whether to permanently delete the alert.`)

	cmd.Use = "trash-alert ID"
	cmd.Short = `Delete an alert (legacy TrashAlert).`
	cmd.Long = `Delete an alert (legacy TrashAlert).

  Moves an alert to the trash. Trashed alerts immediately disappear from list
  views, and can no longer trigger. You can restore a trashed alert through the
  UI. A trashed alert is permanently deleted after 30 days.

  Arguments:
    ID: ID of the alert to move to the trash.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, alerts.NewClient)
		if err != nil {
			return err
		}
		if len(args) == 0 {
			sp := cmdio.NewSpinner(ctx)
			sp.Update("No ID argument specified. Loading names for Alerts V2 drop-down.")
			list := func(ctx context.Context) iter.Seq2[*alerts.Alert, error] {
				ctx = sdkgo.WithPaginationUserAgent(ctx)
				return c.ListAlertsIter(ctx, alerts.ListAlertsRequest{})
			}
			name := func(item *alerts.Alert) *string { return item.DisplayName }
			id := func(item *alerts.Alert) *string { return item.Id }
			names, err := sdkgo.NameToIDMap(ctx, list, name, id, "DisplayName")
			sp.Close()
			if err != nil {
				return fmt.Errorf("failed to load names for Alerts V2 drop-down. Please manually specify required arguments. Original error: %w", err)
			}
			selected, err := cmdio.Select(ctx, names, "ID of the alert to move to the trash")
			if err != nil {
				return err
			}
			args = append(args, selected)
		}
		if len(args) != 1 {
			return errors.New("expected to have id of the alert to move to the trash")
		}
		trashAlertReq.Id = &args[0]

		_, err = c.TrashAlert(ctx, trashAlertReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range trashAlertModularOverrides {
		fn(cmd, &trashAlertReq)
	}

	return cmd
}

// start update-alert command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateAlertOverrides []func(
	*cobra.Command,
	*sql.UpdateAlertV2Request,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateAlertModularOverrides []func(
	*cobra.Command,
	*alerts.UpdateAlertRequest,
)

func newUpdateAlert() *cobra.Command {
	cmd := &cobra.Command{}

	var updateAlertReq sql.UpdateAlertV2Request
	updateAlertReq.Alert = sql.AlertV2{}
	var updateAlertJson flags.JsonFlag

	cmd.Flags().Var(&updateAlertJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().StringVar(&updateAlertReq.Alert.CustomDescription, "custom-description", updateAlertReq.Alert.CustomDescription, `Custom description for the alert, used as the notification body.`)
	cmd.Flags().StringVar(&updateAlertReq.Alert.CustomSummary, "custom-summary", updateAlertReq.Alert.CustomSummary, `Custom summary for the alert, used as the notification subject.`)
	cmd.Flags().Var(&updateAlertReq.Alert.CustomTemplateFormat, "custom-template-format", `The format used to interpret the custom_summary and custom_description templates. Supported values: [HTML, MARKDOWN]`)
	// TODO: complex arg: effective_run_as
	// TODO: array: parameters
	cmd.Flags().StringVar(&updateAlertReq.Alert.ParentPath, "parent-path", updateAlertReq.Alert.ParentPath, `The workspace path of the folder containing the alert.`)
	// TODO: complex arg: run_as
	cmd.Flags().StringVar(&updateAlertReq.Alert.RunAsUserName, "run-as-user-name", updateAlertReq.Alert.RunAsUserName, `Deprecated: Use run_as field instead.`)

	cmd.Use = "update-alert ID UPDATE_MASK DISPLAY_NAME QUERY_TEXT WAREHOUSE_ID EVALUATION SCHEDULE"
	cmd.Short = `Update an alert.`
	cmd.Long = `Update an alert.

  Updates an alert. Only the fields listed in update_mask are changed; all
  other fields keep their current values.

  Arguments:
    ID: The canonical identifier of the alert to retrieve information about.
    UPDATE_MASK: Comma-separated list of the alert fields to update, for example
      display_name,query_text or schedule.pause_status. Only the listed
      fields are changed; all other fields keep their current values.
      parent_path cannot be updated.
    DISPLAY_NAME: The display name of the alert.
    QUERY_TEXT: Text of the query to be run.
    WAREHOUSE_ID: ID of the SQL warehouse attached to the alert.
    EVALUATION: Condition evaluated against the query result, and who is notified when it
      is met.
    SCHEDULE: Schedule on which the alert runs its query and evaluates the condition.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(2)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, provide only ID, UPDATE_MASK as positional arguments. Provide 'display_name', 'query_text', 'warehouse_id', 'evaluation', 'schedule' in your JSON input")
			}
			return nil
		}
		check := root.ExactArgs(7)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		if cmd.Flags().Changed("json") {
			diags := updateAlertJson.Unmarshal(&updateAlertReq.Alert)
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
		updateAlertReq.Id = args[0]
		updateAlertReq.UpdateMask = args[1]
		if !cmd.Flags().Changed("json") {
			updateAlertReq.Alert.DisplayName = args[2]
		}
		if !cmd.Flags().Changed("json") {
			updateAlertReq.Alert.QueryText = args[3]
		}
		if !cmd.Flags().Changed("json") {
			updateAlertReq.Alert.WarehouseId = args[4]
		}
		if !cmd.Flags().Changed("json") {
			_, err = fmt.Sscan(args[5], &updateAlertReq.Alert.Evaluation)
			if err != nil {
				return fmt.Errorf("invalid EVALUATION: %s", args[5])
			}

		}
		if !cmd.Flags().Changed("json") {
			_, err = fmt.Sscan(args[6], &updateAlertReq.Alert.Schedule)
			if err != nil {
				return fmt.Errorf("invalid SCHEDULE: %s", args[6])
			}

		}

		response, err := w.AlertsV2.UpdateAlert(ctx, updateAlertReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range updateAlertOverrides {
		fn(cmd, &updateAlertReq)
	}

	return cmd
}

// end service AlertsV2
