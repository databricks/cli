package aircmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/cli/libs/shellquote"
	"github.com/databricks/cli/libs/textutil"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/listing"
	"github.com/databricks/databricks-sdk-go/service/files"
	"github.com/spf13/cobra"
)

// defaultRegisterTimeout bounds the wait for a checkpoint's weights to be copied.
const defaultRegisterTimeout = time.Hour

// registerResult is the JSON payload for `air models register`.
type registerResult struct {
	Status       string        `json:"status"`
	DryRun       bool          `json:"dry_run,omitempty"`
	Plan         *registerPlan `json:"plan,omitempty"`
	UCModel      string        `json:"uc_model,omitempty"`
	ModelVersion string        `json:"model_version,omitempty"`
	ModelID      string        `json:"model_id,omitempty"`
	// EnvironmentStagingFailed is set when the version's serving environment
	// couldn't be prepared ahead of time, so an endpoint can be slower to start.
	EnvironmentStagingFailed bool `json:"environment_staging_failed,omitempty"`
	// EnvironmentStagingFailureMessage is the server's reason the serving environment
	// failed, set with EnvironmentStagingFailed when the server gives one.
	EnvironmentStagingFailureMessage string `json:"environment_staging_failure_message,omitempty"`
}

// registerPlan is the registration a dry run reports: what serves the checkpoint,
// command or dedicated, and the request that would register it, without the key a
// run generates.
type registerPlan struct {
	Variant string                      `json:"variant"`
	Request registerModelPackageRequest `json:"request"`
}

// registerOptions are the `air models register` flags.
type registerOptions struct {
	file        string
	overrides   []string
	modelSource string
	ucModel     string
	// flagsSet records which of the model source and model flags were passed, so an
	// empty value (say, from an unset shell variable) fails instead of falling back to
	// the file.
	flagsSet map[string]bool
	dryRun   bool
	timeout  time.Duration
}

// newModelsCommand groups the commands that operate on Unity Catalog models
// themselves, rather than on runs or endpoints. It holds only register for now.
func newModelsCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "models",
		Short: "Register model versions in Unity Catalog",
		// Hidden until the registration API is available in every workspace.
		Hidden: true,
		RunE:   runModels,
	}
	cmd.AddCommand(newRegisterCommand())
	return cmd
}

// runModels runs `air models` itself, which only lists its subcommands. An unknown
// subcommand is reported as root reports it, and as the JSON error envelope in JSON mode.
func runModels(cmd *cobra.Command, args []string) error {
	err := root.ReportUnknownSubcommand(cmd, args)
	if err == nil || !jsonOutput(cmd) {
		return err
	}
	return renderInvalidArgs(cmd, err)
}

func newRegisterCommand() *cobra.Command {
	return newRegisterCommandWithPollInterval(registrationPollInterval)
}

func newRegisterCommandWithPollInterval(pollInterval time.Duration) *cobra.Command {
	var opts registerOptions
	cmd := &cobra.Command{
		Use:   "register",
		Args:  noModelArgs,
		Short: "Register a checkpoint or logged model as a model version in Unity Catalog",
		Long: `Register a checkpoint in a Unity Catalog volume, or a logged model, as a new
version of a Unity Catalog model, ready to serve with databricks air serve.

Describe the registration in a YAML file (see --file), or name the checkpoint and
the model with --model-source and --uc-model. A file with engine registers a
checkpoint served by your command; without engine, Databricks serves the
checkpoint with dedicated inference. A logged model (models:/m-<id>), such as one
a training run logged, is served as it was logged.

air models register copies the checkpoint's weights, or the logged model's files,
into the version and waits until the version is ready. Every run registers a new
version: one that fails or is interrupted may leave its version pending, and
running the command again registers another. To look up a YAML field, pass its
path to -h as a separate argument:

  databricks air models register -h config                 all fields, with examples
  databricks air models register -h config.engine          one section`,
		Example: `  # Register a checkpoint described in a file
  databricks air models register -f register.yaml

  # Register a checkpoint for dedicated inference
  databricks air models register --model-source /Volumes/main/weights/gemma4_e4b --uc-model main.serving.gemma4

  # Register a model a training run logged
  databricks air models register --model-source models:/m-0123456789abcdef0123456789abcdef --uc-model main.serving.fraud_scorer`,
	}
	cmd.SetHelpFunc(schemaHelp(registerSchema, registerCommandPath, false, nil))
	cmd.SetFlagErrorFunc(modelFlagErrorFunc)

	// List flags in declaration order (most used first) rather than alphabetically.
	cmd.Flags().SortFlags = false
	cmd.Flags().StringVarP(&opts.file, "file", "f", "", "Path to the registration YAML config")
	cmd.Flags().StringVar(&opts.modelSource, modelSourceFlag, "", "Volume directory of the checkpoint, or a logged model as models:/m-<id>, overriding the file's model_source")
	cmd.Flags().StringVar(&opts.ucModel, ucModelFlag, "", "Unity Catalog model to register a version of, overriding the file's uc_model")
	cmd.Flags().StringArrayVar(&opts.overrides, "override", nil, "Set a config field, over the file's or without a file, e.g. engine.environment.version=6 (repeatable)")
	cmd.Flags().BoolVar(&opts.dryRun, "dry-run", false, "Validate the config, and show the plan, without changing anything")
	cmd.Flags().DurationVar(&opts.timeout, "timeout", defaultRegisterTimeout, "How long to wait for the version to be ready")

	// --dry-run never authenticates, so it reports config mistakes without
	// credentials.
	cmd.PreRunE = func(cmd *cobra.Command, args []string) error {
		if opts.dryRun {
			return nil
		}
		if err := root.MustWorkspaceClient(cmd, args); err != nil {
			return renderWorkspaceClientError(cmd.Context(), cmd, err)
		}
		return nil
	}

	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		opts.flagsSet = changedFlags(cmd, modelSourceFlag, ucModelFlag)
		return renderModelError(cmd, runRegister(cmd, opts, pollInterval))
	}
	return cmd
}

// loadRegisterConfig reads the config from --file, if set, then applies the
// --model-source and --uc-model flags over it, and validates the result.
func loadRegisterConfig(ctx context.Context, opts registerOptions) (*registerConfig, error) {
	if err := validateRegisterFlags(opts); err != nil {
		return nil, err
	}
	cfg := &registerConfig{}
	switch {
	// Without a file, the --override entries alone make up the config.
	case opts.file != "" || len(opts.overrides) > 0:
		loaded, document, err := loadModelConfig[registerConfig](ctx, opts.file, opts.overrides, registerSchema(), registerCommandPath)
		if err != nil {
			return nil, err
		}
		// YAML reads an engine whose fields are all commented out as no engine, which
		// would register the checkpoint for dedicated inference instead.
		if node, _ := mappingValue(document.Content[0], "engine"); loaded.Engine == nil && node != nil {
			return nil, errors.New("engine is empty: set engine.command and engine.environment, or remove engine: a checkpoint is then served with dedicated inference, and a logged model is served as it was logged")
		}
		cfg = loaded
	}
	if opts.modelSource != "" {
		cfg.ModelSource = opts.modelSource
	}
	if opts.ucModel != "" {
		cfg.UCModel = opts.ucModel
	}
	if opts.file == "" && (cfg.ModelSource == "" || cfg.UCModel == "") {
		return nil, errors.New("set --file, or both --model-source and --uc-model")
	}
	return cfg, cfg.validate()
}

// validateRegisterFlags checks the model source and model flags that were passed,
// naming the flag in the error.
func validateRegisterFlags(opts registerOptions) error {
	for _, flag := range []struct{ name, value string }{{modelSourceFlag, opts.modelSource}, {ucModelFlag, opts.ucModel}} {
		if opts.flagsSet[flag.name] && strings.TrimSpace(flag.value) == "" {
			return fmt.Errorf("--%s cannot be empty", flag.name)
		}
	}
	if opts.modelSource != "" {
		if err := validateModelSource("--"+modelSourceFlag, opts.modelSource); err != nil {
			return err
		}
	}
	if opts.ucModel != "" {
		return validateUCModelName(opts.ucModel, "--"+ucModelFlag, "")
	}
	return nil
}

func runRegister(cmd *cobra.Command, opts registerOptions, pollInterval time.Duration) error {
	ctx := cmd.Context()
	if opts.dryRun {
		// The real run fails on the profile before it reads anything else.
		if err := checkDryRunProfile(ctx, cmd); err != nil {
			return withCode(codeInvalidArgs, false, err)
		}
	}
	if opts.timeout <= 0 {
		return withCode(codeInvalidArgs, false, fmt.Errorf("--timeout must be positive, got %s", opts.timeout))
	}
	cfg, err := loadRegisterConfig(ctx, opts)
	if err != nil {
		return withCode(codeInvalidArgs, false, err)
	}

	jsonOut := root.OutputType(cmd) == flags.OutputJSON
	if opts.dryRun {
		return renderRegisterDryRun(ctx, cfg, jsonOut)
	}

	w := cmdctx.WorkspaceClient(ctx)
	ctx, cancel := context.WithTimeout(ctx, opts.timeout)
	defer cancel()
	ctx, stop := notifyStop(ctx)
	defer stop()

	// A logged model has no folder to look at: its files are the server's to copy.
	if !cfg.isLoggedModel() && sourceIsEmpty(ctx, w, cfg.ModelSource) {
		// Named as the user wrote it: the flag when it gave the folder.
		field := "model_source"
		if opts.modelSource != "" {
			field = "--" + modelSourceFlag
		}
		return withCode(codeInvalidArgs, false, fmt.Errorf("%s %s is empty: copy the checkpoint's files into it, then register", field, cfg.ModelSource))
	}
	if stopped := stoppedWaiting(ctx, nil); stopped != nil {
		return fmt.Errorf("air models register %w before it registered anything", stopped)
	}

	resp, err := registerVersion(ctx, w, cfg, pollInterval, !jsonOut)
	if err != nil {
		return err
	}
	result := registerResult{
		Status:                           "READY",
		UCModel:                          cfg.UCModel,
		ModelVersion:                     resp.ModelVersion,
		ModelID:                          resp.ModelID,
		EnvironmentStagingFailed:         resp.environmentState() == stagingStateFailed,
		EnvironmentStagingFailureMessage: resp.environmentFailureReason(),
	}
	if jsonOut {
		return renderEnvelope(ctx, result)
	}
	if result.EnvironmentStagingFailed {
		warning := "Warning: the version's serving environment couldn't be prepared ahead of time, so an endpoint can be slower to start, or fail to start."
		if result.EnvironmentStagingFailureMessage != "" {
			warning += " " + result.EnvironmentStagingFailureMessage
		}
		cmdio.LogString(ctx, warning)
	}
	serve := []string{serveCommandPath, "--" + ucModelFlag, shellquote.BashArg(cfg.UCModel), "--" + endpointNameFlag, "<endpoint>", "--" + modelVersionFlag, shellquote.BashArg(resp.ModelVersion)}
	if profile := w.Config.Profile; profile != "" {
		serve = append(serve, "-p", shellquote.BashArg(profile))
	}
	fmt.Fprintf(cmd.OutOrStdout(), "Version %s of %s is ready. To serve it, run:\n  %s\n", textutil.EscapeControlOneLine(resp.ModelVersion), cfg.UCModel, strings.Join(serve, " "))
	return nil
}

// sourceProbeTimeout bounds the look at the checkpoint's folder, which runs before
// anything is printed: the SDK repeats a throttled request for minutes.
const sourceProbeTimeout = 15 * time.Second

// sourceIsEmpty reports whether the checkpoint's folder was listed and has no
// entries. The server accepts such a folder and fails only when it copies the
// weights, which reads as a problem with the files' permissions and leaves a
// version behind. Any other answer, such as a folder the caller may not list or no
// answer in time, isn't empty: the server reads the folder itself. Nor is a folder
// that holds only empty subfolders, which the server still fails to copy: telling
// that apart would take a walk of the whole folder.
func sourceIsEmpty(ctx context.Context, w *databricks.WorkspaceClient, source string) bool {
	ctx, cancel := context.WithTimeout(ctx, sourceProbeTimeout)
	defer cancel()
	entries := w.Files.ListDirectoryContents(ctx, files.ListDirectoryContentsRequest{DirectoryPath: strings.TrimRight(source, "/"), PageSize: 1})
	_, err := entries.Next(ctx)
	return errors.Is(err, listing.ErrNoMoreItems)
}

// renderRegisterDryRun reports the registration of a valid config, without
// changing anything.
func renderRegisterDryRun(ctx context.Context, cfg *registerConfig, jsonOut bool) error {
	plan := registerPlan{Variant: cfg.variant(), Request: cfg.registrationRequest("")}
	if jsonOut {
		return renderEnvelope(ctx, registerResult{Status: "DRY_RUN_OK", DryRun: true, Plan: &plan})
	}
	served := "its command"
	switch plan.Variant {
	case variantDedicated:
		served = "dedicated inference"
	case variantLoggedModel:
		served = "its own MLmodel"
	}
	described, err := json.MarshalIndent(plan, "  ", "  ")
	if err != nil {
		return withCode(codeInternalError, false, err)
	}
	cmdio.LogString(ctx, fmt.Sprintf("Dry run: would register a new version of %s from %s, served by %s:\n  %s", cfg.UCModel, cfg.ModelSource, served, described))
	cmdio.LogString(ctx, "Dry run: configuration is valid; nothing was changed.")
	return nil
}

// registerAgain is what to do about a registration that didn't finish: nothing
// continues one, so another run registers a new version.
const registerAgain = "Run the command again to register a new version."

// registerVersion registers the version and makes it ready to serve, showing
// progress on a spinner in a terminal, or as lines on a stderr that isn't one.
func registerVersion(ctx context.Context, w *databricks.WorkspaceClient, cfg *registerConfig, pollInterval time.Duration, show bool) (*registerModelPackageResponse, error) {
	// The server requires a key. A new one for each run registers a new version
	// each time, and lets this run repeat a request whose response was lost without
	// registering the checkpoint twice.
	req := cfg.registrationRequest(effectiveIdempotencyToken("", nil))

	display := newWaitDisplay(ctx, show, "Registering a version of "+cfg.UCModel)
	defer display.done()
	resp, err := registerAndFinalize(ctx, w, req, pollInterval, func(resp *registerModelPackageResponse) {
		display.update(registrationProgress(cfg, resp))
	})
	if err == nil {
		return resp, nil
	}
	if errors.Is(err, errStagingFailed) {
		copying, files := "copying the weights in "+cfg.ModelSource, "every file in "+cfg.ModelSource
		if cfg.isLoggedModel() {
			copying, files = "copying the files of "+cfg.ModelSource, "the logged model's files"
		}
		// Without the server's reason, a copy can fail for reasons that aren't the files, so
		// the files are what to check once another run failed too. With one, the reason says
		// what to do, so the advice is left out.
		failed := fmt.Sprintf("%s into version %s of %s failed%s", copying, textutil.EscapeControlOneLine(resp.ModelVersion), cfg.UCModel, stagingFailureReasons(resp))
		if resp.weightsFailureReason() == "" {
			failed += " " + registerAgain + " If that fails too, check that you can read " + files
		}
		return nil, withCode(codeStagingFailed, true, errors.New(failed))
	}
	if stopped := stoppedWaiting(ctx, err); stopped != nil {
		again := registerAgain
		if errors.Is(stopped, errTimedOut) {
			again = "Run the command again with a longer --timeout to register a new version."
		}
		switch {
		// Without a response, the request may not have registered a version.
		case resp == nil:
			return nil, fmt.Errorf("air models register %w while registering a version of %s. %s", stopped, cfg.UCModel, again)
		// Once the wait for the copy is over, the request that finalizes the version
		// may have reached the server.
		case resp.weightsState() != stagingStateInProgress:
			return nil, fmt.Errorf("air models register %w while finalizing version %s of %s. Unless the version is ready, it stays pending and can't be served. %s", stopped, textutil.EscapeControlOneLine(resp.ModelVersion), cfg.UCModel, again)
		}
		return nil, fmt.Errorf("air models register %w while registering version %s of %s, which stays pending and can't be served. %s", stopped, textutil.EscapeControlOneLine(resp.ModelVersion), cfg.UCModel, again)
	}
	failed := fmt.Errorf("registering a version of %s failed: %w", cfg.UCModel, err)
	_, retryable := modelErrorCode(err)
	// What the failure leaves behind, said after the server's message.
	var left string
	_, finalizing := errors.AsType[*finalizeError](err)
	switch {
	case finalizing:
		failed = fmt.Errorf("finalizing version %s of %s failed: %w", textutil.EscapeControlOneLine(resp.ModelVersion), cfg.UCModel, err)
		left = "The version stays pending and can't be served."
		if retryable {
			// The request may have finalized the version before it failed.
			left = "Unless the version is ready, it stays pending and can't be served."
		}
	case resp != nil:
		// The version exists, and nothing finalizes it once this run gives up on it.
		failed = fmt.Errorf("version %s of %s was registered and stays pending, because checking on its copy failed: %w", textutil.EscapeControlOneLine(resp.ModelVersion), cfg.UCModel, err)
	case retryable:
		// A register request that failed this way may still have reached the server.
		left = "The request may still have registered a version, which stays pending."
	}
	if retryable {
		left = strings.TrimSpace(left + " " + registerAgain)
	}
	if left == "" {
		return nil, failed
	}
	return nil, fmt.Errorf("%w\n\n%s", failed, left)
}

// stagingFailureReasons returns what follows "failed" in the error of a failed copy:
// the server's reasons, one sentence each. The environment's is introduced by name,
// since the server's sentence may not say which part failed. A reason both parts share
// is given once, after saying that both failed.
func stagingFailureReasons(resp *registerModelPackageResponse) string {
	weights, environment := resp.weightsFailureReason(), resp.environmentFailureReason()
	if weights != "" && weights == environment {
		return ", and so did preparing the serving environment. " + weights
	}
	reasons := "."
	if weights != "" {
		reasons += " " + weights
	}
	if environment != "" {
		reasons += " Preparing the serving environment failed too. " + environment
	}
	return reasons
}

// registrationProgress describes a registration response on the spinner.
func registrationProgress(cfg *registerConfig, resp *registerModelPackageResponse) string {
	state := resp.weightsState()
	switch state {
	case "":
		return fmt.Sprintf("Registering version %s of %s…", textutil.EscapeControlOneLine(resp.ModelVersion), cfg.UCModel)
	case stagingStateSucceeded:
		return fmt.Sprintf("Finalizing version %s of %s…", textutil.EscapeControlOneLine(resp.ModelVersion), cfg.UCModel)
	}
	if cfg.isLoggedModel() {
		return fmt.Sprintf("Staging version %s of %s (%s)…", textutil.EscapeControlOneLine(resp.ModelVersion), cfg.UCModel, textutil.EscapeControlOneLine(state))
	}
	return fmt.Sprintf("Copying the weights into version %s of %s (%s)…", textutil.EscapeControlOneLine(resp.ModelVersion), cfg.UCModel, textutil.EscapeControlOneLine(state))
}
