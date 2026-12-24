// Code generated from OpenAPI specs by Databricks SDK Generator. DO NOT EDIT.

package lakeview

import (
	"context"
	"errors"
	"fmt"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/cli/libs/sdkgo"
	"github.com/databricks/databricks-sdk-go/service/dashboards"
	lakeview "github.com/databricks/sdk-go/lakeview/v1"
	"github.com/spf13/cobra"
)

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var cmdOverrides []func(*cobra.Command)

// Spec declares the command for this service.
var Spec = root.CommandSpec{
	Use:     "lakeview",
	Short:   `These APIs provide specific management operations for Lakeview dashboards.`,
	GroupID: "dashboards",
	Build:   buildCommand,
}

func buildCommand(ctx context.Context, cmd *cobra.Command) {
	cmd.Long = `These APIs provide specific management operations for Lakeview dashboards.
  Generic resource management can be done with Workspace API (import, export,
  get-status, list, delete).`
	cmd.RunE = root.ReportUnknownSubcommand

	cmd.Annotations = map[string]string{
		"launch_stage":         "GA",
		"launch_stage_display": "GA",
	}

	// Add methods
	cmd.AddCommand(newCreate())
	cmd.AddCommand(newCreateSchedule())
	cmd.AddCommand(newCreateSubscription())
	cmd.AddCommand(newDeleteSchedule(ctx))
	cmd.AddCommand(newDeleteSubscription(ctx))
	cmd.AddCommand(newGet(ctx))
	cmd.AddCommand(newGetPublished(ctx))
	cmd.AddCommand(newGetSchedule(ctx))
	cmd.AddCommand(newGetSubscription(ctx))
	cmd.AddCommand(newList(ctx))
	cmd.AddCommand(newListSchedules(ctx))
	cmd.AddCommand(newListSubscriptions(ctx))
	cmd.AddCommand(newMigrate(ctx))
	cmd.AddCommand(newPublish())
	cmd.AddCommand(newRevert(ctx))
	cmd.AddCommand(newTrash(ctx))
	cmd.AddCommand(newUnpublish(ctx))
	cmd.AddCommand(newUpdate(ctx))
	cmd.AddCommand(newUpdateSchedule(ctx))

	// Apply optional overrides to this command.
	for _, fn := range cmdOverrides {
		fn(cmd)
	}
}

// start create command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createOverrides []func(
	*cobra.Command,
	*dashboards.CreateDashboardRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createModularOverrides []func(
	*cobra.Command,
	*lakeview.CreateDashboardRequest,
)

func newCreate() *cobra.Command {
	cmd := &cobra.Command{}

	var createReq dashboards.CreateDashboardRequest
	createReq.Dashboard = dashboards.Dashboard{}
	var createJson flags.JsonFlag

	cmd.Flags().Var(&createJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().StringVar(&createReq.DatasetCatalog, "dataset-catalog", createReq.DatasetCatalog, `Sets the default catalog for all datasets in this dashboard.`)
	cmd.Flags().StringVar(&createReq.DatasetSchema, "dataset-schema", createReq.DatasetSchema, `Sets the default schema for all datasets in this dashboard.`)
	cmd.Flags().StringVar(&createReq.Dashboard.DisplayName, "display-name", createReq.Dashboard.DisplayName, `The display name of the dashboard.`)
	cmd.Flags().StringVar(&createReq.Dashboard.SerializedDashboard, "serialized-dashboard", createReq.Dashboard.SerializedDashboard, `The dashboard definition (datasets, pages and widgets) as a JSON string, in the same format as a dashboard file exported from the workspace (.lvdash.json).`)
	cmd.Flags().StringVar(&createReq.Dashboard.WarehouseId, "warehouse-id", createReq.Dashboard.WarehouseId, `The warehouse ID used to run the dashboard.`)

	cmd.Use = "create"
	cmd.Short = `Create dashboard.`
	cmd.Long = `Create dashboard.

  Create a draft dashboard.`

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
			diags := createJson.Unmarshal(&createReq.Dashboard)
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

		response, err := w.Lakeview.Create(ctx, createReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createOverrides {
		fn(cmd, &createReq)
	}

	return cmd
}

// start create-schedule command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createScheduleOverrides []func(
	*cobra.Command,
	*dashboards.CreateScheduleRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createScheduleModularOverrides []func(
	*cobra.Command,
	*lakeview.CreateScheduleRequest,
)

func newCreateSchedule() *cobra.Command {
	cmd := &cobra.Command{}

	var createScheduleReq dashboards.CreateScheduleRequest
	createScheduleReq.Schedule = dashboards.Schedule{}
	var createScheduleJson flags.JsonFlag

	cmd.Flags().Var(&createScheduleJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	// TODO: complex arg: attachment
	cmd.Flags().StringVar(&createScheduleReq.Schedule.CustomSubject, "custom-subject", createScheduleReq.Schedule.CustomSubject, `Allows users to specify a custom subject line on the email sent to subscribers.`)
	cmd.Flags().StringVar(&createScheduleReq.Schedule.DisplayName, "display-name", createScheduleReq.Schedule.DisplayName, `The name of the schedule, as shown in the dashboard's list of schedules.`)
	// TODO: array: filters
	cmd.Flags().Var(&createScheduleReq.Schedule.PauseStatus, "pause-status", `Whether the schedule is paused. Supported values: [PAUSED, UNPAUSED]`)
	cmd.Flags().StringVar(&createScheduleReq.Schedule.WarehouseId, "warehouse-id", createScheduleReq.Schedule.WarehouseId, `The ID of the SQL warehouse that runs the dashboard's queries during scheduled refreshes.`)

	cmd.Use = "create-schedule DASHBOARD_ID CRON_SCHEDULE"
	cmd.Short = `Create dashboard schedule.`
	cmd.Long = `Create dashboard schedule.

  Creates a schedule for a dashboard. The dashboard must be published before a
  schedule can be created for it.

  Requires the [Databricks SQL access] entitlement. Grant Databricks SQL access
  in addition to Workspace access.

  [Databricks SQL access]: https://docs.databricks.com/security/auth/entitlements

  Arguments:
    DASHBOARD_ID: UUID identifying the dashboard to which the schedule belongs.
    CRON_SCHEDULE: The cron expression and time zone that define when the schedule runs.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(1)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, provide only DASHBOARD_ID as positional arguments. Provide 'cron_schedule' in your JSON input")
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
			diags := createScheduleJson.Unmarshal(&createScheduleReq.Schedule)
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
		createScheduleReq.DashboardId = args[0]
		if !cmd.Flags().Changed("json") {
			_, err = fmt.Sscan(args[1], &createScheduleReq.Schedule.CronSchedule)
			if err != nil {
				return fmt.Errorf("invalid CRON_SCHEDULE: %s", args[1])
			}

		}

		response, err := w.Lakeview.CreateSchedule(ctx, createScheduleReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createScheduleOverrides {
		fn(cmd, &createScheduleReq)
	}

	return cmd
}

// start create-subscription command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createSubscriptionOverrides []func(
	*cobra.Command,
	*dashboards.CreateSubscriptionRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createSubscriptionModularOverrides []func(
	*cobra.Command,
	*lakeview.CreateSubscriptionRequest,
)

func newCreateSubscription() *cobra.Command {
	cmd := &cobra.Command{}

	var createSubscriptionReq dashboards.CreateSubscriptionRequest
	createSubscriptionReq.Subscription = dashboards.Subscription{}
	var createSubscriptionJson flags.JsonFlag

	cmd.Flags().Var(&createSubscriptionJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().BoolVar(&createSubscriptionReq.Subscription.SkipNotify, "skip-notify", createSubscriptionReq.Subscription.SkipNotify, `Whether the subscription is refresh-only.`)

	cmd.Use = "create-subscription DASHBOARD_ID SCHEDULE_ID SUBSCRIBER"
	cmd.Short = `Create schedule subscription.`
	cmd.Long = `Create schedule subscription.

  Create schedule subscription. Subscribes a workspace user or a notification
  destination to the schedule, so that it receives a snapshot of the dashboard
  each time the schedule runs. Subscribing yourself requires CAN VIEW permission
  on the dashboard; subscribing another user or a notification destination
  requires CAN EDIT. On dashboards published without embedded credentials, you
  can only subscribe yourself. If the subscriber is already subscribed to the
  schedule, the existing subscription is returned.

  The caller must be a workspace user with one of the following [entitlements]:
  Workspace access, Databricks SQL access, or Consumer access.

  Account-level users who are not members of the workspace cannot call this
  endpoint, even if the dashboard has been shared with them.

  [entitlements]: https://docs.databricks.com/security/auth/entitlements

  Arguments:
    DASHBOARD_ID: UUID identifying the dashboard to which the subscription belongs.
    SCHEDULE_ID: UUID identifying the schedule to which the subscription belongs.
    SUBSCRIBER: The subscriber that receives the dashboard snapshot. Exactly one of
      user_subscriber and destination_subscriber must be set.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(2)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, provide only DASHBOARD_ID, SCHEDULE_ID as positional arguments. Provide 'subscriber' in your JSON input")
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
			diags := createSubscriptionJson.Unmarshal(&createSubscriptionReq.Subscription)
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
		createSubscriptionReq.DashboardId = args[0]
		createSubscriptionReq.ScheduleId = args[1]
		if !cmd.Flags().Changed("json") {
			_, err = fmt.Sscan(args[2], &createSubscriptionReq.Subscription.Subscriber)
			if err != nil {
				return fmt.Errorf("invalid SUBSCRIBER: %s", args[2])
			}

		}

		response, err := w.Lakeview.CreateSubscription(ctx, createSubscriptionReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createSubscriptionOverrides {
		fn(cmd, &createSubscriptionReq)
	}

	return cmd
}

// start delete-schedule command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteScheduleOverrides []func(
	*cobra.Command,
	*dashboards.DeleteScheduleRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteScheduleModularOverrides []func(
	*cobra.Command,
	*lakeview.DeleteScheduleRequest,
)

func newDeleteSchedule(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "lakeview", newDeleteScheduleLegacy, newDeleteScheduleModular)
}

func newDeleteScheduleLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteScheduleReq dashboards.DeleteScheduleRequest

	cmd.Flags().StringVar(&deleteScheduleReq.Etag, "etag", deleteScheduleReq.Etag, `The etag for the schedule.`)

	cmd.Use = "delete-schedule DASHBOARD_ID SCHEDULE_ID"
	cmd.Short = `Delete dashboard schedule.`
	cmd.Long = `Delete dashboard schedule.

  Deletes a schedule together with all of its subscriptions.

  Requires the [Databricks SQL access] entitlement. Grant Databricks SQL access
  in addition to Workspace access.

  [Databricks SQL access]: https://docs.databricks.com/security/auth/entitlements

  Arguments:
    DASHBOARD_ID: UUID identifying the dashboard to which the schedule belongs.
    SCHEDULE_ID: UUID identifying the schedule.`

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

		deleteScheduleReq.DashboardId = args[0]
		deleteScheduleReq.ScheduleId = args[1]

		err = w.Lakeview.DeleteSchedule(ctx, deleteScheduleReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteScheduleOverrides {
		fn(cmd, &deleteScheduleReq)
	}

	return cmd
}

func newDeleteScheduleModular() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteScheduleReq lakeview.DeleteScheduleRequest
	flags.PtrVar(cmd.Flags(), &deleteScheduleReq.Etag, "etag", `The etag for the schedule.`)

	cmd.Use = "delete-schedule DASHBOARD_ID SCHEDULE_ID"
	cmd.Short = `Delete dashboard schedule.`
	cmd.Long = `Delete dashboard schedule.

  Deletes a schedule together with all of its subscriptions.

  Requires the [Databricks SQL access] entitlement. Grant Databricks SQL access
  in addition to Workspace access.

  [Databricks SQL access]: https://docs.databricks.com/security/auth/entitlements

  Arguments:
    DASHBOARD_ID: UUID identifying the dashboard to which the schedule belongs.
    SCHEDULE_ID: UUID identifying the schedule.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, lakeview.NewClient)
		if err != nil {
			return err
		}
		deleteScheduleReq.DashboardId = &args[0]
		deleteScheduleReq.ScheduleId = &args[1]

		err = c.DeleteSchedule(ctx, deleteScheduleReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteScheduleModularOverrides {
		fn(cmd, &deleteScheduleReq)
	}

	return cmd
}

// start delete-subscription command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteSubscriptionOverrides []func(
	*cobra.Command,
	*dashboards.DeleteSubscriptionRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteSubscriptionModularOverrides []func(
	*cobra.Command,
	*lakeview.DeleteSubscriptionRequest,
)

func newDeleteSubscription(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "lakeview", newDeleteSubscriptionLegacy, newDeleteSubscriptionModular)
}

func newDeleteSubscriptionLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteSubscriptionReq dashboards.DeleteSubscriptionRequest

	cmd.Flags().StringVar(&deleteSubscriptionReq.Etag, "etag", deleteSubscriptionReq.Etag, `The etag of the subscription, as returned when it was read.`)

	cmd.Use = "delete-subscription DASHBOARD_ID SCHEDULE_ID SUBSCRIPTION_ID"
	cmd.Short = `Delete schedule subscription.`
	cmd.Long = `Delete schedule subscription.

  Delete schedule subscription. The subscriber receives no further snapshots
  from the schedule. Deleting your own subscription requires CAN VIEW permission
  on the dashboard; deleting another user's or a notification destination's
  subscription requires CAN EDIT.

  The caller must be a workspace user with one of the following [entitlements]:
  Workspace access, Databricks SQL access, or Consumer access.

  Account-level users who are not members of the workspace cannot call this
  endpoint, even if the dashboard has been shared with them.

  [entitlements]: https://docs.databricks.com/security/auth/entitlements

  Arguments:
    DASHBOARD_ID: UUID identifying the dashboard to which the subscription belongs.
    SCHEDULE_ID: UUID identifying the schedule to which the subscription belongs.
    SUBSCRIPTION_ID: UUID identifying the subscription.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(3)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		deleteSubscriptionReq.DashboardId = args[0]
		deleteSubscriptionReq.ScheduleId = args[1]
		deleteSubscriptionReq.SubscriptionId = args[2]

		err = w.Lakeview.DeleteSubscription(ctx, deleteSubscriptionReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteSubscriptionOverrides {
		fn(cmd, &deleteSubscriptionReq)
	}

	return cmd
}

func newDeleteSubscriptionModular() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteSubscriptionReq lakeview.DeleteSubscriptionRequest
	flags.PtrVar(cmd.Flags(), &deleteSubscriptionReq.Etag, "etag", `The etag of the subscription, as returned when it was read.`)

	cmd.Use = "delete-subscription DASHBOARD_ID SCHEDULE_ID SUBSCRIPTION_ID"
	cmd.Short = `Delete schedule subscription.`
	cmd.Long = `Delete schedule subscription.

  Delete schedule subscription. The subscriber receives no further snapshots
  from the schedule. Deleting your own subscription requires CAN VIEW permission
  on the dashboard; deleting another user's or a notification destination's
  subscription requires CAN EDIT.

  The caller must be a workspace user with one of the following [entitlements]:
  Workspace access, Databricks SQL access, or Consumer access.

  Account-level users who are not members of the workspace cannot call this
  endpoint, even if the dashboard has been shared with them.

  [entitlements]: https://docs.databricks.com/security/auth/entitlements

  Arguments:
    DASHBOARD_ID: UUID identifying the dashboard to which the subscription belongs.
    SCHEDULE_ID: UUID identifying the schedule to which the subscription belongs.
    SUBSCRIPTION_ID: UUID identifying the subscription.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(3)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, lakeview.NewClient)
		if err != nil {
			return err
		}
		deleteSubscriptionReq.DashboardId = &args[0]
		deleteSubscriptionReq.ScheduleId = &args[1]
		deleteSubscriptionReq.SubscriptionId = &args[2]

		err = c.DeleteSubscription(ctx, deleteSubscriptionReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteSubscriptionModularOverrides {
		fn(cmd, &deleteSubscriptionReq)
	}

	return cmd
}

// start get command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getOverrides []func(
	*cobra.Command,
	*dashboards.GetDashboardRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getModularOverrides []func(
	*cobra.Command,
	*lakeview.GetDashboardRequest,
)

func newGet(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "lakeview", newGetLegacy, newGetModular)
}

func newGetLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var getReq dashboards.GetDashboardRequest

	cmd.Use = "get DASHBOARD_ID"
	cmd.Short = `Get dashboard.`
	cmd.Long = `Get dashboard.

  Get a draft dashboard.

  Arguments:
    DASHBOARD_ID: UUID identifying the dashboard.`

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

		getReq.DashboardId = args[0]

		response, err := w.Lakeview.Get(ctx, getReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getOverrides {
		fn(cmd, &getReq)
	}

	return cmd
}

func newGetModular() *cobra.Command {
	cmd := &cobra.Command{}

	var getReq lakeview.GetDashboardRequest

	cmd.Use = "get DASHBOARD_ID"
	cmd.Short = `Get dashboard.`
	cmd.Long = `Get dashboard.

  Get a draft dashboard.

  Arguments:
    DASHBOARD_ID: UUID identifying the dashboard.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, lakeview.NewClient)
		if err != nil {
			return err
		}
		getReq.DashboardId = &args[0]

		response, err := c.GetDashboard(ctx, getReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getModularOverrides {
		fn(cmd, &getReq)
	}

	return cmd
}

// start get-published command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getPublishedOverrides []func(
	*cobra.Command,
	*dashboards.GetPublishedDashboardRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getPublishedModularOverrides []func(
	*cobra.Command,
	*lakeview.GetPublishedDashboardRequest,
)

func newGetPublished(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "lakeview", newGetPublishedLegacy, newGetPublishedModular)
}

func newGetPublishedLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var getPublishedReq dashboards.GetPublishedDashboardRequest

	cmd.Use = "get-published DASHBOARD_ID"
	cmd.Short = `Get published dashboard.`
	cmd.Long = `Get published dashboard.

  Get the current published dashboard. The request fails with NOT_FOUND if the
  dashboard has never been published or has been unpublished.

  The caller must be a workspace user with one of the following entitlements:
  Workspace access, Databricks SQL access, or Consumer access.

  Account-level users who are not members of the workspace cannot call this
  endpoint, even if the dashboard has been shared with them.

  Arguments:
    DASHBOARD_ID: UUID identifying the published dashboard.`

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

		getPublishedReq.DashboardId = args[0]

		response, err := w.Lakeview.GetPublished(ctx, getPublishedReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getPublishedOverrides {
		fn(cmd, &getPublishedReq)
	}

	return cmd
}

func newGetPublishedModular() *cobra.Command {
	cmd := &cobra.Command{}

	var getPublishedReq lakeview.GetPublishedDashboardRequest

	cmd.Use = "get-published DASHBOARD_ID"
	cmd.Short = `Get published dashboard.`
	cmd.Long = `Get published dashboard.

  Get the current published dashboard. The request fails with NOT_FOUND if the
  dashboard has never been published or has been unpublished.

  The caller must be a workspace user with one of the following entitlements:
  Workspace access, Databricks SQL access, or Consumer access.

  Account-level users who are not members of the workspace cannot call this
  endpoint, even if the dashboard has been shared with them.

  Arguments:
    DASHBOARD_ID: UUID identifying the published dashboard.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, lakeview.NewClient)
		if err != nil {
			return err
		}
		getPublishedReq.DashboardId = &args[0]

		response, err := c.GetPublishedDashboard(ctx, getPublishedReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getPublishedModularOverrides {
		fn(cmd, &getPublishedReq)
	}

	return cmd
}

// start get-schedule command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getScheduleOverrides []func(
	*cobra.Command,
	*dashboards.GetScheduleRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getScheduleModularOverrides []func(
	*cobra.Command,
	*lakeview.GetScheduleRequest,
)

func newGetSchedule(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "lakeview", newGetScheduleLegacy, newGetScheduleModular)
}

func newGetScheduleLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var getScheduleReq dashboards.GetScheduleRequest

	cmd.Use = "get-schedule DASHBOARD_ID SCHEDULE_ID"
	cmd.Short = `Get dashboard schedule.`
	cmd.Long = `Get dashboard schedule.

  Get dashboard schedule.

  The caller must be a workspace user with one of the following [entitlements]:
  Workspace access, Databricks SQL access, or Consumer access.

  Account-level users who are not members of the workspace cannot call this
  endpoint, even if the dashboard has been shared with them.

  [entitlements]: https://docs.databricks.com/security/auth/entitlements

  Arguments:
    DASHBOARD_ID: UUID identifying the dashboard to which the schedule belongs.
    SCHEDULE_ID: UUID identifying the schedule.`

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

		getScheduleReq.DashboardId = args[0]
		getScheduleReq.ScheduleId = args[1]

		response, err := w.Lakeview.GetSchedule(ctx, getScheduleReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getScheduleOverrides {
		fn(cmd, &getScheduleReq)
	}

	return cmd
}

func newGetScheduleModular() *cobra.Command {
	cmd := &cobra.Command{}

	var getScheduleReq lakeview.GetScheduleRequest

	cmd.Use = "get-schedule DASHBOARD_ID SCHEDULE_ID"
	cmd.Short = `Get dashboard schedule.`
	cmd.Long = `Get dashboard schedule.

  Get dashboard schedule.

  The caller must be a workspace user with one of the following [entitlements]:
  Workspace access, Databricks SQL access, or Consumer access.

  Account-level users who are not members of the workspace cannot call this
  endpoint, even if the dashboard has been shared with them.

  [entitlements]: https://docs.databricks.com/security/auth/entitlements

  Arguments:
    DASHBOARD_ID: UUID identifying the dashboard to which the schedule belongs.
    SCHEDULE_ID: UUID identifying the schedule.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, lakeview.NewClient)
		if err != nil {
			return err
		}
		getScheduleReq.DashboardId = &args[0]
		getScheduleReq.ScheduleId = &args[1]

		response, err := c.GetSchedule(ctx, getScheduleReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getScheduleModularOverrides {
		fn(cmd, &getScheduleReq)
	}

	return cmd
}

// start get-subscription command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getSubscriptionOverrides []func(
	*cobra.Command,
	*dashboards.GetSubscriptionRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getSubscriptionModularOverrides []func(
	*cobra.Command,
	*lakeview.GetSubscriptionRequest,
)

func newGetSubscription(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "lakeview", newGetSubscriptionLegacy, newGetSubscriptionModular)
}

func newGetSubscriptionLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var getSubscriptionReq dashboards.GetSubscriptionRequest

	cmd.Use = "get-subscription DASHBOARD_ID SCHEDULE_ID SUBSCRIPTION_ID"
	cmd.Short = `Get schedule subscription.`
	cmd.Long = `Get schedule subscription.

  Get schedule subscription.

  The caller must be a workspace user with one of the following [entitlements]:
  Workspace access, Databricks SQL access, or Consumer access.

  Account-level users who are not members of the workspace cannot call this
  endpoint, even if the dashboard has been shared with them.

  [entitlements]: https://docs.databricks.com/security/auth/entitlements

  Arguments:
    DASHBOARD_ID: UUID identifying the dashboard to which the subscription belongs.
    SCHEDULE_ID: UUID identifying the schedule to which the subscription belongs.
    SUBSCRIPTION_ID: UUID identifying the subscription.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(3)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		getSubscriptionReq.DashboardId = args[0]
		getSubscriptionReq.ScheduleId = args[1]
		getSubscriptionReq.SubscriptionId = args[2]

		response, err := w.Lakeview.GetSubscription(ctx, getSubscriptionReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getSubscriptionOverrides {
		fn(cmd, &getSubscriptionReq)
	}

	return cmd
}

func newGetSubscriptionModular() *cobra.Command {
	cmd := &cobra.Command{}

	var getSubscriptionReq lakeview.GetSubscriptionRequest

	cmd.Use = "get-subscription DASHBOARD_ID SCHEDULE_ID SUBSCRIPTION_ID"
	cmd.Short = `Get schedule subscription.`
	cmd.Long = `Get schedule subscription.

  Get schedule subscription.

  The caller must be a workspace user with one of the following [entitlements]:
  Workspace access, Databricks SQL access, or Consumer access.

  Account-level users who are not members of the workspace cannot call this
  endpoint, even if the dashboard has been shared with them.

  [entitlements]: https://docs.databricks.com/security/auth/entitlements

  Arguments:
    DASHBOARD_ID: UUID identifying the dashboard to which the subscription belongs.
    SCHEDULE_ID: UUID identifying the schedule to which the subscription belongs.
    SUBSCRIPTION_ID: UUID identifying the subscription.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(3)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, lakeview.NewClient)
		if err != nil {
			return err
		}
		getSubscriptionReq.DashboardId = &args[0]
		getSubscriptionReq.ScheduleId = &args[1]
		getSubscriptionReq.SubscriptionId = &args[2]

		response, err := c.GetSubscription(ctx, getSubscriptionReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getSubscriptionModularOverrides {
		fn(cmd, &getSubscriptionReq)
	}

	return cmd
}

// start list command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listOverrides []func(
	*cobra.Command,
	*dashboards.ListDashboardsRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listModularOverrides []func(
	*cobra.Command,
	*lakeview.ListDashboardsRequest,
)

func newList(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "lakeview", newListLegacy, newListModular)
}

func newListLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var listReq dashboards.ListDashboardsRequest
	// Registered for all paginated methods. Validated at call time in the
	// method-call template. Paginated list methods never have Wait or LRO
	// branches, so the method-call path is always reached.
	var listLimit int

	cmd.Flags().IntVar(&listReq.PageSize, "page-size", listReq.PageSize, `The number of dashboards to return per page.`)
	cmd.Flags().BoolVar(&listReq.ShowTrashed, "show-trashed", listReq.ShowTrashed, `The flag to include dashboards located in the trash.`)
	cmd.Flags().Var(&listReq.View, "view", `DASHBOARD_VIEW_BASIC only includes summary metadata from the dashboard. Supported values: [DASHBOARD_VIEW_BASIC]`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listLimit, "limit", 0, `Maximum number of results to return.`)

	// Hidden pagination flags (internal API parameters).
	cmd.Flags().StringVar(&listReq.PageToken, "page-token", listReq.PageToken, `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list"
	cmd.Short = `List dashboards.`
	cmd.Long = `List dashboards.

  List the dashboards that the caller can view. Each entry carries summary
  metadata only; use Get dashboard to retrieve a dashboard's full definition.`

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

		response := w.Lakeview.List(ctx, listReq)
		if listLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listLimit)
		}
		if listLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listLimit)
		}

		return cmdio.RenderIterator(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listOverrides {
		fn(cmd, &listReq)
	}

	return cmd
}

func newListModular() *cobra.Command {
	cmd := &cobra.Command{}

	var listReq lakeview.ListDashboardsRequest
	var listLimit int
	flags.PtrVar(cmd.Flags(), &listReq.PageSize, "page-size", `The number of dashboards to return per page.`)
	flags.PtrVar(cmd.Flags(), &listReq.ShowTrashed, "show-trashed", `The flag to include dashboards located in the trash.`)
	flags.EnumVar(cmd.Flags(), &listReq.View, "view", "DashboardView", `DASHBOARD_VIEW_BASIC only includes summary metadata from the dashboard. Supported values: [DASHBOARD_VIEW_BASIC]`, "DASHBOARD_VIEW_BASIC")

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listLimit, "limit", 0, `Maximum number of results to return.`)
	flags.PtrVar(cmd.Flags(), &listReq.PageToken, "page-token", `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list"
	cmd.Short = `List dashboards.`
	cmd.Long = `List dashboards.

  List the dashboards that the caller can view. Each entry carries summary
  metadata only; use Get dashboard to retrieve a dashboard's full definition.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, lakeview.NewClient)
		if err != nil {
			return err
		}

		if listLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listLimit)
		}
		if listLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listLimit)
		}
		items := c.ListDashboardsIter(sdkgo.WithPaginationUserAgent(ctx), listReq)
		return cmdio.RenderSeq(cmdio.WithSortedKeys(ctx), items)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listModularOverrides {
		fn(cmd, &listReq)
	}

	return cmd
}

// start list-schedules command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listSchedulesOverrides []func(
	*cobra.Command,
	*dashboards.ListSchedulesRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listSchedulesModularOverrides []func(
	*cobra.Command,
	*lakeview.ListSchedulesRequest,
)

func newListSchedules(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "lakeview", newListSchedulesLegacy, newListSchedulesModular)
}

func newListSchedulesLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var listSchedulesReq dashboards.ListSchedulesRequest
	// Registered for all paginated methods. Validated at call time in the
	// method-call template. Paginated list methods never have Wait or LRO
	// branches, so the method-call path is always reached.
	var listSchedulesLimit int

	cmd.Flags().IntVar(&listSchedulesReq.PageSize, "page-size", listSchedulesReq.PageSize, `The number of schedules to return per page.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listSchedulesLimit, "limit", 0, `Maximum number of results to return.`)

	// Hidden pagination flags (internal API parameters).
	cmd.Flags().StringVar(&listSchedulesReq.PageToken, "page-token", listSchedulesReq.PageToken, `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-schedules DASHBOARD_ID"
	cmd.Short = `List dashboard schedules.`
	cmd.Long = `List dashboard schedules.

  List dashboard schedules.

  The caller must be a workspace user with one of the following [entitlements]:
  Workspace access, Databricks SQL access, or Consumer access.

  Account-level users who are not members of the workspace cannot call this
  endpoint, even if the dashboard has been shared with them.

  [entitlements]: https://docs.databricks.com/security/auth/entitlements

  Arguments:
    DASHBOARD_ID: UUID identifying the dashboard to which the schedules belong.`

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

		listSchedulesReq.DashboardId = args[0]

		response := w.Lakeview.ListSchedules(ctx, listSchedulesReq)
		if listSchedulesLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listSchedulesLimit)
		}
		if listSchedulesLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listSchedulesLimit)
		}

		return cmdio.RenderIterator(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listSchedulesOverrides {
		fn(cmd, &listSchedulesReq)
	}

	return cmd
}

func newListSchedulesModular() *cobra.Command {
	cmd := &cobra.Command{}

	var listSchedulesReq lakeview.ListSchedulesRequest
	var listSchedulesLimit int
	flags.PtrVar(cmd.Flags(), &listSchedulesReq.PageSize, "page-size", `The number of schedules to return per page.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listSchedulesLimit, "limit", 0, `Maximum number of results to return.`)
	flags.PtrVar(cmd.Flags(), &listSchedulesReq.PageToken, "page-token", `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-schedules DASHBOARD_ID"
	cmd.Short = `List dashboard schedules.`
	cmd.Long = `List dashboard schedules.

  List dashboard schedules.

  The caller must be a workspace user with one of the following [entitlements]:
  Workspace access, Databricks SQL access, or Consumer access.

  Account-level users who are not members of the workspace cannot call this
  endpoint, even if the dashboard has been shared with them.

  [entitlements]: https://docs.databricks.com/security/auth/entitlements

  Arguments:
    DASHBOARD_ID: UUID identifying the dashboard to which the schedules belong.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, lakeview.NewClient)
		if err != nil {
			return err
		}
		listSchedulesReq.DashboardId = &args[0]

		if listSchedulesLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listSchedulesLimit)
		}
		if listSchedulesLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listSchedulesLimit)
		}
		items := c.ListSchedulesIter(sdkgo.WithPaginationUserAgent(ctx), listSchedulesReq)
		return cmdio.RenderSeq(cmdio.WithSortedKeys(ctx), items)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listSchedulesModularOverrides {
		fn(cmd, &listSchedulesReq)
	}

	return cmd
}

// start list-subscriptions command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listSubscriptionsOverrides []func(
	*cobra.Command,
	*dashboards.ListSubscriptionsRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listSubscriptionsModularOverrides []func(
	*cobra.Command,
	*lakeview.ListSubscriptionsRequest,
)

func newListSubscriptions(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "lakeview", newListSubscriptionsLegacy, newListSubscriptionsModular)
}

func newListSubscriptionsLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var listSubscriptionsReq dashboards.ListSubscriptionsRequest
	// Registered for all paginated methods. Validated at call time in the
	// method-call template. Paginated list methods never have Wait or LRO
	// branches, so the method-call path is always reached.
	var listSubscriptionsLimit int

	cmd.Flags().IntVar(&listSubscriptionsReq.PageSize, "page-size", listSubscriptionsReq.PageSize, `The number of subscriptions to return per page.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listSubscriptionsLimit, "limit", 0, `Maximum number of results to return.`)

	// Hidden pagination flags (internal API parameters).
	cmd.Flags().StringVar(&listSubscriptionsReq.PageToken, "page-token", listSubscriptionsReq.PageToken, `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-subscriptions DASHBOARD_ID SCHEDULE_ID"
	cmd.Short = `List schedule subscriptions.`
	cmd.Long = `List schedule subscriptions.

  List schedule subscriptions.

  The caller must be a workspace user with one of the following [entitlements]:
  Workspace access, Databricks SQL access, or Consumer access.

  Account-level users who are not members of the workspace cannot call this
  endpoint, even if the dashboard has been shared with them.

  [entitlements]: https://docs.databricks.com/security/auth/entitlements

  Arguments:
    DASHBOARD_ID: UUID identifying the dashboard to which the subscriptions belong.
    SCHEDULE_ID: UUID identifying the schedule to which the subscriptions belong.`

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

		listSubscriptionsReq.DashboardId = args[0]
		listSubscriptionsReq.ScheduleId = args[1]

		response := w.Lakeview.ListSubscriptions(ctx, listSubscriptionsReq)
		if listSubscriptionsLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listSubscriptionsLimit)
		}
		if listSubscriptionsLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listSubscriptionsLimit)
		}

		return cmdio.RenderIterator(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listSubscriptionsOverrides {
		fn(cmd, &listSubscriptionsReq)
	}

	return cmd
}

func newListSubscriptionsModular() *cobra.Command {
	cmd := &cobra.Command{}

	var listSubscriptionsReq lakeview.ListSubscriptionsRequest
	var listSubscriptionsLimit int
	flags.PtrVar(cmd.Flags(), &listSubscriptionsReq.PageSize, "page-size", `The number of subscriptions to return per page.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listSubscriptionsLimit, "limit", 0, `Maximum number of results to return.`)
	flags.PtrVar(cmd.Flags(), &listSubscriptionsReq.PageToken, "page-token", `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-subscriptions DASHBOARD_ID SCHEDULE_ID"
	cmd.Short = `List schedule subscriptions.`
	cmd.Long = `List schedule subscriptions.

  List schedule subscriptions.

  The caller must be a workspace user with one of the following [entitlements]:
  Workspace access, Databricks SQL access, or Consumer access.

  Account-level users who are not members of the workspace cannot call this
  endpoint, even if the dashboard has been shared with them.

  [entitlements]: https://docs.databricks.com/security/auth/entitlements

  Arguments:
    DASHBOARD_ID: UUID identifying the dashboard to which the subscriptions belong.
    SCHEDULE_ID: UUID identifying the schedule to which the subscriptions belong.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, lakeview.NewClient)
		if err != nil {
			return err
		}
		listSubscriptionsReq.DashboardId = &args[0]
		listSubscriptionsReq.ScheduleId = &args[1]

		if listSubscriptionsLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listSubscriptionsLimit)
		}
		if listSubscriptionsLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listSubscriptionsLimit)
		}
		items := c.ListSubscriptionsIter(sdkgo.WithPaginationUserAgent(ctx), listSubscriptionsReq)
		return cmdio.RenderSeq(cmdio.WithSortedKeys(ctx), items)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listSubscriptionsModularOverrides {
		fn(cmd, &listSubscriptionsReq)
	}

	return cmd
}

// start migrate command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var migrateOverrides []func(
	*cobra.Command,
	*dashboards.MigrateDashboardRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var migrateModularOverrides []func(
	*cobra.Command,
	*lakeview.MigrateDashboardRequest,
)

func newMigrate(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "lakeview", newMigrateLegacy, newMigrateModular)
}

func newMigrateLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var migrateReq dashboards.MigrateDashboardRequest
	var migrateJson flags.JsonFlag

	cmd.Flags().Var(&migrateJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().StringVar(&migrateReq.DisplayName, "display-name", migrateReq.DisplayName, `Display name for the new Lakeview dashboard.`)
	cmd.Flags().StringVar(&migrateReq.ParentPath, "parent-path", migrateReq.ParentPath, `The workspace path of the folder to contain the migrated Lakeview dashboard.`)
	cmd.Flags().BoolVar(&migrateReq.UpdateParameterSyntax, "update-parameter-syntax", migrateReq.UpdateParameterSyntax, `Flag to indicate if mustache parameter syntax ({{ param }}) should be auto-updated to named syntax (:param) when converting datasets in the dashboard.`)

	cmd.Use = "migrate SOURCE_DASHBOARD_ID"
	cmd.Short = `Migrate dashboard.`
	cmd.Long = `Migrate dashboard.

  Deprecated: Legacy dashboard migration is no longer supported. Use Lakeview
  (AI/BI) dashboards instead.

  Arguments:
    SOURCE_DASHBOARD_ID: UUID of the dashboard to be migrated.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(0)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, no positional arguments are allowed. Provide 'source_dashboard_id' in your JSON input")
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
			diags := migrateJson.Unmarshal(&migrateReq)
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
			migrateReq.SourceDashboardId = args[0]
		}

		response, err := w.Lakeview.Migrate(ctx, migrateReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range migrateOverrides {
		fn(cmd, &migrateReq)
	}

	return cmd
}

func newMigrateModular() *cobra.Command {
	cmd := &cobra.Command{}

	var migrateReq lakeview.MigrateDashboardRequest
	var migrateJson flags.JsonFlag

	cmd.Flags().Var(&migrateJson, "json", `either inline JSON string or @path/to/file.json with request body`)
	flags.PtrVar(cmd.Flags(), &migrateReq.DisplayName, "display-name", `Display name for the new Lakeview dashboard.`)
	flags.PtrVar(cmd.Flags(), &migrateReq.ParentPath, "parent-path", `The workspace path of the folder to contain the migrated Lakeview dashboard.`)
	flags.PtrVar(cmd.Flags(), &migrateReq.UpdateParameterSyntax, "update-parameter-syntax", `Flag to indicate if mustache parameter syntax ({{ param }}) should be auto-updated to named syntax (:param) when converting datasets in the dashboard.`)

	cmd.Use = "migrate SOURCE_DASHBOARD_ID"
	cmd.Short = `Migrate dashboard.`
	cmd.Long = `Migrate dashboard.

  Deprecated: Legacy dashboard migration is no longer supported. Use Lakeview
  (AI/BI) dashboards instead.

  Arguments:
    SOURCE_DASHBOARD_ID: UUID of the dashboard to be migrated.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(0)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, no positional arguments are allowed. Provide 'source_dashboard_id' in your JSON input")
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
		c, err := sdkgo.NewClient(ctx, w.Config, lakeview.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&migrateJson, &migrateReq, &climodMapping, "lakeview/v1.MigrateDashboardRequest")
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
			migrateReq.SourceDashboardId = &args[0]
		}

		// The classic SDK sends a required field that nothing sets as its zero value.
		if migrateReq.SourceDashboardId == nil {
			migrateReq.SourceDashboardId = new(string)
		}

		response, err := c.MigrateDashboard(ctx, migrateReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range migrateModularOverrides {
		fn(cmd, &migrateReq)
	}

	return cmd
}

// start publish command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var publishOverrides []func(
	*cobra.Command,
	*dashboards.PublishRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var publishModularOverrides []func(
	*cobra.Command,
	*lakeview.PublishDashboardRequest,
)

func newPublish() *cobra.Command {
	cmd := &cobra.Command{}

	var publishReq dashboards.PublishRequest
	var publishJson flags.JsonFlag

	cmd.Flags().Var(&publishJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().BoolVar(&publishReq.EmbedCredentials, "embed-credentials", publishReq.EmbedCredentials, `Flag to indicate if the publisher's credentials should be embedded in the published dashboard.`)
	cmd.Flags().StringVar(&publishReq.WarehouseId, "warehouse-id", publishReq.WarehouseId, `The ID of the warehouse that can be used to override the warehouse which was set in the draft.`)

	cmd.Use = "publish DASHBOARD_ID"
	cmd.Short = `Publish dashboard.`
	cmd.Long = `Publish dashboard.

  Publish the current draft dashboard.

  Arguments:
    DASHBOARD_ID: UUID identifying the dashboard to be published.`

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
			diags := publishJson.Unmarshal(&publishReq)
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
		publishReq.DashboardId = args[0]

		response, err := w.Lakeview.Publish(ctx, publishReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range publishOverrides {
		fn(cmd, &publishReq)
	}

	return cmd
}

// start revert command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var revertOverrides []func(
	*cobra.Command,
	*dashboards.RevertDashboardRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var revertModularOverrides []func(
	*cobra.Command,
	*lakeview.RevertDashboardRequest,
)

func newRevert(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "lakeview", newRevertLegacy, newRevertModular)
}

func newRevertLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var revertReq dashboards.RevertDashboardRequest
	var revertJson flags.JsonFlag

	cmd.Flags().Var(&revertJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Use = "revert DASHBOARD_ID"
	cmd.Short = `Revert dashboard.`
	cmd.Long = `Revert dashboard.

  Revert a dashboard's definition in draft mode to the last published version.
  The draft's datasets, pages and widgets are replaced with those of the current
  published version, and the updated draft is returned. The dashboard must have
  been published at least once; the published version itself is not changed.

  Arguments:
    DASHBOARD_ID: UUID identifying the dashboard.`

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
			diags := revertJson.Unmarshal(&revertReq)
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
		revertReq.DashboardId = args[0]

		response, err := w.Lakeview.Revert(ctx, revertReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range revertOverrides {
		fn(cmd, &revertReq)
	}

	return cmd
}

func newRevertModular() *cobra.Command {
	cmd := &cobra.Command{}

	var revertReq lakeview.RevertDashboardRequest
	var revertJson flags.JsonFlag

	cmd.Flags().Var(&revertJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Use = "revert DASHBOARD_ID"
	cmd.Short = `Revert dashboard.`
	cmd.Long = `Revert dashboard.

  Revert a dashboard's definition in draft mode to the last published version.
  The draft's datasets, pages and widgets are replaced with those of the current
  published version, and the updated draft is returned. The dashboard must have
  been published at least once; the published version itself is not changed.

  Arguments:
    DASHBOARD_ID: UUID identifying the dashboard.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, lakeview.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&revertJson, &revertReq, &climodMapping, "lakeview/v1.RevertDashboardRequest")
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
		revertReq.DashboardId = &args[0]

		response, err := c.RevertDashboard(ctx, revertReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range revertModularOverrides {
		fn(cmd, &revertReq)
	}

	return cmd
}

// start trash command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var trashOverrides []func(
	*cobra.Command,
	*dashboards.TrashDashboardRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var trashModularOverrides []func(
	*cobra.Command,
	*lakeview.TrashDashboardRequest,
)

func newTrash(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "lakeview", newTrashLegacy, newTrashModular)
}

func newTrashLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var trashReq dashboards.TrashDashboardRequest

	cmd.Use = "trash DASHBOARD_ID"
	cmd.Short = `Trash dashboard.`
	cmd.Long = `Trash dashboard.

  Trash a dashboard.

  Arguments:
    DASHBOARD_ID: UUID identifying the dashboard.`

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

		trashReq.DashboardId = args[0]

		err = w.Lakeview.Trash(ctx, trashReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range trashOverrides {
		fn(cmd, &trashReq)
	}

	return cmd
}

func newTrashModular() *cobra.Command {
	cmd := &cobra.Command{}

	var trashReq lakeview.TrashDashboardRequest

	cmd.Use = "trash DASHBOARD_ID"
	cmd.Short = `Trash dashboard.`
	cmd.Long = `Trash dashboard.

  Trash a dashboard.

  Arguments:
    DASHBOARD_ID: UUID identifying the dashboard.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, lakeview.NewClient)
		if err != nil {
			return err
		}
		trashReq.DashboardId = &args[0]

		_, err = c.TrashDashboard(ctx, trashReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range trashModularOverrides {
		fn(cmd, &trashReq)
	}

	return cmd
}

// start unpublish command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var unpublishOverrides []func(
	*cobra.Command,
	*dashboards.UnpublishDashboardRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var unpublishModularOverrides []func(
	*cobra.Command,
	*lakeview.UnpublishDashboardRequest,
)

func newUnpublish(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "lakeview", newUnpublishLegacy, newUnpublishModular)
}

func newUnpublishLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var unpublishReq dashboards.UnpublishDashboardRequest

	cmd.Use = "unpublish DASHBOARD_ID"
	cmd.Short = `Unpublish dashboard.`
	cmd.Long = `Unpublish dashboard.

  Unpublish the dashboard. This deletes the published version, so viewers can no
  longer open it, and pauses the dashboard's schedules. The draft is not
  changed; publish it again to make the dashboard available to viewers.

  Arguments:
    DASHBOARD_ID: UUID identifying the published dashboard.`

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

		unpublishReq.DashboardId = args[0]

		err = w.Lakeview.Unpublish(ctx, unpublishReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range unpublishOverrides {
		fn(cmd, &unpublishReq)
	}

	return cmd
}

func newUnpublishModular() *cobra.Command {
	cmd := &cobra.Command{}

	var unpublishReq lakeview.UnpublishDashboardRequest

	cmd.Use = "unpublish DASHBOARD_ID"
	cmd.Short = `Unpublish dashboard.`
	cmd.Long = `Unpublish dashboard.

  Unpublish the dashboard. This deletes the published version, so viewers can no
  longer open it, and pauses the dashboard's schedules. The draft is not
  changed; publish it again to make the dashboard available to viewers.

  Arguments:
    DASHBOARD_ID: UUID identifying the published dashboard.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, lakeview.NewClient)
		if err != nil {
			return err
		}
		unpublishReq.DashboardId = &args[0]

		_, err = c.UnpublishDashboard(ctx, unpublishReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range unpublishModularOverrides {
		fn(cmd, &unpublishReq)
	}

	return cmd
}

// start update command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateOverrides []func(
	*cobra.Command,
	*dashboards.UpdateDashboardRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateModularOverrides []func(
	*cobra.Command,
	*lakeview.UpdateDashboardRequest,
)

func newUpdate(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "lakeview", newUpdateLegacy, newUpdateModular)
}

func newUpdateLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var updateReq dashboards.UpdateDashboardRequest
	updateReq.Dashboard = dashboards.Dashboard{}
	var updateJson flags.JsonFlag

	cmd.Flags().Var(&updateJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().StringVar(&updateReq.DatasetCatalog, "dataset-catalog", updateReq.DatasetCatalog, `Sets the default catalog for all datasets in this dashboard.`)
	cmd.Flags().StringVar(&updateReq.DatasetSchema, "dataset-schema", updateReq.DatasetSchema, `Sets the default schema for all datasets in this dashboard.`)
	cmd.Flags().StringVar(&updateReq.Dashboard.DisplayName, "display-name", updateReq.Dashboard.DisplayName, `The display name of the dashboard.`)
	cmd.Flags().StringVar(&updateReq.Dashboard.SerializedDashboard, "serialized-dashboard", updateReq.Dashboard.SerializedDashboard, `The dashboard definition (datasets, pages and widgets) as a JSON string, in the same format as a dashboard file exported from the workspace (.lvdash.json).`)
	cmd.Flags().StringVar(&updateReq.Dashboard.WarehouseId, "warehouse-id", updateReq.Dashboard.WarehouseId, `The warehouse ID used to run the dashboard.`)

	cmd.Use = "update DASHBOARD_ID"
	cmd.Short = `Update dashboard.`
	cmd.Long = `Update dashboard.

  Update a draft dashboard.

  Arguments:
    DASHBOARD_ID: UUID identifying the dashboard.`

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
			diags := updateJson.Unmarshal(&updateReq.Dashboard)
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
		updateReq.DashboardId = args[0]

		response, err := w.Lakeview.Update(ctx, updateReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range updateOverrides {
		fn(cmd, &updateReq)
	}

	return cmd
}

func newUpdateModular() *cobra.Command {
	cmd := &cobra.Command{}

	var updateReq lakeview.UpdateDashboardRequest
	updateReq.Dashboard = &lakeview.Dashboard{}
	var updateJson flags.JsonFlag

	cmd.Flags().Var(&updateJson, "json", `either inline JSON string or @path/to/file.json with request body`)
	flags.PtrVar(cmd.Flags(), &updateReq.DatasetCatalog, "dataset-catalog", `Sets the default catalog for all datasets in this dashboard.`)
	flags.PtrVar(cmd.Flags(), &updateReq.DatasetSchema, "dataset-schema", `Sets the default schema for all datasets in this dashboard.`)
	flags.PtrVar(cmd.Flags(), &updateReq.Dashboard.DisplayName, "display-name", `The display name of the dashboard.`)
	flags.PtrVar(cmd.Flags(), &updateReq.Dashboard.SerializedDashboard, "serialized-dashboard", `The dashboard definition (datasets, pages and widgets) as a JSON string, in the same format as a dashboard file exported from the workspace (.lvdash.json).`)
	flags.PtrVar(cmd.Flags(), &updateReq.Dashboard.WarehouseId, "warehouse-id", `The warehouse ID used to run the dashboard.`)

	cmd.Use = "update DASHBOARD_ID"
	cmd.Short = `Update dashboard.`
	cmd.Long = `Update dashboard.

  Update a draft dashboard.

  Arguments:
    DASHBOARD_ID: UUID identifying the dashboard.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, lakeview.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&updateJson, updateReq.Dashboard, &climodMapping, "lakeview/v1.Dashboard")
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
		updateReq.Dashboard.DashboardId = &args[0]

		response, err := c.UpdateDashboard(ctx, updateReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range updateModularOverrides {
		fn(cmd, &updateReq)
	}

	return cmd
}

// start update-schedule command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateScheduleOverrides []func(
	*cobra.Command,
	*dashboards.UpdateScheduleRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateScheduleModularOverrides []func(
	*cobra.Command,
	*lakeview.UpdateScheduleRequest,
)

func newUpdateSchedule(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "lakeview", newUpdateScheduleLegacy, newUpdateScheduleModular)
}

func newUpdateScheduleLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var updateScheduleReq dashboards.UpdateScheduleRequest
	updateScheduleReq.Schedule = dashboards.Schedule{}
	var updateScheduleJson flags.JsonFlag

	cmd.Flags().Var(&updateScheduleJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	// TODO: complex arg: attachment
	cmd.Flags().StringVar(&updateScheduleReq.Schedule.CustomSubject, "custom-subject", updateScheduleReq.Schedule.CustomSubject, `Allows users to specify a custom subject line on the email sent to subscribers.`)
	cmd.Flags().StringVar(&updateScheduleReq.Schedule.DisplayName, "display-name", updateScheduleReq.Schedule.DisplayName, `The name of the schedule, as shown in the dashboard's list of schedules.`)
	// TODO: array: filters
	cmd.Flags().Var(&updateScheduleReq.Schedule.PauseStatus, "pause-status", `Whether the schedule is paused. Supported values: [PAUSED, UNPAUSED]`)
	cmd.Flags().StringVar(&updateScheduleReq.Schedule.WarehouseId, "warehouse-id", updateScheduleReq.Schedule.WarehouseId, `The ID of the SQL warehouse that runs the dashboard's queries during scheduled refreshes.`)

	cmd.Use = "update-schedule DASHBOARD_ID SCHEDULE_ID CRON_SCHEDULE"
	cmd.Short = `Update dashboard schedule.`
	cmd.Long = `Update dashboard schedule.

  Updates a schedule. The request body replaces the stored schedule, so fields
  omitted from the body are reset to their defaults.

  Requires the [Databricks SQL access] entitlement. Grant Databricks SQL access
  in addition to Workspace access.

  [Databricks SQL access]: https://docs.databricks.com/security/auth/entitlements

  Arguments:
    DASHBOARD_ID: UUID identifying the dashboard to which the schedule belongs.
    SCHEDULE_ID: UUID identifying the schedule.
    CRON_SCHEDULE: The cron expression and time zone that define when the schedule runs.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(2)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, provide only DASHBOARD_ID, SCHEDULE_ID as positional arguments. Provide 'cron_schedule' in your JSON input")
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
			diags := updateScheduleJson.Unmarshal(&updateScheduleReq.Schedule)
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
		updateScheduleReq.DashboardId = args[0]
		updateScheduleReq.ScheduleId = args[1]
		if !cmd.Flags().Changed("json") {
			_, err = fmt.Sscan(args[2], &updateScheduleReq.Schedule.CronSchedule)
			if err != nil {
				return fmt.Errorf("invalid CRON_SCHEDULE: %s", args[2])
			}

		}

		response, err := w.Lakeview.UpdateSchedule(ctx, updateScheduleReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range updateScheduleOverrides {
		fn(cmd, &updateScheduleReq)
	}

	return cmd
}

func newUpdateScheduleModular() *cobra.Command {
	cmd := &cobra.Command{}

	var updateScheduleReq lakeview.UpdateScheduleRequest
	updateScheduleReq.Schedule = &lakeview.Schedule{}
	var updateScheduleJson flags.JsonFlag

	cmd.Flags().Var(&updateScheduleJson, "json", `either inline JSON string or @path/to/file.json with request body`)
	flags.PtrVar(cmd.Flags(), &updateScheduleReq.Schedule.CustomSubject, "custom-subject", `Allows users to specify a custom subject line on the email sent to subscribers.`)
	flags.PtrVar(cmd.Flags(), &updateScheduleReq.Schedule.DisplayName, "display-name", `The name of the schedule, as shown in the dashboard's list of schedules.`)
	flags.EnumVar(cmd.Flags(), &updateScheduleReq.Schedule.PauseStatus, "pause-status", "SchedulePauseStatus", `Whether the schedule is paused. Supported values: [PAUSED, UNPAUSED]`, "PAUSED", "UNPAUSED")
	flags.PtrVar(cmd.Flags(), &updateScheduleReq.Schedule.WarehouseId, "warehouse-id", `The ID of the SQL warehouse that runs the dashboard's queries during scheduled refreshes.`)

	cmd.Use = "update-schedule DASHBOARD_ID SCHEDULE_ID CRON_SCHEDULE"
	cmd.Short = `Update dashboard schedule.`
	cmd.Long = `Update dashboard schedule.

  Updates a schedule. The request body replaces the stored schedule, so fields
  omitted from the body are reset to their defaults.

  Requires the [Databricks SQL access] entitlement. Grant Databricks SQL access
  in addition to Workspace access.

  [Databricks SQL access]: https://docs.databricks.com/security/auth/entitlements

  Arguments:
    DASHBOARD_ID: UUID identifying the dashboard to which the schedule belongs.
    SCHEDULE_ID: UUID identifying the schedule.
    CRON_SCHEDULE: The cron expression and time zone that define when the schedule runs.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(2)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, provide only DASHBOARD_ID, SCHEDULE_ID as positional arguments. Provide 'cron_schedule' in your JSON input")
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
		c, err := sdkgo.NewClient(ctx, w.Config, lakeview.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&updateScheduleJson, updateScheduleReq.Schedule, &climodMapping, "lakeview/v1.Schedule")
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
		updateScheduleReq.Schedule.DashboardId = &args[0]
		updateScheduleReq.Schedule.ScheduleId = &args[1]
		if !cmd.Flags().Changed("json") {
			// The legacy command's fmt.Sscan fails on a message or a list.
			return fmt.Errorf("invalid CRON_SCHEDULE: %s", args[2])
		}

		// The classic SDK sends a required field that nothing sets as its zero value.
		// A required message gets an empty one, whose own fields stay unset.
		if updateScheduleReq.Schedule.CronSchedule == nil {
			updateScheduleReq.Schedule.CronSchedule = new(lakeview.CronSchedule)
		}

		response, err := c.UpdateSchedule(ctx, updateScheduleReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range updateScheduleModularOverrides {
		fn(cmd, &updateScheduleReq)
	}

	return cmd
}

// end service Lakeview
