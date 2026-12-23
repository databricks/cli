// Code generated from OpenAPI specs by Databricks SDK Generator. DO NOT EDIT.

package clean_room_auto_approval_rules

import (
	"context"
	"errors"
	"fmt"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/cli/libs/sdkgo"
	"github.com/databricks/databricks-sdk-go/service/cleanrooms"
	cleanroomsv1 "github.com/databricks/sdk-go/cleanrooms/v1"
	"github.com/spf13/cobra"
)

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var cmdOverrides []func(*cobra.Command)

// Spec declares the command for this service.
var Spec = root.CommandSpec{
	Use:     "clean-room-auto-approval-rules",
	Short:   `*Beta* Clean room auto-approval rules automatically create an approval on your behalf when an asset (e.g.`,
	GroupID: "cleanrooms",
	Build:   buildCommand,
}

func buildCommand(ctx context.Context, cmd *cobra.Command) {
	cmd.Long = `This command is in Beta and may change without notice.

Clean room auto-approval rules automatically create an approval on your behalf
  when an asset (e.g. notebook) meeting specific criteria is shared in a clean
  room.`
	cmd.RunE = root.ReportUnknownSubcommand

	cmd.Annotations = map[string]string{
		"launch_stage":         "PUBLIC_BETA",
		"launch_stage_display": "Beta",
	}

	// Add methods
	cmd.AddCommand(newCreate(ctx))
	cmd.AddCommand(newDelete(ctx))
	cmd.AddCommand(newGet(ctx))
	cmd.AddCommand(newList(ctx))
	cmd.AddCommand(newUpdate())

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
	*cleanrooms.CreateCleanRoomAutoApprovalRuleRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createModularOverrides []func(
	*cobra.Command,
	*cleanroomsv1.CreateCleanRoomAutoApprovalRuleRequest,
)

func newCreate(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "clean-room-auto-approval-rules", newCreateLegacy, newCreateModular)
}

func newCreateLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var createReq cleanrooms.CreateCleanRoomAutoApprovalRuleRequest
	var createJson flags.JsonFlag

	cmd.Flags().Var(&createJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Use = "create CLEAN_ROOM_NAME"
	cmd.Short = `*Beta* Create an auto-approval rule.`
	cmd.Long = `This command is in Beta and may change without notice.

Create an auto-approval rule.

  Create an auto-approval rule owned by the caller's collaborator. The caller
  must own the clean room or have the MANAGE privilege. Auto-approval rules are
  not supported in packaged clean rooms.

  Arguments:
    CLEAN_ROOM_NAME: The name of the clean room this auto-approval rule belongs to.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		if cmd.Flags().Changed("json") {
			diags := createJson.Unmarshal(&createReq)
			if diags.HasError() {
				return diags.Error()
			}
			if len(diags) > 0 {
				err := cmdio.RenderDiagnostics(ctx, diags)
				if err != nil {
					return err
				}
			}
		} else {
			return errors.New("please provide command input in JSON format by specifying the --json flag")
		}
		createReq.CleanRoomName = args[0]

		response, err := w.CleanRoomAutoApprovalRules.Create(ctx, createReq)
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

	var createReq cleanroomsv1.CreateCleanRoomAutoApprovalRuleRequest
	var createJson flags.JsonFlag

	cmd.Flags().Var(&createJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Use = "create CLEAN_ROOM_NAME"
	cmd.Short = `*Beta* Create an auto-approval rule.`
	cmd.Long = `This command is in Beta and may change without notice.

Create an auto-approval rule.

  Create an auto-approval rule owned by the caller's collaborator. The caller
  must own the clean room or have the MANAGE privilege. Auto-approval rules are
  not supported in packaged clean rooms.

  Arguments:
    CLEAN_ROOM_NAME: The name of the clean room this auto-approval rule belongs to.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, cleanroomsv1.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&createJson, &createReq, &climodMapping, "cleanrooms/v1.CreateCleanRoomAutoApprovalRuleRequest")
			if diags.HasError() {
				return diags.Error()
			}
			if len(diags) > 0 {
				err := cmdio.RenderDiagnostics(ctx, diags)
				if err != nil {
					return err
				}
			}
		} else {
			return errors.New("please provide command input in JSON format by specifying the --json flag")
		}
		if createReq.AutoApprovalRule == nil {
			createReq.AutoApprovalRule = &cleanroomsv1.CleanRoomAutoApprovalRule{}
		}
		createReq.AutoApprovalRule.CleanRoomName = &args[0]

		// The classic SDK sends a required field that nothing sets as its zero value.
		// A required message gets an empty one, whose own fields stay unset.
		if createReq.AutoApprovalRule == nil {
			createReq.AutoApprovalRule = new(cleanroomsv1.CleanRoomAutoApprovalRule)
		}

		response, err := c.CreateCleanRoomAutoApprovalRule(ctx, createReq)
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
	*cleanrooms.DeleteCleanRoomAutoApprovalRuleRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteModularOverrides []func(
	*cobra.Command,
	*cleanroomsv1.DeleteCleanRoomAutoApprovalRuleRequest,
)

func newDelete(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "clean-room-auto-approval-rules", newDeleteLegacy, newDeleteModular)
}

func newDeleteLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteReq cleanrooms.DeleteCleanRoomAutoApprovalRuleRequest

	cmd.Use = "delete CLEAN_ROOM_NAME RULE_ID"
	cmd.Short = `*Beta* Delete an auto-approval rule.`
	cmd.Long = `This command is in Beta and may change without notice.

Delete an auto-approval rule.

  Delete an auto-approval rule owned by the caller's collaborator. The caller
  must own the clean room or have the MANAGE privilege.

  Arguments:
    CLEAN_ROOM_NAME: The name identifies the clean room containing the rule.
    RULE_ID: The UUID identifies the auto-approval rule owned by the caller's
      collaborator.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(2)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		deleteReq.CleanRoomName = args[0]
		deleteReq.RuleId = args[1]

		err = w.CleanRoomAutoApprovalRules.Delete(ctx, deleteReq)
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

	var deleteReq cleanroomsv1.DeleteCleanRoomAutoApprovalRuleRequest

	cmd.Use = "delete CLEAN_ROOM_NAME RULE_ID"
	cmd.Short = `*Beta* Delete an auto-approval rule.`
	cmd.Long = `This command is in Beta and may change without notice.

Delete an auto-approval rule.

  Delete an auto-approval rule owned by the caller's collaborator. The caller
  must own the clean room or have the MANAGE privilege.

  Arguments:
    CLEAN_ROOM_NAME: The name identifies the clean room containing the rule.
    RULE_ID: The UUID identifies the auto-approval rule owned by the caller's
      collaborator.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(2)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, cleanroomsv1.NewClient)
		if err != nil {
			return err
		}
		deleteReq.CleanRoomName = &args[0]
		deleteReq.RuleId = &args[1]

		err = c.DeleteCleanRoomAutoApprovalRule(ctx, deleteReq)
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
	*cleanrooms.GetCleanRoomAutoApprovalRuleRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getModularOverrides []func(
	*cobra.Command,
	*cleanroomsv1.GetCleanRoomAutoApprovalRuleRequest,
)

func newGet(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "clean-room-auto-approval-rules", newGetLegacy, newGetModular)
}

func newGetLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var getReq cleanrooms.GetCleanRoomAutoApprovalRuleRequest

	cmd.Use = "get CLEAN_ROOM_NAME RULE_ID"
	cmd.Short = `*Beta* Get an auto-approval rule.`
	cmd.Long = `This command is in Beta and may change without notice.

Get an auto-approval rule.

  Get a auto-approval rule by rule ID

  Arguments:
    CLEAN_ROOM_NAME: The name identifies the clean room containing the rule.
    RULE_ID: The UUID identifies the auto-approval rule owned by the caller's
      collaborator.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(2)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		getReq.CleanRoomName = args[0]
		getReq.RuleId = args[1]

		response, err := w.CleanRoomAutoApprovalRules.Get(ctx, getReq)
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

	var getReq cleanroomsv1.GetCleanRoomAutoApprovalRuleRequest

	cmd.Use = "get CLEAN_ROOM_NAME RULE_ID"
	cmd.Short = `*Beta* Get an auto-approval rule.`
	cmd.Long = `This command is in Beta and may change without notice.

Get an auto-approval rule.

  Get a auto-approval rule by rule ID

  Arguments:
    CLEAN_ROOM_NAME: The name identifies the clean room containing the rule.
    RULE_ID: The UUID identifies the auto-approval rule owned by the caller's
      collaborator.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(2)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, cleanroomsv1.NewClient)
		if err != nil {
			return err
		}
		getReq.CleanRoomName = &args[0]
		getReq.RuleId = &args[1]

		response, err := c.GetCleanRoomAutoApprovalRule(ctx, getReq)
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
	*cleanrooms.ListCleanRoomAutoApprovalRulesRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listModularOverrides []func(
	*cobra.Command,
	*cleanroomsv1.ListCleanRoomAutoApprovalRulesRequest,
)

func newList(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "clean-room-auto-approval-rules", newListLegacy, newListModular)
}

func newListLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var listReq cleanrooms.ListCleanRoomAutoApprovalRulesRequest
	// Registered for all paginated methods. Validated at call time in the
	// method-call template. Paginated list methods never have Wait or LRO
	// branches, so the method-call path is always reached.
	var listLimit int

	cmd.Flags().IntVar(&listReq.PageSize, "page-size", listReq.PageSize, `The value limits the number of rules to return.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listLimit, "limit", 0, `Maximum number of results to return.`)

	// Hidden pagination flags (internal API parameters).
	cmd.Flags().StringVar(&listReq.PageToken, "page-token", listReq.PageToken, `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list CLEAN_ROOM_NAME"
	cmd.Short = `*Beta* List auto-approval rules.`
	cmd.Long = `This command is in Beta and may change without notice.

List auto-approval rules.

  List the auto-approval rules owned by the caller's collaborator in the clean
  room, newest first. Rules owned by other collaborators are not returned.

  Arguments:
    CLEAN_ROOM_NAME: The name identifies the clean room containing the rule.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		listReq.CleanRoomName = args[0]

		response := w.CleanRoomAutoApprovalRules.List(ctx, listReq)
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

	var listReq cleanroomsv1.ListCleanRoomAutoApprovalRulesRequest
	var listLimit int
	flags.PtrVar(cmd.Flags(), &listReq.PageSize, "page-size", `The value limits the number of rules to return.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listLimit, "limit", 0, `Maximum number of results to return.`)
	flags.PtrVar(cmd.Flags(), &listReq.PageToken, "page-token", `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list CLEAN_ROOM_NAME"
	cmd.Short = `*Beta* List auto-approval rules.`
	cmd.Long = `This command is in Beta and may change without notice.

List auto-approval rules.

  List the auto-approval rules owned by the caller's collaborator in the clean
  room, newest first. Rules owned by other collaborators are not returned.

  Arguments:
    CLEAN_ROOM_NAME: The name identifies the clean room containing the rule.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, cleanroomsv1.NewClient)
		if err != nil {
			return err
		}
		listReq.CleanRoomName = &args[0]

		if listLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listLimit)
		}
		if listLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listLimit)
		}
		items := c.ListCleanRoomAutoApprovalRulesIter(sdkgo.WithPaginationUserAgent(ctx), listReq)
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
	*cleanrooms.UpdateCleanRoomAutoApprovalRuleRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateModularOverrides []func(
	*cobra.Command,
	*cleanroomsv1.UpdateCleanRoomAutoApprovalRuleRequest,
)

func newUpdate() *cobra.Command {
	cmd := &cobra.Command{}

	var updateReq cleanrooms.UpdateCleanRoomAutoApprovalRuleRequest
	updateReq.AutoApprovalRule = cleanrooms.CleanRoomAutoApprovalRule{}
	var updateJson flags.JsonFlag

	cmd.Flags().Var(&updateJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().StringVar(&updateReq.AutoApprovalRule.AuthorCollaboratorAlias, "author-collaborator-alias", updateReq.AutoApprovalRule.AuthorCollaboratorAlias, `The alias identifies the notebook author covered by the rule.`)
	cmd.Flags().Var(&updateReq.AutoApprovalRule.AuthorScope, "author-scope", `The scope determines which authors the rule covers. Supported values: [ANY_AUTHOR]`)
	cmd.Flags().StringVar(&updateReq.AutoApprovalRule.CleanRoomName, "clean-room-name", updateReq.AutoApprovalRule.CleanRoomName, `The name of the clean room this auto-approval rule belongs to.`)
	cmd.Flags().StringVar(&updateReq.AutoApprovalRule.RunnerCollaboratorAlias, "runner-collaborator-alias", updateReq.AutoApprovalRule.RunnerCollaboratorAlias, `The alias identifies the single collaborator designated to run matching notebooks.`)

	cmd.Use = "update CLEAN_ROOM_NAME RULE_ID"
	cmd.Short = `*Beta* Update an auto-approval rule.`
	cmd.Long = `This command is in Beta and may change without notice.

Update an auto-approval rule.

  Auto-approval rules are currently immutable. This method returns
  NOT_IMPLEMENTED. To change a rule, delete it and create a new rule.

  Arguments:
    CLEAN_ROOM_NAME: The name of the clean room this auto-approval rule belongs to.
    RULE_ID: A generated UUID identifying the rule.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(2)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		if cmd.Flags().Changed("json") {
			diags := updateJson.Unmarshal(&updateReq.AutoApprovalRule)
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
		updateReq.CleanRoomName = args[0]
		updateReq.RuleId = args[1]

		response, err := w.CleanRoomAutoApprovalRules.Update(ctx, updateReq)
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

// end service CleanRoomAutoApprovalRules
