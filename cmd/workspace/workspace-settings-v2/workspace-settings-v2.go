// Code generated from OpenAPI specs by Databricks SDK Generator. DO NOT EDIT.

package workspace_settings_v2

import (
	"context"
	"fmt"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/cli/libs/sdkgo"
	"github.com/databricks/databricks-sdk-go/service/settingsv2"
	settings "github.com/databricks/sdk-go/settings/v2"
	"github.com/spf13/cobra"
)

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var cmdOverrides []func(*cobra.Command)

// Spec declares the command for this service.
var Spec = root.CommandSpec{
	Use:     "workspace-settings-v2",
	Short:   `APIs to manage workspace level settings.`,
	GroupID: "settings",
	Build:   buildCommand,
}

func buildCommand(ctx context.Context, cmd *cobra.Command) {
	cmd.Long = `APIs to manage workspace level settings`
	cmd.RunE = root.ReportUnknownSubcommand

	cmd.Annotations = map[string]string{
		"launch_stage":         "GA",
		"launch_stage_display": "GA",
	}

	// Add methods
	cmd.AddCommand(newGetPublicWorkspaceSetting(ctx))
	cmd.AddCommand(newListWorkspaceSettingsMetadata(ctx))
	patchPublicWorkspaceSettingCmd := newPatchPublicWorkspaceSetting(ctx)
	root.RegisterGenerateSkeleton[settingsv2.Setting](patchPublicWorkspaceSettingCmd)
	cmd.AddCommand(patchPublicWorkspaceSettingCmd)

	// Apply optional overrides to this command.
	for _, fn := range cmdOverrides {
		fn(cmd)
	}
}

// start get-public-workspace-setting command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getPublicWorkspaceSettingOverrides []func(
	*cobra.Command,
	*settingsv2.GetPublicWorkspaceSettingRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getPublicWorkspaceSettingModularOverrides []func(
	*cobra.Command,
	*settings.GetPublicWorkspaceSettingRequest,
)

func newGetPublicWorkspaceSetting(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "workspace-settings-v2", newGetPublicWorkspaceSettingLegacy, newGetPublicWorkspaceSettingModular)
}

func newGetPublicWorkspaceSettingLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var getPublicWorkspaceSettingReq settingsv2.GetPublicWorkspaceSettingRequest

	cmd.Use = "get-public-workspace-setting NAME"
	cmd.Short = `Get a workspace setting.`
	cmd.Long = `Get a workspace setting.

  Get a setting value at workspace level. See
  :method:settingsv2/listworkspacesettingsmetadata for the list of settings
  available via public APIs.

  Arguments:
    NAME: Name of the setting to retrieve.`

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

		getPublicWorkspaceSettingReq.Name = args[0]

		response, err := w.WorkspaceSettingsV2.GetPublicWorkspaceSetting(ctx, getPublicWorkspaceSettingReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getPublicWorkspaceSettingOverrides {
		fn(cmd, &getPublicWorkspaceSettingReq)
	}

	return cmd
}

func newGetPublicWorkspaceSettingModular() *cobra.Command {
	cmd := &cobra.Command{}

	var getPublicWorkspaceSettingReq settings.GetPublicWorkspaceSettingRequest

	cmd.Use = "get-public-workspace-setting NAME"
	cmd.Short = `Get a workspace setting.`
	cmd.Long = `Get a workspace setting.

  Get a setting value at workspace level. See
  :method:settingsv2/listworkspacesettingsmetadata for the list of settings
  available via public APIs.

  Arguments:
    NAME: Name of the setting to retrieve.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, settings.NewClient)
		if err != nil {
			return err
		}
		getPublicWorkspaceSettingReq.Name = &args[0]

		response, err := c.GetPublicWorkspaceSetting(ctx, getPublicWorkspaceSettingReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getPublicWorkspaceSettingModularOverrides {
		fn(cmd, &getPublicWorkspaceSettingReq)
	}

	return cmd
}

// start list-workspace-settings-metadata command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listWorkspaceSettingsMetadataOverrides []func(
	*cobra.Command,
	*settingsv2.ListWorkspaceSettingsMetadataRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listWorkspaceSettingsMetadataModularOverrides []func(
	*cobra.Command,
	*settings.ListWorkspaceSettingsMetadataRequest,
)

func newListWorkspaceSettingsMetadata(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "workspace-settings-v2", newListWorkspaceSettingsMetadataLegacy, newListWorkspaceSettingsMetadataModular)
}

func newListWorkspaceSettingsMetadataLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var listWorkspaceSettingsMetadataReq settingsv2.ListWorkspaceSettingsMetadataRequest
	// Registered for all paginated methods. Validated at call time in the
	// method-call template. Paginated list methods never have Wait or LRO
	// branches, so the method-call path is always reached.
	var listWorkspaceSettingsMetadataLimit int

	cmd.Flags().IntVar(&listWorkspaceSettingsMetadataReq.PageSize, "page-size", listWorkspaceSettingsMetadataReq.PageSize, `The maximum number of settings to return.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listWorkspaceSettingsMetadataLimit, "limit", 0, `Maximum number of results to return.`)

	// Hidden pagination flags (internal API parameters).
	cmd.Flags().StringVar(&listWorkspaceSettingsMetadataReq.PageToken, "page-token", listWorkspaceSettingsMetadataReq.PageToken, `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-workspace-settings-metadata"
	cmd.Short = `List valid setting keys and their metadata.`
	cmd.Long = `List valid setting keys and their metadata.

  List valid setting keys and metadata. These settings are available to be
  referenced via GET :method:settingsv2/getpublicworkspacesetting and PATCH
  :method:settingsv2/patchpublicworkspacesetting APIs`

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

		response := w.WorkspaceSettingsV2.ListWorkspaceSettingsMetadata(ctx, listWorkspaceSettingsMetadataReq)
		if listWorkspaceSettingsMetadataLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listWorkspaceSettingsMetadataLimit)
		}
		if listWorkspaceSettingsMetadataLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listWorkspaceSettingsMetadataLimit)
		}

		return cmdio.RenderIterator(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listWorkspaceSettingsMetadataOverrides {
		fn(cmd, &listWorkspaceSettingsMetadataReq)
	}

	return cmd
}

func newListWorkspaceSettingsMetadataModular() *cobra.Command {
	cmd := &cobra.Command{}

	var listWorkspaceSettingsMetadataReq settings.ListWorkspaceSettingsMetadataRequest
	var listWorkspaceSettingsMetadataLimit int
	flags.PtrVar(cmd.Flags(), &listWorkspaceSettingsMetadataReq.PageSize, "page-size", `The maximum number of settings to return.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listWorkspaceSettingsMetadataLimit, "limit", 0, `Maximum number of results to return.`)
	flags.PtrVar(cmd.Flags(), &listWorkspaceSettingsMetadataReq.PageToken, "page-token", `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-workspace-settings-metadata"
	cmd.Short = `List valid setting keys and their metadata.`
	cmd.Long = `List valid setting keys and their metadata.

  List valid setting keys and metadata. These settings are available to be
  referenced via GET :method:settingsv2/getpublicworkspacesetting and PATCH
  :method:settingsv2/patchpublicworkspacesetting APIs`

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
		c, err := sdkgo.NewClient(ctx, w.Config, settings.NewClient)
		if err != nil {
			return err
		}

		if listWorkspaceSettingsMetadataLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listWorkspaceSettingsMetadataLimit)
		}
		if listWorkspaceSettingsMetadataLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listWorkspaceSettingsMetadataLimit)
		}
		items := c.ListWorkspaceSettingsMetadataIter(sdkgo.WithPaginationUserAgent(ctx), listWorkspaceSettingsMetadataReq)
		return cmdio.RenderSeq(cmdio.WithSortedKeys(ctx), items)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listWorkspaceSettingsMetadataModularOverrides {
		fn(cmd, &listWorkspaceSettingsMetadataReq)
	}

	return cmd
}

// start patch-public-workspace-setting command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var patchPublicWorkspaceSettingOverrides []func(
	*cobra.Command,
	*settingsv2.PatchPublicWorkspaceSettingRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var patchPublicWorkspaceSettingModularOverrides []func(
	*cobra.Command,
	*settings.PatchPublicWorkspaceSettingRequest,
)

func newPatchPublicWorkspaceSetting(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "workspace-settings-v2", newPatchPublicWorkspaceSettingLegacy, newPatchPublicWorkspaceSettingModular)
}

func newPatchPublicWorkspaceSettingLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var patchPublicWorkspaceSettingReq settingsv2.PatchPublicWorkspaceSettingRequest
	patchPublicWorkspaceSettingReq.Setting = settingsv2.Setting{}
	var patchPublicWorkspaceSettingJson flags.JsonFlag

	cmd.Flags().Var(&patchPublicWorkspaceSettingJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	// TODO: complex arg: aibi_dashboard_embedding_access_policy
	// TODO: complex arg: aibi_dashboard_embedding_approved_domains
	// TODO: complex arg: allowed_apps_user_api_scopes
	// TODO: complex arg: automatic_cluster_update_workspace
	// TODO: complex arg: boolean_val
	// TODO: complex arg: collaboration_platform_connectivity
	// TODO: complex arg: effective_aibi_dashboard_embedding_access_policy
	// TODO: complex arg: effective_aibi_dashboard_embedding_approved_domains
	// TODO: complex arg: effective_allowed_apps_user_api_scopes
	// TODO: complex arg: effective_automatic_cluster_update_workspace
	// TODO: complex arg: effective_boolean_val
	// TODO: complex arg: effective_collaboration_platform_connectivity
	// TODO: complex arg: effective_integer_val
	// TODO: complex arg: effective_operational_email_custom_recipient
	// TODO: complex arg: effective_personal_compute
	// TODO: complex arg: effective_repo_allowlist_permission
	// TODO: complex arg: effective_restrict_workspace_admins
	// TODO: complex arg: effective_string_val
	// TODO: complex arg: effective_workspace_dashboard_theme
	// TODO: complex arg: effective_workspace_label
	// TODO: complex arg: integer_val
	cmd.Flags().StringVar(&patchPublicWorkspaceSettingReq.Setting.Name, "name", patchPublicWorkspaceSettingReq.Setting.Name, `Name of the setting.`)
	// TODO: complex arg: operational_email_custom_recipient
	// TODO: complex arg: personal_compute
	// TODO: complex arg: repo_allowlist_permission
	// TODO: complex arg: restrict_workspace_admins
	// TODO: complex arg: string_val
	// TODO: complex arg: workspace_dashboard_theme
	// TODO: complex arg: workspace_label

	cmd.Use = "patch-public-workspace-setting NAME"
	cmd.Short = `Update a workspace setting.`
	cmd.Long = `Update a workspace setting.

  Patch a setting value at workspace level. See
  :method:settingsv2/listworkspacesettingsmetadata for the list of settings
  available via public APIs at workspace level. To determine the correct field
  to include in a patch request, refer to the type field of the setting returned
  in the :method:settingsv2/listworkspacesettingsmetadata response.

  Note: Page refresh is required for changes to take effect in UI.

  Arguments:
    NAME: Name of the setting to update.`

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
			diags := patchPublicWorkspaceSettingJson.Unmarshal(&patchPublicWorkspaceSettingReq.Setting)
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
		patchPublicWorkspaceSettingReq.Name = args[0]

		response, err := w.WorkspaceSettingsV2.PatchPublicWorkspaceSetting(ctx, patchPublicWorkspaceSettingReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range patchPublicWorkspaceSettingOverrides {
		fn(cmd, &patchPublicWorkspaceSettingReq)
	}

	return cmd
}

func newPatchPublicWorkspaceSettingModular() *cobra.Command {
	cmd := &cobra.Command{}

	var patchPublicWorkspaceSettingReq settings.PatchPublicWorkspaceSettingRequest
	patchPublicWorkspaceSettingReq.Setting = &settings.Setting{}
	var patchPublicWorkspaceSettingJson flags.JsonFlag

	cmd.Flags().Var(&patchPublicWorkspaceSettingJson, "json", `either inline JSON string or @path/to/file.json with request body`)
	flags.PtrVar(cmd.Flags(), &patchPublicWorkspaceSettingReq.Setting.Name, "name", `Name of the setting.`)

	cmd.Use = "patch-public-workspace-setting NAME"
	cmd.Short = `Update a workspace setting.`
	cmd.Long = `Update a workspace setting.

  Patch a setting value at workspace level. See
  :method:settingsv2/listworkspacesettingsmetadata for the list of settings
  available via public APIs at workspace level. To determine the correct field
  to include in a patch request, refer to the type field of the setting returned
  in the :method:settingsv2/listworkspacesettingsmetadata response.

  Note: Page refresh is required for changes to take effect in UI.

  Arguments:
    NAME: Name of the setting to update.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, settings.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&patchPublicWorkspaceSettingJson, patchPublicWorkspaceSettingReq.Setting, &climodMapping, "settings/v2.Setting")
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
		patchPublicWorkspaceSettingReq.Name = &args[0]

		response, err := c.PatchPublicWorkspaceSetting(ctx, patchPublicWorkspaceSettingReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range patchPublicWorkspaceSettingModularOverrides {
		fn(cmd, &patchPublicWorkspaceSettingReq)
	}

	return cmd
}

// end service WorkspaceSettingsV2
