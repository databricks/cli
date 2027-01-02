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
	"github.com/databricks/cli/libs/sdkgo"
	"github.com/databricks/databricks-sdk-go/service/aifunctions"
	aifunctionsv1 "github.com/databricks/sdk-go/aifunctions/v1"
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
	aiClassifyCmd := newAiClassify(ctx)
	root.RegisterGenerateSkeleton[aifunctions.AiClassifyRequest](aiClassifyCmd)
	cmd.AddCommand(aiClassifyCmd)
	aiDecideCmd := newAiDecide(ctx)
	root.RegisterGenerateSkeleton[aifunctions.AiDecideRequest](aiDecideCmd)
	cmd.AddCommand(aiDecideCmd)
	aiExtractCmd := newAiExtract(ctx)
	root.RegisterGenerateSkeleton[aifunctions.AiExtractRequest](aiExtractCmd)
	cmd.AddCommand(aiExtractCmd)
	aiParseDocumentCmd := newAiParseDocument(ctx)
	root.RegisterGenerateSkeleton[aifunctions.AiParseDocumentRequest](aiParseDocumentCmd)
	cmd.AddCommand(aiParseDocumentCmd)
	cmd.AddCommand(newCancelBatch(ctx))
	createBatchCmd := newCreateBatch(ctx)
	root.RegisterGenerateSkeleton[aifunctions.Batch](createBatchCmd)
	cmd.AddCommand(createBatchCmd)
	cmd.AddCommand(newGetBatch(ctx))
	cmd.AddCommand(newListBatches(ctx))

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

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var aiClassifyModularOverrides []func(
	*cobra.Command,
	*aifunctionsv1.AiClassifyRequest,
)

func newAiClassify(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "ai-functions", newAiClassifyLegacy, newAiClassifyModular)
}

func newAiClassifyLegacy() *cobra.Command {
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

func newAiClassifyModular() *cobra.Command {
	cmd := &cobra.Command{}

	var aiClassifyReq aifunctionsv1.AiClassifyRequest
	var aiClassifyJson flags.JsonFlag

	cmd.Flags().Var(&aiClassifyJson, "json", `either inline JSON string or @path/to/file.json with request body`)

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
		c, err := sdkgo.NewClient(ctx, w.Config, aifunctionsv1.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&aiClassifyJson, &aiClassifyReq, &climodMapping, "aifunctions/v1.AiClassifyRequest")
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

		response, err := c.AiClassify(ctx, aiClassifyReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range aiClassifyModularOverrides {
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

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var aiDecideModularOverrides []func(
	*cobra.Command,
	*aifunctionsv1.AiDecideRequest,
)

func newAiDecide(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "ai-functions", newAiDecideLegacy, newAiDecideModular)
}

func newAiDecideLegacy() *cobra.Command {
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

func newAiDecideModular() *cobra.Command {
	cmd := &cobra.Command{}

	var aiDecideReq aifunctionsv1.AiDecideRequest
	var aiDecideJson flags.JsonFlag

	cmd.Flags().Var(&aiDecideJson, "json", `either inline JSON string or @path/to/file.json with request body`)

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
		c, err := sdkgo.NewClient(ctx, w.Config, aifunctionsv1.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&aiDecideJson, &aiDecideReq, &climodMapping, "aifunctions/v1.AiDecideRequest")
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

		response, err := c.AiDecide(ctx, aiDecideReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range aiDecideModularOverrides {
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

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var aiExtractModularOverrides []func(
	*cobra.Command,
	*aifunctionsv1.AiExtractRequest,
)

func newAiExtract(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "ai-functions", newAiExtractLegacy, newAiExtractModular)
}

func newAiExtractLegacy() *cobra.Command {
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

func newAiExtractModular() *cobra.Command {
	cmd := &cobra.Command{}

	var aiExtractReq aifunctionsv1.AiExtractRequest
	var aiExtractJson flags.JsonFlag

	cmd.Flags().Var(&aiExtractJson, "json", `either inline JSON string or @path/to/file.json with request body`)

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
		c, err := sdkgo.NewClient(ctx, w.Config, aifunctionsv1.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&aiExtractJson, &aiExtractReq, &climodMapping, "aifunctions/v1.AiExtractRequest")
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

		response, err := c.AiExtract(ctx, aiExtractReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range aiExtractModularOverrides {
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

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var aiParseDocumentModularOverrides []func(
	*cobra.Command,
	*aifunctionsv1.AiParseDocumentRequest,
)

func newAiParseDocument(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "ai-functions", newAiParseDocumentLegacy, newAiParseDocumentModular)
}

func newAiParseDocumentLegacy() *cobra.Command {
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

func newAiParseDocumentModular() *cobra.Command {
	cmd := &cobra.Command{}

	var aiParseDocumentReq aifunctionsv1.AiParseDocumentRequest
	var aiParseDocumentJson flags.JsonFlag

	cmd.Flags().Var(&aiParseDocumentJson, "json", `either inline JSON string or @path/to/file.json with request body`)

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
		c, err := sdkgo.NewClient(ctx, w.Config, aifunctionsv1.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&aiParseDocumentJson, &aiParseDocumentReq, &climodMapping, "aifunctions/v1.AiParseDocumentRequest")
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
			aiParseDocumentReq.Content = &args[0]
		}

		// The classic SDK sends a required field that nothing sets as its zero value.
		if aiParseDocumentReq.Content == nil {
			aiParseDocumentReq.Content = new(string)
		}

		response, err := c.AiParseDocument(ctx, aiParseDocumentReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range aiParseDocumentModularOverrides {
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

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var cancelBatchModularOverrides []func(
	*cobra.Command,
	*aifunctionsv1.CancelBatchRequest,
)

func newCancelBatch(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "ai-functions", newCancelBatchLegacy, newCancelBatchModular)
}

func newCancelBatchLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var cancelBatchReq aifunctions.CancelBatchRequest

	cmd.Use = "cancel-batch NAME"
	cmd.Short = `Cancel a batch.`
	cmd.Long = `Cancel a batch.

  Starts the asynchronous cancellation of a batch. Requests in progress are
  stopped, and the results of the requests that finished are kept. Cancellation
  is best effort, so the batch can still complete.

  Arguments:
    NAME: Unique identifier of the batch. Format: batch_<id>.`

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

func newCancelBatchModular() *cobra.Command {
	cmd := &cobra.Command{}

	var cancelBatchReq aifunctionsv1.CancelBatchRequest

	cmd.Use = "cancel-batch NAME"
	cmd.Short = `Cancel a batch.`
	cmd.Long = `Cancel a batch.

  Starts the asynchronous cancellation of a batch. Requests in progress are
  stopped, and the results of the requests that finished are kept. Cancellation
  is best effort, so the batch can still complete.

  Arguments:
    NAME: Unique identifier of the batch. Format: batch_<id>.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, aifunctionsv1.NewClient)
		if err != nil {
			return err
		}
		cancelBatchReq.Name = &args[0]

		response, err := c.CancelBatch(ctx, cancelBatchReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range cancelBatchModularOverrides {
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

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createBatchModularOverrides []func(
	*cobra.Command,
	*aifunctionsv1.CreateBatchRequest,
)

func newCreateBatch(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "ai-functions", newCreateBatchLegacy, newCreateBatchModular)
}

func newCreateBatchLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var createBatchReq aifunctions.CreateBatchRequest
	createBatchReq.Batch = aifunctions.Batch{}
	var createBatchJson flags.JsonFlag

	cmd.Flags().Var(&createBatchJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	// TODO: map via StringToStringVar: params
	// TODO: complex arg: request_counts

	cmd.Use = "create-batch ENDPOINT INPUT_REF OUTPUT_REF"
	cmd.Short = `Create a batch.`
	cmd.Long = `Create a batch.

  Creates a batch that runs an AI function on every request in a JSONL file on a
  Unity Catalog volume. The batch runs asynchronously. To follow its progress,
  get the batch.

  Arguments:
    ENDPOINT: The AI function: ai_classify, ai_decide, ai_extract, or
      ai_parse_document.
    INPUT_REF: Unity Catalog volume path of the JSONL input file (or a volume directory
      for ai_parse_document). Each line is one request in the form
      {"custom_id": ..., "body": ...}, up to 50,000 requests and 200 MiB.

      body holds per-request arguments under their SQL parameter names (see
      params). Inline binary and base64 media inputs are not supported; pass
      Unity Catalog volume paths for multimodal media (for example, documents
      for ai_parse_document and image files for ai_decide).

      For example, a line for ai_classify with per-row labels:

      json {"custom_id": "ticket-1", "body": {"content": "The mug arrived
      damaged.", "labels": ["refund", "support"]}}

      For example, a line for ai_decide with an image in a volume:

      json {"custom_id": "ticket-1", "body": {"state": [{"type": "text",
      "text": "The mug arrived damaged."}, {"type": "image", "file":
      "/Volumes/main/default/batch/ticket-1.png"}]}}
    OUTPUT_REF: Unity Catalog volume path to write the JSONL output file to. If the path
      is a directory, the file is <path>/<name>_output.jsonl. Each line is the
      result of one request, in the form {"custom_id": ..., "response": ...},
      or {"custom_id": ..., "error": {"type": ..., "message": ...}} for a
      request that failed or did not finish.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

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

func newCreateBatchModular() *cobra.Command {
	cmd := &cobra.Command{}

	var createBatchReq aifunctionsv1.CreateBatchRequest
	createBatchReq.Batch = &aifunctionsv1.Batch{}
	var createBatchJson flags.JsonFlag

	cmd.Flags().Var(&createBatchJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Use = "create-batch ENDPOINT INPUT_REF OUTPUT_REF"
	cmd.Short = `Create a batch.`
	cmd.Long = `Create a batch.

  Creates a batch that runs an AI function on every request in a JSONL file on a
  Unity Catalog volume. The batch runs asynchronously. To follow its progress,
  get the batch.

  Arguments:
    ENDPOINT: The AI function: ai_classify, ai_decide, ai_extract, or
      ai_parse_document.
    INPUT_REF: Unity Catalog volume path of the JSONL input file (or a volume directory
      for ai_parse_document). Each line is one request in the form
      {"custom_id": ..., "body": ...}, up to 50,000 requests and 200 MiB.

      body holds per-request arguments under their SQL parameter names (see
      params). Inline binary and base64 media inputs are not supported; pass
      Unity Catalog volume paths for multimodal media (for example, documents
      for ai_parse_document and image files for ai_decide).

      For example, a line for ai_classify with per-row labels:

      json {"custom_id": "ticket-1", "body": {"content": "The mug arrived
      damaged.", "labels": ["refund", "support"]}}

      For example, a line for ai_decide with an image in a volume:

      json {"custom_id": "ticket-1", "body": {"state": [{"type": "text",
      "text": "The mug arrived damaged."}, {"type": "image", "file":
      "/Volumes/main/default/batch/ticket-1.png"}]}}
    OUTPUT_REF: Unity Catalog volume path to write the JSONL output file to. If the path
      is a directory, the file is <path>/<name>_output.jsonl. Each line is the
      result of one request, in the form {"custom_id": ..., "response": ...},
      or {"custom_id": ..., "error": {"type": ..., "message": ...}} for a
      request that failed or did not finish.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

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
		c, err := sdkgo.NewClient(ctx, w.Config, aifunctionsv1.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&createBatchJson, createBatchReq.Batch, &climodMapping, "aifunctions/v1.Batch")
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
			createBatchReq.Batch.Endpoint = &args[0]
		}
		if !cmd.Flags().Changed("json") {
			createBatchReq.Batch.InputRef = &args[1]
		}
		if !cmd.Flags().Changed("json") {
			createBatchReq.Batch.OutputRef = &args[2]
		}

		// The classic SDK sends a required field that nothing sets as its zero value.
		if createBatchReq.Batch.Endpoint == nil {
			createBatchReq.Batch.Endpoint = new(string)
		}
		if createBatchReq.Batch.InputRef == nil {
			createBatchReq.Batch.InputRef = new(string)
		}
		if createBatchReq.Batch.OutputRef == nil {
			createBatchReq.Batch.OutputRef = new(string)
		}

		response, err := c.CreateBatch(ctx, createBatchReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createBatchModularOverrides {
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

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getBatchModularOverrides []func(
	*cobra.Command,
	*aifunctionsv1.GetBatchRequest,
)

func newGetBatch(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "ai-functions", newGetBatchLegacy, newGetBatchModular)
}

func newGetBatchLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var getBatchReq aifunctions.GetBatchRequest

	cmd.Use = "get-batch NAME"
	cmd.Short = `Get a batch.`
	cmd.Long = `Get a batch.

  Gets the latest status and progress of a batch.

  Arguments:
    NAME: Unique identifier of the batch. Format: batch_<id>.`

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

func newGetBatchModular() *cobra.Command {
	cmd := &cobra.Command{}

	var getBatchReq aifunctionsv1.GetBatchRequest

	cmd.Use = "get-batch NAME"
	cmd.Short = `Get a batch.`
	cmd.Long = `Get a batch.

  Gets the latest status and progress of a batch.

  Arguments:
    NAME: Unique identifier of the batch. Format: batch_<id>.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, aifunctionsv1.NewClient)
		if err != nil {
			return err
		}
		getBatchReq.Name = &args[0]

		response, err := c.GetBatch(ctx, getBatchReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getBatchModularOverrides {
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

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listBatchesModularOverrides []func(
	*cobra.Command,
	*aifunctionsv1.ListBatchesRequest,
)

func newListBatches(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "ai-functions", newListBatchesLegacy, newListBatchesModular)
}

func newListBatchesLegacy() *cobra.Command {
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
	cmd.Short = `List batches.`
	cmd.Long = `List batches.

  Lists the batches that the caller created in this workspace.`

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

func newListBatchesModular() *cobra.Command {
	cmd := &cobra.Command{}

	var listBatchesReq aifunctionsv1.ListBatchesRequest
	var listBatchesLimit int
	flags.PtrVar(cmd.Flags(), &listBatchesReq.PageSize, "page-size", `Maximum number of batches to return in one page.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listBatchesLimit, "limit", 0, `Maximum number of results to return.`)
	flags.PtrVar(cmd.Flags(), &listBatchesReq.PageToken, "page-token", `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-batches"
	cmd.Short = `List batches.`
	cmd.Long = `List batches.

  Lists the batches that the caller created in this workspace.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, aifunctionsv1.NewClient)
		if err != nil {
			return err
		}

		if listBatchesLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listBatchesLimit)
		}
		if listBatchesLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listBatchesLimit)
		}
		items := c.ListBatchesIter(sdkgo.WithPaginationUserAgent(ctx), listBatchesReq)
		return cmdio.RenderSeq(cmdio.WithSortedKeys(ctx), items)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listBatchesModularOverrides {
		fn(cmd, &listBatchesReq)
	}

	return cmd
}

// end service AiFunctions
