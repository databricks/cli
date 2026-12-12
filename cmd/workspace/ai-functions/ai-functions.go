// Code generated from OpenAPI specs by Databricks SDK Generator. DO NOT EDIT.

package ai_functions

import (
	"context"
	"errors"
	"fmt"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/databricks-sdk-go/service/aifunctions"
	"github.com/spf13/cobra"
)

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var cmdOverrides []func(*cobra.Command)

// Spec declares the command for this service.
var Spec = root.CommandSpec{
	Use:     "ai-functions",
	Short:   `Transform and enrich data with AI.`,
	GroupID: "aifunctions",
	Build:   buildCommand,
}

func buildCommand(ctx context.Context, cmd *cobra.Command) {
	cmd.Long = `Transform and enrich data with AI.`
	cmd.RunE = root.ReportUnknownSubcommand

	cmd.Annotations = map[string]string{
		"launch_stage":         "GA",
		"launch_stage_display": "GA",
	}

	// Add methods
	aiClassifyCmd := newAiClassify()
	root.RegisterGenerateSkeleton[aifunctions.AiClassifyRequest](aiClassifyCmd)
	cmd.AddCommand(aiClassifyCmd)
	aiDecideCmd := newAiDecide()
	root.RegisterGenerateSkeleton[aifunctions.AiDecideRequest](aiDecideCmd)
	cmd.AddCommand(aiDecideCmd)
	aiExtractCmd := newAiExtract()
	root.RegisterGenerateSkeleton[aifunctions.AiExtractRequest](aiExtractCmd)
	cmd.AddCommand(aiExtractCmd)
	aiParseDocumentCmd := newAiParseDocument()
	root.RegisterGenerateSkeleton[aifunctions.AiParseDocumentRequest](aiParseDocumentCmd)
	cmd.AddCommand(aiParseDocumentCmd)
	cmd.AddCommand(newCancelBatch())
	createBatchCmd := newCreateBatch()
	root.RegisterGenerateSkeleton[aifunctions.Batch](createBatchCmd)
	cmd.AddCommand(createBatchCmd)
	cmd.AddCommand(newGetBatch())
	cmd.AddCommand(newListBatches())

	// Apply optional overrides to this command.
	for _, fn := range cmdOverrides {
		fn(cmd)
	}
}

// start ai-classify command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var aiClassifyOverrides []func(
	*cobra.Command,
	*aifunctions.AiClassifyRequest,
)

func newAiClassify() *cobra.Command {
	cmd := &cobra.Command{}

	var aiClassifyReq aifunctions.AiClassifyRequest
	var aiClassifyJson flags.JsonFlag

	cmd.Flags().Var(&aiClassifyJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	// TODO: complex arg: options

	cmd.Use = "ai-classify"
	cmd.Short = `Classify text into labels.`
	cmd.Long = `Classify text into labels.

  Classifies content according to a set of provided labels. The AI Classify REST
  API has a default rate limit of 1,200 requests per minute per workspace.
  Contact your account team to request a higher limit.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		if cmd.Flags().Changed("json") {
			diags := aiClassifyJson.Unmarshal(&aiClassifyReq)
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

		response, err := w.AiFunctions.AiClassify(ctx, aiClassifyReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range aiClassifyOverrides {
		fn(cmd, &aiClassifyReq)
	}

	return cmd
}

// start ai-decide command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var aiDecideOverrides []func(
	*cobra.Command,
	*aifunctions.AiDecideRequest,
)

func newAiDecide() *cobra.Command {
	cmd := &cobra.Command{}

	var aiDecideReq aifunctions.AiDecideRequest
	var aiDecideJson flags.JsonFlag

	cmd.Flags().Var(&aiDecideJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	// TODO: complex arg: options

	cmd.Use = "ai-decide"
	cmd.Short = `Get fast structured decisions.`
	cmd.Long = `Get fast structured decisions.

  Turn text and structured data into decisions your application can use. Define
  questions and criteria to choose an option, estimate a probability, or assign
  a score given a provided state. The AI Decide REST API has a default rate
  limit of 1,200 requests per minute per workspace. Contact your account team to
  request a higher limit.

  > **Note:** The v1 AI Decide syntax supporting strings and objects in state
  and objects and arrays in instructions will no longer be supported starting
  February 1, 2027. To use AI Decide, you must set options.version to "2.0",
  pass an array of typed content objects to state, and a nonblank string to
  instructions.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		if cmd.Flags().Changed("json") {
			diags := aiDecideJson.Unmarshal(&aiDecideReq)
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

		response, err := w.AiFunctions.AiDecide(ctx, aiDecideReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range aiDecideOverrides {
		fn(cmd, &aiDecideReq)
	}

	return cmd
}

// start ai-extract command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var aiExtractOverrides []func(
	*cobra.Command,
	*aifunctions.AiExtractRequest,
)

func newAiExtract() *cobra.Command {
	cmd := &cobra.Command{}

	var aiExtractReq aifunctions.AiExtractRequest
	var aiExtractJson flags.JsonFlag

	cmd.Flags().Var(&aiExtractJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	// TODO: complex arg: options

	cmd.Use = "ai-extract"
	cmd.Short = `Extract structured data from text.`
	cmd.Long = `Extract structured data from text.

  Extracts structured data from text and documents according to a provided
  schema. The AI Extract REST API has a default rate limit of 120 requests per
  minute per workspace. Contact your account team to request a higher limit.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		if cmd.Flags().Changed("json") {
			diags := aiExtractJson.Unmarshal(&aiExtractReq)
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

		response, err := w.AiFunctions.AiExtract(ctx, aiExtractReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range aiExtractOverrides {
		fn(cmd, &aiExtractReq)
	}

	return cmd
}

// start ai-parse-document command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var aiParseDocumentOverrides []func(
	*cobra.Command,
	*aifunctions.AiParseDocumentRequest,
)

func newAiParseDocument() *cobra.Command {
	cmd := &cobra.Command{}

	var aiParseDocumentReq aifunctions.AiParseDocumentRequest
	var aiParseDocumentJson flags.JsonFlag

	cmd.Flags().Var(&aiParseDocumentJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	// TODO: complex arg: options

	cmd.Use = "ai-parse-document CONTENT"
	cmd.Short = `Parse documents into structured content.`
	cmd.Long = `Parse documents into structured content.

  Parse structured content from unstructured documents.

  Arguments:
    CONTENT: The document to parse. The REST API accepts a Unity Catalog volume path to
      the source file or a base64 data URL containing the file bytes (for
      example, data:application/pdf;base64,<encoded-file-bytes> or
      data:image/jpeg;base64,<encoded-file-bytes>). Supported formats: PDF,
      DOCX, DOC, PPTX, PPT, JPG, JPEG, PNG, TIFF. Accepts up to 100 pages and
      100 MB per document.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(0)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, no positional arguments are allowed. Provide 'content' in your JSON input")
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
			diags := aiParseDocumentJson.Unmarshal(&aiParseDocumentReq)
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
			aiParseDocumentReq.Content = args[0]
		}

		response, err := w.AiFunctions.AiParseDocument(ctx, aiParseDocumentReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range aiParseDocumentOverrides {
		fn(cmd, &aiParseDocumentReq)
	}

	return cmd
}

// start cancel-batch command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var cancelBatchOverrides []func(
	*cobra.Command,
	*aifunctions.CancelBatchRequest,
)

func newCancelBatch() *cobra.Command {
	cmd := &cobra.Command{}

	var cancelBatchReq aifunctions.CancelBatchRequest

	cmd.Use = "cancel-batch NAME"
	cmd.Short = `*Beta* Cancel a batch.`
	cmd.Long = `This command is in Beta and may change without notice.

Cancel a batch.

  Starts the asynchronous cancellation of a batch. Requests in progress are
  stopped, and the results of the requests that finished are kept. Cancellation
  is best effort, so the batch can still complete.

  Arguments:
    NAME: Unique identifier of the batch. Format: batch_<id>.`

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

		cancelBatchReq.Name = args[0]

		response, err := w.AiFunctions.CancelBatch(ctx, cancelBatchReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range cancelBatchOverrides {
		fn(cmd, &cancelBatchReq)
	}

	return cmd
}

// start create-batch command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createBatchOverrides []func(
	*cobra.Command,
	*aifunctions.CreateBatchRequest,
)

func newCreateBatch() *cobra.Command {
	cmd := &cobra.Command{}

	var createBatchReq aifunctions.CreateBatchRequest
	createBatchReq.Batch = aifunctions.Batch{}
	var createBatchJson flags.JsonFlag

	cmd.Flags().Var(&createBatchJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	// TODO: map via StringToStringVar: params
	// TODO: complex arg: request_counts

	cmd.Use = "create-batch ENDPOINT INPUT_REF OUTPUT_REF"
	cmd.Short = `*Beta* Create a batch.`
	cmd.Long = `This command is in Beta and may change without notice.

Create a batch.

  Creates a batch that runs an AI function on every request in a JSONL file on a
  Unity Catalog volume. The batch runs asynchronously. To follow its progress,
  get the batch.

  Arguments:
    ENDPOINT: The AI function, for example ai_parse_document.
    INPUT_REF: Unity Catalog volume path of the JSONL input file. Each line is one
      request, in the form {"custom_id": ..., "body": ...}. The file can hold
      up to 50,000 requests and be up to 200 MiB.
    OUTPUT_REF: Unity Catalog volume path to write the JSONL output file to. If the path
      is a directory, the file is <path>/<name>_output.jsonl. Each line is the
      result of one request, in the form {"custom_id": ..., "response": ...},
      or {"custom_id": ..., "error": {"type": ..., "message": ...}} for a
      request that failed or did not finish.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(0)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, no positional arguments are allowed. Provide 'endpoint', 'input_ref', 'output_ref' in your JSON input")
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
			diags := createBatchJson.Unmarshal(&createBatchReq.Batch)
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
			createBatchReq.Batch.Endpoint = args[0]
		}
		if !cmd.Flags().Changed("json") {
			createBatchReq.Batch.InputRef = args[1]
		}
		if !cmd.Flags().Changed("json") {
			createBatchReq.Batch.OutputRef = args[2]
		}

		response, err := w.AiFunctions.CreateBatch(ctx, createBatchReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createBatchOverrides {
		fn(cmd, &createBatchReq)
	}

	return cmd
}

// start get-batch command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getBatchOverrides []func(
	*cobra.Command,
	*aifunctions.GetBatchRequest,
)

func newGetBatch() *cobra.Command {
	cmd := &cobra.Command{}

	var getBatchReq aifunctions.GetBatchRequest

	cmd.Use = "get-batch NAME"
	cmd.Short = `*Beta* Get a batch.`
	cmd.Long = `This command is in Beta and may change without notice.

Get a batch.

  Gets the latest status and progress of a batch.

  Arguments:
    NAME: Unique identifier of the batch. Format: batch_<id>.`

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

		getBatchReq.Name = args[0]

		response, err := w.AiFunctions.GetBatch(ctx, getBatchReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getBatchOverrides {
		fn(cmd, &getBatchReq)
	}

	return cmd
}

// start list-batches command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listBatchesOverrides []func(
	*cobra.Command,
	*aifunctions.ListBatchesRequest,
)

func newListBatches() *cobra.Command {
	cmd := &cobra.Command{}

	var listBatchesReq aifunctions.ListBatchesRequest
	// Registered for all paginated methods. Validated at call time in the
	// method-call template. Paginated list methods never have Wait or LRO
	// branches, so the method-call path is always reached.
	var listBatchesLimit int

	cmd.Flags().IntVar(&listBatchesReq.PageSize, "page-size", listBatchesReq.PageSize, `Maximum number of batches to return in one page.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listBatchesLimit, "limit", 0, `Maximum number of results to return.`)

	// Hidden pagination flags (internal API parameters).
	cmd.Flags().StringVar(&listBatchesReq.PageToken, "page-token", listBatchesReq.PageToken, `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-batches"
	cmd.Short = `*Beta* List batches.`
	cmd.Long = `This command is in Beta and may change without notice.

List batches.

  Lists the batches that the caller created in this workspace.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(0)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		response := w.AiFunctions.ListBatches(ctx, listBatchesReq)
		if listBatchesLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listBatchesLimit)
		}
		if listBatchesLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listBatchesLimit)
		}

		return cmdio.RenderIterator(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listBatchesOverrides {
		fn(cmd, &listBatchesReq)
	}

	return cmd
}

// end service AiFunctions
