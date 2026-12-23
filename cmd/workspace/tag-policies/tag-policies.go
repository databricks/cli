// Code generated from OpenAPI specs by Databricks SDK Generator. DO NOT EDIT.

package tag_policies

import (
	"context"
	"errors"
	"fmt"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/cli/libs/sdkgo"
	"github.com/databricks/databricks-sdk-go/service/tags"
	tagpolicies "github.com/databricks/sdk-go/tagpolicies/v1"
	"github.com/spf13/cobra"
)

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var cmdOverrides []func(*cobra.Command)

// Spec declares the command for this service.
var Spec = root.CommandSpec{
	Use:     "tag-policies",
	Short:   `The Tag Policy API allows you to manage policies for governed tags in Databricks.`,
	GroupID: "tags",
	Build:   buildCommand,
}

func buildCommand(ctx context.Context, cmd *cobra.Command) {
	cmd.Long = `The Tag Policy API allows you to manage policies for governed tags in
  Databricks. For Terraform usage, see the [Tag Policy Terraform documentation].
  Permissions for tag policies can be managed using the [Account Access Control
  Proxy API].

  [Account Access Control Proxy API]: https://docs.databricks.com/api/workspace/accountaccesscontrolproxy
  [Tag Policy Terraform documentation]: https://registry.terraform.io/providers/databricks/databricks/latest/docs/resources/tag_policy`
	cmd.RunE = root.ReportUnknownSubcommand

	cmd.Annotations = map[string]string{
		"launch_stage":         "GA",
		"launch_stage_display": "GA",
	}

	// Add methods
	cmd.AddCommand(newCreateTagPolicy(ctx))
	cmd.AddCommand(newDeleteTagPolicy(ctx))
	cmd.AddCommand(newGetTagPolicy(ctx))
	cmd.AddCommand(newListTagPolicies(ctx))
	cmd.AddCommand(newUpdateTagPolicy())

	// Apply optional overrides to this command.
	for _, fn := range cmdOverrides {
		fn(cmd)
	}
}

// start create-tag-policy command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createTagPolicyOverrides []func(
	*cobra.Command,
	*tags.CreateTagPolicyRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createTagPolicyModularOverrides []func(
	*cobra.Command,
	*tagpolicies.CreateTagPolicyRequest,
)

func newCreateTagPolicy(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "tag-policies", newCreateTagPolicyLegacy, newCreateTagPolicyModular)
}

func newCreateTagPolicyLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var createTagPolicyReq tags.CreateTagPolicyRequest
	createTagPolicyReq.TagPolicy = tags.TagPolicy{}
	var createTagPolicyJson flags.JsonFlag

	cmd.Flags().Var(&createTagPolicyJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().StringVar(&createTagPolicyReq.TagPolicy.Description, "description", createTagPolicyReq.TagPolicy.Description, `A description of the governed tag, such as its purpose or the meaning of its values.`)
	// TODO: array: values

	cmd.Use = "create-tag-policy TAG_KEY"
	cmd.Short = `Create a new tag policy.`
	cmd.Long = `Create a new tag policy.

  Creates a new tag policy, making the associated tag key governed. For
  Terraform usage, see the [Tag Policy Terraform documentation]. To manage
  permissions for tag policies, use the [Account Access Control Proxy API].

  [Account Access Control Proxy API]: https://docs.databricks.com/api/workspace/accountaccesscontrolproxy
  [Tag Policy Terraform documentation]: https://registry.terraform.io/providers/databricks/databricks/latest/docs/resources/tag_policy

  Arguments:
    TAG_KEY: The tag key that this policy governs. Tag keys are case-sensitive.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(0)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, no positional arguments are allowed. Provide 'tag_key' in your JSON input")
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
			diags := createTagPolicyJson.Unmarshal(&createTagPolicyReq.TagPolicy)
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
			createTagPolicyReq.TagPolicy.TagKey = args[0]
		}

		response, err := w.TagPolicies.CreateTagPolicy(ctx, createTagPolicyReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createTagPolicyOverrides {
		fn(cmd, &createTagPolicyReq)
	}

	return cmd
}

func newCreateTagPolicyModular() *cobra.Command {
	cmd := &cobra.Command{}

	var createTagPolicyReq tagpolicies.CreateTagPolicyRequest
	createTagPolicyReq.TagPolicy = &tagpolicies.TagPolicy{}
	var createTagPolicyJson flags.JsonFlag

	cmd.Flags().Var(&createTagPolicyJson, "json", `either inline JSON string or @path/to/file.json with request body`)
	flags.PtrVar(cmd.Flags(), &createTagPolicyReq.TagPolicy.Description, "description", `A description of the governed tag, such as its purpose or the meaning of its values.`)

	cmd.Use = "create-tag-policy TAG_KEY"
	cmd.Short = `Create a new tag policy.`
	cmd.Long = `Create a new tag policy.

  Creates a new tag policy, making the associated tag key governed. For
  Terraform usage, see the [Tag Policy Terraform documentation]. To manage
  permissions for tag policies, use the [Account Access Control Proxy API].

  [Account Access Control Proxy API]: https://docs.databricks.com/api/workspace/accountaccesscontrolproxy
  [Tag Policy Terraform documentation]: https://registry.terraform.io/providers/databricks/databricks/latest/docs/resources/tag_policy

  Arguments:
    TAG_KEY: The tag key that this policy governs. Tag keys are case-sensitive.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(0)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, no positional arguments are allowed. Provide 'tag_key' in your JSON input")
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
		c, err := sdkgo.NewClient(ctx, w.Config, tagpolicies.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&createTagPolicyJson, createTagPolicyReq.TagPolicy, &climodMapping, "tagpolicies/v1.TagPolicy")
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
			createTagPolicyReq.TagPolicy.TagKey = &args[0]
		}

		// The classic SDK sends a required field that nothing sets as its zero value.
		if createTagPolicyReq.TagPolicy.TagKey == nil {
			createTagPolicyReq.TagPolicy.TagKey = new(string)
		}

		response, err := c.CreateTagPolicy(ctx, createTagPolicyReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createTagPolicyModularOverrides {
		fn(cmd, &createTagPolicyReq)
	}

	return cmd
}

// start delete-tag-policy command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteTagPolicyOverrides []func(
	*cobra.Command,
	*tags.DeleteTagPolicyRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteTagPolicyModularOverrides []func(
	*cobra.Command,
	*tagpolicies.DeleteTagPolicyRequest,
)

func newDeleteTagPolicy(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "tag-policies", newDeleteTagPolicyLegacy, newDeleteTagPolicyModular)
}

func newDeleteTagPolicyLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteTagPolicyReq tags.DeleteTagPolicyRequest

	cmd.Use = "delete-tag-policy TAG_KEY"
	cmd.Short = `Delete a tag policy.`
	cmd.Long = `Delete a tag policy.

  Deletes a tag policy by its associated governed tag's key, leaving that tag
  key ungoverned. For Terraform usage, see the [Tag Policy Terraform
  documentation].

  [Tag Policy Terraform documentation]: https://registry.terraform.io/providers/databricks/databricks/latest/docs/resources/tag_policy

  Arguments:
    TAG_KEY: The key of the governed tag whose policy to delete.`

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

		deleteTagPolicyReq.TagKey = args[0]

		err = w.TagPolicies.DeleteTagPolicy(ctx, deleteTagPolicyReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteTagPolicyOverrides {
		fn(cmd, &deleteTagPolicyReq)
	}

	return cmd
}

func newDeleteTagPolicyModular() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteTagPolicyReq tagpolicies.DeleteTagPolicyRequest

	cmd.Use = "delete-tag-policy TAG_KEY"
	cmd.Short = `Delete a tag policy.`
	cmd.Long = `Delete a tag policy.

  Deletes a tag policy by its associated governed tag's key, leaving that tag
  key ungoverned. For Terraform usage, see the [Tag Policy Terraform
  documentation].

  [Tag Policy Terraform documentation]: https://registry.terraform.io/providers/databricks/databricks/latest/docs/resources/tag_policy

  Arguments:
    TAG_KEY: The key of the governed tag whose policy to delete.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, tagpolicies.NewClient)
		if err != nil {
			return err
		}
		deleteTagPolicyReq.TagKey = &args[0]

		err = c.DeleteTagPolicy(ctx, deleteTagPolicyReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteTagPolicyModularOverrides {
		fn(cmd, &deleteTagPolicyReq)
	}

	return cmd
}

// start get-tag-policy command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getTagPolicyOverrides []func(
	*cobra.Command,
	*tags.GetTagPolicyRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getTagPolicyModularOverrides []func(
	*cobra.Command,
	*tagpolicies.GetTagPolicyRequest,
)

func newGetTagPolicy(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "tag-policies", newGetTagPolicyLegacy, newGetTagPolicyModular)
}

func newGetTagPolicyLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var getTagPolicyReq tags.GetTagPolicyRequest

	cmd.Use = "get-tag-policy TAG_KEY"
	cmd.Short = `Get a tag policy.`
	cmd.Long = `Get a tag policy.

  Gets a single tag policy by its associated governed tag's key. For Terraform
  usage, see the [Tag Policy Terraform documentation]. To list granted
  permissions for tag policies, use the [Account Access Control Proxy API].

  [Account Access Control Proxy API]: https://docs.databricks.com/api/workspace/accountaccesscontrolproxy
  [Tag Policy Terraform documentation]: https://registry.terraform.io/providers/databricks/databricks/latest/docs/data-sources/tag_policy

  Arguments:
    TAG_KEY: The key of the governed tag whose policy to get.`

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

		getTagPolicyReq.TagKey = args[0]

		response, err := w.TagPolicies.GetTagPolicy(ctx, getTagPolicyReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getTagPolicyOverrides {
		fn(cmd, &getTagPolicyReq)
	}

	return cmd
}

func newGetTagPolicyModular() *cobra.Command {
	cmd := &cobra.Command{}

	var getTagPolicyReq tagpolicies.GetTagPolicyRequest

	cmd.Use = "get-tag-policy TAG_KEY"
	cmd.Short = `Get a tag policy.`
	cmd.Long = `Get a tag policy.

  Gets a single tag policy by its associated governed tag's key. For Terraform
  usage, see the [Tag Policy Terraform documentation]. To list granted
  permissions for tag policies, use the [Account Access Control Proxy API].

  [Account Access Control Proxy API]: https://docs.databricks.com/api/workspace/accountaccesscontrolproxy
  [Tag Policy Terraform documentation]: https://registry.terraform.io/providers/databricks/databricks/latest/docs/data-sources/tag_policy

  Arguments:
    TAG_KEY: The key of the governed tag whose policy to get.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, tagpolicies.NewClient)
		if err != nil {
			return err
		}
		getTagPolicyReq.TagKey = &args[0]

		response, err := c.GetTagPolicy(ctx, getTagPolicyReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getTagPolicyModularOverrides {
		fn(cmd, &getTagPolicyReq)
	}

	return cmd
}

// start list-tag-policies command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listTagPoliciesOverrides []func(
	*cobra.Command,
	*tags.ListTagPoliciesRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listTagPoliciesModularOverrides []func(
	*cobra.Command,
	*tagpolicies.ListTagPoliciesRequest,
)

func newListTagPolicies(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "tag-policies", newListTagPoliciesLegacy, newListTagPoliciesModular)
}

func newListTagPoliciesLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var listTagPoliciesReq tags.ListTagPoliciesRequest
	// Registered for all paginated methods. Validated at call time in the
	// method-call template. Paginated list methods never have Wait or LRO
	// branches, so the method-call path is always reached.
	var listTagPoliciesLimit int

	cmd.Flags().IntVar(&listTagPoliciesReq.PageSize, "page-size", listTagPoliciesReq.PageSize, `The maximum number of results to return in this request.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listTagPoliciesLimit, "limit", 0, `Maximum number of results to return.`)

	// Hidden pagination flags (internal API parameters).
	cmd.Flags().StringVar(&listTagPoliciesReq.PageToken, "page-token", listTagPoliciesReq.PageToken, `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-tag-policies"
	cmd.Short = `List tag policies.`
	cmd.Long = `List tag policies.

  Lists the tag policies for all governed tags in the account. For Terraform
  usage, see the [Tag Policy Terraform documentation]. To list granted
  permissions for tag policies, use the [Account Access Control Proxy API].

  [Account Access Control Proxy API]: https://docs.databricks.com/api/workspace/accountaccesscontrolproxy
  [Tag Policy Terraform documentation]: https://registry.terraform.io/providers/databricks/databricks/latest/docs/data-sources/tag_policies`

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

		response := w.TagPolicies.ListTagPolicies(ctx, listTagPoliciesReq)
		if listTagPoliciesLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listTagPoliciesLimit)
		}
		if listTagPoliciesLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listTagPoliciesLimit)
		}

		return cmdio.RenderIterator(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listTagPoliciesOverrides {
		fn(cmd, &listTagPoliciesReq)
	}

	return cmd
}

func newListTagPoliciesModular() *cobra.Command {
	cmd := &cobra.Command{}

	var listTagPoliciesReq tagpolicies.ListTagPoliciesRequest
	var listTagPoliciesLimit int
	flags.PtrVar(cmd.Flags(), &listTagPoliciesReq.PageSize, "page-size", `The maximum number of results to return in this request.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listTagPoliciesLimit, "limit", 0, `Maximum number of results to return.`)
	flags.PtrVar(cmd.Flags(), &listTagPoliciesReq.PageToken, "page-token", `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-tag-policies"
	cmd.Short = `List tag policies.`
	cmd.Long = `List tag policies.

  Lists the tag policies for all governed tags in the account. For Terraform
  usage, see the [Tag Policy Terraform documentation]. To list granted
  permissions for tag policies, use the [Account Access Control Proxy API].

  [Account Access Control Proxy API]: https://docs.databricks.com/api/workspace/accountaccesscontrolproxy
  [Tag Policy Terraform documentation]: https://registry.terraform.io/providers/databricks/databricks/latest/docs/data-sources/tag_policies`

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
		c, err := sdkgo.NewClient(ctx, w.Config, tagpolicies.NewClient)
		if err != nil {
			return err
		}

		if listTagPoliciesLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listTagPoliciesLimit)
		}
		if listTagPoliciesLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listTagPoliciesLimit)
		}
		items := c.ListTagPoliciesIter(sdkgo.WithPaginationUserAgent(ctx), listTagPoliciesReq)
		return cmdio.RenderSeq(cmdio.WithSortedKeys(ctx), items)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listTagPoliciesModularOverrides {
		fn(cmd, &listTagPoliciesReq)
	}

	return cmd
}

// start update-tag-policy command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateTagPolicyOverrides []func(
	*cobra.Command,
	*tags.UpdateTagPolicyRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateTagPolicyModularOverrides []func(
	*cobra.Command,
	*tagpolicies.UpdateTagPolicyRequest,
)

func newUpdateTagPolicy() *cobra.Command {
	cmd := &cobra.Command{}

	var updateTagPolicyReq tags.UpdateTagPolicyRequest
	updateTagPolicyReq.TagPolicy = tags.TagPolicy{}
	var updateTagPolicyJson flags.JsonFlag

	cmd.Flags().Var(&updateTagPolicyJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().StringVar(&updateTagPolicyReq.TagPolicy.Description, "description", updateTagPolicyReq.TagPolicy.Description, `A description of the governed tag, such as its purpose or the meaning of its values.`)
	// TODO: array: values

	cmd.Use = "update-tag-policy TAG_KEY UPDATE_MASK"
	cmd.Short = `Update an existing tag policy.`
	cmd.Long = `Update an existing tag policy.

  Updates an existing tag policy for a single governed tag. For Terraform usage,
  see the [Tag Policy Terraform documentation]. To manage permissions for tag
  policies, use the [Account Access Control Proxy API].

  [Account Access Control Proxy API]: https://docs.databricks.com/api/workspace/accountaccesscontrolproxy
  [Tag Policy Terraform documentation]: https://registry.terraform.io/providers/databricks/databricks/latest/docs/resources/tag_policy

  Arguments:
    TAG_KEY: The tag key that this policy governs. Tag keys are case-sensitive.
    UPDATE_MASK: The comma-separated list of tag policy fields to update. When the mask
      includes values, the values in the request replace all existing allowed
      values.`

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
			diags := updateTagPolicyJson.Unmarshal(&updateTagPolicyReq.TagPolicy)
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
		updateTagPolicyReq.TagKey = args[0]
		updateTagPolicyReq.UpdateMask = args[1]

		response, err := w.TagPolicies.UpdateTagPolicy(ctx, updateTagPolicyReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range updateTagPolicyOverrides {
		fn(cmd, &updateTagPolicyReq)
	}

	return cmd
}

// end service TagPolicies
