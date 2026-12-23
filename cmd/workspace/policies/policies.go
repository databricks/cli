// Code generated from OpenAPI specs by Databricks SDK Generator. DO NOT EDIT.

package policies

import (
	"context"
	"errors"
	"fmt"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/cli/libs/sdkgo"
	"github.com/databricks/databricks-sdk-go/service/catalog"
	abacpolicies "github.com/databricks/sdk-go/uc/abacpolicies/v1"
	"github.com/spf13/cobra"
)

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var cmdOverrides []func(*cobra.Command)

// Spec declares the command for this service.
var Spec = root.CommandSpec{
	Use:     "policies",
	Short:   `Attribute-Based Access Control (ABAC) provides high leverage governance for enforcing compliance policies in Unity Catalog.`,
	GroupID: "catalog",
	Build:   buildCommand,
}

func buildCommand(ctx context.Context, cmd *cobra.Command) {
	cmd.Long = `Attribute-Based Access Control (ABAC) provides high leverage governance for
  enforcing compliance policies in Unity Catalog. With ABAC policies, access is
  controlled in a hierarchical and scalable manner, based on data attributes
  rather than specific resources, enabling more flexible and comprehensive
  access control. ABAC policies in Unity Catalog support conditions on securable
  properties, governance tags, and environment contexts. Callers must have the
  MANAGE privilege on a securable to view, create, update, or delete ABAC
  policies.`
	cmd.RunE = root.ReportUnknownSubcommand

	cmd.Annotations = map[string]string{
		"launch_stage":         "GA",
		"launch_stage_display": "GA",
	}

	// Add methods
	cmd.AddCommand(newCreatePolicy(ctx))
	cmd.AddCommand(newDeletePolicy(ctx))
	cmd.AddCommand(newGetPolicy(ctx))
	cmd.AddCommand(newListPolicies(ctx))
	cmd.AddCommand(newUpdatePolicy())

	// Apply optional overrides to this command.
	for _, fn := range cmdOverrides {
		fn(cmd)
	}
}

// start create-policy command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createPolicyOverrides []func(
	*cobra.Command,
	*catalog.CreatePolicyRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createPolicyModularOverrides []func(
	*cobra.Command,
	*abacpolicies.CreatePolicyRequest,
)

func newCreatePolicy(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "policies", newCreatePolicyLegacy, newCreatePolicyModular)
}

func newCreatePolicyLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var createPolicyReq catalog.CreatePolicyRequest
	createPolicyReq.PolicyInfo = catalog.PolicyInfo{}
	var createPolicyJson flags.JsonFlag

	cmd.Flags().Var(&createPolicyJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	// TODO: complex arg: column_mask
	cmd.Flags().StringVar(&createPolicyReq.PolicyInfo.Comment, "comment", createPolicyReq.PolicyInfo.Comment, `Optional description of the policy.`)
	// TODO: complex arg: deny
	// TODO: array: except_principals
	// TODO: array: governed_tags
	// TODO: complex arg: grant
	// TODO: array: match_columns
	cmd.Flags().StringVar(&createPolicyReq.PolicyInfo.Name, "name", createPolicyReq.PolicyInfo.Name, `Name of the policy.`)
	cmd.Flags().StringVar(&createPolicyReq.PolicyInfo.OnSecurableFullname, "on-securable-fullname", createPolicyReq.PolicyInfo.OnSecurableFullname, `Full name of the securable on which the policy is defined.`)
	cmd.Flags().Var(&createPolicyReq.PolicyInfo.OnSecurableType, "on-securable-type", `Type of the securable on which the policy is defined. Supported values: [
  AGENT_SERVICE,
  CATALOG,
  CLEAN_ROOM,
  CONNECTION,
  CREDENTIAL,
  EXTERNAL_LOCATION,
  EXTERNAL_METADATA,
  FEATURE,
  FUNCTION,
  MCP_SERVICE,
  METASTORE,
  MODEL,
  MODEL_PROVIDER_SERVICE,
  MODEL_SERVICE,
  PIPELINE,
  PROVIDER,
  RECIPIENT,
  SCHEMA,
  SHARE,
  SKILL,
  STAGING_TABLE,
  STORAGE_CREDENTIAL,
  TABLE,
  VOLUME,
]`)
	// TODO: complex arg: row_filter
	// TODO: complex arg: service
	cmd.Flags().StringVar(&createPolicyReq.PolicyInfo.WhenCondition, "when-condition", createPolicyReq.PolicyInfo.WhenCondition, `Optional condition when the policy should take effect.`)

	cmd.Use = "create-policy TO_PRINCIPALS FOR_SECURABLE_TYPE POLICY_TYPE"
	cmd.Short = `Create an ABAC policy.`
	cmd.Long = `Create an ABAC policy.

  Creates a new policy on a securable. The new policy applies to the securable
  and all its descendants.

  Arguments:
    TO_PRINCIPALS: List of user or group names that the policy applies to. Required on create
      and optional on update.
    FOR_SECURABLE_TYPE: Type of securables that the policy should take effect on. Required on
      create and optional on update.
      Supported values: [
        AGENT_SERVICE,
        CATALOG,
        CLEAN_ROOM,
        CONNECTION,
        CREDENTIAL,
        EXTERNAL_LOCATION,
        EXTERNAL_METADATA,
        FEATURE,
        FUNCTION,
        MCP_SERVICE,
        METASTORE,
        MODEL,
        MODEL_PROVIDER_SERVICE,
        MODEL_SERVICE,
        PIPELINE,
        PROVIDER,
        RECIPIENT,
        SCHEMA,
        SHARE,
        SKILL,
        STAGING_TABLE,
        STORAGE_CREDENTIAL,
        TABLE,
        VOLUME,
      ]
    POLICY_TYPE: Type of the policy. Required on create.
      Supported values: [POLICY_TYPE_COLUMN_MASK, POLICY_TYPE_DENY, POLICY_TYPE_GRANT, POLICY_TYPE_ROW_FILTER, POLICY_TYPE_SERVICE]`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(0)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, no positional arguments are allowed. Provide 'to_principals', 'for_securable_type', 'policy_type' in your JSON input")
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
			diags := createPolicyJson.Unmarshal(&createPolicyReq.PolicyInfo)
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
			_, err = fmt.Sscan(args[0], &createPolicyReq.PolicyInfo.ToPrincipals)
			if err != nil {
				return fmt.Errorf("invalid TO_PRINCIPALS: %s", args[0])
			}

		}
		if !cmd.Flags().Changed("json") {
			_, err = fmt.Sscan(args[1], &createPolicyReq.PolicyInfo.ForSecurableType)
			if err != nil {
				return fmt.Errorf("invalid FOR_SECURABLE_TYPE: %s", args[1])
			}

		}
		if !cmd.Flags().Changed("json") {
			_, err = fmt.Sscan(args[2], &createPolicyReq.PolicyInfo.PolicyType)
			if err != nil {
				return fmt.Errorf("invalid POLICY_TYPE: %s", args[2])
			}

		}

		response, err := w.Policies.CreatePolicy(ctx, createPolicyReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createPolicyOverrides {
		fn(cmd, &createPolicyReq)
	}

	return cmd
}

func newCreatePolicyModular() *cobra.Command {
	cmd := &cobra.Command{}

	var createPolicyReq abacpolicies.CreatePolicyRequest
	createPolicyReq.PolicyInfo = &abacpolicies.PolicyInfo{}
	var createPolicyJson flags.JsonFlag

	cmd.Flags().Var(&createPolicyJson, "json", `either inline JSON string or @path/to/file.json with request body`)
	flags.PtrVar(cmd.Flags(), &createPolicyReq.PolicyInfo.Comment, "comment", `Optional description of the policy.`)
	flags.PtrVar(cmd.Flags(), &createPolicyReq.PolicyInfo.Name, "name", `Name of the policy.`)
	flags.PtrVar(cmd.Flags(), &createPolicyReq.PolicyInfo.OnSecurableFullname, "on-securable-fullname", `Full name of the securable on which the policy is defined.`)
	flags.EnumVar(cmd.Flags(), &createPolicyReq.PolicyInfo.OnSecurableType, "on-securable-type", "SecurableType", `Type of the securable on which the policy is defined. Supported values: [
  AGENT_SERVICE,
  CATALOG,
  CLEAN_ROOM,
  CONNECTION,
  CREDENTIAL,
  EXTERNAL_LOCATION,
  EXTERNAL_METADATA,
  FEATURE,
  FUNCTION,
  MCP_SERVICE,
  METASTORE,
  MODEL,
  MODEL_PROVIDER_SERVICE,
  MODEL_SERVICE,
  PIPELINE,
  PROVIDER,
  RECIPIENT,
  SCHEMA,
  SHARE,
  SKILL,
  STAGING_TABLE,
  STORAGE_CREDENTIAL,
  TABLE,
  VOLUME,
]`, "AGENT_SERVICE", "CATALOG", "CLEAN_ROOM", "CONNECTION", "CREDENTIAL", "EXTERNAL_LOCATION", "EXTERNAL_METADATA", "FEATURE", "FUNCTION", "MCP_SERVICE", "METASTORE", "MODEL", "MODEL_PROVIDER_SERVICE", "MODEL_SERVICE", "PIPELINE", "PROVIDER", "RECIPIENT", "SCHEMA", "SHARE", "SKILL", "STAGING_TABLE", "STORAGE_CREDENTIAL", "TABLE", "VOLUME")
	flags.PtrVar(cmd.Flags(), &createPolicyReq.PolicyInfo.WhenCondition, "when-condition", `Optional condition when the policy should take effect.`)

	cmd.Use = "create-policy TO_PRINCIPALS FOR_SECURABLE_TYPE POLICY_TYPE"
	cmd.Short = `Create an ABAC policy.`
	cmd.Long = `Create an ABAC policy.

  Creates a new policy on a securable. The new policy applies to the securable
  and all its descendants.

  Arguments:
    TO_PRINCIPALS: List of user or group names that the policy applies to. Required on create
      and optional on update.
    FOR_SECURABLE_TYPE: Type of securables that the policy should take effect on. Required on
      create and optional on update.
      Supported values: [
        AGENT_SERVICE,
        CATALOG,
        CLEAN_ROOM,
        CONNECTION,
        CREDENTIAL,
        EXTERNAL_LOCATION,
        EXTERNAL_METADATA,
        FEATURE,
        FUNCTION,
        MCP_SERVICE,
        METASTORE,
        MODEL,
        MODEL_PROVIDER_SERVICE,
        MODEL_SERVICE,
        PIPELINE,
        PROVIDER,
        RECIPIENT,
        SCHEMA,
        SHARE,
        SKILL,
        STAGING_TABLE,
        STORAGE_CREDENTIAL,
        TABLE,
        VOLUME,
      ]
    POLICY_TYPE: Type of the policy. Required on create.
      Supported values: [POLICY_TYPE_COLUMN_MASK, POLICY_TYPE_DENY, POLICY_TYPE_GRANT, POLICY_TYPE_ROW_FILTER, POLICY_TYPE_SERVICE]`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(0)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, no positional arguments are allowed. Provide 'to_principals', 'for_securable_type', 'policy_type' in your JSON input")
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
		c, err := sdkgo.NewClient(ctx, w.Config, abacpolicies.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&createPolicyJson, createPolicyReq.PolicyInfo, &climodMapping, "uc/abacpolicies/v1.PolicyInfo")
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
			// The legacy command's fmt.Sscan fails on a message or a list.
			return fmt.Errorf("invalid TO_PRINCIPALS: %s", args[0])
		}
		if !cmd.Flags().Changed("json") {
			_, err = fmt.Sscan(args[1], &createPolicyReq.PolicyInfo.ForSecurableType)
			if err != nil {
				return fmt.Errorf("invalid FOR_SECURABLE_TYPE: %s", args[1])
			}
		}
		if !cmd.Flags().Changed("json") {
			_, err = fmt.Sscan(args[2], &createPolicyReq.PolicyInfo.PolicyType)
			if err != nil {
				return fmt.Errorf("invalid POLICY_TYPE: %s", args[2])
			}
		}

		response, err := c.CreatePolicy(ctx, createPolicyReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createPolicyModularOverrides {
		fn(cmd, &createPolicyReq)
	}

	return cmd
}

// start delete-policy command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deletePolicyOverrides []func(
	*cobra.Command,
	*catalog.DeletePolicyRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deletePolicyModularOverrides []func(
	*cobra.Command,
	*abacpolicies.DeletePolicyRequest,
)

func newDeletePolicy(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "policies", newDeletePolicyLegacy, newDeletePolicyModular)
}

func newDeletePolicyLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var deletePolicyReq catalog.DeletePolicyRequest

	cmd.Use = "delete-policy ON_SECURABLE_TYPE ON_SECURABLE_FULLNAME NAME"
	cmd.Short = `Delete an ABAC policy.`
	cmd.Long = `Delete an ABAC policy.

  Delete an ABAC policy defined on a securable.

  Arguments:
    ON_SECURABLE_TYPE: Required. The type of the securable to delete the policy from.
    ON_SECURABLE_FULLNAME: Required. The fully qualified name of the securable to delete the policy
      from.
    NAME: Required. The name of the policy to delete`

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

		deletePolicyReq.OnSecurableType = args[0]
		deletePolicyReq.OnSecurableFullname = args[1]
		deletePolicyReq.Name = args[2]

		response, err := w.Policies.DeletePolicy(ctx, deletePolicyReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deletePolicyOverrides {
		fn(cmd, &deletePolicyReq)
	}

	return cmd
}

func newDeletePolicyModular() *cobra.Command {
	cmd := &cobra.Command{}

	var deletePolicyReq abacpolicies.DeletePolicyRequest

	cmd.Use = "delete-policy ON_SECURABLE_TYPE ON_SECURABLE_FULLNAME NAME"
	cmd.Short = `Delete an ABAC policy.`
	cmd.Long = `Delete an ABAC policy.

  Delete an ABAC policy defined on a securable.

  Arguments:
    ON_SECURABLE_TYPE: Required. The type of the securable to delete the policy from.
    ON_SECURABLE_FULLNAME: Required. The fully qualified name of the securable to delete the policy
      from.
    NAME: Required. The name of the policy to delete`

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
		c, err := sdkgo.NewClient(ctx, w.Config, abacpolicies.NewClient)
		if err != nil {
			return err
		}
		deletePolicyReq.OnSecurableType = &args[0]
		deletePolicyReq.OnSecurableFullname = &args[1]
		deletePolicyReq.Name = &args[2]

		response, err := c.DeletePolicy(ctx, deletePolicyReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deletePolicyModularOverrides {
		fn(cmd, &deletePolicyReq)
	}

	return cmd
}

// start get-policy command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getPolicyOverrides []func(
	*cobra.Command,
	*catalog.GetPolicyRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getPolicyModularOverrides []func(
	*cobra.Command,
	*abacpolicies.GetPolicyRequest,
)

func newGetPolicy(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "policies", newGetPolicyLegacy, newGetPolicyModular)
}

func newGetPolicyLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var getPolicyReq catalog.GetPolicyRequest

	cmd.Use = "get-policy ON_SECURABLE_TYPE ON_SECURABLE_FULLNAME NAME"
	cmd.Short = `Get an ABAC policy.`
	cmd.Long = `Get an ABAC policy.

  Get the policy definition on a securable

  Arguments:
    ON_SECURABLE_TYPE: Required. The type of the securable to retrieve the policy for.
    ON_SECURABLE_FULLNAME: Required. The fully qualified name of securable to retrieve policy for.
    NAME: Required. The name of the policy to retrieve.`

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

		getPolicyReq.OnSecurableType = args[0]
		getPolicyReq.OnSecurableFullname = args[1]
		getPolicyReq.Name = args[2]

		response, err := w.Policies.GetPolicy(ctx, getPolicyReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getPolicyOverrides {
		fn(cmd, &getPolicyReq)
	}

	return cmd
}

func newGetPolicyModular() *cobra.Command {
	cmd := &cobra.Command{}

	var getPolicyReq abacpolicies.GetPolicyRequest

	cmd.Use = "get-policy ON_SECURABLE_TYPE ON_SECURABLE_FULLNAME NAME"
	cmd.Short = `Get an ABAC policy.`
	cmd.Long = `Get an ABAC policy.

  Get the policy definition on a securable

  Arguments:
    ON_SECURABLE_TYPE: Required. The type of the securable to retrieve the policy for.
    ON_SECURABLE_FULLNAME: Required. The fully qualified name of securable to retrieve policy for.
    NAME: Required. The name of the policy to retrieve.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, abacpolicies.NewClient)
		if err != nil {
			return err
		}
		getPolicyReq.OnSecurableType = &args[0]
		getPolicyReq.OnSecurableFullname = &args[1]
		getPolicyReq.Name = &args[2]

		response, err := c.GetPolicy(ctx, getPolicyReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getPolicyModularOverrides {
		fn(cmd, &getPolicyReq)
	}

	return cmd
}

// start list-policies command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listPoliciesOverrides []func(
	*cobra.Command,
	*catalog.ListPoliciesRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listPoliciesModularOverrides []func(
	*cobra.Command,
	*abacpolicies.ListPoliciesRequest,
)

func newListPolicies(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "policies", newListPoliciesLegacy, newListPoliciesModular)
}

func newListPoliciesLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var listPoliciesReq catalog.ListPoliciesRequest
	// Registered for all paginated methods. Validated at call time in the
	// method-call template. Paginated list methods never have Wait or LRO
	// branches, so the method-call path is always reached.
	var listPoliciesLimit int

	cmd.Flags().BoolVar(&listPoliciesReq.IncludeInherited, "include-inherited", listPoliciesReq.IncludeInherited, `Optional.`)
	cmd.Flags().IntVar(&listPoliciesReq.MaxResults, "max-results", listPoliciesReq.MaxResults, `Optional.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listPoliciesLimit, "limit", 0, `Maximum number of results to return.`)

	// Hidden pagination flags (internal API parameters).
	cmd.Flags().StringVar(&listPoliciesReq.PageToken, "page-token", listPoliciesReq.PageToken, `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-policies ON_SECURABLE_TYPE ON_SECURABLE_FULLNAME"
	cmd.Short = `List ABAC policies.`
	cmd.Long = `List ABAC policies.

  List all policies defined on a securable. Optionally, the list can include
  inherited policies defined on the securable's parent schema or catalog.

  PAGINATION BEHAVIOR: The API is by default paginated, a page may contain zero
  results while still providing a next_page_token. Clients must continue reading
  pages until next_page_token is absent, which is the only indication that the
  end of results has been reached.

  Arguments:
    ON_SECURABLE_TYPE: Required. The type of the securable to list policies for.
    ON_SECURABLE_FULLNAME: Required. The fully qualified name of securable to list policies for.`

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

		listPoliciesReq.OnSecurableType = args[0]
		listPoliciesReq.OnSecurableFullname = args[1]

		response := w.Policies.ListPolicies(ctx, listPoliciesReq)
		if listPoliciesLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listPoliciesLimit)
		}
		if listPoliciesLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listPoliciesLimit)
		}

		return cmdio.RenderIterator(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listPoliciesOverrides {
		fn(cmd, &listPoliciesReq)
	}

	return cmd
}

func newListPoliciesModular() *cobra.Command {
	cmd := &cobra.Command{}

	var listPoliciesReq abacpolicies.ListPoliciesRequest
	var listPoliciesLimit int
	flags.PtrVar(cmd.Flags(), &listPoliciesReq.IncludeInherited, "include-inherited", `Optional.`)
	flags.PtrVar(cmd.Flags(), &listPoliciesReq.MaxResults, "max-results", `Optional.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listPoliciesLimit, "limit", 0, `Maximum number of results to return.`)
	flags.PtrVar(cmd.Flags(), &listPoliciesReq.PageToken, "page-token", `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-policies ON_SECURABLE_TYPE ON_SECURABLE_FULLNAME"
	cmd.Short = `List ABAC policies.`
	cmd.Long = `List ABAC policies.

  List all policies defined on a securable. Optionally, the list can include
  inherited policies defined on the securable's parent schema or catalog.

  PAGINATION BEHAVIOR: The API is by default paginated, a page may contain zero
  results while still providing a next_page_token. Clients must continue reading
  pages until next_page_token is absent, which is the only indication that the
  end of results has been reached.

  Arguments:
    ON_SECURABLE_TYPE: Required. The type of the securable to list policies for.
    ON_SECURABLE_FULLNAME: Required. The fully qualified name of securable to list policies for.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, abacpolicies.NewClient)
		if err != nil {
			return err
		}
		listPoliciesReq.OnSecurableType = &args[0]
		listPoliciesReq.OnSecurableFullname = &args[1]

		if listPoliciesLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listPoliciesLimit)
		}
		if listPoliciesLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listPoliciesLimit)
		}
		items := c.ListPoliciesIter(sdkgo.WithPaginationUserAgent(ctx), listPoliciesReq)
		return cmdio.RenderSeq(cmdio.WithSortedKeys(ctx), items)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listPoliciesModularOverrides {
		fn(cmd, &listPoliciesReq)
	}

	return cmd
}

// start update-policy command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updatePolicyOverrides []func(
	*cobra.Command,
	*catalog.UpdatePolicyRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updatePolicyModularOverrides []func(
	*cobra.Command,
	*abacpolicies.UpdatePolicyRequest,
)

func newUpdatePolicy() *cobra.Command {
	cmd := &cobra.Command{}

	var updatePolicyReq catalog.UpdatePolicyRequest
	updatePolicyReq.PolicyInfo = catalog.PolicyInfo{}
	var updatePolicyJson flags.JsonFlag

	cmd.Flags().Var(&updatePolicyJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().StringVar(&updatePolicyReq.UpdateMask, "update-mask", updatePolicyReq.UpdateMask, `Optional.`)
	// TODO: complex arg: column_mask
	cmd.Flags().StringVar(&updatePolicyReq.PolicyInfo.Comment, "comment", updatePolicyReq.PolicyInfo.Comment, `Optional description of the policy.`)
	// TODO: complex arg: deny
	// TODO: array: except_principals
	// TODO: array: governed_tags
	// TODO: complex arg: grant
	// TODO: array: match_columns
	cmd.Flags().StringVar(&updatePolicyReq.PolicyInfo.Name, "name", updatePolicyReq.PolicyInfo.Name, `Name of the policy.`)
	cmd.Flags().StringVar(&updatePolicyReq.PolicyInfo.OnSecurableFullname, "on-securable-fullname", updatePolicyReq.PolicyInfo.OnSecurableFullname, `Full name of the securable on which the policy is defined.`)
	cmd.Flags().Var(&updatePolicyReq.PolicyInfo.OnSecurableType, "on-securable-type", `Type of the securable on which the policy is defined. Supported values: [
  AGENT_SERVICE,
  CATALOG,
  CLEAN_ROOM,
  CONNECTION,
  CREDENTIAL,
  EXTERNAL_LOCATION,
  EXTERNAL_METADATA,
  FEATURE,
  FUNCTION,
  MCP_SERVICE,
  METASTORE,
  MODEL,
  MODEL_PROVIDER_SERVICE,
  MODEL_SERVICE,
  PIPELINE,
  PROVIDER,
  RECIPIENT,
  SCHEMA,
  SHARE,
  SKILL,
  STAGING_TABLE,
  STORAGE_CREDENTIAL,
  TABLE,
  VOLUME,
]`)
	// TODO: complex arg: row_filter
	// TODO: complex arg: service
	cmd.Flags().StringVar(&updatePolicyReq.PolicyInfo.WhenCondition, "when-condition", updatePolicyReq.PolicyInfo.WhenCondition, `Optional condition when the policy should take effect.`)

	cmd.Use = "update-policy ON_SECURABLE_TYPE ON_SECURABLE_FULLNAME NAME TO_PRINCIPALS FOR_SECURABLE_TYPE POLICY_TYPE"
	cmd.Short = `Update an ABAC policy.`
	cmd.Long = `Update an ABAC policy.

  Update an ABAC policy on a securable.

  Arguments:
    ON_SECURABLE_TYPE: Required. The type of the securable to update the policy for.
    ON_SECURABLE_FULLNAME: Required. The fully qualified name of the securable to update the policy
      for.
    NAME: Required. The name of the policy to update.
    TO_PRINCIPALS: List of user or group names that the policy applies to. Required on create
      and optional on update.
    FOR_SECURABLE_TYPE: Type of securables that the policy should take effect on. Required on
      create and optional on update.
      Supported values: [
        AGENT_SERVICE,
        CATALOG,
        CLEAN_ROOM,
        CONNECTION,
        CREDENTIAL,
        EXTERNAL_LOCATION,
        EXTERNAL_METADATA,
        FEATURE,
        FUNCTION,
        MCP_SERVICE,
        METASTORE,
        MODEL,
        MODEL_PROVIDER_SERVICE,
        MODEL_SERVICE,
        PIPELINE,
        PROVIDER,
        RECIPIENT,
        SCHEMA,
        SHARE,
        SKILL,
        STAGING_TABLE,
        STORAGE_CREDENTIAL,
        TABLE,
        VOLUME,
      ]
    POLICY_TYPE: Type of the policy. Required on create.
      Supported values: [POLICY_TYPE_COLUMN_MASK, POLICY_TYPE_DENY, POLICY_TYPE_GRANT, POLICY_TYPE_ROW_FILTER, POLICY_TYPE_SERVICE]`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(3)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, provide only ON_SECURABLE_TYPE, ON_SECURABLE_FULLNAME, NAME as positional arguments. Provide 'to_principals', 'for_securable_type', 'policy_type' in your JSON input")
			}
			return nil
		}
		check := root.ExactArgs(6)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		if cmd.Flags().Changed("json") {
			diags := updatePolicyJson.Unmarshal(&updatePolicyReq.PolicyInfo)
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
		updatePolicyReq.OnSecurableType = args[0]
		updatePolicyReq.OnSecurableFullname = args[1]
		updatePolicyReq.Name = args[2]
		if !cmd.Flags().Changed("json") {
			_, err = fmt.Sscan(args[3], &updatePolicyReq.PolicyInfo.ToPrincipals)
			if err != nil {
				return fmt.Errorf("invalid TO_PRINCIPALS: %s", args[3])
			}

		}
		if !cmd.Flags().Changed("json") {
			_, err = fmt.Sscan(args[4], &updatePolicyReq.PolicyInfo.ForSecurableType)
			if err != nil {
				return fmt.Errorf("invalid FOR_SECURABLE_TYPE: %s", args[4])
			}

		}
		if !cmd.Flags().Changed("json") {
			_, err = fmt.Sscan(args[5], &updatePolicyReq.PolicyInfo.PolicyType)
			if err != nil {
				return fmt.Errorf("invalid POLICY_TYPE: %s", args[5])
			}

		}

		response, err := w.Policies.UpdatePolicy(ctx, updatePolicyReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range updatePolicyOverrides {
		fn(cmd, &updatePolicyReq)
	}

	return cmd
}

// end service Policies
