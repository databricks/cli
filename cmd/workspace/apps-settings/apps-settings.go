// Code generated from OpenAPI specs by Databricks SDK Generator. DO NOT EDIT.

package apps_settings

import (
	"context"
	"errors"
	"fmt"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/cli/libs/sdkgo"
	"github.com/databricks/databricks-sdk-go/service/apps"
	appsv1 "github.com/databricks/sdk-go/apps/v1"
	"github.com/spf13/cobra"
)

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var cmdOverrides []func(*cobra.Command)

// Spec declares the command for this service.
var Spec = root.CommandSpec{
	Use:     "apps-settings",
	Short:   `Apps Settings manage the settings for the Apps service on a customer's Databricks instance.`,
	GroupID: "apps",

	// This service is being previewed; hide from help output.
	Hidden: true,
	Build:  buildCommand,
}

func buildCommand(ctx context.Context, cmd *cobra.Command) {
	cmd.Long = `Apps Settings manage the settings for the Apps service on a customer's
  Databricks instance.`
	cmd.RunE = root.ReportUnknownSubcommand

	cmd.Annotations = map[string]string{
		"launch_stage":         "PRIVATE_PREVIEW",
		"launch_stage_display": "Private Preview",
	}

	// Add methods
	cmd.AddCommand(newCreateCustomTemplate(ctx))
	cmd.AddCommand(newDeleteCustomTemplate(ctx))
	cmd.AddCommand(newGetCustomTemplate(ctx))
	cmd.AddCommand(newListCustomTemplates(ctx))
	cmd.AddCommand(newUpdateCustomTemplate(ctx))

	// Apply optional overrides to this command.
	for _, fn := range cmdOverrides {
		fn(cmd)
	}
}

// start create-custom-template command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createCustomTemplateOverrides []func(
	*cobra.Command,
	*apps.CreateCustomTemplateRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createCustomTemplateModularOverrides []func(
	*cobra.Command,
	*appsv1.CreateCustomTemplateRequest,
)

func newCreateCustomTemplate(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "apps-settings", newCreateCustomTemplateLegacy, newCreateCustomTemplateModular)
}

func newCreateCustomTemplateLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var createCustomTemplateReq apps.CreateCustomTemplateRequest
	createCustomTemplateReq.Template = apps.CustomTemplate{}
	var createCustomTemplateJson flags.JsonFlag

	cmd.Flags().Var(&createCustomTemplateJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().StringVar(&createCustomTemplateReq.Template.Description, "description", createCustomTemplateReq.Template.Description, `The description of the template.`)

	cmd.Use = "create-custom-template NAME GIT_REPO PATH MANIFEST GIT_PROVIDER"
	cmd.Short = `Create a template.`
	cmd.Long = `Create a template.

  Creates a custom template.

  Arguments:
    NAME: The name of the template. It must contain only alphanumeric characters,
      hyphens, underscores, and whitespaces. It must be unique within the
      workspace.
    GIT_REPO: The Git repository URL that the template resides in.
    PATH: The path to the template within the Git repository.
    MANIFEST: The manifest of the template. It defines fields and default values when
      installing the template.
    GIT_PROVIDER: The Git provider of the template.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PRIVATE_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Private Preview"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(0)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, no positional arguments are allowed. Provide 'name', 'git_repo', 'path', 'manifest', 'git_provider' in your JSON input")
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
			diags := createCustomTemplateJson.Unmarshal(&createCustomTemplateReq.Template)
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
			createCustomTemplateReq.Template.Name = args[0]
		}
		if !cmd.Flags().Changed("json") {
			createCustomTemplateReq.Template.GitRepo = args[1]
		}
		if !cmd.Flags().Changed("json") {
			createCustomTemplateReq.Template.Path = args[2]
		}
		if !cmd.Flags().Changed("json") {
			_, err = fmt.Sscan(args[3], &createCustomTemplateReq.Template.Manifest)
			if err != nil {
				return fmt.Errorf("invalid MANIFEST: %s", args[3])
			}

		}
		if !cmd.Flags().Changed("json") {
			createCustomTemplateReq.Template.GitProvider = args[4]
		}

		response, err := w.AppsSettings.CreateCustomTemplate(ctx, createCustomTemplateReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createCustomTemplateOverrides {
		fn(cmd, &createCustomTemplateReq)
	}

	return cmd
}

func newCreateCustomTemplateModular() *cobra.Command {
	cmd := &cobra.Command{}

	var createCustomTemplateReq appsv1.CreateCustomTemplateRequest
	createCustomTemplateReq.Template = &appsv1.CustomTemplate{}
	var createCustomTemplateJson flags.JsonFlag

	cmd.Flags().Var(&createCustomTemplateJson, "json", `either inline JSON string or @path/to/file.json with request body`)
	flags.PtrVar(cmd.Flags(), &createCustomTemplateReq.Template.Description, "description", `The description of the template.`)

	cmd.Use = "create-custom-template NAME GIT_REPO PATH MANIFEST GIT_PROVIDER"
	cmd.Short = `Create a template.`
	cmd.Long = `Create a template.

  Creates a custom template.

  Arguments:
    NAME: The name of the template. It must contain only alphanumeric characters,
      hyphens, underscores, and whitespaces. It must be unique within the
      workspace.
    GIT_REPO: The Git repository URL that the template resides in.
    PATH: The path to the template within the Git repository.
    MANIFEST: The manifest of the template. It defines fields and default values when
      installing the template.
    GIT_PROVIDER: The Git provider of the template.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PRIVATE_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Private Preview"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(0)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, no positional arguments are allowed. Provide 'name', 'git_repo', 'path', 'manifest', 'git_provider' in your JSON input")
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
		c, err := sdkgo.NewClient(ctx, w.Config, appsv1.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&createCustomTemplateJson, createCustomTemplateReq.Template, &climodMapping, "apps/v1.CustomTemplate")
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
			createCustomTemplateReq.Template.Name = &args[0]
		}
		if !cmd.Flags().Changed("json") {
			createCustomTemplateReq.Template.GitRepo = &args[1]
		}
		if !cmd.Flags().Changed("json") {
			createCustomTemplateReq.Template.Path = &args[2]
		}
		if !cmd.Flags().Changed("json") {
			// The legacy command's fmt.Sscan fails on a message or a list.
			return fmt.Errorf("invalid MANIFEST: %s", args[3])
		}
		if !cmd.Flags().Changed("json") {
			createCustomTemplateReq.Template.GitProvider = &args[4]
		}

		// The classic SDK sends a required field that nothing sets as its zero value.
		if createCustomTemplateReq.Template.GitProvider == nil {
			createCustomTemplateReq.Template.GitProvider = new(string)
		}
		if createCustomTemplateReq.Template.GitRepo == nil {
			createCustomTemplateReq.Template.GitRepo = new(string)
		}
		// A required message gets an empty one, whose own fields stay unset.
		if createCustomTemplateReq.Template.Manifest == nil {
			createCustomTemplateReq.Template.Manifest = new(appsv1.AppManifest)
		}
		if createCustomTemplateReq.Template.Name == nil {
			createCustomTemplateReq.Template.Name = new(string)
		}
		if createCustomTemplateReq.Template.Path == nil {
			createCustomTemplateReq.Template.Path = new(string)
		}

		response, err := c.CreateCustomTemplate(ctx, createCustomTemplateReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createCustomTemplateModularOverrides {
		fn(cmd, &createCustomTemplateReq)
	}

	return cmd
}

// start delete-custom-template command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteCustomTemplateOverrides []func(
	*cobra.Command,
	*apps.DeleteCustomTemplateRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteCustomTemplateModularOverrides []func(
	*cobra.Command,
	*appsv1.DeleteCustomTemplateRequest,
)

func newDeleteCustomTemplate(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "apps-settings", newDeleteCustomTemplateLegacy, newDeleteCustomTemplateModular)
}

func newDeleteCustomTemplateLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteCustomTemplateReq apps.DeleteCustomTemplateRequest

	cmd.Use = "delete-custom-template NAME"
	cmd.Short = `Delete a template.`
	cmd.Long = `Delete a template.

  Deletes the custom template with the specified name.

  Arguments:
    NAME: The name of the custom template.`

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

		deleteCustomTemplateReq.Name = args[0]

		response, err := w.AppsSettings.DeleteCustomTemplate(ctx, deleteCustomTemplateReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteCustomTemplateOverrides {
		fn(cmd, &deleteCustomTemplateReq)
	}

	return cmd
}

func newDeleteCustomTemplateModular() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteCustomTemplateReq appsv1.DeleteCustomTemplateRequest

	cmd.Use = "delete-custom-template NAME"
	cmd.Short = `Delete a template.`
	cmd.Long = `Delete a template.

  Deletes the custom template with the specified name.

  Arguments:
    NAME: The name of the custom template.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, appsv1.NewClient)
		if err != nil {
			return err
		}
		deleteCustomTemplateReq.Name = &args[0]

		response, err := c.DeleteCustomTemplate(ctx, deleteCustomTemplateReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteCustomTemplateModularOverrides {
		fn(cmd, &deleteCustomTemplateReq)
	}

	return cmd
}

// start get-custom-template command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getCustomTemplateOverrides []func(
	*cobra.Command,
	*apps.GetCustomTemplateRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getCustomTemplateModularOverrides []func(
	*cobra.Command,
	*appsv1.GetCustomTemplateRequest,
)

func newGetCustomTemplate(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "apps-settings", newGetCustomTemplateLegacy, newGetCustomTemplateModular)
}

func newGetCustomTemplateLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var getCustomTemplateReq apps.GetCustomTemplateRequest

	cmd.Use = "get-custom-template NAME"
	cmd.Short = `Get a template.`
	cmd.Long = `Get a template.

  Gets the custom template with the specified name.

  Arguments:
    NAME: The name of the custom template.`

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

		getCustomTemplateReq.Name = args[0]

		response, err := w.AppsSettings.GetCustomTemplate(ctx, getCustomTemplateReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getCustomTemplateOverrides {
		fn(cmd, &getCustomTemplateReq)
	}

	return cmd
}

func newGetCustomTemplateModular() *cobra.Command {
	cmd := &cobra.Command{}

	var getCustomTemplateReq appsv1.GetCustomTemplateRequest

	cmd.Use = "get-custom-template NAME"
	cmd.Short = `Get a template.`
	cmd.Long = `Get a template.

  Gets the custom template with the specified name.

  Arguments:
    NAME: The name of the custom template.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, appsv1.NewClient)
		if err != nil {
			return err
		}
		getCustomTemplateReq.Name = &args[0]

		response, err := c.GetCustomTemplate(ctx, getCustomTemplateReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getCustomTemplateModularOverrides {
		fn(cmd, &getCustomTemplateReq)
	}

	return cmd
}

// start list-custom-templates command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listCustomTemplatesOverrides []func(
	*cobra.Command,
	*apps.ListCustomTemplatesRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listCustomTemplatesModularOverrides []func(
	*cobra.Command,
	*appsv1.ListCustomTemplatesRequest,
)

func newListCustomTemplates(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "apps-settings", newListCustomTemplatesLegacy, newListCustomTemplatesModular)
}

func newListCustomTemplatesLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var listCustomTemplatesReq apps.ListCustomTemplatesRequest
	// Registered for all paginated methods. Validated at call time in the
	// method-call template. Paginated list methods never have Wait or LRO
	// branches, so the method-call path is always reached.
	var listCustomTemplatesLimit int

	cmd.Flags().IntVar(&listCustomTemplatesReq.PageSize, "page-size", listCustomTemplatesReq.PageSize, `Upper bound for items returned.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listCustomTemplatesLimit, "limit", 0, `Maximum number of results to return.`)

	// Hidden pagination flags (internal API parameters).
	cmd.Flags().StringVar(&listCustomTemplatesReq.PageToken, "page-token", listCustomTemplatesReq.PageToken, `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-custom-templates"
	cmd.Short = `List templates.`
	cmd.Long = `List templates.

  Lists all custom templates in the workspace.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PRIVATE_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Private Preview"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(0)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		response := w.AppsSettings.ListCustomTemplates(ctx, listCustomTemplatesReq)
		if listCustomTemplatesLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listCustomTemplatesLimit)
		}
		if listCustomTemplatesLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listCustomTemplatesLimit)
		}

		return cmdio.RenderIterator(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listCustomTemplatesOverrides {
		fn(cmd, &listCustomTemplatesReq)
	}

	return cmd
}

func newListCustomTemplatesModular() *cobra.Command {
	cmd := &cobra.Command{}

	var listCustomTemplatesReq appsv1.ListCustomTemplatesRequest
	var listCustomTemplatesLimit int
	flags.PtrVar(cmd.Flags(), &listCustomTemplatesReq.PageSize, "page-size", `Upper bound for items returned.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listCustomTemplatesLimit, "limit", 0, `Maximum number of results to return.`)
	flags.PtrVar(cmd.Flags(), &listCustomTemplatesReq.PageToken, "page-token", `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-custom-templates"
	cmd.Short = `List templates.`
	cmd.Long = `List templates.

  Lists all custom templates in the workspace.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PRIVATE_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Private Preview"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(0)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, appsv1.NewClient)
		if err != nil {
			return err
		}

		if listCustomTemplatesLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listCustomTemplatesLimit)
		}
		if listCustomTemplatesLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listCustomTemplatesLimit)
		}
		items := c.ListCustomTemplatesIter(sdkgo.WithPaginationUserAgent(ctx), listCustomTemplatesReq)
		return cmdio.RenderSeq(cmdio.WithSortedKeys(ctx), items)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listCustomTemplatesModularOverrides {
		fn(cmd, &listCustomTemplatesReq)
	}

	return cmd
}

// start update-custom-template command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateCustomTemplateOverrides []func(
	*cobra.Command,
	*apps.UpdateCustomTemplateRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateCustomTemplateModularOverrides []func(
	*cobra.Command,
	*appsv1.UpdateCustomTemplateRequest,
)

func newUpdateCustomTemplate(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "apps-settings", newUpdateCustomTemplateLegacy, newUpdateCustomTemplateModular)
}

func newUpdateCustomTemplateLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var updateCustomTemplateReq apps.UpdateCustomTemplateRequest
	updateCustomTemplateReq.Template = apps.CustomTemplate{}
	var updateCustomTemplateJson flags.JsonFlag

	cmd.Flags().Var(&updateCustomTemplateJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().StringVar(&updateCustomTemplateReq.Template.Description, "description", updateCustomTemplateReq.Template.Description, `The description of the template.`)

	cmd.Use = "update-custom-template NAME GIT_REPO PATH MANIFEST GIT_PROVIDER"
	cmd.Short = `Update a template.`
	cmd.Long = `Update a template.

  Updates the custom template with the specified name. Note that the template
  name cannot be updated.

  Arguments:
    NAME: The name of the template. It must contain only alphanumeric characters,
      hyphens, underscores, and whitespaces. It must be unique within the
      workspace.
    GIT_REPO: The Git repository URL that the template resides in.
    PATH: The path to the template within the Git repository.
    MANIFEST: The manifest of the template. It defines fields and default values when
      installing the template.
    GIT_PROVIDER: The Git provider of the template.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PRIVATE_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Private Preview"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(1)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, provide only NAME as positional arguments. Provide 'name', 'git_repo', 'path', 'manifest', 'git_provider' in your JSON input")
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
			diags := updateCustomTemplateJson.Unmarshal(&updateCustomTemplateReq.Template)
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
		updateCustomTemplateReq.Name = args[0]
		if !cmd.Flags().Changed("json") {
			updateCustomTemplateReq.Template.GitRepo = args[1]
		}
		if !cmd.Flags().Changed("json") {
			updateCustomTemplateReq.Template.Path = args[2]
		}
		if !cmd.Flags().Changed("json") {
			_, err = fmt.Sscan(args[3], &updateCustomTemplateReq.Template.Manifest)
			if err != nil {
				return fmt.Errorf("invalid MANIFEST: %s", args[3])
			}

		}
		if !cmd.Flags().Changed("json") {
			updateCustomTemplateReq.Template.GitProvider = args[4]
		}

		response, err := w.AppsSettings.UpdateCustomTemplate(ctx, updateCustomTemplateReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range updateCustomTemplateOverrides {
		fn(cmd, &updateCustomTemplateReq)
	}

	return cmd
}

func newUpdateCustomTemplateModular() *cobra.Command {
	cmd := &cobra.Command{}

	var updateCustomTemplateReq appsv1.UpdateCustomTemplateRequest
	updateCustomTemplateReq.Template = &appsv1.CustomTemplate{}
	var updateCustomTemplateJson flags.JsonFlag

	cmd.Flags().Var(&updateCustomTemplateJson, "json", `either inline JSON string or @path/to/file.json with request body`)
	flags.PtrVar(cmd.Flags(), &updateCustomTemplateReq.Template.Description, "description", `The description of the template.`)

	cmd.Use = "update-custom-template NAME GIT_REPO PATH MANIFEST GIT_PROVIDER"
	cmd.Short = `Update a template.`
	cmd.Long = `Update a template.

  Updates the custom template with the specified name. Note that the template
  name cannot be updated.

  Arguments:
    NAME: The name of the template. It must contain only alphanumeric characters,
      hyphens, underscores, and whitespaces. It must be unique within the
      workspace.
    GIT_REPO: The Git repository URL that the template resides in.
    PATH: The path to the template within the Git repository.
    MANIFEST: The manifest of the template. It defines fields and default values when
      installing the template.
    GIT_PROVIDER: The Git provider of the template.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PRIVATE_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Private Preview"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(1)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, provide only NAME as positional arguments. Provide 'name', 'git_repo', 'path', 'manifest', 'git_provider' in your JSON input")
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
		c, err := sdkgo.NewClient(ctx, w.Config, appsv1.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&updateCustomTemplateJson, updateCustomTemplateReq.Template, &climodMapping, "apps/v1.CustomTemplate")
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
		updateCustomTemplateReq.Template.Name = &args[0]
		if !cmd.Flags().Changed("json") {
			updateCustomTemplateReq.Template.GitRepo = &args[1]
		}
		if !cmd.Flags().Changed("json") {
			updateCustomTemplateReq.Template.Path = &args[2]
		}
		if !cmd.Flags().Changed("json") {
			// The legacy command's fmt.Sscan fails on a message or a list.
			return fmt.Errorf("invalid MANIFEST: %s", args[3])
		}
		if !cmd.Flags().Changed("json") {
			updateCustomTemplateReq.Template.GitProvider = &args[4]
		}

		// The classic SDK sends a required field that nothing sets as its zero value.
		if updateCustomTemplateReq.Template.GitProvider == nil {
			updateCustomTemplateReq.Template.GitProvider = new(string)
		}
		if updateCustomTemplateReq.Template.GitRepo == nil {
			updateCustomTemplateReq.Template.GitRepo = new(string)
		}
		// A required message gets an empty one, whose own fields stay unset.
		if updateCustomTemplateReq.Template.Manifest == nil {
			updateCustomTemplateReq.Template.Manifest = new(appsv1.AppManifest)
		}
		if updateCustomTemplateReq.Template.Name == nil {
			updateCustomTemplateReq.Template.Name = new(string)
		}
		if updateCustomTemplateReq.Template.Path == nil {
			updateCustomTemplateReq.Template.Path = new(string)
		}

		response, err := c.UpdateCustomTemplate(ctx, updateCustomTemplateReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range updateCustomTemplateModularOverrides {
		fn(cmd, &updateCustomTemplateReq)
	}

	return cmd
}

// end service AppsSettings
