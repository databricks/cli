// Code generated from OpenAPI specs by Databricks SDK Generator. DO NOT EDIT.

package service_principal_federation_policy

import (
	"context"
	"fmt"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/cli/libs/sdkgo"
	"github.com/databricks/databricks-sdk-go/service/oauth2"
	authentication "github.com/databricks/sdk-go/authentication/v1"
	"github.com/spf13/cobra"
)

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var cmdOverrides []func(*cobra.Command)

// Spec declares the command for this service.
var Spec = root.CommandSpec{
	Use:     "service-principal-federation-policy",
	Short:   `These APIs manage service principal federation policies.`,
	GroupID: "oauth2",
	Build:   buildCommand,
}

func buildCommand(ctx context.Context, cmd *cobra.Command) {
	cmd.Long = `These APIs manage service principal federation policies.

  Service principal federation, also known as Workload Identity Federation,
  allows your automated workloads running outside of Databricks to securely
  access Databricks APIs without the need for Databricks secrets. With Workload
  Identity Federation, your application (or workload) authenticates to
  Databricks as a Databricks service principal, using tokens provided by the
  workload runtime.

  Databricks strongly recommends using Workload Identity Federation to
  authenticate to Databricks from automated workloads, over alternatives such as
  OAuth client secrets or Personal Access Tokens, whenever possible. Workload
  Identity Federation is supported by many popular services, including Github
  Actions, Azure DevOps, GitLab, Terraform Cloud, and Kubernetes clusters, among
  others.

  Workload identity federation is configured in your Databricks account using a
  service principal federation policy. A service principal federation policy
  specifies: * which IdP, or issuer, the service principal is allowed to
  authenticate from * which workload identity, or subject, is allowed to
  authenticate as the Databricks service principal

  To configure a federation policy, you provide the following: * The required
  token __issuer__, as specified in the “iss” claim of workload identity
  tokens. The issuer is an https URL that identifies the workload identity
  provider. * The required token __subject__, as specified in the “sub”
  claim of workload identity tokens. The subject uniquely identifies the
  workload in the workload runtime environment. * The allowed token
  __audiences__, as specified in the “aud” claim of workload identity
  tokens. The audience is intended to represent the recipient of the token. As
  long as the audience in the token matches at least one audience in the policy,
  the token is considered a match. If unspecified, the default value is your
  Databricks account id. * Optionally, the public keys used to validate the
  signature of the workload identity tokens, in JWKS format. If unspecified
  (recommended), Databricks automatically fetches the public keys from the
  issuer’s well known endpoint. Databricks strongly recommends relying on the
  issuer’s well known endpoint for discovering public keys.

  An example service principal federation policy, for a Github Actions workload,
  is:  issuer: "https://token.actions.githubusercontent.com" audiences:
  ["https://github.com/my-github-org"] subject:
  "repo:my-github-org/my-repo:environment:prod"

  An example JWT token body that matches this policy and could be used to
  authenticate to Databricks is:  { "iss":
  "https://token.actions.githubusercontent.com", "aud":
  "https://github.com/my-github-org", "sub":
  "repo:my-github-org/my-repo:environment:prod" }

  You may also need to configure the workload runtime to generate tokens for
  your workloads.

  You do not need to configure an OAuth application in Databricks to use token
  federation.`
	cmd.RunE = root.ReportUnknownSubcommand

	cmd.Annotations = map[string]string{
		"launch_stage":         "GA",
		"launch_stage_display": "GA",
	}

	// Add methods
	createCmd := newCreate(ctx)
	root.RegisterGenerateSkeleton[oauth2.FederationPolicy](createCmd)
	cmd.AddCommand(createCmd)
	cmd.AddCommand(newDelete(ctx))
	cmd.AddCommand(newGet(ctx))
	cmd.AddCommand(newList(ctx))
	updateCmd := newUpdate()
	root.RegisterGenerateSkeleton[oauth2.FederationPolicy](updateCmd)
	cmd.AddCommand(updateCmd)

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
	*oauth2.CreateServicePrincipalFederationPolicyRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createModularOverrides []func(
	*cobra.Command,
	*authentication.CreateServicePrincipalFederationPolicyRequest,
)

func newCreate(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "account service-principal-federation-policy", newCreateLegacy, newCreateModular)
}

func newCreateLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var createReq oauth2.CreateServicePrincipalFederationPolicyRequest
	createReq.Policy = oauth2.FederationPolicy{}
	var createJson flags.JsonFlag

	cmd.Flags().Var(&createJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().StringVar(&createReq.PolicyId, "policy-id", createReq.PolicyId, `The identifier for the federation policy.`)
	cmd.Flags().StringVar(&createReq.Policy.Description, "description", createReq.Policy.Description, `Description of the federation policy.`)
	// TODO: complex arg: oidc_policy

	cmd.Use = "create SERVICE_PRINCIPAL_ID"
	cmd.Short = `Create service principal federation policy.`
	cmd.Long = `Create service principal federation policy.

  Create account federation policy.

  Arguments:
    SERVICE_PRINCIPAL_ID: The service principal id for the federation policy.`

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
			diags := createJson.Unmarshal(&createReq.Policy)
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
		_, err = fmt.Sscan(args[0], &createReq.ServicePrincipalId)
		if err != nil {
			return fmt.Errorf("invalid SERVICE_PRINCIPAL_ID: %s", args[0])
		}

		response, err := a.ServicePrincipalFederationPolicy.Create(ctx, createReq)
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

func newCreateModular() *cobra.Command {
	cmd := &cobra.Command{}

	var createReq authentication.CreateServicePrincipalFederationPolicyRequest
	createReq.Policy = &authentication.FederationPolicy{}
	var createJson flags.JsonFlag

	cmd.Flags().Var(&createJson, "json", `either inline JSON string or @path/to/file.json with request body`)
	flags.PtrVar(cmd.Flags(), &createReq.PolicyId, "policy-id", `The identifier for the federation policy.`)
	flags.PtrVar(cmd.Flags(), &createReq.Policy.Description, "description", `Description of the federation policy.`)

	cmd.Use = "create SERVICE_PRINCIPAL_ID"
	cmd.Short = `Create service principal federation policy.`
	cmd.Long = `Create service principal federation policy.

  Create account federation policy.

  Arguments:
    SERVICE_PRINCIPAL_ID: The service principal id for the federation policy.`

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
		c, err := sdkgo.NewClient(ctx, a.Config, authentication.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&createJson, createReq.Policy, &climodMapping, "authentication/v1.FederationPolicy")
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
		var servicePrincipalIdArg int64
		_, err = fmt.Sscan(args[0], &servicePrincipalIdArg)
		if err != nil {
			return fmt.Errorf("invalid SERVICE_PRINCIPAL_ID: %s", args[0])
		}
		createReq.ServicePrincipalId = &servicePrincipalIdArg

		response, err := c.CreateServicePrincipalFederationPolicy(ctx, createReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createModularOverrides {
		fn(cmd, &createReq)
	}

	return cmd
}

// start delete command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteOverrides []func(
	*cobra.Command,
	*oauth2.DeleteServicePrincipalFederationPolicyRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteModularOverrides []func(
	*cobra.Command,
	*authentication.DeleteServicePrincipalFederationPolicyRequest,
)

func newDelete(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "account service-principal-federation-policy", newDeleteLegacy, newDeleteModular)
}

func newDeleteLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteReq oauth2.DeleteServicePrincipalFederationPolicyRequest

	cmd.Use = "delete SERVICE_PRINCIPAL_ID POLICY_ID"
	cmd.Short = `Delete service principal federation policy.`
	cmd.Long = `Delete service principal federation policy.

  Delete account federation policy.

  Arguments:
    SERVICE_PRINCIPAL_ID: The service principal id for the federation policy.
    POLICY_ID: The identifier for the federation policy.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(2)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustAccountClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		a := cmdctx.AccountClient(ctx)

		_, err = fmt.Sscan(args[0], &deleteReq.ServicePrincipalId)
		if err != nil {
			return fmt.Errorf("invalid SERVICE_PRINCIPAL_ID: %s", args[0])
		}

		deleteReq.PolicyId = args[1]

		err = a.ServicePrincipalFederationPolicy.Delete(ctx, deleteReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteOverrides {
		fn(cmd, &deleteReq)
	}

	return cmd
}

func newDeleteModular() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteReq authentication.DeleteServicePrincipalFederationPolicyRequest

	cmd.Use = "delete SERVICE_PRINCIPAL_ID POLICY_ID"
	cmd.Short = `Delete service principal federation policy.`
	cmd.Long = `Delete service principal federation policy.

  Delete account federation policy.

  Arguments:
    SERVICE_PRINCIPAL_ID: The service principal id for the federation policy.
    POLICY_ID: The identifier for the federation policy.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(2)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustAccountClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		a := cmdctx.AccountClient(ctx)
		c, err := sdkgo.NewClient(ctx, a.Config, authentication.NewClient)
		if err != nil {
			return err
		}
		var servicePrincipalIdArg int64
		_, err = fmt.Sscan(args[0], &servicePrincipalIdArg)
		if err != nil {
			return fmt.Errorf("invalid SERVICE_PRINCIPAL_ID: %s", args[0])
		}
		deleteReq.ServicePrincipalId = &servicePrincipalIdArg
		deleteReq.PolicyId = &args[1]

		err = c.DeleteServicePrincipalFederationPolicy(ctx, deleteReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteModularOverrides {
		fn(cmd, &deleteReq)
	}

	return cmd
}

// start get command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getOverrides []func(
	*cobra.Command,
	*oauth2.GetServicePrincipalFederationPolicyRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getModularOverrides []func(
	*cobra.Command,
	*authentication.GetServicePrincipalFederationPolicyRequest,
)

func newGet(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "account service-principal-federation-policy", newGetLegacy, newGetModular)
}

func newGetLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var getReq oauth2.GetServicePrincipalFederationPolicyRequest

	cmd.Use = "get SERVICE_PRINCIPAL_ID POLICY_ID"
	cmd.Short = `Get service principal federation policy.`
	cmd.Long = `Get service principal federation policy.

  Get account federation policy.

  Arguments:
    SERVICE_PRINCIPAL_ID: The service principal id for the federation policy.
    POLICY_ID: The identifier for the federation policy.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(2)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustAccountClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		a := cmdctx.AccountClient(ctx)

		_, err = fmt.Sscan(args[0], &getReq.ServicePrincipalId)
		if err != nil {
			return fmt.Errorf("invalid SERVICE_PRINCIPAL_ID: %s", args[0])
		}

		getReq.PolicyId = args[1]

		response, err := a.ServicePrincipalFederationPolicy.Get(ctx, getReq)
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

	var getReq authentication.GetServicePrincipalFederationPolicyRequest

	cmd.Use = "get SERVICE_PRINCIPAL_ID POLICY_ID"
	cmd.Short = `Get service principal federation policy.`
	cmd.Long = `Get service principal federation policy.

  Get account federation policy.

  Arguments:
    SERVICE_PRINCIPAL_ID: The service principal id for the federation policy.
    POLICY_ID: The identifier for the federation policy.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(2)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustAccountClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		a := cmdctx.AccountClient(ctx)
		c, err := sdkgo.NewClient(ctx, a.Config, authentication.NewClient)
		if err != nil {
			return err
		}
		var servicePrincipalIdArg int64
		_, err = fmt.Sscan(args[0], &servicePrincipalIdArg)
		if err != nil {
			return fmt.Errorf("invalid SERVICE_PRINCIPAL_ID: %s", args[0])
		}
		getReq.ServicePrincipalId = &servicePrincipalIdArg
		getReq.PolicyId = &args[1]

		response, err := c.GetServicePrincipalFederationPolicy(ctx, getReq)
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

// start list command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listOverrides []func(
	*cobra.Command,
	*oauth2.ListServicePrincipalFederationPoliciesRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listModularOverrides []func(
	*cobra.Command,
	*authentication.ListServicePrincipalFederationPoliciesRequest,
)

func newList(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "account service-principal-federation-policy", newListLegacy, newListModular)
}

func newListLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var listReq oauth2.ListServicePrincipalFederationPoliciesRequest
	// Registered for all paginated methods. Validated at call time in the
	// method-call template. Paginated list methods never have Wait or LRO
	// branches, so the method-call path is always reached.
	var listLimit int

	cmd.Flags().IntVar(&listReq.PageSize, "page-size", listReq.PageSize, ``)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listLimit, "limit", 0, `Maximum number of results to return.`)

	// Hidden pagination flags (internal API parameters).
	cmd.Flags().StringVar(&listReq.PageToken, "page-token", listReq.PageToken, `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list SERVICE_PRINCIPAL_ID"
	cmd.Short = `List service principal federation policies.`
	cmd.Long = `List service principal federation policies.

  List account federation policies.

  Arguments:
    SERVICE_PRINCIPAL_ID: The service principal id for the federation policy.`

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

		_, err = fmt.Sscan(args[0], &listReq.ServicePrincipalId)
		if err != nil {
			return fmt.Errorf("invalid SERVICE_PRINCIPAL_ID: %s", args[0])
		}

		response := a.ServicePrincipalFederationPolicy.List(ctx, listReq)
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

	var listReq authentication.ListServicePrincipalFederationPoliciesRequest
	var listLimit int
	flags.PtrVar(cmd.Flags(), &listReq.PageSize, "page-size", ``)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listLimit, "limit", 0, `Maximum number of results to return.`)
	flags.PtrVar(cmd.Flags(), &listReq.PageToken, "page-token", `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list SERVICE_PRINCIPAL_ID"
	cmd.Short = `List service principal federation policies.`
	cmd.Long = `List service principal federation policies.

  List account federation policies.

  Arguments:
    SERVICE_PRINCIPAL_ID: The service principal id for the federation policy.`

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
		c, err := sdkgo.NewClient(ctx, a.Config, authentication.NewClient)
		if err != nil {
			return err
		}
		var servicePrincipalIdArg int64
		_, err = fmt.Sscan(args[0], &servicePrincipalIdArg)
		if err != nil {
			return fmt.Errorf("invalid SERVICE_PRINCIPAL_ID: %s", args[0])
		}
		listReq.ServicePrincipalId = &servicePrincipalIdArg

		if listLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listLimit)
		}
		if listLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listLimit)
		}
		items := c.ListServicePrincipalFederationPoliciesIter(sdkgo.WithPaginationUserAgent(ctx), listReq)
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

// start update command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateOverrides []func(
	*cobra.Command,
	*oauth2.UpdateServicePrincipalFederationPolicyRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateModularOverrides []func(
	*cobra.Command,
	*authentication.UpdateServicePrincipalFederationPolicyRequest,
)

func newUpdate() *cobra.Command {
	cmd := &cobra.Command{}

	var updateReq oauth2.UpdateServicePrincipalFederationPolicyRequest
	updateReq.Policy = oauth2.FederationPolicy{}
	var updateJson flags.JsonFlag

	cmd.Flags().Var(&updateJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().StringVar(&updateReq.UpdateMask, "update-mask", updateReq.UpdateMask, `The field mask specifies which fields of the policy to update.`)
	cmd.Flags().StringVar(&updateReq.Policy.Description, "description", updateReq.Policy.Description, `Description of the federation policy.`)
	// TODO: complex arg: oidc_policy

	cmd.Use = "update SERVICE_PRINCIPAL_ID POLICY_ID"
	cmd.Short = `Update service principal federation policy.`
	cmd.Long = `Update service principal federation policy.

  Update account federation policy.

  Arguments:
    SERVICE_PRINCIPAL_ID: The service principal id for the federation policy.
    POLICY_ID: The identifier for the federation policy.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(2)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustAccountClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		a := cmdctx.AccountClient(ctx)

		if cmd.Flags().Changed("json") {
			diags := updateJson.Unmarshal(&updateReq.Policy)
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
		_, err = fmt.Sscan(args[0], &updateReq.ServicePrincipalId)
		if err != nil {
			return fmt.Errorf("invalid SERVICE_PRINCIPAL_ID: %s", args[0])
		}

		updateReq.PolicyId = args[1]

		response, err := a.ServicePrincipalFederationPolicy.Update(ctx, updateReq)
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

// end service ServicePrincipalFederationPolicy
