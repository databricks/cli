// Code generated from OpenAPI specs by Databricks SDK Generator. DO NOT EDIT.

package genie

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/cli/libs/sdkgo"
	"github.com/databricks/databricks-sdk-go/service/dashboards"
	genie "github.com/databricks/sdk-go/genie/v1"
	"github.com/spf13/cobra"
)

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var cmdOverrides []func(*cobra.Command)

// Spec declares the command for this service.
var Spec = root.CommandSpec{
	Use:     "genie",
	Short:   `Genie provides a no-code experience for business users, powered by AI/BI.`,
	GroupID: "dashboards",
	Build:   buildCommand,
}

func buildCommand(ctx context.Context, cmd *cobra.Command) {
	cmd.Long = `Genie provides a no-code experience for business users, powered by AI/BI.
  Analysts set up spaces that business users can use to ask questions using
  natural language. Genie uses data registered to Unity Catalog and requires at
  least CAN USE permission on a Pro or Serverless SQL warehouse. Also,
  Databricks Assistant must be enabled.`
	cmd.RunE = root.ReportUnknownSubcommand

	cmd.Annotations = map[string]string{
		"launch_stage":         "GA",
		"launch_stage_display": "GA",
	}

	// Add methods
	cmd.AddCommand(newCreateMessage())
	cmd.AddCommand(newCreateMessageComment(ctx))
	cmd.AddCommand(newCreateSpace(ctx))
	cmd.AddCommand(newDeleteConversation(ctx))
	cmd.AddCommand(newDeleteConversationMessage(ctx))
	cmd.AddCommand(newDownloadMessageAttachmentVisualization())
	cmd.AddCommand(newExecuteMessageAttachmentQuery(ctx))
	cmd.AddCommand(newExecuteMessageQuery(ctx))
	cmd.AddCommand(newGenerateDownloadFullQueryResult(ctx))
	cmd.AddCommand(newGenieCancelResponse(ctx))
	cmd.AddCommand(newGenieCreateEvalRun(ctx))
	cmd.AddCommand(newGenieGetEvalResultDetails(ctx))
	cmd.AddCommand(newGenieGetEvalRun(ctx))
	cmd.AddCommand(newGenieListEvalResults(ctx))
	cmd.AddCommand(newGenieListEvalRuns(ctx))
	cmd.AddCommand(newGetDownloadFullQueryResult(ctx))
	cmd.AddCommand(newGetMessage(ctx))
	cmd.AddCommand(newGetMessageAttachmentQueryResult(ctx))
	cmd.AddCommand(newGetMessageQueryResult(ctx))
	cmd.AddCommand(newGetMessageQueryResultByAttachment(ctx))
	cmd.AddCommand(newGetSpace(ctx))
	cmd.AddCommand(newListConversationComments(ctx))
	cmd.AddCommand(newListConversationMessages(ctx))
	cmd.AddCommand(newListConversations(ctx))
	cmd.AddCommand(newListMessageComments(ctx))
	cmd.AddCommand(newListSpaces(ctx))
	cmd.AddCommand(newSendMessageFeedback(ctx))
	cmd.AddCommand(newStartConversation())
	cmd.AddCommand(newTrashSpace(ctx))
	cmd.AddCommand(newUpdateSpace(ctx))

	// Apply optional overrides to this command.
	for _, fn := range cmdOverrides {
		fn(cmd)
	}
}

// start create-message command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createMessageOverrides []func(
	*cobra.Command,
	*dashboards.GenieCreateConversationMessageRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createMessageModularOverrides []func(
	*cobra.Command,
	*genie.GenieCreateConversationMessageRequest,
)

func newCreateMessage() *cobra.Command {
	cmd := &cobra.Command{}

	var createMessageReq dashboards.GenieCreateConversationMessageRequest
	var createMessageJson flags.JsonFlag

	var createMessageSkipWait bool
	var createMessageTimeout time.Duration

	cmd.Flags().BoolVar(&createMessageSkipWait, "no-wait", createMessageSkipWait, `do not wait to reach COMPLETED state`)
	cmd.Flags().DurationVar(&createMessageTimeout, "timeout", 20*time.Minute, `maximum amount of time to reach COMPLETED state`)

	cmd.Flags().Var(&createMessageJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().BoolVar(&createMessageReq.EnableVisualization, "enable-visualization", createMessageReq.EnableVisualization, `Enable visualization generation.`)

	cmd.Use = "create-message SPACE_ID CONVERSATION_ID CONTENT"
	cmd.Short = `Chat mode: Send a message.`
	cmd.Long = `Chat mode: Send a message.

  Sends a new message in a chat-mode
  [conversation](:method:genie/startconversation). The AI response uses all
  previously created messages in the conversation to respond. The message is
  processed asynchronously. Poll [Get a conversation
  message](:method:genie/getmessage) until its status is COMPLETED,
  FAILED, or CANCELLED.

  Arguments:
    SPACE_ID: The ID associated with the Genie space where the conversation is started.
    CONVERSATION_ID: The ID associated with the conversation.
    CONTENT: User message content.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(2)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, provide only SPACE_ID, CONVERSATION_ID as positional arguments. Provide 'content' in your JSON input")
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
			diags := createMessageJson.Unmarshal(&createMessageReq)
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
		createMessageReq.SpaceId = args[0]
		createMessageReq.ConversationId = args[1]
		if !cmd.Flags().Changed("json") {
			createMessageReq.Content = args[2]
		}

		wait, err := w.Genie.CreateMessage(ctx, createMessageReq)
		if err != nil {
			return err
		}
		if createMessageSkipWait {
			return cmdio.Render(ctx, wait.Response)
		}
		sp := cmdio.NewSpinner(ctx)
		info, err := wait.OnProgress(func(i *dashboards.GenieMessage) {
			status := i.Status
			statusMessage := fmt.Sprintf("current status: %s", status)
			sp.Update(statusMessage)
		}).GetWithTimeout(createMessageTimeout)
		sp.Close()
		if err != nil {
			return err
		}
		return cmdio.Render(ctx, info)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createMessageOverrides {
		fn(cmd, &createMessageReq)
	}

	return cmd
}

// start create-message-comment command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createMessageCommentOverrides []func(
	*cobra.Command,
	*dashboards.GenieCreateMessageCommentRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createMessageCommentModularOverrides []func(
	*cobra.Command,
	*genie.GenieCreateMessageCommentRequest,
)

func newCreateMessageComment(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "genie", newCreateMessageCommentLegacy, newCreateMessageCommentModular)
}

func newCreateMessageCommentLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var createMessageCommentReq dashboards.GenieCreateMessageCommentRequest
	var createMessageCommentJson flags.JsonFlag

	cmd.Flags().Var(&createMessageCommentJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Use = "create-message-comment SPACE_ID CONVERSATION_ID MESSAGE_ID CONTENT"
	cmd.Short = `*Public Preview* Add a comment to a message.`
	cmd.Long = `This command is in Public Preview and may change without notice.

Add a comment to a message.

  Create a comment on a conversation message.

  Arguments:
    SPACE_ID: The ID associated with the Genie space.
    CONVERSATION_ID: The ID associated with the conversation.
    MESSAGE_ID: The ID associated with the message.
    CONTENT: Comment text content.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Public Preview"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(3)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, provide only SPACE_ID, CONVERSATION_ID, MESSAGE_ID as positional arguments. Provide 'content' in your JSON input")
			}
			return nil
		}
		check := root.ExactArgs(4)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		if cmd.Flags().Changed("json") {
			diags := createMessageCommentJson.Unmarshal(&createMessageCommentReq)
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
		createMessageCommentReq.SpaceId = args[0]
		createMessageCommentReq.ConversationId = args[1]
		createMessageCommentReq.MessageId = args[2]
		if !cmd.Flags().Changed("json") {
			createMessageCommentReq.Content = args[3]
		}

		response, err := w.Genie.CreateMessageComment(ctx, createMessageCommentReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createMessageCommentOverrides {
		fn(cmd, &createMessageCommentReq)
	}

	return cmd
}

func newCreateMessageCommentModular() *cobra.Command {
	cmd := &cobra.Command{}

	var createMessageCommentReq genie.GenieCreateMessageCommentRequest
	var createMessageCommentJson flags.JsonFlag

	cmd.Flags().Var(&createMessageCommentJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Use = "create-message-comment SPACE_ID CONVERSATION_ID MESSAGE_ID CONTENT"
	cmd.Short = `*Public Preview* Add a comment to a message.`
	cmd.Long = `This command is in Public Preview and may change without notice.

Add a comment to a message.

  Create a comment on a conversation message.

  Arguments:
    SPACE_ID: The ID associated with the Genie space.
    CONVERSATION_ID: The ID associated with the conversation.
    MESSAGE_ID: The ID associated with the message.
    CONTENT: Comment text content.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Public Preview"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(3)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, provide only SPACE_ID, CONVERSATION_ID, MESSAGE_ID as positional arguments. Provide 'content' in your JSON input")
			}
			return nil
		}
		check := root.ExactArgs(4)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, genie.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&createMessageCommentJson, &createMessageCommentReq, &climodMapping, "genie/v1.GenieCreateMessageCommentRequest")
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
		createMessageCommentReq.SpaceId = &args[0]
		createMessageCommentReq.ConversationId = &args[1]
		createMessageCommentReq.MessageId = &args[2]
		if !cmd.Flags().Changed("json") {
			createMessageCommentReq.Content = &args[3]
		}

		// The classic SDK sends a required field that nothing sets as its zero value.
		if createMessageCommentReq.Content == nil {
			createMessageCommentReq.Content = new(string)
		}

		response, err := c.GenieCreateMessageComment(ctx, createMessageCommentReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createMessageCommentModularOverrides {
		fn(cmd, &createMessageCommentReq)
	}

	return cmd
}

// start create-space command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createSpaceOverrides []func(
	*cobra.Command,
	*dashboards.GenieCreateSpaceRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createSpaceModularOverrides []func(
	*cobra.Command,
	*genie.GenieCreateSpaceRequest,
)

func newCreateSpace(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "genie", newCreateSpaceLegacy, newCreateSpaceModular)
}

func newCreateSpaceLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var createSpaceReq dashboards.GenieCreateSpaceRequest
	var createSpaceJson flags.JsonFlag

	cmd.Flags().Var(&createSpaceJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().StringVar(&createSpaceReq.Description, "description", createSpaceReq.Description, `Description of the space, up to 16384 bytes.`)
	cmd.Flags().StringVar(&createSpaceReq.ParentPath, "parent-path", createSpaceReq.ParentPath, `Path of the workspace folder in which to create the space.`)
	cmd.Flags().StringVar(&createSpaceReq.Title, "title", createSpaceReq.Title, `Display name of the new space.`)

	cmd.Use = "create-space WAREHOUSE_ID SERIALIZED_SPACE"
	cmd.Short = `Create a Genie space.`
	cmd.Long = `Create a Genie space.

  Creates a Genie space from a serialized payload.

  Arguments:
    WAREHOUSE_ID: ID of the SQL warehouse that runs the queries Genie generates for the
      space, as a 16-character hexadecimal string.
    SERIALIZED_SPACE: Configuration of the new space as a JSON string. The configuration must
      include at least one table, metric view, volume, MCP connection, or
      sub-agent data source. To copy an existing space, use the value that [Get
      Genie Space](:method:genie/getspace) returns when
      include_serialized_space is true. For the JSON format and its validation
      rules, see
      https://docs.databricks.com/aws/en/genie-agents/conversation-api.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(0)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, no positional arguments are allowed. Provide 'warehouse_id', 'serialized_space' in your JSON input")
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
			diags := createSpaceJson.Unmarshal(&createSpaceReq)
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
			createSpaceReq.WarehouseId = args[0]
		}
		if !cmd.Flags().Changed("json") {
			createSpaceReq.SerializedSpace = args[1]
		}

		response, err := w.Genie.CreateSpace(ctx, createSpaceReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createSpaceOverrides {
		fn(cmd, &createSpaceReq)
	}

	return cmd
}

func newCreateSpaceModular() *cobra.Command {
	cmd := &cobra.Command{}

	var createSpaceReq genie.GenieCreateSpaceRequest
	var createSpaceJson flags.JsonFlag

	cmd.Flags().Var(&createSpaceJson, "json", `either inline JSON string or @path/to/file.json with request body`)
	flags.PtrVar(cmd.Flags(), &createSpaceReq.Description, "description", `Description of the space, up to 16384 bytes.`)
	flags.PtrVar(cmd.Flags(), &createSpaceReq.ParentPath, "parent-path", `Path of the workspace folder in which to create the space.`)
	flags.PtrVar(cmd.Flags(), &createSpaceReq.Title, "title", `Display name of the new space.`)

	cmd.Use = "create-space WAREHOUSE_ID SERIALIZED_SPACE"
	cmd.Short = `Create a Genie space.`
	cmd.Long = `Create a Genie space.

  Creates a Genie space from a serialized payload.

  Arguments:
    WAREHOUSE_ID: ID of the SQL warehouse that runs the queries Genie generates for the
      space, as a 16-character hexadecimal string.
    SERIALIZED_SPACE: Configuration of the new space as a JSON string. The configuration must
      include at least one table, metric view, volume, MCP connection, or
      sub-agent data source. To copy an existing space, use the value that [Get
      Genie Space](:method:genie/getspace) returns when
      include_serialized_space is true. For the JSON format and its validation
      rules, see
      https://docs.databricks.com/aws/en/genie-agents/conversation-api.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(0)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, no positional arguments are allowed. Provide 'warehouse_id', 'serialized_space' in your JSON input")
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
		c, err := sdkgo.NewClient(ctx, w.Config, genie.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&createSpaceJson, &createSpaceReq, &climodMapping, "genie/v1.GenieCreateSpaceRequest")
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
			createSpaceReq.WarehouseId = &args[0]
		}
		if !cmd.Flags().Changed("json") {
			createSpaceReq.SerializedSpace = &args[1]
		}

		// The classic SDK sends a required field that nothing sets as its zero value.
		if createSpaceReq.SerializedSpace == nil {
			createSpaceReq.SerializedSpace = new(string)
		}
		if createSpaceReq.WarehouseId == nil {
			createSpaceReq.WarehouseId = new(string)
		}

		response, err := c.CreateSpace(ctx, createSpaceReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createSpaceModularOverrides {
		fn(cmd, &createSpaceReq)
	}

	return cmd
}

// start delete-conversation command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteConversationOverrides []func(
	*cobra.Command,
	*dashboards.GenieDeleteConversationRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteConversationModularOverrides []func(
	*cobra.Command,
	*genie.GenieDeleteConversationRequest,
)

func newDeleteConversation(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "genie", newDeleteConversationLegacy, newDeleteConversationModular)
}

func newDeleteConversationLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteConversationReq dashboards.GenieDeleteConversationRequest

	cmd.Use = "delete-conversation SPACE_ID CONVERSATION_ID"
	cmd.Short = `Delete a conversation.`
	cmd.Long = `Delete a conversation.

  Deletes a conversation and all of its messages. Users can delete their own
  conversations. Deleting another user's conversation requires at least CAN
  MANAGE permission on the space.

  Arguments:
    SPACE_ID: The ID associated with the Genie space where the conversation is located.
    CONVERSATION_ID: The ID of the conversation to delete.`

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

		deleteConversationReq.SpaceId = args[0]
		deleteConversationReq.ConversationId = args[1]

		err = w.Genie.DeleteConversation(ctx, deleteConversationReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteConversationOverrides {
		fn(cmd, &deleteConversationReq)
	}

	return cmd
}

func newDeleteConversationModular() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteConversationReq genie.GenieDeleteConversationRequest

	cmd.Use = "delete-conversation SPACE_ID CONVERSATION_ID"
	cmd.Short = `Delete a conversation.`
	cmd.Long = `Delete a conversation.

  Deletes a conversation and all of its messages. Users can delete their own
  conversations. Deleting another user's conversation requires at least CAN
  MANAGE permission on the space.

  Arguments:
    SPACE_ID: The ID associated with the Genie space where the conversation is located.
    CONVERSATION_ID: The ID of the conversation to delete.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, genie.NewClient)
		if err != nil {
			return err
		}
		deleteConversationReq.SpaceId = &args[0]
		deleteConversationReq.ConversationId = &args[1]

		err = c.GenieDeleteConversation(ctx, deleteConversationReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteConversationModularOverrides {
		fn(cmd, &deleteConversationReq)
	}

	return cmd
}

// start delete-conversation-message command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteConversationMessageOverrides []func(
	*cobra.Command,
	*dashboards.GenieDeleteConversationMessageRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteConversationMessageModularOverrides []func(
	*cobra.Command,
	*genie.GenieDeleteConversationMessageRequest,
)

func newDeleteConversationMessage(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "genie", newDeleteConversationMessageLegacy, newDeleteConversationMessageModular)
}

func newDeleteConversationMessageLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteConversationMessageReq dashboards.GenieDeleteConversationMessageRequest

	cmd.Use = "delete-conversation-message SPACE_ID CONVERSATION_ID MESSAGE_ID"
	cmd.Short = `Delete a conversation message.`
	cmd.Long = `Delete a conversation message.

  Arguments:
    SPACE_ID: The ID associated with the Genie space where the message is located.
    CONVERSATION_ID: The ID associated with the conversation.
    MESSAGE_ID: The ID associated with the message to delete.`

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

		deleteConversationMessageReq.SpaceId = args[0]
		deleteConversationMessageReq.ConversationId = args[1]
		deleteConversationMessageReq.MessageId = args[2]

		err = w.Genie.DeleteConversationMessage(ctx, deleteConversationMessageReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteConversationMessageOverrides {
		fn(cmd, &deleteConversationMessageReq)
	}

	return cmd
}

func newDeleteConversationMessageModular() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteConversationMessageReq genie.GenieDeleteConversationMessageRequest

	cmd.Use = "delete-conversation-message SPACE_ID CONVERSATION_ID MESSAGE_ID"
	cmd.Short = `Delete a conversation message.`
	cmd.Long = `Delete a conversation message.

  Arguments:
    SPACE_ID: The ID associated with the Genie space where the message is located.
    CONVERSATION_ID: The ID associated with the conversation.
    MESSAGE_ID: The ID associated with the message to delete.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, genie.NewClient)
		if err != nil {
			return err
		}
		deleteConversationMessageReq.SpaceId = &args[0]
		deleteConversationMessageReq.ConversationId = &args[1]
		deleteConversationMessageReq.MessageId = &args[2]

		err = c.GenieDeleteConversationMessage(ctx, deleteConversationMessageReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteConversationMessageModularOverrides {
		fn(cmd, &deleteConversationMessageReq)
	}

	return cmd
}

// start download-message-attachment-visualization command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var downloadMessageAttachmentVisualizationOverrides []func(
	*cobra.Command,
	*dashboards.DownloadMessageAttachmentVisualizationRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var downloadMessageAttachmentVisualizationModularOverrides []func(
	*cobra.Command,
	*genie.DownloadMessageAttachmentVisualizationRequest,
)

func newDownloadMessageAttachmentVisualization() *cobra.Command {
	cmd := &cobra.Command{}

	var downloadMessageAttachmentVisualizationReq dashboards.DownloadMessageAttachmentVisualizationRequest

	cmd.Use = "download-message-attachment-visualization NAME"
	cmd.Short = `Download an attachment visualization.`
	cmd.Long = `Download an attachment visualization.

  Download a rendered image of a message visualization attachment. The response
  body is the raw PNG image, not a JSON payload. This is only available if the
  attachment is a visualization and the message status is COMPLETED.

  Arguments:
    NAME: The resource name of the attachment to render, in the format
      spaces/{space_id}/conversations/{conversation_id}/messages/{message_id}/attachments/{attachment_id}.`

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

		downloadMessageAttachmentVisualizationReq.Name = args[0]

		response, err := w.Genie.DownloadMessageAttachmentVisualization(ctx, downloadMessageAttachmentVisualizationReq)
		if err != nil {
			return err
		}

		defer response.Contents.Close()
		return cmdio.Render(ctx, response.Contents)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range downloadMessageAttachmentVisualizationOverrides {
		fn(cmd, &downloadMessageAttachmentVisualizationReq)
	}

	return cmd
}

// start execute-message-attachment-query command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var executeMessageAttachmentQueryOverrides []func(
	*cobra.Command,
	*dashboards.GenieExecuteMessageAttachmentQueryRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var executeMessageAttachmentQueryModularOverrides []func(
	*cobra.Command,
	*genie.GenieExecuteMessageAttachmentQueryRequest,
)

func newExecuteMessageAttachmentQuery(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "genie", newExecuteMessageAttachmentQueryLegacy, newExecuteMessageAttachmentQueryModular)
}

func newExecuteMessageAttachmentQueryLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var executeMessageAttachmentQueryReq dashboards.GenieExecuteMessageAttachmentQueryRequest

	cmd.Use = "execute-message-attachment-query SPACE_ID CONVERSATION_ID MESSAGE_ID ATTACHMENT_ID"
	cmd.Short = `Execute an attachment SQL query.`
	cmd.Long = `Execute an attachment SQL query.

  Execute the SQL for a message query attachment. Use this API when the query
  attachment has expired and needs to be re-executed.

  Arguments:
    SPACE_ID: Genie space ID
    CONVERSATION_ID: Conversation ID
    MESSAGE_ID: Message ID
    ATTACHMENT_ID: Attachment ID`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(4)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		executeMessageAttachmentQueryReq.SpaceId = args[0]
		executeMessageAttachmentQueryReq.ConversationId = args[1]
		executeMessageAttachmentQueryReq.MessageId = args[2]
		executeMessageAttachmentQueryReq.AttachmentId = args[3]

		response, err := w.Genie.ExecuteMessageAttachmentQuery(ctx, executeMessageAttachmentQueryReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range executeMessageAttachmentQueryOverrides {
		fn(cmd, &executeMessageAttachmentQueryReq)
	}

	return cmd
}

func newExecuteMessageAttachmentQueryModular() *cobra.Command {
	cmd := &cobra.Command{}

	var executeMessageAttachmentQueryReq genie.GenieExecuteMessageAttachmentQueryRequest

	cmd.Use = "execute-message-attachment-query SPACE_ID CONVERSATION_ID MESSAGE_ID ATTACHMENT_ID"
	cmd.Short = `Execute an attachment SQL query.`
	cmd.Long = `Execute an attachment SQL query.

  Execute the SQL for a message query attachment. Use this API when the query
  attachment has expired and needs to be re-executed.

  Arguments:
    SPACE_ID: Genie space ID
    CONVERSATION_ID: Conversation ID
    MESSAGE_ID: Message ID
    ATTACHMENT_ID: Attachment ID`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(4)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, genie.NewClient)
		if err != nil {
			return err
		}
		executeMessageAttachmentQueryReq.SpaceId = &args[0]
		executeMessageAttachmentQueryReq.ConversationId = &args[1]
		executeMessageAttachmentQueryReq.MessageId = &args[2]
		executeMessageAttachmentQueryReq.AttachmentId = &args[3]

		response, err := c.GenieExecuteMessageAttachmentQuery(ctx, executeMessageAttachmentQueryReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range executeMessageAttachmentQueryModularOverrides {
		fn(cmd, &executeMessageAttachmentQueryReq)
	}

	return cmd
}

// start execute-message-query command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var executeMessageQueryOverrides []func(
	*cobra.Command,
	*dashboards.GenieExecuteMessageQueryRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var executeMessageQueryModularOverrides []func(
	*cobra.Command,
	*genie.GenieExecuteMessageQueryRequest,
)

func newExecuteMessageQuery(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "genie", newExecuteMessageQueryLegacy, newExecuteMessageQueryModular)
}

func newExecuteMessageQueryLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var executeMessageQueryReq dashboards.GenieExecuteMessageQueryRequest

	cmd.Use = "execute-message-query SPACE_ID CONVERSATION_ID MESSAGE_ID"
	cmd.Short = `[Deprecated] Execute SQL query in a conversation message.`
	cmd.Long = `[Deprecated] Execute SQL query in a conversation message.

  DEPRECATED: Use [Execute Message Attachment
  Query](:method:genie/executemessageattachmentquery) instead.

  Arguments:
    SPACE_ID: Genie space ID
    CONVERSATION_ID: Conversation ID
    MESSAGE_ID: Message ID`

	// This command is being previewed; hide from help output.
	cmd.Hidden = true

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PRIVATE_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Private Preview"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(3)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		executeMessageQueryReq.SpaceId = args[0]
		executeMessageQueryReq.ConversationId = args[1]
		executeMessageQueryReq.MessageId = args[2]

		response, err := w.Genie.ExecuteMessageQuery(ctx, executeMessageQueryReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range executeMessageQueryOverrides {
		fn(cmd, &executeMessageQueryReq)
	}

	return cmd
}

func newExecuteMessageQueryModular() *cobra.Command {
	cmd := &cobra.Command{}

	var executeMessageQueryReq genie.GenieExecuteMessageQueryRequest

	cmd.Use = "execute-message-query SPACE_ID CONVERSATION_ID MESSAGE_ID"
	cmd.Short = `[Deprecated] Execute SQL query in a conversation message.`
	cmd.Long = `[Deprecated] Execute SQL query in a conversation message.

  DEPRECATED: Use [Execute Message Attachment
  Query](:method:genie/executemessageattachmentquery) instead.

  Arguments:
    SPACE_ID: Genie space ID
    CONVERSATION_ID: Conversation ID
    MESSAGE_ID: Message ID`

	// This command is being previewed; hide from help output.
	cmd.Hidden = true

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PRIVATE_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Private Preview"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(3)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, genie.NewClient)
		if err != nil {
			return err
		}
		executeMessageQueryReq.SpaceId = &args[0]
		executeMessageQueryReq.ConversationId = &args[1]
		executeMessageQueryReq.MessageId = &args[2]

		response, err := c.GenieExecuteMessageQuery(ctx, executeMessageQueryReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range executeMessageQueryModularOverrides {
		fn(cmd, &executeMessageQueryReq)
	}

	return cmd
}

// start generate-download-full-query-result command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var generateDownloadFullQueryResultOverrides []func(
	*cobra.Command,
	*dashboards.GenieGenerateDownloadFullQueryResultRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var generateDownloadFullQueryResultModularOverrides []func(
	*cobra.Command,
	*genie.GenieGenerateDownloadFullQueryResultRequest,
)

func newGenerateDownloadFullQueryResult(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "genie", newGenerateDownloadFullQueryResultLegacy, newGenerateDownloadFullQueryResultModular)
}

func newGenerateDownloadFullQueryResultLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var generateDownloadFullQueryResultReq dashboards.GenieGenerateDownloadFullQueryResultRequest

	cmd.Use = "generate-download-full-query-result SPACE_ID CONVERSATION_ID MESSAGE_ID ATTACHMENT_ID"
	cmd.Short = `Start a full query-result download.`
	cmd.Long = `Start a full query-result download.

  Initiates a new SQL execution and returns a download_id and
  download_id_signature that you can use to track the progress of the
  download. The query result is stored in an external link and can be retrieved
  using the [Get Download Full Query
  Result](:method:genie/getdownloadfullqueryresult) API. Both download_id and
  download_id_signature must be provided when calling the Get endpoint.

  ----

  ### **Warning: Databricks strongly recommends that you protect the URLs that
  are returned by the EXTERNAL_LINKS disposition.**

  When you use the EXTERNAL_LINKS disposition, a short-lived cloud-storage URL
  is generated to download the results. The URL contains temporary access
  credentials, so protect it and do not set an Authorization header in the
  download request.

  See [Execute Statement](:method:statementexecution/executestatement) for more
  details.

  ----

  Arguments:
    SPACE_ID: Genie space ID
    CONVERSATION_ID: Conversation ID
    MESSAGE_ID: Message ID
    ATTACHMENT_ID: Attachment ID`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(4)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		generateDownloadFullQueryResultReq.SpaceId = args[0]
		generateDownloadFullQueryResultReq.ConversationId = args[1]
		generateDownloadFullQueryResultReq.MessageId = args[2]
		generateDownloadFullQueryResultReq.AttachmentId = args[3]

		response, err := w.Genie.GenerateDownloadFullQueryResult(ctx, generateDownloadFullQueryResultReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range generateDownloadFullQueryResultOverrides {
		fn(cmd, &generateDownloadFullQueryResultReq)
	}

	return cmd
}

func newGenerateDownloadFullQueryResultModular() *cobra.Command {
	cmd := &cobra.Command{}

	var generateDownloadFullQueryResultReq genie.GenieGenerateDownloadFullQueryResultRequest

	cmd.Use = "generate-download-full-query-result SPACE_ID CONVERSATION_ID MESSAGE_ID ATTACHMENT_ID"
	cmd.Short = `Start a full query-result download.`
	cmd.Long = `Start a full query-result download.

  Initiates a new SQL execution and returns a download_id and
  download_id_signature that you can use to track the progress of the
  download. The query result is stored in an external link and can be retrieved
  using the [Get Download Full Query
  Result](:method:genie/getdownloadfullqueryresult) API. Both download_id and
  download_id_signature must be provided when calling the Get endpoint.

  ----

  ### **Warning: Databricks strongly recommends that you protect the URLs that
  are returned by the EXTERNAL_LINKS disposition.**

  When you use the EXTERNAL_LINKS disposition, a short-lived cloud-storage URL
  is generated to download the results. The URL contains temporary access
  credentials, so protect it and do not set an Authorization header in the
  download request.

  See [Execute Statement](:method:statementexecution/executestatement) for more
  details.

  ----

  Arguments:
    SPACE_ID: Genie space ID
    CONVERSATION_ID: Conversation ID
    MESSAGE_ID: Message ID
    ATTACHMENT_ID: Attachment ID`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(4)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, genie.NewClient)
		if err != nil {
			return err
		}
		generateDownloadFullQueryResultReq.SpaceId = &args[0]
		generateDownloadFullQueryResultReq.ConversationId = &args[1]
		generateDownloadFullQueryResultReq.MessageId = &args[2]
		generateDownloadFullQueryResultReq.AttachmentId = &args[3]

		response, err := c.GenieGenerateDownloadFullQueryResult(ctx, generateDownloadFullQueryResultReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range generateDownloadFullQueryResultModularOverrides {
		fn(cmd, &generateDownloadFullQueryResultReq)
	}

	return cmd
}

// start genie-cancel-response command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var genieCancelResponseOverrides []func(
	*cobra.Command,
	*dashboards.GenieCancelResponseRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var genieCancelResponseModularOverrides []func(
	*cobra.Command,
	*genie.GenieCancelResponseRequest,
)

func newGenieCancelResponse(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "genie", newGenieCancelResponseLegacy, newGenieCancelResponseModular)
}

func newGenieCancelResponseLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var genieCancelResponseReq dashboards.GenieCancelResponseRequest

	cmd.Use = "genie-cancel-response AGENT_ID CONVERSATION_ID RESPONSE_ID"
	cmd.Short = `Agent mode: Cancel a response.`
	cmd.Long = `Agent mode: Cancel a response.

  Cancels an in-flight agent-mode response. response_id is the id returned in
  the response.created event from the agent-mode responses endpoint. The
  response stops at the next agent boundary and its terminal state is returned.

  Arguments:
    AGENT_ID: The ID of the Genie agent (synonymous with the Genie space ID).
    CONVERSATION_ID: The ID of the conversation containing the response.
    RESPONSE_ID: The ID of the response to cancel (the id from the response.created
      event).`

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

		genieCancelResponseReq.AgentId = args[0]
		genieCancelResponseReq.ConversationId = args[1]
		genieCancelResponseReq.ResponseId = args[2]

		response, err := w.Genie.GenieCancelResponse(ctx, genieCancelResponseReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range genieCancelResponseOverrides {
		fn(cmd, &genieCancelResponseReq)
	}

	return cmd
}

func newGenieCancelResponseModular() *cobra.Command {
	cmd := &cobra.Command{}

	var genieCancelResponseReq genie.GenieCancelResponseRequest

	cmd.Use = "genie-cancel-response AGENT_ID CONVERSATION_ID RESPONSE_ID"
	cmd.Short = `Agent mode: Cancel a response.`
	cmd.Long = `Agent mode: Cancel a response.

  Cancels an in-flight agent-mode response. response_id is the id returned in
  the response.created event from the agent-mode responses endpoint. The
  response stops at the next agent boundary and its terminal state is returned.

  Arguments:
    AGENT_ID: The ID of the Genie agent (synonymous with the Genie space ID).
    CONVERSATION_ID: The ID of the conversation containing the response.
    RESPONSE_ID: The ID of the response to cancel (the id from the response.created
      event).`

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
		c, err := sdkgo.NewClient(ctx, w.Config, genie.NewClient)
		if err != nil {
			return err
		}
		genieCancelResponseReq.AgentId = &args[0]
		genieCancelResponseReq.ConversationId = &args[1]
		genieCancelResponseReq.ResponseId = &args[2]

		response, err := c.GenieCancelResponse(ctx, genieCancelResponseReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range genieCancelResponseModularOverrides {
		fn(cmd, &genieCancelResponseReq)
	}

	return cmd
}

// start genie-create-eval-run command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var genieCreateEvalRunOverrides []func(
	*cobra.Command,
	*dashboards.GenieCreateEvalRunRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var genieCreateEvalRunModularOverrides []func(
	*cobra.Command,
	*genie.GenieCreateEvalRunRequest,
)

func newGenieCreateEvalRun(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "genie", newGenieCreateEvalRunLegacy, newGenieCreateEvalRunModular)
}

func newGenieCreateEvalRunLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var genieCreateEvalRunReq dashboards.GenieCreateEvalRunRequest
	var genieCreateEvalRunJson flags.JsonFlag

	cmd.Flags().Var(&genieCreateEvalRunJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	// TODO: array: benchmark_question_ids

	cmd.Use = "genie-create-eval-run SPACE_ID"
	cmd.Short = `*Beta* Start a benchmark evaluation run.`
	cmd.Long = `This command is in Beta and may change without notice.

Start a benchmark evaluation run.

  Starts a benchmark evaluation run that asks Genie each selected benchmark
  question in a Genie space and compares every response with the benchmark SQL.
  The run executes asynchronously: the response is the new run with its current
  status. If it is still running, poll with the get method until the status is
  terminal.

  Arguments:
    SPACE_ID: The ID associated with the Genie space where the evaluations will be
      executed.`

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
			diags := genieCreateEvalRunJson.Unmarshal(&genieCreateEvalRunReq)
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
		genieCreateEvalRunReq.SpaceId = args[0]

		response, err := w.Genie.GenieCreateEvalRun(ctx, genieCreateEvalRunReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range genieCreateEvalRunOverrides {
		fn(cmd, &genieCreateEvalRunReq)
	}

	return cmd
}

func newGenieCreateEvalRunModular() *cobra.Command {
	cmd := &cobra.Command{}

	var genieCreateEvalRunReq genie.GenieCreateEvalRunRequest
	var genieCreateEvalRunJson flags.JsonFlag

	cmd.Flags().Var(&genieCreateEvalRunJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Use = "genie-create-eval-run SPACE_ID"
	cmd.Short = `*Beta* Start a benchmark evaluation run.`
	cmd.Long = `This command is in Beta and may change without notice.

Start a benchmark evaluation run.

  Starts a benchmark evaluation run that asks Genie each selected benchmark
  question in a Genie space and compares every response with the benchmark SQL.
  The run executes asynchronously: the response is the new run with its current
  status. If it is still running, poll with the get method until the status is
  terminal.

  Arguments:
    SPACE_ID: The ID associated with the Genie space where the evaluations will be
      executed.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, genie.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&genieCreateEvalRunJson, &genieCreateEvalRunReq, &climodMapping, "genie/v1.GenieCreateEvalRunRequest")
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
		genieCreateEvalRunReq.SpaceId = &args[0]

		response, err := c.GenieCreateEvalRun(ctx, genieCreateEvalRunReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range genieCreateEvalRunModularOverrides {
		fn(cmd, &genieCreateEvalRunReq)
	}

	return cmd
}

// start genie-get-eval-result-details command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var genieGetEvalResultDetailsOverrides []func(
	*cobra.Command,
	*dashboards.GenieGetEvalResultDetailsRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var genieGetEvalResultDetailsModularOverrides []func(
	*cobra.Command,
	*genie.GenieGetEvalResultDetailsRequest,
)

func newGenieGetEvalResultDetails(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "genie", newGenieGetEvalResultDetailsLegacy, newGenieGetEvalResultDetailsModular)
}

func newGenieGetEvalResultDetailsLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var genieGetEvalResultDetailsReq dashboards.GenieGetEvalResultDetailsRequest

	cmd.Use = "genie-get-eval-result-details SPACE_ID EVAL_RUN_ID RESULT_ID"
	cmd.Short = `*Beta* Get benchmark evaluation result details.`
	cmd.Long = `This command is in Beta and may change without notice.

Get benchmark evaluation result details.

  Gets the full result for one benchmark question in an evaluation run: its
  assessment and the reasons for it, Genie's response with the SQL execution
  result, and the expected response from the benchmark. The result must belong
  to the given run.

  Arguments:
    SPACE_ID: The ID associated with the Genie space where the evaluation run is
      located.
    EVAL_RUN_ID: The unique identifier for the evaluation run.
    RESULT_ID: The unique identifier for the evaluation result.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(3)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		genieGetEvalResultDetailsReq.SpaceId = args[0]
		genieGetEvalResultDetailsReq.EvalRunId = args[1]
		genieGetEvalResultDetailsReq.ResultId = args[2]

		response, err := w.Genie.GenieGetEvalResultDetails(ctx, genieGetEvalResultDetailsReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range genieGetEvalResultDetailsOverrides {
		fn(cmd, &genieGetEvalResultDetailsReq)
	}

	return cmd
}

func newGenieGetEvalResultDetailsModular() *cobra.Command {
	cmd := &cobra.Command{}

	var genieGetEvalResultDetailsReq genie.GenieGetEvalResultDetailsRequest

	cmd.Use = "genie-get-eval-result-details SPACE_ID EVAL_RUN_ID RESULT_ID"
	cmd.Short = `*Beta* Get benchmark evaluation result details.`
	cmd.Long = `This command is in Beta and may change without notice.

Get benchmark evaluation result details.

  Gets the full result for one benchmark question in an evaluation run: its
  assessment and the reasons for it, Genie's response with the SQL execution
  result, and the expected response from the benchmark. The result must belong
  to the given run.

  Arguments:
    SPACE_ID: The ID associated with the Genie space where the evaluation run is
      located.
    EVAL_RUN_ID: The unique identifier for the evaluation run.
    RESULT_ID: The unique identifier for the evaluation result.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(3)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, genie.NewClient)
		if err != nil {
			return err
		}
		genieGetEvalResultDetailsReq.SpaceId = &args[0]
		genieGetEvalResultDetailsReq.EvalRunId = &args[1]
		genieGetEvalResultDetailsReq.ResultId = &args[2]

		response, err := c.GenieGetEvalResultDetails(ctx, genieGetEvalResultDetailsReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range genieGetEvalResultDetailsModularOverrides {
		fn(cmd, &genieGetEvalResultDetailsReq)
	}

	return cmd
}

// start genie-get-eval-run command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var genieGetEvalRunOverrides []func(
	*cobra.Command,
	*dashboards.GenieGetEvalRunRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var genieGetEvalRunModularOverrides []func(
	*cobra.Command,
	*genie.GenieGetEvalRunRequest,
)

func newGenieGetEvalRun(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "genie", newGenieGetEvalRunLegacy, newGenieGetEvalRunModular)
}

func newGenieGetEvalRunLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var genieGetEvalRunReq dashboards.GenieGetEvalRunRequest

	cmd.Use = "genie-get-eval-run SPACE_ID EVAL_RUN_ID"
	cmd.Short = `*Beta* Get a benchmark evaluation run.`
	cmd.Long = `This command is in Beta and may change without notice.

Get a benchmark evaluation run.

  Gets the current status and summary counts of a benchmark evaluation run. Poll
  this method until eval_run_status is terminal: DONE, EVALUATION_CANCELLED or
  EVALUATION_TIMEOUT.

  Arguments:
    SPACE_ID: The ID associated with the Genie space where the evaluation run is
      located.
    EVAL_RUN_ID: The ID of the evaluation run, as returned when the run was created.`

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

		genieGetEvalRunReq.SpaceId = args[0]
		genieGetEvalRunReq.EvalRunId = args[1]

		response, err := w.Genie.GenieGetEvalRun(ctx, genieGetEvalRunReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range genieGetEvalRunOverrides {
		fn(cmd, &genieGetEvalRunReq)
	}

	return cmd
}

func newGenieGetEvalRunModular() *cobra.Command {
	cmd := &cobra.Command{}

	var genieGetEvalRunReq genie.GenieGetEvalRunRequest

	cmd.Use = "genie-get-eval-run SPACE_ID EVAL_RUN_ID"
	cmd.Short = `*Beta* Get a benchmark evaluation run.`
	cmd.Long = `This command is in Beta and may change without notice.

Get a benchmark evaluation run.

  Gets the current status and summary counts of a benchmark evaluation run. Poll
  this method until eval_run_status is terminal: DONE, EVALUATION_CANCELLED or
  EVALUATION_TIMEOUT.

  Arguments:
    SPACE_ID: The ID associated with the Genie space where the evaluation run is
      located.
    EVAL_RUN_ID: The ID of the evaluation run, as returned when the run was created.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, genie.NewClient)
		if err != nil {
			return err
		}
		genieGetEvalRunReq.SpaceId = &args[0]
		genieGetEvalRunReq.EvalRunId = &args[1]

		response, err := c.GenieGetEvalRun(ctx, genieGetEvalRunReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range genieGetEvalRunModularOverrides {
		fn(cmd, &genieGetEvalRunReq)
	}

	return cmd
}

// start genie-list-eval-results command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var genieListEvalResultsOverrides []func(
	*cobra.Command,
	*dashboards.GenieListEvalResultsRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var genieListEvalResultsModularOverrides []func(
	*cobra.Command,
	*genie.GenieListEvalResultsRequest,
)

func newGenieListEvalResults(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "genie", newGenieListEvalResultsLegacy, newGenieListEvalResultsModular)
}

func newGenieListEvalResultsLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var genieListEvalResultsReq dashboards.GenieListEvalResultsRequest

	cmd.Flags().IntVar(&genieListEvalResultsReq.PageSize, "page-size", genieListEvalResultsReq.PageSize, `Maximum number of eval results to return per page.`)
	cmd.Flags().StringVar(&genieListEvalResultsReq.PageToken, "page-token", genieListEvalResultsReq.PageToken, `Opaque token to retrieve the next page of results.`)

	cmd.Use = "genie-list-eval-results SPACE_ID EVAL_RUN_ID"
	cmd.Short = `*Beta* List results for a benchmark evaluation run.`
	cmd.Long = `This command is in Beta and may change without notice.

List results for a benchmark evaluation run.

  Lists the results of a benchmark evaluation run, one per benchmark question.
  Each entry carries the result status and a snapshot of the question and
  benchmark answer; the assessment and Genie's response are available through
  the result details method.

  Arguments:
    SPACE_ID: The ID associated with the Genie space where the evaluation run is
      located.
    EVAL_RUN_ID: The unique identifier for the evaluation run.`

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

		genieListEvalResultsReq.SpaceId = args[0]
		genieListEvalResultsReq.EvalRunId = args[1]

		response, err := w.Genie.GenieListEvalResults(ctx, genieListEvalResultsReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range genieListEvalResultsOverrides {
		fn(cmd, &genieListEvalResultsReq)
	}

	return cmd
}

func newGenieListEvalResultsModular() *cobra.Command {
	cmd := &cobra.Command{}

	var genieListEvalResultsReq genie.GenieListEvalResultsRequest
	flags.PtrVar(cmd.Flags(), &genieListEvalResultsReq.PageSize, "page-size", `Maximum number of eval results to return per page.`)
	flags.PtrVar(cmd.Flags(), &genieListEvalResultsReq.PageToken, "page-token", `Opaque token to retrieve the next page of results.`)

	cmd.Use = "genie-list-eval-results SPACE_ID EVAL_RUN_ID"
	cmd.Short = `*Beta* List results for a benchmark evaluation run.`
	cmd.Long = `This command is in Beta and may change without notice.

List results for a benchmark evaluation run.

  Lists the results of a benchmark evaluation run, one per benchmark question.
  Each entry carries the result status and a snapshot of the question and
  benchmark answer; the assessment and Genie's response are available through
  the result details method.

  Arguments:
    SPACE_ID: The ID associated with the Genie space where the evaluation run is
      located.
    EVAL_RUN_ID: The unique identifier for the evaluation run.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, genie.NewClient)
		if err != nil {
			return err
		}
		genieListEvalResultsReq.SpaceId = &args[0]
		genieListEvalResultsReq.EvalRunId = &args[1]

		response, err := c.GenieListEvalResults(ctx, genieListEvalResultsReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range genieListEvalResultsModularOverrides {
		fn(cmd, &genieListEvalResultsReq)
	}

	return cmd
}

// start genie-list-eval-runs command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var genieListEvalRunsOverrides []func(
	*cobra.Command,
	*dashboards.GenieListEvalRunsRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var genieListEvalRunsModularOverrides []func(
	*cobra.Command,
	*genie.GenieListEvalRunsRequest,
)

func newGenieListEvalRuns(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "genie", newGenieListEvalRunsLegacy, newGenieListEvalRunsModular)
}

func newGenieListEvalRunsLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var genieListEvalRunsReq dashboards.GenieListEvalRunsRequest

	cmd.Flags().IntVar(&genieListEvalRunsReq.PageSize, "page-size", genieListEvalRunsReq.PageSize, `Maximum number of evaluation runs to return per page.`)
	cmd.Flags().StringVar(&genieListEvalRunsReq.PageToken, "page-token", genieListEvalRunsReq.PageToken, `Token to get the next page of results.`)

	cmd.Use = "genie-list-eval-runs SPACE_ID"
	cmd.Short = `*Beta* List benchmark evaluation runs.`
	cmd.Long = `This command is in Beta and may change without notice.

List benchmark evaluation runs.

  Lists the benchmark evaluation runs in a Genie space with the current status
  and summary counts of each run.

  Arguments:
    SPACE_ID: The ID associated with the Genie space where the evaluation run is
      located.`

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

		genieListEvalRunsReq.SpaceId = args[0]

		response, err := w.Genie.GenieListEvalRuns(ctx, genieListEvalRunsReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range genieListEvalRunsOverrides {
		fn(cmd, &genieListEvalRunsReq)
	}

	return cmd
}

func newGenieListEvalRunsModular() *cobra.Command {
	cmd := &cobra.Command{}

	var genieListEvalRunsReq genie.GenieListEvalRunsRequest
	flags.PtrVar(cmd.Flags(), &genieListEvalRunsReq.PageSize, "page-size", `Maximum number of evaluation runs to return per page.`)
	flags.PtrVar(cmd.Flags(), &genieListEvalRunsReq.PageToken, "page-token", `Token to get the next page of results.`)

	cmd.Use = "genie-list-eval-runs SPACE_ID"
	cmd.Short = `*Beta* List benchmark evaluation runs.`
	cmd.Long = `This command is in Beta and may change without notice.

List benchmark evaluation runs.

  Lists the benchmark evaluation runs in a Genie space with the current status
  and summary counts of each run.

  Arguments:
    SPACE_ID: The ID associated with the Genie space where the evaluation run is
      located.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, genie.NewClient)
		if err != nil {
			return err
		}
		genieListEvalRunsReq.SpaceId = &args[0]

		response, err := c.GenieListEvalRuns(ctx, genieListEvalRunsReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range genieListEvalRunsModularOverrides {
		fn(cmd, &genieListEvalRunsReq)
	}

	return cmd
}

// start get-download-full-query-result command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getDownloadFullQueryResultOverrides []func(
	*cobra.Command,
	*dashboards.GenieGetDownloadFullQueryResultRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getDownloadFullQueryResultModularOverrides []func(
	*cobra.Command,
	*genie.GenieGetDownloadFullQueryResultRequest,
)

func newGetDownloadFullQueryResult(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "genie", newGetDownloadFullQueryResultLegacy, newGetDownloadFullQueryResultModular)
}

func newGetDownloadFullQueryResultLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var getDownloadFullQueryResultReq dashboards.GenieGetDownloadFullQueryResultRequest

	cmd.Use = "get-download-full-query-result SPACE_ID CONVERSATION_ID MESSAGE_ID ATTACHMENT_ID DOWNLOAD_ID DOWNLOAD_ID_SIGNATURE"
	cmd.Short = `Get full query-result download status.`
	cmd.Long = `Get full query-result download status.

  After [Generating a Full Query Result
  Download](:method:genie/generatedownloadfullqueryresult) and successfully
  receiving a download_id and download_id_signature, use this API to poll
  the download progress. Both download_id and download_id_signature are
  required to call this endpoint. When the download is complete, the API returns
  the result in the EXTERNAL_LINKS disposition, containing one or more
  external links to the query result files.

  ----

  ### **Warning: Databricks strongly recommends that you protect the URLs that
  are returned by the EXTERNAL_LINKS disposition.**

  When you use the EXTERNAL_LINKS disposition, a short-lived cloud-storage URL
  is generated to download the results. The URL contains temporary access
  credentials, so protect it and do not set an Authorization header in the
  download request.

  See [Execute Statement](:method:statementexecution/executestatement) for more
  details.

  ----

  Arguments:
    SPACE_ID: Genie space ID
    CONVERSATION_ID: Conversation ID
    MESSAGE_ID: Message ID
    ATTACHMENT_ID: Attachment ID
    DOWNLOAD_ID: Download ID. This ID is provided by the [Generate Download
      endpoint](:method:genie/generateDownloadFullQueryResult)
    DOWNLOAD_ID_SIGNATURE: JWT signature for the download_id to ensure secure access to query results`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(6)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		getDownloadFullQueryResultReq.SpaceId = args[0]
		getDownloadFullQueryResultReq.ConversationId = args[1]
		getDownloadFullQueryResultReq.MessageId = args[2]
		getDownloadFullQueryResultReq.AttachmentId = args[3]
		getDownloadFullQueryResultReq.DownloadId = args[4]
		getDownloadFullQueryResultReq.DownloadIdSignature = args[5]

		response, err := w.Genie.GetDownloadFullQueryResult(ctx, getDownloadFullQueryResultReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getDownloadFullQueryResultOverrides {
		fn(cmd, &getDownloadFullQueryResultReq)
	}

	return cmd
}

func newGetDownloadFullQueryResultModular() *cobra.Command {
	cmd := &cobra.Command{}

	var getDownloadFullQueryResultReq genie.GenieGetDownloadFullQueryResultRequest

	cmd.Use = "get-download-full-query-result SPACE_ID CONVERSATION_ID MESSAGE_ID ATTACHMENT_ID DOWNLOAD_ID DOWNLOAD_ID_SIGNATURE"
	cmd.Short = `Get full query-result download status.`
	cmd.Long = `Get full query-result download status.

  After [Generating a Full Query Result
  Download](:method:genie/generatedownloadfullqueryresult) and successfully
  receiving a download_id and download_id_signature, use this API to poll
  the download progress. Both download_id and download_id_signature are
  required to call this endpoint. When the download is complete, the API returns
  the result in the EXTERNAL_LINKS disposition, containing one or more
  external links to the query result files.

  ----

  ### **Warning: Databricks strongly recommends that you protect the URLs that
  are returned by the EXTERNAL_LINKS disposition.**

  When you use the EXTERNAL_LINKS disposition, a short-lived cloud-storage URL
  is generated to download the results. The URL contains temporary access
  credentials, so protect it and do not set an Authorization header in the
  download request.

  See [Execute Statement](:method:statementexecution/executestatement) for more
  details.

  ----

  Arguments:
    SPACE_ID: Genie space ID
    CONVERSATION_ID: Conversation ID
    MESSAGE_ID: Message ID
    ATTACHMENT_ID: Attachment ID
    DOWNLOAD_ID: Download ID. This ID is provided by the [Generate Download
      endpoint](:method:genie/generateDownloadFullQueryResult)
    DOWNLOAD_ID_SIGNATURE: JWT signature for the download_id to ensure secure access to query results`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(6)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, genie.NewClient)
		if err != nil {
			return err
		}
		getDownloadFullQueryResultReq.SpaceId = &args[0]
		getDownloadFullQueryResultReq.ConversationId = &args[1]
		getDownloadFullQueryResultReq.MessageId = &args[2]
		getDownloadFullQueryResultReq.AttachmentId = &args[3]
		getDownloadFullQueryResultReq.DownloadId = &args[4]
		getDownloadFullQueryResultReq.DownloadIdSignature = &args[5]

		response, err := c.GenieGetDownloadFullQueryResult(ctx, getDownloadFullQueryResultReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getDownloadFullQueryResultModularOverrides {
		fn(cmd, &getDownloadFullQueryResultReq)
	}

	return cmd
}

// start get-message command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getMessageOverrides []func(
	*cobra.Command,
	*dashboards.GenieGetConversationMessageRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getMessageModularOverrides []func(
	*cobra.Command,
	*genie.GenieGetConversationMessageRequest,
)

func newGetMessage(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "genie", newGetMessageLegacy, newGetMessageModular)
}

func newGetMessageLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var getMessageReq dashboards.GenieGetConversationMessageRequest

	cmd.Use = "get-message SPACE_ID CONVERSATION_ID MESSAGE_ID"
	cmd.Short = `Get a conversation message.`
	cmd.Long = `Get a conversation message.

  Gets a message from a chat-mode or agent-mode conversation. For a complete
  agent-mode transcript, use the List conversation items endpoint.

  Arguments:
    SPACE_ID: The ID associated with the Genie space where the target conversation is
      located.
    CONVERSATION_ID: The ID associated with the target conversation.
    MESSAGE_ID: The ID associated with the target message from the identified
      conversation.`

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

		getMessageReq.SpaceId = args[0]
		getMessageReq.ConversationId = args[1]
		getMessageReq.MessageId = args[2]

		response, err := w.Genie.GetMessage(ctx, getMessageReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getMessageOverrides {
		fn(cmd, &getMessageReq)
	}

	return cmd
}

func newGetMessageModular() *cobra.Command {
	cmd := &cobra.Command{}

	var getMessageReq genie.GenieGetConversationMessageRequest

	cmd.Use = "get-message SPACE_ID CONVERSATION_ID MESSAGE_ID"
	cmd.Short = `Get a conversation message.`
	cmd.Long = `Get a conversation message.

  Gets a message from a chat-mode or agent-mode conversation. For a complete
  agent-mode transcript, use the List conversation items endpoint.

  Arguments:
    SPACE_ID: The ID associated with the Genie space where the target conversation is
      located.
    CONVERSATION_ID: The ID associated with the target conversation.
    MESSAGE_ID: The ID associated with the target message from the identified
      conversation.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, genie.NewClient)
		if err != nil {
			return err
		}
		getMessageReq.SpaceId = &args[0]
		getMessageReq.ConversationId = &args[1]
		getMessageReq.MessageId = &args[2]

		response, err := c.GenieGetConversationMessage(ctx, getMessageReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getMessageModularOverrides {
		fn(cmd, &getMessageReq)
	}

	return cmd
}

// start get-message-attachment-query-result command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getMessageAttachmentQueryResultOverrides []func(
	*cobra.Command,
	*dashboards.GenieGetMessageAttachmentQueryResultRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getMessageAttachmentQueryResultModularOverrides []func(
	*cobra.Command,
	*genie.GenieGetMessageAttachmentQueryResultRequest,
)

func newGetMessageAttachmentQueryResult(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "genie", newGetMessageAttachmentQueryResultLegacy, newGetMessageAttachmentQueryResultModular)
}

func newGetMessageAttachmentQueryResultLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var getMessageAttachmentQueryResultReq dashboards.GenieGetMessageAttachmentQueryResultRequest

	cmd.Use = "get-message-attachment-query-result SPACE_ID CONVERSATION_ID MESSAGE_ID ATTACHMENT_ID"
	cmd.Short = `Get an attachment SQL result.`
	cmd.Long = `Get an attachment SQL result.

  Gets the result of the SQL query in a message's query attachment. The result
  is available only while the message status is EXECUTING_QUERY or
  COMPLETED.

  Arguments:
    SPACE_ID: Genie space ID
    CONVERSATION_ID: Conversation ID
    MESSAGE_ID: Message ID
    ATTACHMENT_ID: Attachment ID`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(4)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		getMessageAttachmentQueryResultReq.SpaceId = args[0]
		getMessageAttachmentQueryResultReq.ConversationId = args[1]
		getMessageAttachmentQueryResultReq.MessageId = args[2]
		getMessageAttachmentQueryResultReq.AttachmentId = args[3]

		response, err := w.Genie.GetMessageAttachmentQueryResult(ctx, getMessageAttachmentQueryResultReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getMessageAttachmentQueryResultOverrides {
		fn(cmd, &getMessageAttachmentQueryResultReq)
	}

	return cmd
}

func newGetMessageAttachmentQueryResultModular() *cobra.Command {
	cmd := &cobra.Command{}

	var getMessageAttachmentQueryResultReq genie.GenieGetMessageAttachmentQueryResultRequest

	cmd.Use = "get-message-attachment-query-result SPACE_ID CONVERSATION_ID MESSAGE_ID ATTACHMENT_ID"
	cmd.Short = `Get an attachment SQL result.`
	cmd.Long = `Get an attachment SQL result.

  Gets the result of the SQL query in a message's query attachment. The result
  is available only while the message status is EXECUTING_QUERY or
  COMPLETED.

  Arguments:
    SPACE_ID: Genie space ID
    CONVERSATION_ID: Conversation ID
    MESSAGE_ID: Message ID
    ATTACHMENT_ID: Attachment ID`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(4)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, genie.NewClient)
		if err != nil {
			return err
		}
		getMessageAttachmentQueryResultReq.SpaceId = &args[0]
		getMessageAttachmentQueryResultReq.ConversationId = &args[1]
		getMessageAttachmentQueryResultReq.MessageId = &args[2]
		getMessageAttachmentQueryResultReq.AttachmentId = &args[3]

		response, err := c.GenieGetMessageAttachmentQueryResult(ctx, getMessageAttachmentQueryResultReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getMessageAttachmentQueryResultModularOverrides {
		fn(cmd, &getMessageAttachmentQueryResultReq)
	}

	return cmd
}

// start get-message-query-result command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getMessageQueryResultOverrides []func(
	*cobra.Command,
	*dashboards.GenieGetMessageQueryResultRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getMessageQueryResultModularOverrides []func(
	*cobra.Command,
	*genie.GenieGetMessageQueryResultRequest,
)

func newGetMessageQueryResult(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "genie", newGetMessageQueryResultLegacy, newGetMessageQueryResultModular)
}

func newGetMessageQueryResultLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var getMessageQueryResultReq dashboards.GenieGetMessageQueryResultRequest

	cmd.Use = "get-message-query-result SPACE_ID CONVERSATION_ID MESSAGE_ID"
	cmd.Short = `[Deprecated] Get conversation message SQL query result.`
	cmd.Long = `[Deprecated] Get conversation message SQL query result.

  DEPRECATED: Use [Get Message Attachment Query
  Result](:method:genie/getmessageattachmentqueryresult) instead.

  Arguments:
    SPACE_ID: Genie space ID
    CONVERSATION_ID: Conversation ID
    MESSAGE_ID: Message ID`

	// This command is being previewed; hide from help output.
	cmd.Hidden = true

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PRIVATE_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Private Preview"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(3)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		getMessageQueryResultReq.SpaceId = args[0]
		getMessageQueryResultReq.ConversationId = args[1]
		getMessageQueryResultReq.MessageId = args[2]

		response, err := w.Genie.GetMessageQueryResult(ctx, getMessageQueryResultReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getMessageQueryResultOverrides {
		fn(cmd, &getMessageQueryResultReq)
	}

	return cmd
}

func newGetMessageQueryResultModular() *cobra.Command {
	cmd := &cobra.Command{}

	var getMessageQueryResultReq genie.GenieGetMessageQueryResultRequest

	cmd.Use = "get-message-query-result SPACE_ID CONVERSATION_ID MESSAGE_ID"
	cmd.Short = `[Deprecated] Get conversation message SQL query result.`
	cmd.Long = `[Deprecated] Get conversation message SQL query result.

  DEPRECATED: Use [Get Message Attachment Query
  Result](:method:genie/getmessageattachmentqueryresult) instead.

  Arguments:
    SPACE_ID: Genie space ID
    CONVERSATION_ID: Conversation ID
    MESSAGE_ID: Message ID`

	// This command is being previewed; hide from help output.
	cmd.Hidden = true

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PRIVATE_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Private Preview"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(3)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, genie.NewClient)
		if err != nil {
			return err
		}
		getMessageQueryResultReq.SpaceId = &args[0]
		getMessageQueryResultReq.ConversationId = &args[1]
		getMessageQueryResultReq.MessageId = &args[2]

		response, err := c.GenieGetMessageQueryResult(ctx, getMessageQueryResultReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getMessageQueryResultModularOverrides {
		fn(cmd, &getMessageQueryResultReq)
	}

	return cmd
}

// start get-message-query-result-by-attachment command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getMessageQueryResultByAttachmentOverrides []func(
	*cobra.Command,
	*dashboards.GenieGetQueryResultByAttachmentRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getMessageQueryResultByAttachmentModularOverrides []func(
	*cobra.Command,
	*genie.GenieGetQueryResultByAttachmentRequest,
)

func newGetMessageQueryResultByAttachment(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "genie", newGetMessageQueryResultByAttachmentLegacy, newGetMessageQueryResultByAttachmentModular)
}

func newGetMessageQueryResultByAttachmentLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var getMessageQueryResultByAttachmentReq dashboards.GenieGetQueryResultByAttachmentRequest

	cmd.Use = "get-message-query-result-by-attachment SPACE_ID CONVERSATION_ID MESSAGE_ID ATTACHMENT_ID"
	cmd.Short = `[Deprecated] Get conversation message SQL query result.`
	cmd.Long = `[Deprecated] Get conversation message SQL query result.

  DEPRECATED: Use [Get Message Attachment Query
  Result](:method:genie/getmessageattachmentqueryresult) instead.

  Arguments:
    SPACE_ID: Genie space ID
    CONVERSATION_ID: Conversation ID
    MESSAGE_ID: Message ID
    ATTACHMENT_ID: Attachment ID`

	// This command is being previewed; hide from help output.
	cmd.Hidden = true

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PRIVATE_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Private Preview"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(4)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		getMessageQueryResultByAttachmentReq.SpaceId = args[0]
		getMessageQueryResultByAttachmentReq.ConversationId = args[1]
		getMessageQueryResultByAttachmentReq.MessageId = args[2]
		getMessageQueryResultByAttachmentReq.AttachmentId = args[3]

		response, err := w.Genie.GetMessageQueryResultByAttachment(ctx, getMessageQueryResultByAttachmentReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getMessageQueryResultByAttachmentOverrides {
		fn(cmd, &getMessageQueryResultByAttachmentReq)
	}

	return cmd
}

func newGetMessageQueryResultByAttachmentModular() *cobra.Command {
	cmd := &cobra.Command{}

	var getMessageQueryResultByAttachmentReq genie.GenieGetQueryResultByAttachmentRequest

	cmd.Use = "get-message-query-result-by-attachment SPACE_ID CONVERSATION_ID MESSAGE_ID ATTACHMENT_ID"
	cmd.Short = `[Deprecated] Get conversation message SQL query result.`
	cmd.Long = `[Deprecated] Get conversation message SQL query result.

  DEPRECATED: Use [Get Message Attachment Query
  Result](:method:genie/getmessageattachmentqueryresult) instead.

  Arguments:
    SPACE_ID: Genie space ID
    CONVERSATION_ID: Conversation ID
    MESSAGE_ID: Message ID
    ATTACHMENT_ID: Attachment ID`

	// This command is being previewed; hide from help output.
	cmd.Hidden = true

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PRIVATE_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Private Preview"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(4)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, genie.NewClient)
		if err != nil {
			return err
		}
		getMessageQueryResultByAttachmentReq.SpaceId = &args[0]
		getMessageQueryResultByAttachmentReq.ConversationId = &args[1]
		getMessageQueryResultByAttachmentReq.MessageId = &args[2]
		getMessageQueryResultByAttachmentReq.AttachmentId = &args[3]

		response, err := c.GenieGetQueryResultByAttachment(ctx, getMessageQueryResultByAttachmentReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getMessageQueryResultByAttachmentModularOverrides {
		fn(cmd, &getMessageQueryResultByAttachmentReq)
	}

	return cmd
}

// start get-space command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getSpaceOverrides []func(
	*cobra.Command,
	*dashboards.GenieGetSpaceRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getSpaceModularOverrides []func(
	*cobra.Command,
	*genie.GenieGetSpaceRequest,
)

func newGetSpace(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "genie", newGetSpaceLegacy, newGetSpaceModular)
}

func newGetSpaceLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var getSpaceReq dashboards.GenieGetSpaceRequest

	cmd.Flags().BoolVar(&getSpaceReq.IncludeSerializedSpace, "include-serialized-space", getSpaceReq.IncludeSerializedSpace, `Whether to include the serialized space export in the response.`)

	cmd.Use = "get-space SPACE_ID"
	cmd.Short = `Get a Genie space.`
	cmd.Long = `Get a Genie space.

  Get details of a Genie Space.

  Arguments:
    SPACE_ID: The ID associated with the Genie space`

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

		getSpaceReq.SpaceId = args[0]

		response, err := w.Genie.GetSpace(ctx, getSpaceReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getSpaceOverrides {
		fn(cmd, &getSpaceReq)
	}

	return cmd
}

func newGetSpaceModular() *cobra.Command {
	cmd := &cobra.Command{}

	var getSpaceReq genie.GenieGetSpaceRequest
	flags.PtrVar(cmd.Flags(), &getSpaceReq.IncludeSerializedSpace, "include-serialized-space", `Whether to include the serialized space export in the response.`)

	cmd.Use = "get-space SPACE_ID"
	cmd.Short = `Get a Genie space.`
	cmd.Long = `Get a Genie space.

  Get details of a Genie Space.

  Arguments:
    SPACE_ID: The ID associated with the Genie space`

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
		c, err := sdkgo.NewClient(ctx, w.Config, genie.NewClient)
		if err != nil {
			return err
		}
		getSpaceReq.SpaceId = &args[0]

		response, err := c.GenieGetSpace(ctx, getSpaceReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getSpaceModularOverrides {
		fn(cmd, &getSpaceReq)
	}

	return cmd
}

// start list-conversation-comments command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listConversationCommentsOverrides []func(
	*cobra.Command,
	*dashboards.GenieListConversationCommentsRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listConversationCommentsModularOverrides []func(
	*cobra.Command,
	*genie.GenieListConversationCommentsRequest,
)

func newListConversationComments(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "genie", newListConversationCommentsLegacy, newListConversationCommentsModular)
}

func newListConversationCommentsLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var listConversationCommentsReq dashboards.GenieListConversationCommentsRequest

	cmd.Flags().IntVar(&listConversationCommentsReq.PageSize, "page-size", listConversationCommentsReq.PageSize, `Maximum number of comments to return per page.`)
	cmd.Flags().StringVar(&listConversationCommentsReq.PageToken, "page-token", listConversationCommentsReq.PageToken, `Pagination token for getting the next page of results.`)

	cmd.Use = "list-conversation-comments SPACE_ID CONVERSATION_ID"
	cmd.Short = `*Public Preview* List all comments in a conversation.`
	cmd.Long = `This command is in Public Preview and may change without notice.

List all comments in a conversation.

  List all comments across all messages in a conversation.

  Arguments:
    SPACE_ID: The ID associated with the Genie space.
    CONVERSATION_ID: The ID associated with the conversation.`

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

		listConversationCommentsReq.SpaceId = args[0]
		listConversationCommentsReq.ConversationId = args[1]

		response, err := w.Genie.ListConversationComments(ctx, listConversationCommentsReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listConversationCommentsOverrides {
		fn(cmd, &listConversationCommentsReq)
	}

	return cmd
}

func newListConversationCommentsModular() *cobra.Command {
	cmd := &cobra.Command{}

	var listConversationCommentsReq genie.GenieListConversationCommentsRequest
	flags.PtrVar(cmd.Flags(), &listConversationCommentsReq.PageSize, "page-size", `Maximum number of comments to return per page.`)
	flags.PtrVar(cmd.Flags(), &listConversationCommentsReq.PageToken, "page-token", `Pagination token for getting the next page of results.`)

	cmd.Use = "list-conversation-comments SPACE_ID CONVERSATION_ID"
	cmd.Short = `*Public Preview* List all comments in a conversation.`
	cmd.Long = `This command is in Public Preview and may change without notice.

List all comments in a conversation.

  List all comments across all messages in a conversation.

  Arguments:
    SPACE_ID: The ID associated with the Genie space.
    CONVERSATION_ID: The ID associated with the conversation.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, genie.NewClient)
		if err != nil {
			return err
		}
		listConversationCommentsReq.SpaceId = &args[0]
		listConversationCommentsReq.ConversationId = &args[1]

		response, err := c.GenieListConversationComments(ctx, listConversationCommentsReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listConversationCommentsModularOverrides {
		fn(cmd, &listConversationCommentsReq)
	}

	return cmd
}

// start list-conversation-messages command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listConversationMessagesOverrides []func(
	*cobra.Command,
	*dashboards.GenieListConversationMessagesRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listConversationMessagesModularOverrides []func(
	*cobra.Command,
	*genie.GenieListConversationMessagesRequest,
)

func newListConversationMessages(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "genie", newListConversationMessagesLegacy, newListConversationMessagesModular)
}

func newListConversationMessagesLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var listConversationMessagesReq dashboards.GenieListConversationMessagesRequest

	cmd.Flags().IntVar(&listConversationMessagesReq.PageSize, "page-size", listConversationMessagesReq.PageSize, `Maximum number of messages to return per page.`)
	cmd.Flags().StringVar(&listConversationMessagesReq.PageToken, "page-token", listConversationMessagesReq.PageToken, `Token to get the next page of results.`)

	cmd.Use = "list-conversation-messages SPACE_ID CONVERSATION_ID"
	cmd.Short = `List conversation messages.`
	cmd.Long = `List conversation messages.

  Lists messages in a chat-mode or agent-mode conversation. Agent-mode messages
  are returned as GenieMessage projections. Use the List conversation items
  endpoint for the complete reasoning and tool-call history.

  Arguments:
    SPACE_ID: The ID associated with the Genie space where the conversation is located
    CONVERSATION_ID: The ID of the conversation to list messages from`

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

		listConversationMessagesReq.SpaceId = args[0]
		listConversationMessagesReq.ConversationId = args[1]

		response, err := w.Genie.ListConversationMessages(ctx, listConversationMessagesReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listConversationMessagesOverrides {
		fn(cmd, &listConversationMessagesReq)
	}

	return cmd
}

func newListConversationMessagesModular() *cobra.Command {
	cmd := &cobra.Command{}

	var listConversationMessagesReq genie.GenieListConversationMessagesRequest
	flags.PtrVar(cmd.Flags(), &listConversationMessagesReq.PageSize, "page-size", `Maximum number of messages to return per page.`)
	flags.PtrVar(cmd.Flags(), &listConversationMessagesReq.PageToken, "page-token", `Token to get the next page of results.`)

	cmd.Use = "list-conversation-messages SPACE_ID CONVERSATION_ID"
	cmd.Short = `List conversation messages.`
	cmd.Long = `List conversation messages.

  Lists messages in a chat-mode or agent-mode conversation. Agent-mode messages
  are returned as GenieMessage projections. Use the List conversation items
  endpoint for the complete reasoning and tool-call history.

  Arguments:
    SPACE_ID: The ID associated with the Genie space where the conversation is located
    CONVERSATION_ID: The ID of the conversation to list messages from`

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
		c, err := sdkgo.NewClient(ctx, w.Config, genie.NewClient)
		if err != nil {
			return err
		}
		listConversationMessagesReq.SpaceId = &args[0]
		listConversationMessagesReq.ConversationId = &args[1]

		response, err := c.GenieListConversationMessages(ctx, listConversationMessagesReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listConversationMessagesModularOverrides {
		fn(cmd, &listConversationMessagesReq)
	}

	return cmd
}

// start list-conversations command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listConversationsOverrides []func(
	*cobra.Command,
	*dashboards.GenieListConversationsRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listConversationsModularOverrides []func(
	*cobra.Command,
	*genie.GenieListConversationsRequest,
)

func newListConversations(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "genie", newListConversationsLegacy, newListConversationsModular)
}

func newListConversationsLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var listConversationsReq dashboards.GenieListConversationsRequest

	cmd.Flags().BoolVar(&listConversationsReq.IncludeAll, "include-all", listConversationsReq.IncludeAll, `Include all conversations in the space across all users.`)
	cmd.Flags().IntVar(&listConversationsReq.PageSize, "page-size", listConversationsReq.PageSize, `Maximum number of conversations to return per page.`)
	cmd.Flags().StringVar(&listConversationsReq.PageToken, "page-token", listConversationsReq.PageToken, `Token to get the next page of results.`)

	cmd.Use = "list-conversations SPACE_ID"
	cmd.Short = `List conversations.`
	cmd.Long = `List conversations.

  Lists the conversations in a Genie space. By default the list contains only
  the caller's own conversations, ordered by most recent activity. With
  include_all, it contains every user's conversations in the space, ordered by
  creation time with the newest first.

  Arguments:
    SPACE_ID: The ID of the Genie space to retrieve conversations from.`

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

		listConversationsReq.SpaceId = args[0]

		response, err := w.Genie.ListConversations(ctx, listConversationsReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listConversationsOverrides {
		fn(cmd, &listConversationsReq)
	}

	return cmd
}

func newListConversationsModular() *cobra.Command {
	cmd := &cobra.Command{}

	var listConversationsReq genie.GenieListConversationsRequest
	flags.PtrVar(cmd.Flags(), &listConversationsReq.IncludeAll, "include-all", `Include all conversations in the space across all users.`)
	flags.PtrVar(cmd.Flags(), &listConversationsReq.PageSize, "page-size", `Maximum number of conversations to return per page.`)
	flags.PtrVar(cmd.Flags(), &listConversationsReq.PageToken, "page-token", `Token to get the next page of results.`)

	cmd.Use = "list-conversations SPACE_ID"
	cmd.Short = `List conversations.`
	cmd.Long = `List conversations.

  Lists the conversations in a Genie space. By default the list contains only
  the caller's own conversations, ordered by most recent activity. With
  include_all, it contains every user's conversations in the space, ordered by
  creation time with the newest first.

  Arguments:
    SPACE_ID: The ID of the Genie space to retrieve conversations from.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, genie.NewClient)
		if err != nil {
			return err
		}
		listConversationsReq.SpaceId = &args[0]

		response, err := c.GenieListConversations(ctx, listConversationsReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listConversationsModularOverrides {
		fn(cmd, &listConversationsReq)
	}

	return cmd
}

// start list-message-comments command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listMessageCommentsOverrides []func(
	*cobra.Command,
	*dashboards.GenieListMessageCommentsRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listMessageCommentsModularOverrides []func(
	*cobra.Command,
	*genie.GenieListMessageCommentsRequest,
)

func newListMessageComments(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "genie", newListMessageCommentsLegacy, newListMessageCommentsModular)
}

func newListMessageCommentsLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var listMessageCommentsReq dashboards.GenieListMessageCommentsRequest

	cmd.Flags().IntVar(&listMessageCommentsReq.PageSize, "page-size", listMessageCommentsReq.PageSize, `Maximum number of comments to return per page.`)
	cmd.Flags().StringVar(&listMessageCommentsReq.PageToken, "page-token", listMessageCommentsReq.PageToken, `Pagination token for getting the next page of results.`)

	cmd.Use = "list-message-comments SPACE_ID CONVERSATION_ID MESSAGE_ID"
	cmd.Short = `*Public Preview* List comments on a message.`
	cmd.Long = `This command is in Public Preview and may change without notice.

List comments on a message.

  List comments on a specific conversation message.

  Arguments:
    SPACE_ID: The ID associated with the Genie space.
    CONVERSATION_ID: The ID associated with the conversation.
    MESSAGE_ID: The ID associated with the message.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Public Preview"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(3)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		listMessageCommentsReq.SpaceId = args[0]
		listMessageCommentsReq.ConversationId = args[1]
		listMessageCommentsReq.MessageId = args[2]

		response, err := w.Genie.ListMessageComments(ctx, listMessageCommentsReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listMessageCommentsOverrides {
		fn(cmd, &listMessageCommentsReq)
	}

	return cmd
}

func newListMessageCommentsModular() *cobra.Command {
	cmd := &cobra.Command{}

	var listMessageCommentsReq genie.GenieListMessageCommentsRequest
	flags.PtrVar(cmd.Flags(), &listMessageCommentsReq.PageSize, "page-size", `Maximum number of comments to return per page.`)
	flags.PtrVar(cmd.Flags(), &listMessageCommentsReq.PageToken, "page-token", `Pagination token for getting the next page of results.`)

	cmd.Use = "list-message-comments SPACE_ID CONVERSATION_ID MESSAGE_ID"
	cmd.Short = `*Public Preview* List comments on a message.`
	cmd.Long = `This command is in Public Preview and may change without notice.

List comments on a message.

  List comments on a specific conversation message.

  Arguments:
    SPACE_ID: The ID associated with the Genie space.
    CONVERSATION_ID: The ID associated with the conversation.
    MESSAGE_ID: The ID associated with the message.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Public Preview"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(3)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, genie.NewClient)
		if err != nil {
			return err
		}
		listMessageCommentsReq.SpaceId = &args[0]
		listMessageCommentsReq.ConversationId = &args[1]
		listMessageCommentsReq.MessageId = &args[2]

		response, err := c.GenieListMessageComments(ctx, listMessageCommentsReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listMessageCommentsModularOverrides {
		fn(cmd, &listMessageCommentsReq)
	}

	return cmd
}

// start list-spaces command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listSpacesOverrides []func(
	*cobra.Command,
	*dashboards.GenieListSpacesRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listSpacesModularOverrides []func(
	*cobra.Command,
	*genie.GenieListSpacesRequest,
)

func newListSpaces(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "genie", newListSpacesLegacy, newListSpacesModular)
}

func newListSpacesLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var listSpacesReq dashboards.GenieListSpacesRequest

	cmd.Flags().IntVar(&listSpacesReq.PageSize, "page-size", listSpacesReq.PageSize, `Maximum number of spaces to return per page.`)
	cmd.Flags().StringVar(&listSpacesReq.PageToken, "page-token", listSpacesReq.PageToken, `Pagination token for getting the next page of results.`)

	cmd.Use = "list-spaces"
	cmd.Short = `List Genie spaces.`
	cmd.Long = `List Genie spaces.

  Lists the Genie spaces that the caller can access, most recently updated
  first.`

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

		response, err := w.Genie.ListSpaces(ctx, listSpacesReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listSpacesOverrides {
		fn(cmd, &listSpacesReq)
	}

	return cmd
}

func newListSpacesModular() *cobra.Command {
	cmd := &cobra.Command{}

	var listSpacesReq genie.GenieListSpacesRequest
	flags.PtrVar(cmd.Flags(), &listSpacesReq.PageSize, "page-size", `Maximum number of spaces to return per page.`)
	flags.PtrVar(cmd.Flags(), &listSpacesReq.PageToken, "page-token", `Pagination token for getting the next page of results.`)

	cmd.Use = "list-spaces"
	cmd.Short = `List Genie spaces.`
	cmd.Long = `List Genie spaces.

  Lists the Genie spaces that the caller can access, most recently updated
  first.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, genie.NewClient)
		if err != nil {
			return err
		}

		response, err := c.GenieListSpaces(ctx, listSpacesReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listSpacesModularOverrides {
		fn(cmd, &listSpacesReq)
	}

	return cmd
}

// start send-message-feedback command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var sendMessageFeedbackOverrides []func(
	*cobra.Command,
	*dashboards.GenieSendMessageFeedbackRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var sendMessageFeedbackModularOverrides []func(
	*cobra.Command,
	*genie.GenieSendMessageFeedbackRequest,
)

func newSendMessageFeedback(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "genie", newSendMessageFeedbackLegacy, newSendMessageFeedbackModular)
}

func newSendMessageFeedbackLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var sendMessageFeedbackReq dashboards.GenieSendMessageFeedbackRequest
	var sendMessageFeedbackJson flags.JsonFlag

	cmd.Flags().Var(&sendMessageFeedbackJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().StringVar(&sendMessageFeedbackReq.Comment, "comment", sendMessageFeedbackReq.Comment, `Optional text feedback that will be stored as a comment.`)

	cmd.Use = "send-message-feedback SPACE_ID CONVERSATION_ID MESSAGE_ID RATING"
	cmd.Short = `Send feedback on a message.`
	cmd.Long = `Send feedback on a message.

  Sends feedback for a message in a chat-mode or agent-mode conversation.

  Arguments:
    SPACE_ID: The ID associated with the Genie space where the message is located.
    CONVERSATION_ID: The ID associated with the conversation.
    MESSAGE_ID: The ID associated with the message to provide feedback for.
    RATING: The rating (POSITIVE, NEGATIVE, or NONE).
      Supported values: [NEGATIVE, NONE, POSITIVE]`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(3)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, provide only SPACE_ID, CONVERSATION_ID, MESSAGE_ID as positional arguments. Provide 'rating' in your JSON input")
			}
			return nil
		}
		check := root.ExactArgs(4)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		if cmd.Flags().Changed("json") {
			diags := sendMessageFeedbackJson.Unmarshal(&sendMessageFeedbackReq)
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
		sendMessageFeedbackReq.SpaceId = args[0]
		sendMessageFeedbackReq.ConversationId = args[1]
		sendMessageFeedbackReq.MessageId = args[2]
		if !cmd.Flags().Changed("json") {
			_, err = fmt.Sscan(args[3], &sendMessageFeedbackReq.Rating)
			if err != nil {
				return fmt.Errorf("invalid RATING: %s", args[3])
			}

		}

		err = w.Genie.SendMessageFeedback(ctx, sendMessageFeedbackReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range sendMessageFeedbackOverrides {
		fn(cmd, &sendMessageFeedbackReq)
	}

	return cmd
}

func newSendMessageFeedbackModular() *cobra.Command {
	cmd := &cobra.Command{}

	var sendMessageFeedbackReq genie.GenieSendMessageFeedbackRequest
	var sendMessageFeedbackJson flags.JsonFlag

	cmd.Flags().Var(&sendMessageFeedbackJson, "json", `either inline JSON string or @path/to/file.json with request body`)
	flags.PtrVar(cmd.Flags(), &sendMessageFeedbackReq.Comment, "comment", `Optional text feedback that will be stored as a comment.`)

	cmd.Use = "send-message-feedback SPACE_ID CONVERSATION_ID MESSAGE_ID RATING"
	cmd.Short = `Send feedback on a message.`
	cmd.Long = `Send feedback on a message.

  Sends feedback for a message in a chat-mode or agent-mode conversation.

  Arguments:
    SPACE_ID: The ID associated with the Genie space where the message is located.
    CONVERSATION_ID: The ID associated with the conversation.
    MESSAGE_ID: The ID associated with the message to provide feedback for.
    RATING: The rating (POSITIVE, NEGATIVE, or NONE).
      Supported values: [NEGATIVE, NONE, POSITIVE]`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(3)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, provide only SPACE_ID, CONVERSATION_ID, MESSAGE_ID as positional arguments. Provide 'rating' in your JSON input")
			}
			return nil
		}
		check := root.ExactArgs(4)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, genie.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&sendMessageFeedbackJson, &sendMessageFeedbackReq, &climodMapping, "genie/v1.GenieSendMessageFeedbackRequest")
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
		sendMessageFeedbackReq.SpaceId = &args[0]
		sendMessageFeedbackReq.ConversationId = &args[1]
		sendMessageFeedbackReq.MessageId = &args[2]
		if !cmd.Flags().Changed("json") {
			_, err = fmt.Sscan(args[3], &sendMessageFeedbackReq.Rating)
			if err != nil {
				return fmt.Errorf("invalid RATING: %s", args[3])
			}
		}

		err = c.GenieSendMessageFeedback(ctx, sendMessageFeedbackReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range sendMessageFeedbackModularOverrides {
		fn(cmd, &sendMessageFeedbackReq)
	}

	return cmd
}

// start start-conversation command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var startConversationOverrides []func(
	*cobra.Command,
	*dashboards.GenieStartConversationMessageRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var startConversationModularOverrides []func(
	*cobra.Command,
	*genie.GenieStartConversationRequest,
)

func newStartConversation() *cobra.Command {
	cmd := &cobra.Command{}

	var startConversationReq dashboards.GenieStartConversationMessageRequest
	var startConversationJson flags.JsonFlag

	var startConversationSkipWait bool
	var startConversationTimeout time.Duration

	cmd.Flags().BoolVar(&startConversationSkipWait, "no-wait", startConversationSkipWait, `do not wait to reach COMPLETED state`)
	cmd.Flags().DurationVar(&startConversationTimeout, "timeout", 20*time.Minute, `maximum amount of time to reach COMPLETED state`)

	cmd.Flags().Var(&startConversationJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().BoolVar(&startConversationReq.EnableVisualization, "enable-visualization", startConversationReq.EnableVisualization, `Enable visualization generation.`)

	cmd.Use = "start-conversation SPACE_ID CONTENT"
	cmd.Short = `Chat mode: Start a conversation.`
	cmd.Long = `Chat mode: Start a conversation.

  Starts a new chat-mode conversation and sends its first message. The message
  is processed asynchronously. Poll [Get a conversation
  message](:method:genie/getmessage) until its status is COMPLETED,
  FAILED, or CANCELLED.

  Arguments:
    SPACE_ID: The ID associated with the Genie space where you want to start a
      conversation.
    CONTENT: The text of the message that starts the conversation.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(1)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, provide only SPACE_ID as positional arguments. Provide 'content' in your JSON input")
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
			diags := startConversationJson.Unmarshal(&startConversationReq)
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
		startConversationReq.SpaceId = args[0]
		if !cmd.Flags().Changed("json") {
			startConversationReq.Content = args[1]
		}

		wait, err := w.Genie.StartConversation(ctx, startConversationReq)
		if err != nil {
			return err
		}
		if startConversationSkipWait {
			return cmdio.Render(ctx, wait.Response)
		}
		sp := cmdio.NewSpinner(ctx)
		info, err := wait.OnProgress(func(i *dashboards.GenieMessage) {
			status := i.Status
			statusMessage := fmt.Sprintf("current status: %s", status)
			sp.Update(statusMessage)
		}).GetWithTimeout(startConversationTimeout)
		sp.Close()
		if err != nil {
			return err
		}
		return cmdio.Render(ctx, info)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range startConversationOverrides {
		fn(cmd, &startConversationReq)
	}

	return cmd
}

// start trash-space command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var trashSpaceOverrides []func(
	*cobra.Command,
	*dashboards.GenieTrashSpaceRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var trashSpaceModularOverrides []func(
	*cobra.Command,
	*genie.GenieTrashSpaceRequest,
)

func newTrashSpace(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "genie", newTrashSpaceLegacy, newTrashSpaceModular)
}

func newTrashSpaceLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var trashSpaceReq dashboards.GenieTrashSpaceRequest

	cmd.Use = "trash-space SPACE_ID"
	cmd.Short = `Trash a Genie space.`
	cmd.Long = `Trash a Genie space.

  Move a Genie Space to the trash.

  Arguments:
    SPACE_ID: The ID associated with the Genie space to be sent to the trash.`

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

		trashSpaceReq.SpaceId = args[0]

		err = w.Genie.TrashSpace(ctx, trashSpaceReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range trashSpaceOverrides {
		fn(cmd, &trashSpaceReq)
	}

	return cmd
}

func newTrashSpaceModular() *cobra.Command {
	cmd := &cobra.Command{}

	var trashSpaceReq genie.GenieTrashSpaceRequest

	cmd.Use = "trash-space SPACE_ID"
	cmd.Short = `Trash a Genie space.`
	cmd.Long = `Trash a Genie space.

  Move a Genie Space to the trash.

  Arguments:
    SPACE_ID: The ID associated with the Genie space to be sent to the trash.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, genie.NewClient)
		if err != nil {
			return err
		}
		trashSpaceReq.SpaceId = &args[0]

		err = c.GenieTrashSpace(ctx, trashSpaceReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range trashSpaceModularOverrides {
		fn(cmd, &trashSpaceReq)
	}

	return cmd
}

// start update-space command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateSpaceOverrides []func(
	*cobra.Command,
	*dashboards.GenieUpdateSpaceRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateSpaceModularOverrides []func(
	*cobra.Command,
	*genie.GenieUpdateSpaceRequest,
)

func newUpdateSpace(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "genie", newUpdateSpaceLegacy, newUpdateSpaceModular)
}

func newUpdateSpaceLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var updateSpaceReq dashboards.GenieUpdateSpaceRequest
	var updateSpaceJson flags.JsonFlag

	cmd.Flags().Var(&updateSpaceJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().StringVar(&updateSpaceReq.Description, "description", updateSpaceReq.Description, `New description for the space, up to 16384 bytes.`)
	cmd.Flags().StringVar(&updateSpaceReq.Etag, "etag", updateSpaceReq.Etag, `ETag returned by a previous GET or UPDATE.`)
	cmd.Flags().StringVar(&updateSpaceReq.ParentPath, "parent-path", updateSpaceReq.ParentPath, `Parent workspace folder path to move this Genie space under.`)
	cmd.Flags().StringVar(&updateSpaceReq.SerializedSpace, "serialized-space", updateSpaceReq.SerializedSpace, `New configuration of the space as a JSON string.`)
	cmd.Flags().StringVar(&updateSpaceReq.Title, "title", updateSpaceReq.Title, `New display name for the space.`)
	cmd.Flags().StringVar(&updateSpaceReq.WarehouseId, "warehouse-id", updateSpaceReq.WarehouseId, `ID of the SQL warehouse that runs the queries Genie generates for the space.`)

	cmd.Use = "update-space SPACE_ID"
	cmd.Short = `Update a Genie space.`
	cmd.Long = `Update a Genie space.

  Updates a Genie space. Replaces the whole configuration when
  serialized_space is set and changes the title, description, warehouse or
  folder when those fields are set; omitted fields keep their current values.

  Arguments:
    SPACE_ID: Genie space ID`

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
			diags := updateSpaceJson.Unmarshal(&updateSpaceReq)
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
		updateSpaceReq.SpaceId = args[0]

		response, err := w.Genie.UpdateSpace(ctx, updateSpaceReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range updateSpaceOverrides {
		fn(cmd, &updateSpaceReq)
	}

	return cmd
}

func newUpdateSpaceModular() *cobra.Command {
	cmd := &cobra.Command{}

	var updateSpaceReq genie.GenieUpdateSpaceRequest
	var updateSpaceJson flags.JsonFlag

	cmd.Flags().Var(&updateSpaceJson, "json", `either inline JSON string or @path/to/file.json with request body`)
	flags.PtrVar(cmd.Flags(), &updateSpaceReq.Description, "description", `New description for the space, up to 16384 bytes.`)
	flags.PtrVar(cmd.Flags(), &updateSpaceReq.Etag, "etag", `ETag returned by a previous GET or UPDATE.`)
	flags.PtrVar(cmd.Flags(), &updateSpaceReq.ParentPath, "parent-path", `Parent workspace folder path to move this Genie space under.`)
	flags.PtrVar(cmd.Flags(), &updateSpaceReq.SerializedSpace, "serialized-space", `New configuration of the space as a JSON string.`)
	flags.PtrVar(cmd.Flags(), &updateSpaceReq.Title, "title", `New display name for the space.`)
	flags.PtrVar(cmd.Flags(), &updateSpaceReq.WarehouseId, "warehouse-id", `ID of the SQL warehouse that runs the queries Genie generates for the space.`)

	cmd.Use = "update-space SPACE_ID"
	cmd.Short = `Update a Genie space.`
	cmd.Long = `Update a Genie space.

  Updates a Genie space. Replaces the whole configuration when
  serialized_space is set and changes the title, description, warehouse or
  folder when those fields are set; omitted fields keep their current values.

  Arguments:
    SPACE_ID: Genie space ID`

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
		c, err := sdkgo.NewClient(ctx, w.Config, genie.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&updateSpaceJson, &updateSpaceReq, &climodMapping, "genie/v1.GenieUpdateSpaceRequest")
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
		updateSpaceReq.SpaceId = &args[0]

		response, err := c.UpdateSpace(ctx, updateSpaceReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range updateSpaceModularOverrides {
		fn(cmd, &updateSpaceReq)
	}

	return cmd
}

// end service Genie
