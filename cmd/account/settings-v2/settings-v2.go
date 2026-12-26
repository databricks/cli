// Code generated from OpenAPI specs by Databricks SDK Generator. DO NOT EDIT.

package settings_v2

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
	Use:     "settings-v2",
	Short:   `APIs to manage account level settings.`,
	GroupID: "settings",
	Build:   buildCommand,
}

func buildCommand(ctx context.Context, cmd *cobra.Command) {
	cmd.Long = `APIs to manage account level settings`
	cmd.RunE = root.ReportUnknownSubcommand

	cmd.Annotations = map[string]string{
		"launch_stage":         "GA",
		"launch_stage_display": "GA",
	}

	// Add methods
	cmd.AddCommand(newGetPublicAccountSetting(ctx))
	cmd.AddCommand(newGetPublicAccountUserPreference(ctx))
	cmd.AddCommand(newListAccountSettingsMetadata(ctx))
	cmd.AddCommand(newListAccountUserPreferencesMetadata(ctx))
	patchPublicAccountSettingCmd := newPatchPublicAccountSetting(ctx)
	root.RegisterGenerateSkeleton[settingsv2.Setting](patchPublicAccountSettingCmd)
	cmd.AddCommand(patchPublicAccountSettingCmd)
	patchPublicAccountUserPreferenceCmd := newPatchPublicAccountUserPreference(ctx)
	root.RegisterGenerateSkeleton[settingsv2.UserPreference](patchPublicAccountUserPreferenceCmd)
	cmd.AddCommand(patchPublicAccountUserPreferenceCmd)

	// Apply optional overrides to this command.
	for _, fn := range cmdOverrides {
		fn(cmd)
	}
}

// start get-public-account-setting command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getPublicAccountSettingOverrides []func(
	*cobra.Command,
	*settingsv2.GetPublicAccountSettingRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getPublicAccountSettingModularOverrides []func(
	*cobra.Command,
	*settings.GetPublicAccountSettingRequest,
)

func newGetPublicAccountSetting(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "account settings-v2", newGetPublicAccountSettingLegacy, newGetPublicAccountSettingModular)
}

func newGetPublicAccountSettingLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var getPublicAccountSettingReq settingsv2.GetPublicAccountSettingRequest

	cmd.Use = "get-public-account-setting NAME"
	cmd.Short = `Get an account setting.`
	cmd.Long = `Get an account setting.

  Get a setting value at account level. See
  :method:settingsv2/listaccountsettingsmetadata for list of setting available
  via public APIs at account level.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustAccountClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		a := cmdctx.AccountClient(ctx)

		getPublicAccountSettingReq.Name = args[0]

		response, err := a.SettingsV2.GetPublicAccountSetting(ctx, getPublicAccountSettingReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getPublicAccountSettingOverrides {
		fn(cmd, &getPublicAccountSettingReq)
	}

	return cmd
}

func newGetPublicAccountSettingModular() *cobra.Command {
	cmd := &cobra.Command{}

	var getPublicAccountSettingReq settings.GetPublicAccountSettingRequest

	cmd.Use = "get-public-account-setting NAME"
	cmd.Short = `Get an account setting.`
	cmd.Long = `Get an account setting.

  Get a setting value at account level. See
  :method:settingsv2/listaccountsettingsmetadata for list of setting available
  via public APIs at account level.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustAccountClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		a := cmdctx.AccountClient(ctx)
		c, err := sdkgo.NewClient(ctx, a.Config, settings.NewClient)
		if err != nil {
			return err
		}
		getPublicAccountSettingReq.Name = &args[0]

		response, err := c.GetPublicAccountSetting(ctx, getPublicAccountSettingReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getPublicAccountSettingModularOverrides {
		fn(cmd, &getPublicAccountSettingReq)
	}

	return cmd
}

// start get-public-account-user-preference command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getPublicAccountUserPreferenceOverrides []func(
	*cobra.Command,
	*settingsv2.GetPublicAccountUserPreferenceRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getPublicAccountUserPreferenceModularOverrides []func(
	*cobra.Command,
	*settings.GetPublicAccountUserPreferenceRequest,
)

func newGetPublicAccountUserPreference(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "account settings-v2", newGetPublicAccountUserPreferenceLegacy, newGetPublicAccountUserPreferenceModular)
}

func newGetPublicAccountUserPreferenceLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var getPublicAccountUserPreferenceReq settingsv2.GetPublicAccountUserPreferenceRequest

	cmd.Use = "get-public-account-user-preference USER_ID NAME"
	cmd.Short = `*Beta* Get a user preference.`
	cmd.Long = `This command is in Beta and may change without notice.

Get a user preference.

  Get a user preference for a specific user. User preferences are personal
  settings that allow individual customization without affecting other users.
  See :method:settingsv2/listaccountuserpreferencesmetadata for list of user
  preferences available via public APIs.

  Arguments:
    USER_ID: User ID of the user whose setting is being retrieved.
    NAME: Identifies the user preference to retrieve.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(2)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustAccountClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		a := cmdctx.AccountClient(ctx)

		getPublicAccountUserPreferenceReq.UserId = args[0]
		getPublicAccountUserPreferenceReq.Name = args[1]

		response, err := a.SettingsV2.GetPublicAccountUserPreference(ctx, getPublicAccountUserPreferenceReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getPublicAccountUserPreferenceOverrides {
		fn(cmd, &getPublicAccountUserPreferenceReq)
	}

	return cmd
}

func newGetPublicAccountUserPreferenceModular() *cobra.Command {
	cmd := &cobra.Command{}

	var getPublicAccountUserPreferenceReq settings.GetPublicAccountUserPreferenceRequest

	cmd.Use = "get-public-account-user-preference USER_ID NAME"
	cmd.Short = `*Beta* Get a user preference.`
	cmd.Long = `This command is in Beta and may change without notice.

Get a user preference.

  Get a user preference for a specific user. User preferences are personal
  settings that allow individual customization without affecting other users.
  See :method:settingsv2/listaccountuserpreferencesmetadata for list of user
  preferences available via public APIs.

  Arguments:
    USER_ID: User ID of the user whose setting is being retrieved.
    NAME: Identifies the user preference to retrieve.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(2)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustAccountClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		a := cmdctx.AccountClient(ctx)
		c, err := sdkgo.NewClient(ctx, a.Config, settings.NewClient)
		if err != nil {
			return err
		}
		getPublicAccountUserPreferenceReq.UserId = &args[0]
		getPublicAccountUserPreferenceReq.Name = &args[1]

		response, err := c.GetPublicAccountUserPreference(ctx, getPublicAccountUserPreferenceReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getPublicAccountUserPreferenceModularOverrides {
		fn(cmd, &getPublicAccountUserPreferenceReq)
	}

	return cmd
}

// start list-account-settings-metadata command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listAccountSettingsMetadataOverrides []func(
	*cobra.Command,
	*settingsv2.ListAccountSettingsMetadataRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listAccountSettingsMetadataModularOverrides []func(
	*cobra.Command,
	*settings.ListAccountSettingsMetadataRequest,
)

func newListAccountSettingsMetadata(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "account settings-v2", newListAccountSettingsMetadataLegacy, newListAccountSettingsMetadataModular)
}

func newListAccountSettingsMetadataLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var listAccountSettingsMetadataReq settingsv2.ListAccountSettingsMetadataRequest
	// Registered for all paginated methods. Validated at call time in the
	// method-call template. Paginated list methods never have Wait or LRO
	// branches, so the method-call path is always reached.
	var listAccountSettingsMetadataLimit int

	cmd.Flags().IntVar(&listAccountSettingsMetadataReq.PageSize, "page-size", listAccountSettingsMetadataReq.PageSize, `The maximum number of settings to return.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listAccountSettingsMetadataLimit, "limit", 0, `Maximum number of results to return.`)

	// Hidden pagination flags (internal API parameters).
	cmd.Flags().StringVar(&listAccountSettingsMetadataReq.PageToken, "page-token", listAccountSettingsMetadataReq.PageToken, `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-account-settings-metadata"
	cmd.Short = `List valid setting keys and their metadata.`
	cmd.Long = `List valid setting keys and their metadata.

  List valid setting keys and metadata. These settings are available to be
  referenced via GET :method:settingsv2/getpublicaccountsetting and PATCH
  :method:settingsv2/patchpublicaccountsetting APIs`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(0)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustAccountClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		a := cmdctx.AccountClient(ctx)

		response := a.SettingsV2.ListAccountSettingsMetadata(ctx, listAccountSettingsMetadataReq)
		if listAccountSettingsMetadataLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listAccountSettingsMetadataLimit)
		}
		if listAccountSettingsMetadataLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listAccountSettingsMetadataLimit)
		}

		return cmdio.RenderIterator(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listAccountSettingsMetadataOverrides {
		fn(cmd, &listAccountSettingsMetadataReq)
	}

	return cmd
}

func newListAccountSettingsMetadataModular() *cobra.Command {
	cmd := &cobra.Command{}

	var listAccountSettingsMetadataReq settings.ListAccountSettingsMetadataRequest
	var listAccountSettingsMetadataLimit int
	flags.PtrVar(cmd.Flags(), &listAccountSettingsMetadataReq.PageSize, "page-size", `The maximum number of settings to return.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listAccountSettingsMetadataLimit, "limit", 0, `Maximum number of results to return.`)
	flags.PtrVar(cmd.Flags(), &listAccountSettingsMetadataReq.PageToken, "page-token", `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-account-settings-metadata"
	cmd.Short = `List valid setting keys and their metadata.`
	cmd.Long = `List valid setting keys and their metadata.

  List valid setting keys and metadata. These settings are available to be
  referenced via GET :method:settingsv2/getpublicaccountsetting and PATCH
  :method:settingsv2/patchpublicaccountsetting APIs`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(0)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustAccountClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		a := cmdctx.AccountClient(ctx)
		c, err := sdkgo.NewClient(ctx, a.Config, settings.NewClient)
		if err != nil {
			return err
		}

		if listAccountSettingsMetadataLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listAccountSettingsMetadataLimit)
		}
		if listAccountSettingsMetadataLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listAccountSettingsMetadataLimit)
		}
		items := c.ListAccountSettingsMetadataIter(sdkgo.WithPaginationUserAgent(ctx), listAccountSettingsMetadataReq)
		return cmdio.RenderSeq(cmdio.WithSortedKeys(ctx), items)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listAccountSettingsMetadataModularOverrides {
		fn(cmd, &listAccountSettingsMetadataReq)
	}

	return cmd
}

// start list-account-user-preferences-metadata command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listAccountUserPreferencesMetadataOverrides []func(
	*cobra.Command,
	*settingsv2.ListAccountUserPreferencesMetadataRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listAccountUserPreferencesMetadataModularOverrides []func(
	*cobra.Command,
	*settings.ListAccountUserPreferencesMetadataRequest,
)

func newListAccountUserPreferencesMetadata(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "account settings-v2", newListAccountUserPreferencesMetadataLegacy, newListAccountUserPreferencesMetadataModular)
}

func newListAccountUserPreferencesMetadataLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var listAccountUserPreferencesMetadataReq settingsv2.ListAccountUserPreferencesMetadataRequest
	// Registered for all paginated methods. Validated at call time in the
	// method-call template. Paginated list methods never have Wait or LRO
	// branches, so the method-call path is always reached.
	var listAccountUserPreferencesMetadataLimit int

	cmd.Flags().IntVar(&listAccountUserPreferencesMetadataReq.PageSize, "page-size", listAccountUserPreferencesMetadataReq.PageSize, `The maximum number of settings to return.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listAccountUserPreferencesMetadataLimit, "limit", 0, `Maximum number of results to return.`)

	// Hidden pagination flags (internal API parameters).
	cmd.Flags().StringVar(&listAccountUserPreferencesMetadataReq.PageToken, "page-token", listAccountUserPreferencesMetadataReq.PageToken, `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-account-user-preferences-metadata USER_ID"
	cmd.Short = `*Beta* List user preferences and their metadata.`
	cmd.Long = `This command is in Beta and may change without notice.

List user preferences and their metadata.

  List valid user preferences and their metadata for a specific user. User
  preferences are personal settings that allow individual customization without
  affecting other users. These settings are available to be referenced via GET
  :method:settingsv2/getpublicaccountuserpreference and PATCH
  :method:settingsv2/patchpublicaccountuserpreference APIs

  Arguments:
    USER_ID: User ID of the user whose settings metadata is being retrieved.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustAccountClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		a := cmdctx.AccountClient(ctx)

		listAccountUserPreferencesMetadataReq.UserId = args[0]

		response := a.SettingsV2.ListAccountUserPreferencesMetadata(ctx, listAccountUserPreferencesMetadataReq)
		if listAccountUserPreferencesMetadataLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listAccountUserPreferencesMetadataLimit)
		}
		if listAccountUserPreferencesMetadataLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listAccountUserPreferencesMetadataLimit)
		}

		return cmdio.RenderIterator(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listAccountUserPreferencesMetadataOverrides {
		fn(cmd, &listAccountUserPreferencesMetadataReq)
	}

	return cmd
}

func newListAccountUserPreferencesMetadataModular() *cobra.Command {
	cmd := &cobra.Command{}

	var listAccountUserPreferencesMetadataReq settings.ListAccountUserPreferencesMetadataRequest
	var listAccountUserPreferencesMetadataLimit int
	flags.PtrVar(cmd.Flags(), &listAccountUserPreferencesMetadataReq.PageSize, "page-size", `The maximum number of settings to return.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listAccountUserPreferencesMetadataLimit, "limit", 0, `Maximum number of results to return.`)
	flags.PtrVar(cmd.Flags(), &listAccountUserPreferencesMetadataReq.PageToken, "page-token", `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-account-user-preferences-metadata USER_ID"
	cmd.Short = `*Beta* List user preferences and their metadata.`
	cmd.Long = `This command is in Beta and may change without notice.

List user preferences and their metadata.

  List valid user preferences and their metadata for a specific user. User
  preferences are personal settings that allow individual customization without
  affecting other users. These settings are available to be referenced via GET
  :method:settingsv2/getpublicaccountuserpreference and PATCH
  :method:settingsv2/patchpublicaccountuserpreference APIs

  Arguments:
    USER_ID: User ID of the user whose settings metadata is being retrieved.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustAccountClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		a := cmdctx.AccountClient(ctx)
		c, err := sdkgo.NewClient(ctx, a.Config, settings.NewClient)
		if err != nil {
			return err
		}
		listAccountUserPreferencesMetadataReq.UserId = &args[0]

		if listAccountUserPreferencesMetadataLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listAccountUserPreferencesMetadataLimit)
		}
		if listAccountUserPreferencesMetadataLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listAccountUserPreferencesMetadataLimit)
		}
		items := c.ListAccountUserPreferencesMetadataIter(sdkgo.WithPaginationUserAgent(ctx), listAccountUserPreferencesMetadataReq)
		return cmdio.RenderSeq(cmdio.WithSortedKeys(ctx), items)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listAccountUserPreferencesMetadataModularOverrides {
		fn(cmd, &listAccountUserPreferencesMetadataReq)
	}

	return cmd
}

// start patch-public-account-setting command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var patchPublicAccountSettingOverrides []func(
	*cobra.Command,
	*settingsv2.PatchPublicAccountSettingRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var patchPublicAccountSettingModularOverrides []func(
	*cobra.Command,
	*settings.PatchPublicAccountSettingRequest,
)

func newPatchPublicAccountSetting(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "account settings-v2", newPatchPublicAccountSettingLegacy, newPatchPublicAccountSettingModular)
}

func newPatchPublicAccountSettingLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var patchPublicAccountSettingReq settingsv2.PatchPublicAccountSettingRequest
	patchPublicAccountSettingReq.Setting = settingsv2.Setting{}
	var patchPublicAccountSettingJson flags.JsonFlag

	cmd.Flags().Var(&patchPublicAccountSettingJson, "json", `either inline JSON string or @path/to/file.json with request body`)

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
	cmd.Flags().StringVar(&patchPublicAccountSettingReq.Setting.Name, "name", patchPublicAccountSettingReq.Setting.Name, `Name of the setting.`)
	// TODO: complex arg: operational_email_custom_recipient
	// TODO: complex arg: personal_compute
	// TODO: complex arg: repo_allowlist_permission
	// TODO: complex arg: restrict_workspace_admins
	// TODO: complex arg: string_val
	// TODO: complex arg: workspace_dashboard_theme
	// TODO: complex arg: workspace_label

	cmd.Use = "patch-public-account-setting NAME"
	cmd.Short = `Update an account setting.`
	cmd.Long = `Update an account setting.

  Patch a setting value at account level. See
  :method:settingsv2/listaccountsettingsmetadata for list of setting available
  via public APIs at account level. To determine the correct field to include in
  a patch request, refer to the type field of the setting returned in the
  :method:settingsv2/listaccountsettingsmetadata response.

  Note: Page refresh is required for changes to take effect in UI.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustAccountClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		a := cmdctx.AccountClient(ctx)

		if cmd.Flags().Changed("json") {
			diags := patchPublicAccountSettingJson.Unmarshal(&patchPublicAccountSettingReq.Setting)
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
		patchPublicAccountSettingReq.Name = args[0]

		response, err := a.SettingsV2.PatchPublicAccountSetting(ctx, patchPublicAccountSettingReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range patchPublicAccountSettingOverrides {
		fn(cmd, &patchPublicAccountSettingReq)
	}

	return cmd
}

func newPatchPublicAccountSettingModular() *cobra.Command {
	cmd := &cobra.Command{}

	var patchPublicAccountSettingReq settings.PatchPublicAccountSettingRequest
	patchPublicAccountSettingReq.Setting = &settings.Setting{}
	var patchPublicAccountSettingJson flags.JsonFlag

	cmd.Flags().Var(&patchPublicAccountSettingJson, "json", `either inline JSON string or @path/to/file.json with request body`)
	flags.PtrVar(cmd.Flags(), &patchPublicAccountSettingReq.Setting.Name, "name", `Name of the setting.`)

	cmd.Use = "patch-public-account-setting NAME"
	cmd.Short = `Update an account setting.`
	cmd.Long = `Update an account setting.

  Patch a setting value at account level. See
  :method:settingsv2/listaccountsettingsmetadata for list of setting available
  via public APIs at account level. To determine the correct field to include in
  a patch request, refer to the type field of the setting returned in the
  :method:settingsv2/listaccountsettingsmetadata response.

  Note: Page refresh is required for changes to take effect in UI.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustAccountClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		a := cmdctx.AccountClient(ctx)
		c, err := sdkgo.NewClient(ctx, a.Config, settings.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&patchPublicAccountSettingJson, patchPublicAccountSettingReq.Setting, &climodMapping, "settings/v2.Setting")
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
		patchPublicAccountSettingReq.Name = &args[0]

		response, err := c.PatchPublicAccountSetting(ctx, patchPublicAccountSettingReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range patchPublicAccountSettingModularOverrides {
		fn(cmd, &patchPublicAccountSettingReq)
	}

	return cmd
}

// start patch-public-account-user-preference command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var patchPublicAccountUserPreferenceOverrides []func(
	*cobra.Command,
	*settingsv2.PatchPublicAccountUserPreferenceRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var patchPublicAccountUserPreferenceModularOverrides []func(
	*cobra.Command,
	*settings.PatchPublicAccountUserPreferenceRequest,
)

func newPatchPublicAccountUserPreference(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "account settings-v2", newPatchPublicAccountUserPreferenceLegacy, newPatchPublicAccountUserPreferenceModular)
}

func newPatchPublicAccountUserPreferenceLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var patchPublicAccountUserPreferenceReq settingsv2.PatchPublicAccountUserPreferenceRequest
	patchPublicAccountUserPreferenceReq.Setting = settingsv2.UserPreference{}
	var patchPublicAccountUserPreferenceJson flags.JsonFlag

	cmd.Flags().Var(&patchPublicAccountUserPreferenceJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	// TODO: complex arg: boolean_val
	// TODO: complex arg: effective_boolean_val
	// TODO: complex arg: effective_string_val
	cmd.Flags().StringVar(&patchPublicAccountUserPreferenceReq.Setting.Name, "name", patchPublicAccountUserPreferenceReq.Setting.Name, `Identifies the user preference.`)
	// TODO: complex arg: string_val
	cmd.Flags().StringVar(&patchPublicAccountUserPreferenceReq.Setting.UserId, "user-id", patchPublicAccountUserPreferenceReq.Setting.UserId, `Identifies the user that the preference belongs to.`)

	cmd.Use = "patch-public-account-user-preference USER_ID NAME"
	cmd.Short = `*Beta* Update a user preference.`
	cmd.Long = `This command is in Beta and may change without notice.

Update a user preference.

  Update a user preference for a specific user. User preferences are personal
  settings that allow individual customization without affecting other users.
  See :method:settingsv2/listaccountuserpreferencesmetadata for list of user
  preferences available via public APIs.

  Note: Page refresh is required for changes to take effect in UI.

  Arguments:
    USER_ID: User ID of the user whose setting is being updated.
    NAME: Identifies the user preference to update. The request body's name and
      user_id are ignored; the path parameters select the preference.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(2)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustAccountClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		a := cmdctx.AccountClient(ctx)

		if cmd.Flags().Changed("json") {
			diags := patchPublicAccountUserPreferenceJson.Unmarshal(&patchPublicAccountUserPreferenceReq.Setting)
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
		patchPublicAccountUserPreferenceReq.UserId = args[0]
		patchPublicAccountUserPreferenceReq.Name = args[1]

		response, err := a.SettingsV2.PatchPublicAccountUserPreference(ctx, patchPublicAccountUserPreferenceReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range patchPublicAccountUserPreferenceOverrides {
		fn(cmd, &patchPublicAccountUserPreferenceReq)
	}

	return cmd
}

func newPatchPublicAccountUserPreferenceModular() *cobra.Command {
	cmd := &cobra.Command{}

	var patchPublicAccountUserPreferenceReq settings.PatchPublicAccountUserPreferenceRequest
	patchPublicAccountUserPreferenceReq.Setting = &settings.UserPreference{}
	var patchPublicAccountUserPreferenceJson flags.JsonFlag

	cmd.Flags().Var(&patchPublicAccountUserPreferenceJson, "json", `either inline JSON string or @path/to/file.json with request body`)
	flags.PtrVar(cmd.Flags(), &patchPublicAccountUserPreferenceReq.Setting.Name, "name", `Identifies the user preference.`)
	flags.PtrVar(cmd.Flags(), &patchPublicAccountUserPreferenceReq.Setting.UserId, "user-id", `Identifies the user that the preference belongs to.`)

	cmd.Use = "patch-public-account-user-preference USER_ID NAME"
	cmd.Short = `*Beta* Update a user preference.`
	cmd.Long = `This command is in Beta and may change without notice.

Update a user preference.

  Update a user preference for a specific user. User preferences are personal
  settings that allow individual customization without affecting other users.
  See :method:settingsv2/listaccountuserpreferencesmetadata for list of user
  preferences available via public APIs.

  Note: Page refresh is required for changes to take effect in UI.

  Arguments:
    USER_ID: User ID of the user whose setting is being updated.
    NAME: Identifies the user preference to update. The request body's name and
      user_id are ignored; the path parameters select the preference.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(2)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustAccountClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		a := cmdctx.AccountClient(ctx)
		c, err := sdkgo.NewClient(ctx, a.Config, settings.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&patchPublicAccountUserPreferenceJson, patchPublicAccountUserPreferenceReq.Setting, &climodMapping, "settings/v2.UserPreference")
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
		patchPublicAccountUserPreferenceReq.UserId = &args[0]
		patchPublicAccountUserPreferenceReq.Name = &args[1]

		response, err := c.PatchPublicAccountUserPreference(ctx, patchPublicAccountUserPreferenceReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range patchPublicAccountUserPreferenceModularOverrides {
		fn(cmd, &patchPublicAccountUserPreferenceReq)
	}

	return cmd
}

// end service AccountSettingsV2
