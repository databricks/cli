// Code generated from OpenAPI specs by Databricks SDK Generator. DO NOT EDIT.

package permissions

import (
	"context"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/cli/libs/sdkgo"
	"github.com/databricks/databricks-sdk-go/service/iam"
	accessmanagement "github.com/databricks/sdk-go/accessmanagement/v1"
	"github.com/spf13/cobra"
)

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var cmdOverrides []func(*cobra.Command)

// Spec declares the command for this service.
var Spec = root.CommandSpec{
	Use:     "permissions",
	Short:   `Permissions API are used to create read, write, edit, update and manage access for various users on different objects and endpoints.`,
	GroupID: "iam",
	Build:   buildCommand,
}

func buildCommand(ctx context.Context, cmd *cobra.Command) {
	cmd.Long = `Permissions API are used to create read, write, edit, update and manage access
  for various users on different objects and endpoints. * **[Apps
  permissions](:service:apps)** — Manage which users can manage or use apps. *
  **[Cluster permissions](:service:clusters)** — Manage which users can
  manage, restart, or attach to clusters. * **[Cluster policy
  permissions](:service:clusterpolicies)** — Manage which users can use
  cluster policies. * **[Spark Declarative Pipelines
  permissions](:service:pipelines)** — Manage which users can view, manage,
  run, cancel, or own a Spark Declarative Pipeline. * **[Job
  permissions](:service:jobs)** — Manage which users can view, manage,
  trigger, cancel, or own a job. * **[MLflow experiment
  permissions](:service:experiments)** — Manage which users can read, edit, or
  manage MLflow experiments. * **[MLflow registered model
  permissions](:service:modelregistry)** — Manage which users can read, edit,
  or manage MLflow registered models. * **[Instance Pool
  permissions](:service:instancepools)** — Manage which users can manage or
  attach to pools. * **[Repo permissions](repos)** — Manage which users can
  read, run, edit, or manage a repo. * **[Serving endpoint
  permissions](:service:servingendpoints)** — Manage which users can view,
  query, or manage a serving endpoint. * **[SQL warehouse
  permissions](:service:warehouses)** — Manage which users can use or manage
  SQL warehouses. * **[Token permissions](:service:tokenmanagement)** — Manage
  which users can create or use tokens. * **[Workspace object
  permissions](:service:workspace)** — Manage which users can read, run, edit,
  or manage alerts, dbsql-dashboards, directories, files, notebooks and queries.
  For the mapping of the required permissions for specific actions or abilities
  and other important information, see [Access Control]. Note that to manage
  access control on service principals, use **[Account Access Control
  Proxy](:service:accountaccesscontrolproxy)**.

  [Access Control]: https://docs.databricks.com/security/auth-authz/access-control/index.html`
	cmd.RunE = root.ReportUnknownSubcommand

	cmd.Annotations = map[string]string{
		"launch_stage":         "GA",
		"launch_stage_display": "GA",
	}

	// Add methods
	cmd.AddCommand(newGet(ctx))
	cmd.AddCommand(newGetPermissionLevels(ctx))
	setCmd := newSet(ctx)
	root.RegisterGenerateSkeleton[iam.SetObjectPermissions](setCmd)
	cmd.AddCommand(setCmd)
	updateCmd := newUpdate(ctx)
	root.RegisterGenerateSkeleton[iam.UpdateObjectPermissions](updateCmd)
	cmd.AddCommand(updateCmd)

	// Apply optional overrides to this command.
	for _, fn := range cmdOverrides {
		fn(cmd)
	}
}

// start get command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getOverrides []func(
	*cobra.Command,
	*iam.GetPermissionRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getModularOverrides []func(
	*cobra.Command,
	*accessmanagement.GetObjectPermissionsRequest,
)

func newGet(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "permissions", newGetLegacy, newGetModular)
}

func newGetLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var getReq iam.GetPermissionRequest

	cmd.Use = "get REQUEST_OBJECT_TYPE REQUEST_OBJECT_ID"
	cmd.Short = `Get object permissions.`
	cmd.Long = `Get object permissions.

  Gets the permissions of an object. Objects can inherit permissions from their
  parent objects or root object.

  Arguments:
    REQUEST_OBJECT_TYPE: The type of the request object. Can be one of the following: alerts,
      alertsv2, authorization, clusters, cluster-policies, dashboards,
      database-projects, dbsql-dashboards, directories, experiments, files,
      genie, instance-pools, jobs, knowledge-assistants, notebooks, pipelines,
      queries, registered-models, repos, serving-endpoints, supervisor-agents,
      vector-search-endpoints, or warehouses.
    REQUEST_OBJECT_ID: The id of the object. It is the id that the object's own API uses, for
      example the cluster id for clusters, the job id for jobs, and the
      workspace object id for notebooks and directories. For the authorization
      object type, use tokens to manage token permissions.`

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

		getReq.RequestObjectType = args[0]
		getReq.RequestObjectId = args[1]

		response, err := w.Permissions.Get(ctx, getReq)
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

	var getReq accessmanagement.GetObjectPermissionsRequest

	cmd.Use = "get REQUEST_OBJECT_TYPE REQUEST_OBJECT_ID"
	cmd.Short = `Get object permissions.`
	cmd.Long = `Get object permissions.

  Gets the permissions of an object. Objects can inherit permissions from their
  parent objects or root object.

  Arguments:
    REQUEST_OBJECT_TYPE: The type of the request object. Can be one of the following: alerts,
      alertsv2, authorization, clusters, cluster-policies, dashboards,
      database-projects, dbsql-dashboards, directories, experiments, files,
      genie, instance-pools, jobs, knowledge-assistants, notebooks, pipelines,
      queries, registered-models, repos, serving-endpoints, supervisor-agents,
      vector-search-endpoints, or warehouses.
    REQUEST_OBJECT_ID: The id of the object. It is the id that the object's own API uses, for
      example the cluster id for clusters, the job id for jobs, and the
      workspace object id for notebooks and directories. For the authorization
      object type, use tokens to manage token permissions.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, accessmanagement.NewClient)
		if err != nil {
			return err
		}
		getReq.RequestObjectType = &args[0]
		getReq.RequestObjectId = &args[1]

		response, err := c.GetObjectPermissions(ctx, getReq)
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

// start get-permission-levels command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getPermissionLevelsOverrides []func(
	*cobra.Command,
	*iam.GetPermissionLevelsRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getPermissionLevelsModularOverrides []func(
	*cobra.Command,
	*accessmanagement.ListPermissionLevelsRequest,
)

func newGetPermissionLevels(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "permissions", newGetPermissionLevelsLegacy, newGetPermissionLevelsModular)
}

func newGetPermissionLevelsLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var getPermissionLevelsReq iam.GetPermissionLevelsRequest

	cmd.Use = "get-permission-levels REQUEST_OBJECT_TYPE REQUEST_OBJECT_ID"
	cmd.Short = `Get object permission levels.`
	cmd.Long = `Get object permission levels.

  Gets the permission levels that a user can have on an object.

  Arguments:
    REQUEST_OBJECT_TYPE: The type of the request object. Can be one of the following: alerts,
      alertsv2, authorization, clusters, cluster-policies, dashboards,
      database-projects, dbsql-dashboards, directories, experiments, files,
      genie, instance-pools, jobs, knowledge-assistants, notebooks, pipelines,
      queries, registered-models, repos, serving-endpoints, supervisor-agents,
      vector-search-endpoints, or warehouses.
    REQUEST_OBJECT_ID: The id of the object. It is the id that the object's own API uses, for
      example the cluster id for clusters, the job id for jobs, and the
      workspace object id for notebooks and directories. For the authorization
      object type, use tokens to manage token permissions.`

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

		getPermissionLevelsReq.RequestObjectType = args[0]
		getPermissionLevelsReq.RequestObjectId = args[1]

		response, err := w.Permissions.GetPermissionLevels(ctx, getPermissionLevelsReq)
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

	cmd.Use = "get-permission-levels REQUEST_OBJECT_TYPE REQUEST_OBJECT_ID"
	cmd.Short = `Get object permission levels.`
	cmd.Long = `Get object permission levels.

  Gets the permission levels that a user can have on an object.

  Arguments:
    REQUEST_OBJECT_TYPE: The type of the request object. Can be one of the following: alerts,
      alertsv2, authorization, clusters, cluster-policies, dashboards,
      database-projects, dbsql-dashboards, directories, experiments, files,
      genie, instance-pools, jobs, knowledge-assistants, notebooks, pipelines,
      queries, registered-models, repos, serving-endpoints, supervisor-agents,
      vector-search-endpoints, or warehouses.
    REQUEST_OBJECT_ID: The id of the object. It is the id that the object's own API uses, for
      example the cluster id for clusters, the job id for jobs, and the
      workspace object id for notebooks and directories. For the authorization
      object type, use tokens to manage token permissions.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, accessmanagement.NewClient)
		if err != nil {
			return err
		}
		getPermissionLevelsReq.RequestObjectType = &args[0]
		getPermissionLevelsReq.RequestObjectId = &args[1]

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

// start set command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var setOverrides []func(
	*cobra.Command,
	*iam.SetObjectPermissions,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var setModularOverrides []func(
	*cobra.Command,
	*accessmanagement.SetObjectPermissionsRequest,
)

func newSet(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "permissions", newSetLegacy, newSetModular)
}

func newSetLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var setReq iam.SetObjectPermissions
	var setJson flags.JsonFlag

	cmd.Flags().Var(&setJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	// TODO: array: access_control_list

	cmd.Use = "set REQUEST_OBJECT_TYPE REQUEST_OBJECT_ID"
	cmd.Short = `Set object permissions.`
	cmd.Long = `Set object permissions.

  Sets permissions on an object, replacing all direct permissions with the ones
  in the request. Principals that are not in the request lose their direct
  permissions on the object, and all direct permissions are deleted if none are
  specified. Objects can inherit permissions from their parent objects or root
  object.

  Arguments:
    REQUEST_OBJECT_TYPE: The type of the request object. Can be one of the following: alerts,
      alertsv2, authorization, clusters, cluster-policies, dashboards,
      database-projects, dbsql-dashboards, directories, experiments, files,
      genie, instance-pools, jobs, knowledge-assistants, notebooks, pipelines,
      queries, registered-models, repos, serving-endpoints, supervisor-agents,
      vector-search-endpoints, or warehouses.
    REQUEST_OBJECT_ID: The id of the object. It is the id that the object's own API uses, for
      example the cluster id for clusters, the job id for jobs, and the
      workspace object id for notebooks and directories. For the authorization
      object type, use tokens to manage token permissions.`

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
			diags := setJson.Unmarshal(&setReq)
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
		setReq.RequestObjectType = args[0]
		setReq.RequestObjectId = args[1]

		response, err := w.Permissions.Set(ctx, setReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range setOverrides {
		fn(cmd, &setReq)
	}

	return cmd
}

func newSetModular() *cobra.Command {
	cmd := &cobra.Command{}

	var setReq accessmanagement.SetObjectPermissionsRequest
	var setJson flags.JsonFlag

	cmd.Flags().Var(&setJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Use = "set REQUEST_OBJECT_TYPE REQUEST_OBJECT_ID"
	cmd.Short = `Set object permissions.`
	cmd.Long = `Set object permissions.

  Sets permissions on an object, replacing all direct permissions with the ones
  in the request. Principals that are not in the request lose their direct
  permissions on the object, and all direct permissions are deleted if none are
  specified. Objects can inherit permissions from their parent objects or root
  object.

  Arguments:
    REQUEST_OBJECT_TYPE: The type of the request object. Can be one of the following: alerts,
      alertsv2, authorization, clusters, cluster-policies, dashboards,
      database-projects, dbsql-dashboards, directories, experiments, files,
      genie, instance-pools, jobs, knowledge-assistants, notebooks, pipelines,
      queries, registered-models, repos, serving-endpoints, supervisor-agents,
      vector-search-endpoints, or warehouses.
    REQUEST_OBJECT_ID: The id of the object. It is the id that the object's own API uses, for
      example the cluster id for clusters, the job id for jobs, and the
      workspace object id for notebooks and directories. For the authorization
      object type, use tokens to manage token permissions.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, accessmanagement.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&setJson, &setReq, &climodMapping, "accessmanagement/v1.SetObjectPermissionsRequest")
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
		setReq.RequestObjectType = &args[0]
		setReq.RequestObjectId = &args[1]

		response, err := c.SetObjectPermissions(ctx, setReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range setModularOverrides {
		fn(cmd, &setReq)
	}

	return cmd
}

// start update command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateOverrides []func(
	*cobra.Command,
	*iam.UpdateObjectPermissions,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateModularOverrides []func(
	*cobra.Command,
	*accessmanagement.UpdateObjectPermissionsRequest,
)

func newUpdate(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "permissions", newUpdateLegacy, newUpdateModular)
}

func newUpdateLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var updateReq iam.UpdateObjectPermissions
	var updateJson flags.JsonFlag

	cmd.Flags().Var(&updateJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	// TODO: array: access_control_list

	cmd.Use = "update REQUEST_OBJECT_TYPE REQUEST_OBJECT_ID"
	cmd.Short = `Update object permissions.`
	cmd.Long = `Update object permissions.

  Updates the permissions on an object by adding or changing the permissions of
  the principals in the request. Principals that are not in the request keep
  their existing permissions. Objects can inherit permissions from their parent
  objects or root object.

  Arguments:
    REQUEST_OBJECT_TYPE: The type of the request object. Can be one of the following: alerts,
      alertsv2, authorization, clusters, cluster-policies, dashboards,
      database-projects, dbsql-dashboards, directories, experiments, files,
      genie, instance-pools, jobs, knowledge-assistants, notebooks, pipelines,
      queries, registered-models, repos, serving-endpoints, supervisor-agents,
      vector-search-endpoints, or warehouses.
    REQUEST_OBJECT_ID: The id of the object. It is the id that the object's own API uses, for
      example the cluster id for clusters, the job id for jobs, and the
      workspace object id for notebooks and directories. For the authorization
      object type, use tokens to manage token permissions.`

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
			diags := updateJson.Unmarshal(&updateReq)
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
		updateReq.RequestObjectType = args[0]
		updateReq.RequestObjectId = args[1]

		response, err := w.Permissions.Update(ctx, updateReq)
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

	var updateReq accessmanagement.UpdateObjectPermissionsRequest
	var updateJson flags.JsonFlag

	cmd.Flags().Var(&updateJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Use = "update REQUEST_OBJECT_TYPE REQUEST_OBJECT_ID"
	cmd.Short = `Update object permissions.`
	cmd.Long = `Update object permissions.

  Updates the permissions on an object by adding or changing the permissions of
  the principals in the request. Principals that are not in the request keep
  their existing permissions. Objects can inherit permissions from their parent
  objects or root object.

  Arguments:
    REQUEST_OBJECT_TYPE: The type of the request object. Can be one of the following: alerts,
      alertsv2, authorization, clusters, cluster-policies, dashboards,
      database-projects, dbsql-dashboards, directories, experiments, files,
      genie, instance-pools, jobs, knowledge-assistants, notebooks, pipelines,
      queries, registered-models, repos, serving-endpoints, supervisor-agents,
      vector-search-endpoints, or warehouses.
    REQUEST_OBJECT_ID: The id of the object. It is the id that the object's own API uses, for
      example the cluster id for clusters, the job id for jobs, and the
      workspace object id for notebooks and directories. For the authorization
      object type, use tokens to manage token permissions.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, accessmanagement.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&updateJson, &updateReq, &climodMapping, "accessmanagement/v1.UpdateObjectPermissionsRequest")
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
		updateReq.RequestObjectType = &args[0]
		updateReq.RequestObjectId = &args[1]

		response, err := c.UpdateObjectPermissions(ctx, updateReq)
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

// end service Permissions
