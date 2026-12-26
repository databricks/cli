// Code generated from OpenAPI specs by Databricks SDK Generator. DO NOT EDIT.

package recipient_federation_policies

import (
	"context"
	"fmt"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/cli/libs/sdkgo"
	"github.com/databricks/databricks-sdk-go/service/sharing"
	sharingv1 "github.com/databricks/sdk-go/sharing/v1"
	"github.com/spf13/cobra"
)

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var cmdOverrides []func(*cobra.Command)

// Spec declares the command for this service.
var Spec = root.CommandSpec{
	Use:     "recipient-federation-policies",
	Short:   `*Public Preview* The Recipient Federation Policies APIs are only applicable in the open sharing model where the recipient object has the authentication type of OIDC_RECIPIENT, enabling data sharing from Databricks to non-Databricks recipients.`,
	GroupID: "sharing",
	Build:   buildCommand,
}

func buildCommand(ctx context.Context, cmd *cobra.Command) {
	cmd.Long = `This command is in Public Preview and may change without notice.

The Recipient Federation Policies APIs are only applicable in the open sharing
  model where the recipient object has the authentication type of
  OIDC_RECIPIENT, enabling data sharing from Databricks to non-Databricks
  recipients. OIDC Token Federation enables secure, secret-less authentication
  for accessing Delta Sharing servers. Users and applications authenticate using
  short-lived OIDC tokens issued by their own Identity Provider (IdP), such as
  Azure Entra ID or Okta, without the need for managing static credentials or
  client secrets. A federation policy defines how non-Databricks recipients
  authenticate using OIDC tokens. It validates the OIDC claims in federated
  tokens and is set at the recipient level. The caller must be the owner of the
  recipient to create or manage a federation policy. Federation policies support
  the following scenarios: - User-to-Machine (U2M) flow: A user accesses Delta
  Shares using their own identity, such as connecting through PowerBI Delta
  Sharing Client. - Machine-to-Machine (M2M) flow: An application accesses Delta
  Shares using its own identity, typically for automation tasks like nightly
  jobs through Python Delta Sharing Client. OIDC Token Federation enables
  fine-grained access control, supports Multi-Factor Authentication (MFA), and
  enhances security by minimizing the risk of credential leakage through the use
  of short-lived, expiring tokens. It is designed for strong identity
  governance, secure cross-platform data sharing, and reduced operational
  overhead for credential management.

  For more information, see
  https://www.databricks.com/blog/announcing-oidc-token-federation-enhanced-delta-sharing-security
  and https://docs.databricks.com/en/delta-sharing/create-recipient-oidc-fed`
	cmd.RunE = root.ReportUnknownSubcommand

	cmd.Annotations = map[string]string{
		"launch_stage":         "PUBLIC_PREVIEW",
		"launch_stage_display": "Public Preview",
	}

	// Add methods
	createCmd := newCreate(ctx)
	root.RegisterGenerateSkeleton[sharing.FederationPolicy](createCmd)
	cmd.AddCommand(createCmd)
	cmd.AddCommand(newDelete(ctx))
	cmd.AddCommand(newGetFederationPolicy(ctx))
	cmd.AddCommand(newList(ctx))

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
	*sharing.CreateFederationPolicyRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createModularOverrides []func(
	*cobra.Command,
	*sharingv1.CreateFederationPolicyRequest,
)

func newCreate(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "recipient-federation-policies", newCreateLegacy, newCreateModular)
}

func newCreateLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var createReq sharing.CreateFederationPolicyRequest
	createReq.Policy = sharing.FederationPolicy{}
	var createJson flags.JsonFlag

	cmd.Flags().Var(&createJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().StringVar(&createReq.Policy.Comment, "comment", createReq.Policy.Comment, `Description of the policy.`)
	cmd.Flags().StringVar(&createReq.Policy.Name, "name", createReq.Policy.Name, `Name of the federation policy.`)
	// TODO: complex arg: oidc_policy

	cmd.Use = "create RECIPIENT_NAME"
	cmd.Short = `*Public Preview* Create recipient federation policy.`
	cmd.Long = `This command is in Public Preview and may change without notice.

Create recipient federation policy.

  Create a federation policy for an OIDC_FEDERATION recipient for sharing data
  from Databricks to non-Databricks recipients. The caller must be the owner of
  the recipient. When sharing data from Databricks to non-Databricks clients,
  you can define a federation policy to authenticate non-Databricks recipients.
  The federation policy validates OIDC claims in federated tokens and is defined
  at the recipient level. This enables secretless sharing clients to
  authenticate using OIDC tokens.

  Supported scenarios for federation policies: 1. **User-to-Machine (U2M) flow**
  (e.g., PowerBI): A user accesses a resource using their own identity. 2.
  **Machine-to-Machine (M2M) flow** (e.g., OAuth App): An OAuth App accesses a
  resource using its own identity, typically for tasks like running nightly
  jobs.

  For an overview, refer to: - Blog post: Overview of feature:
  https://www.databricks.com/blog/announcing-oidc-token-federation-enhanced-delta-sharing-security

  For detailed configuration guides based on your use case: - Creating a
  Federation Policy as a provider:
  https://docs.databricks.com/en/delta-sharing/create-recipient-oidc-fed -
  Configuration and usage for Machine-to-Machine (M2M) applications (e.g.,
  Python Delta Sharing Client):
  https://docs.databricks.com/aws/en/delta-sharing/sharing-over-oidc-m2m -
  Configuration and usage for User-to-Machine (U2M) applications (e.g.,
  PowerBI):
  https://docs.databricks.com/aws/en/delta-sharing/sharing-over-oidc-u2m

  Arguments:
    RECIPIENT_NAME: Name of the recipient. This is the name of the recipient for which the
      policy is being created.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Public Preview"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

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
		createReq.RecipientName = args[0]

		response, err := w.RecipientFederationPolicies.Create(ctx, createReq)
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

	var createReq sharingv1.CreateFederationPolicyRequest
	createReq.Policy = &sharingv1.FederationPolicy{}
	var createJson flags.JsonFlag

	cmd.Flags().Var(&createJson, "json", `either inline JSON string or @path/to/file.json with request body`)
	flags.PtrVar(cmd.Flags(), &createReq.Policy.Comment, "comment", `Description of the policy.`)
	flags.PtrVar(cmd.Flags(), &createReq.Policy.Name, "name", `Name of the federation policy.`)

	cmd.Use = "create RECIPIENT_NAME"
	cmd.Short = `*Public Preview* Create recipient federation policy.`
	cmd.Long = `This command is in Public Preview and may change without notice.

Create recipient federation policy.

  Create a federation policy for an OIDC_FEDERATION recipient for sharing data
  from Databricks to non-Databricks recipients. The caller must be the owner of
  the recipient. When sharing data from Databricks to non-Databricks clients,
  you can define a federation policy to authenticate non-Databricks recipients.
  The federation policy validates OIDC claims in federated tokens and is defined
  at the recipient level. This enables secretless sharing clients to
  authenticate using OIDC tokens.

  Supported scenarios for federation policies: 1. **User-to-Machine (U2M) flow**
  (e.g., PowerBI): A user accesses a resource using their own identity. 2.
  **Machine-to-Machine (M2M) flow** (e.g., OAuth App): An OAuth App accesses a
  resource using its own identity, typically for tasks like running nightly
  jobs.

  For an overview, refer to: - Blog post: Overview of feature:
  https://www.databricks.com/blog/announcing-oidc-token-federation-enhanced-delta-sharing-security

  For detailed configuration guides based on your use case: - Creating a
  Federation Policy as a provider:
  https://docs.databricks.com/en/delta-sharing/create-recipient-oidc-fed -
  Configuration and usage for Machine-to-Machine (M2M) applications (e.g.,
  Python Delta Sharing Client):
  https://docs.databricks.com/aws/en/delta-sharing/sharing-over-oidc-m2m -
  Configuration and usage for User-to-Machine (U2M) applications (e.g.,
  PowerBI):
  https://docs.databricks.com/aws/en/delta-sharing/sharing-over-oidc-u2m

  Arguments:
    RECIPIENT_NAME: Name of the recipient. This is the name of the recipient for which the
      policy is being created.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Public Preview"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, sharingv1.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&createJson, createReq.Policy, &climodMapping, "sharing/v1.FederationPolicy")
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
		createReq.RecipientName = &args[0]

		response, err := c.CreateFederationPolicy(ctx, createReq)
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
	*sharing.DeleteFederationPolicyRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteModularOverrides []func(
	*cobra.Command,
	*sharingv1.DeleteFederationPolicyRequest,
)

func newDelete(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "recipient-federation-policies", newDeleteLegacy, newDeleteModular)
}

func newDeleteLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteReq sharing.DeleteFederationPolicyRequest

	cmd.Use = "delete RECIPIENT_NAME NAME"
	cmd.Short = `*Public Preview* Delete recipient federation policy.`
	cmd.Long = `This command is in Public Preview and may change without notice.

Delete recipient federation policy.

  Deletes an existing federation policy for an OIDC_FEDERATION recipient. The
  caller must be the owner of the recipient.

  Arguments:
    RECIPIENT_NAME: Name of the recipient. This is the name of the recipient for which the
      policy is being deleted.
    NAME: Name of the policy. This is the name of the policy to be deleted.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Public Preview"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(2)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		deleteReq.RecipientName = args[0]
		deleteReq.Name = args[1]

		err = w.RecipientFederationPolicies.Delete(ctx, deleteReq)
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

	var deleteReq sharingv1.DeleteFederationPolicyRequest

	cmd.Use = "delete RECIPIENT_NAME NAME"
	cmd.Short = `*Public Preview* Delete recipient federation policy.`
	cmd.Long = `This command is in Public Preview and may change without notice.

Delete recipient federation policy.

  Deletes an existing federation policy for an OIDC_FEDERATION recipient. The
  caller must be the owner of the recipient.

  Arguments:
    RECIPIENT_NAME: Name of the recipient. This is the name of the recipient for which the
      policy is being deleted.
    NAME: Name of the policy. This is the name of the policy to be deleted.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Public Preview"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(2)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, sharingv1.NewClient)
		if err != nil {
			return err
		}
		deleteReq.RecipientName = &args[0]
		deleteReq.Name = &args[1]

		err = c.DeleteFederationPolicy(ctx, deleteReq)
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

// start get-federation-policy command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getFederationPolicyOverrides []func(
	*cobra.Command,
	*sharing.GetFederationPolicyRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getFederationPolicyModularOverrides []func(
	*cobra.Command,
	*sharingv1.GetFederationPolicyRequest,
)

func newGetFederationPolicy(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "recipient-federation-policies", newGetFederationPolicyLegacy, newGetFederationPolicyModular)
}

func newGetFederationPolicyLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var getFederationPolicyReq sharing.GetFederationPolicyRequest

	cmd.Use = "get-federation-policy RECIPIENT_NAME NAME"
	cmd.Short = `*Public Preview* Get recipient federation policy.`
	cmd.Long = `This command is in Public Preview and may change without notice.

Get recipient federation policy.

  Reads an existing federation policy for an OIDC_FEDERATION recipient for
  sharing data from Databricks to non-Databricks recipients. The caller must
  have read access to the recipient.

  Arguments:
    RECIPIENT_NAME: Name of the recipient. This is the name of the recipient for which the
      policy is being retrieved.
    NAME: Name of the policy. This is the name of the policy to be retrieved.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Public Preview"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(2)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		getFederationPolicyReq.RecipientName = args[0]
		getFederationPolicyReq.Name = args[1]

		response, err := w.RecipientFederationPolicies.GetFederationPolicy(ctx, getFederationPolicyReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getFederationPolicyOverrides {
		fn(cmd, &getFederationPolicyReq)
	}

	return cmd
}

func newGetFederationPolicyModular() *cobra.Command {
	cmd := &cobra.Command{}

	var getFederationPolicyReq sharingv1.GetFederationPolicyRequest

	cmd.Use = "get-federation-policy RECIPIENT_NAME NAME"
	cmd.Short = `*Public Preview* Get recipient federation policy.`
	cmd.Long = `This command is in Public Preview and may change without notice.

Get recipient federation policy.

  Reads an existing federation policy for an OIDC_FEDERATION recipient for
  sharing data from Databricks to non-Databricks recipients. The caller must
  have read access to the recipient.

  Arguments:
    RECIPIENT_NAME: Name of the recipient. This is the name of the recipient for which the
      policy is being retrieved.
    NAME: Name of the policy. This is the name of the policy to be retrieved.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Public Preview"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(2)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, sharingv1.NewClient)
		if err != nil {
			return err
		}
		getFederationPolicyReq.RecipientName = &args[0]
		getFederationPolicyReq.Name = &args[1]

		response, err := c.GetFederationPolicy(ctx, getFederationPolicyReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getFederationPolicyModularOverrides {
		fn(cmd, &getFederationPolicyReq)
	}

	return cmd
}

// start list command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listOverrides []func(
	*cobra.Command,
	*sharing.ListFederationPoliciesRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listModularOverrides []func(
	*cobra.Command,
	*sharingv1.ListFederationPoliciesRequest,
)

func newList(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "recipient-federation-policies", newListLegacy, newListModular)
}

func newListLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var listReq sharing.ListFederationPoliciesRequest
	// Registered for all paginated methods. Validated at call time in the
	// method-call template. Paginated list methods never have Wait or LRO
	// branches, so the method-call path is always reached.
	var listLimit int

	cmd.Flags().IntVar(&listReq.MaxResults, "max-results", listReq.MaxResults, ``)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listLimit, "limit", 0, `Maximum number of results to return.`)

	// Hidden pagination flags (internal API parameters).
	cmd.Flags().StringVar(&listReq.PageToken, "page-token", listReq.PageToken, `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list RECIPIENT_NAME"
	cmd.Short = `*Public Preview* List recipient federation policies.`
	cmd.Long = `This command is in Public Preview and may change without notice.

List recipient federation policies.

  Lists federation policies for an OIDC_FEDERATION recipient for sharing data
  from Databricks to non-Databricks recipients. The caller must have read access
  to the recipient.

  Arguments:
    RECIPIENT_NAME: Name of the recipient. This is the name of the recipient for which the
      policies are being listed.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Public Preview"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		listReq.RecipientName = args[0]

		response := w.RecipientFederationPolicies.List(ctx, listReq)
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

	var listReq sharingv1.ListFederationPoliciesRequest
	var listLimit int
	flags.PtrVar(cmd.Flags(), &listReq.MaxResults, "max-results", ``)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listLimit, "limit", 0, `Maximum number of results to return.`)
	flags.PtrVar(cmd.Flags(), &listReq.PageToken, "page-token", `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list RECIPIENT_NAME"
	cmd.Short = `*Public Preview* List recipient federation policies.`
	cmd.Long = `This command is in Public Preview and may change without notice.

List recipient federation policies.

  Lists federation policies for an OIDC_FEDERATION recipient for sharing data
  from Databricks to non-Databricks recipients. The caller must have read access
  to the recipient.

  Arguments:
    RECIPIENT_NAME: Name of the recipient. This is the name of the recipient for which the
      policies are being listed.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Public Preview"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, sharingv1.NewClient)
		if err != nil {
			return err
		}
		listReq.RecipientName = &args[0]

		if listLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listLimit)
		}
		if listLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listLimit)
		}
		items := c.ListFederationPoliciesIter(sdkgo.WithPaginationUserAgent(ctx), listReq)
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

// end service RecipientFederationPolicies
