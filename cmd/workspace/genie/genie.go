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
	"github.com/databricks/databricks-sdk-go/service/dashboards"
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
	createMessageCmd := newCreateMessage()
	root.RegisterGenerateSkeleton[dashboards.GenieCreateConversationMessageRequest](createMessageCmd)
	cmd.AddCommand(createMessageCmd)
	createMessageCommentCmd := newCreateMessageComment()
	root.RegisterGenerateSkeleton[dashboards.GenieCreateMessageCommentRequest](createMessageCommentCmd)
	cmd.AddCommand(createMessageCommentCmd)
	createSpaceCmd := newCreateSpace()
	root.RegisterGenerateSkeleton[dashboards.GenieCreateSpaceRequest](createSpaceCmd)
	cmd.AddCommand(createSpaceCmd)
	cmd.AddCommand(newDeleteConversation())
	cmd.AddCommand(newDeleteConversationMessage())
	cmd.AddCommand(newDownloadMessageAttachmentVisualization())
	cmd.AddCommand(newExecuteMessageAttachmentQuery())
	cmd.AddCommand(newExecuteMessageQuery())
	cmd.AddCommand(newGenerateDownloadFullQueryResult())
	cmd.AddCommand(newGenieCancelResponse())
	genieCreateEvalRunCmd := newGenieCreateEvalRun()
	root.RegisterGenerateSkeleton[dashboards.GenieCreateEvalRunRequest](genieCreateEvalRunCmd)
	cmd.AddCommand(genieCreateEvalRunCmd)
	cmd.AddCommand(newGenieGetEvalResultDetails())
	cmd.AddCommand(newGenieGetEvalRun())
	cmd.AddCommand(newGenieListEvalResults())
	cmd.AddCommand(newGenieListEvalRuns())
	cmd.AddCommand(newGetDownloadFullQueryResult())
	cmd.AddCommand(newGetMessage())
	cmd.AddCommand(newGetMessageAttachmentQueryResult())
	cmd.AddCommand(newGetMessageQueryResult())
	cmd.AddCommand(newGetMessageQueryResultByAttachment())
	cmd.AddCommand(newGetSpace())
	cmd.AddCommand(newListConversationComments())
	cmd.AddCommand(newListConversationMessages())
	cmd.AddCommand(newListConversations())
	cmd.AddCommand(newListMessageComments())
	cmd.AddCommand(newListSpaces())
	sendMessageFeedbackCmd := newSendMessageFeedback()
	root.RegisterGenerateSkeleton[dashboards.GenieSendMessageFeedbackRequest](sendMessageFeedbackCmd)
	cmd.AddCommand(sendMessageFeedbackCmd)
	startConversationCmd := newStartConversation()
	root.RegisterGenerateSkeleton[dashboards.GenieStartConversationMessageRequest](startConversationCmd)
	cmd.AddCommand(startConversationCmd)
	cmd.AddCommand(newTrashSpace())
	updateSpaceCmd := newUpdateSpace()
	root.RegisterGenerateSkeleton[dashboards.GenieUpdateSpaceRequest](updateSpaceCmd)
	cmd.AddCommand(updateSpaceCmd)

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

func newCreateMessageComment() *cobra.Command {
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

// start create-space command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createSpaceOverrides []func(
	*cobra.Command,
	*dashboards.GenieCreateSpaceRequest,
)

func newCreateSpace() *cobra.Command {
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

// start delete-conversation command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteConversationOverrides []func(
	*cobra.Command,
	*dashboards.GenieDeleteConversationRequest,
)

func newDeleteConversation() *cobra.Command {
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

// start delete-conversation-message command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteConversationMessageOverrides []func(
	*cobra.Command,
	*dashboards.GenieDeleteConversationMessageRequest,
)

func newDeleteConversationMessage() *cobra.Command {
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

// start download-message-attachment-visualization command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var downloadMessageAttachmentVisualizationOverrides []func(
	*cobra.Command,
	*dashboards.DownloadMessageAttachmentVisualizationRequest,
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

func newExecuteMessageAttachmentQuery() *cobra.Command {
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

// start execute-message-query command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var executeMessageQueryOverrides []func(
	*cobra.Command,
	*dashboards.GenieExecuteMessageQueryRequest,
)

func newExecuteMessageQuery() *cobra.Command {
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

// start generate-download-full-query-result command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var generateDownloadFullQueryResultOverrides []func(
	*cobra.Command,
	*dashboards.GenieGenerateDownloadFullQueryResultRequest,
)

func newGenerateDownloadFullQueryResult() *cobra.Command {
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

// start genie-cancel-response command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var genieCancelResponseOverrides []func(
	*cobra.Command,
	*dashboards.GenieCancelResponseRequest,
)

func newGenieCancelResponse() *cobra.Command {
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

// start genie-create-eval-run command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var genieCreateEvalRunOverrides []func(
	*cobra.Command,
	*dashboards.GenieCreateEvalRunRequest,
)

func newGenieCreateEvalRun() *cobra.Command {
	cmd := &cobra.Command{}

	var genieCreateEvalRunReq dashboards.GenieCreateEvalRunRequest
	var genieCreateEvalRunJson flags.JsonFlag

	cmd.Flags().Var(&genieCreateEvalRunJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	// TODO: array: benchmark_question_ids
	cmd.Flags().Var(&genieCreateEvalRunReq.ExecutionMode, "execution-mode", `The mode Genie uses to answer the benchmark questions. Supported values: [GENIE_EVAL_EXECUTION_MODE_AGENT, GENIE_EVAL_EXECUTION_MODE_CHAT, GENIE_EVAL_EXECUTION_MODE_FLASH]`)

	cmd.Use = "genie-create-eval-run SPACE_ID"
	cmd.Short = `*Beta* Start a benchmark evaluation run.`
	cmd.Long = `This command is in Beta and may change without notice.

Start a benchmark evaluation run.

  Starts a benchmark evaluation run: Genie answers each selected benchmark
  question, and each response is assessed against the benchmark's expected
  answer. The run executes asynchronously; poll it with [Get a benchmark
  evaluation run](:method:genie/geniegetevalrun) until its status is terminal.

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

// start genie-get-eval-result-details command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var genieGetEvalResultDetailsOverrides []func(
	*cobra.Command,
	*dashboards.GenieGetEvalResultDetailsRequest,
)

func newGenieGetEvalResultDetails() *cobra.Command {
	cmd := &cobra.Command{}

	var genieGetEvalResultDetailsReq dashboards.GenieGetEvalResultDetailsRequest

	cmd.Use = "genie-get-eval-result-details SPACE_ID EVAL_RUN_ID RESULT_ID"
	cmd.Short = `*Beta* Get benchmark evaluation result details.`
	cmd.Long = `This command is in Beta and may change without notice.

Get benchmark evaluation result details.

  Gets the full result for one benchmark question in an evaluation run: the
  assessment and its reasons, Genie's response, and the expected response. The
  result must belong to the given run.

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

// start genie-get-eval-run command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var genieGetEvalRunOverrides []func(
	*cobra.Command,
	*dashboards.GenieGetEvalRunRequest,
)

func newGenieGetEvalRun() *cobra.Command {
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

// start genie-list-eval-results command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var genieListEvalResultsOverrides []func(
	*cobra.Command,
	*dashboards.GenieListEvalResultsRequest,
)

func newGenieListEvalResults() *cobra.Command {
	cmd := &cobra.Command{}

	var genieListEvalResultsReq dashboards.GenieListEvalResultsRequest

	cmd.Flags().IntVar(&genieListEvalResultsReq.PageSize, "page-size", genieListEvalResultsReq.PageSize, `Maximum number of results to return per page.`)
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

// start genie-list-eval-runs command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var genieListEvalRunsOverrides []func(
	*cobra.Command,
	*dashboards.GenieListEvalRunsRequest,
)

func newGenieListEvalRuns() *cobra.Command {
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

// start get-download-full-query-result command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getDownloadFullQueryResultOverrides []func(
	*cobra.Command,
	*dashboards.GenieGetDownloadFullQueryResultRequest,
)

func newGetDownloadFullQueryResult() *cobra.Command {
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

// start get-message command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getMessageOverrides []func(
	*cobra.Command,
	*dashboards.GenieGetConversationMessageRequest,
)

func newGetMessage() *cobra.Command {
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

// start get-message-attachment-query-result command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getMessageAttachmentQueryResultOverrides []func(
	*cobra.Command,
	*dashboards.GenieGetMessageAttachmentQueryResultRequest,
)

func newGetMessageAttachmentQueryResult() *cobra.Command {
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

// start get-message-query-result command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getMessageQueryResultOverrides []func(
	*cobra.Command,
	*dashboards.GenieGetMessageQueryResultRequest,
)

func newGetMessageQueryResult() *cobra.Command {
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

// start get-message-query-result-by-attachment command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getMessageQueryResultByAttachmentOverrides []func(
	*cobra.Command,
	*dashboards.GenieGetQueryResultByAttachmentRequest,
)

func newGetMessageQueryResultByAttachment() *cobra.Command {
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

// start get-space command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getSpaceOverrides []func(
	*cobra.Command,
	*dashboards.GenieGetSpaceRequest,
)

func newGetSpace() *cobra.Command {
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

// start list-conversation-comments command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listConversationCommentsOverrides []func(
	*cobra.Command,
	*dashboards.GenieListConversationCommentsRequest,
)

func newListConversationComments() *cobra.Command {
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

// start list-conversation-messages command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listConversationMessagesOverrides []func(
	*cobra.Command,
	*dashboards.GenieListConversationMessagesRequest,
)

func newListConversationMessages() *cobra.Command {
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

// start list-conversations command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listConversationsOverrides []func(
	*cobra.Command,
	*dashboards.GenieListConversationsRequest,
)

func newListConversations() *cobra.Command {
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

// start list-message-comments command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listMessageCommentsOverrides []func(
	*cobra.Command,
	*dashboards.GenieListMessageCommentsRequest,
)

func newListMessageComments() *cobra.Command {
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

// start list-spaces command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listSpacesOverrides []func(
	*cobra.Command,
	*dashboards.GenieListSpacesRequest,
)

func newListSpaces() *cobra.Command {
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

// start send-message-feedback command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var sendMessageFeedbackOverrides []func(
	*cobra.Command,
	*dashboards.GenieSendMessageFeedbackRequest,
)

func newSendMessageFeedback() *cobra.Command {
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

// start start-conversation command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var startConversationOverrides []func(
	*cobra.Command,
	*dashboards.GenieStartConversationMessageRequest,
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

func newTrashSpace() *cobra.Command {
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

// start update-space command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateSpaceOverrides []func(
	*cobra.Command,
	*dashboards.GenieUpdateSpaceRequest,
)

func newUpdateSpace() *cobra.Command {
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

// end service Genie
