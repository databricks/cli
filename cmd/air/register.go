package aircmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/cli/libs/shellquote"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/listing"
	"github.com/databricks/databricks-sdk-go/service/files"
	"github.com/spf13/cobra"
)

// defaultRegisterTimeout bounds the wait for a checkpoint's weights to be copied.
const defaultRegisterTimeout = time.Hour

// registerResult is the JSON payload for `air models register`.
type registerResult struct {
	Status         string        `json:"status"`
	DryRun         bool          `json:"dry_run,omitempty"`
	Plan           *registerPlan `json:"plan,omitempty"`
	UCModel        string        `json:"uc_model,omitempty"`
	ModelVersion   string        `json:"model_version,omitempty"`
	ModelID        string        `json:"model_id,omitempty"`
	IdempotencyKey string        `json:"idempotency_key,omitempty"`
	// EnvironmentStagingFailed is set when the version's serving environment
	// couldn't be prepared ahead of time, so an endpoint can be slower to start.
	EnvironmentStagingFailed bool `json:"environment_staging_failed,omitempty"`
	// EnvironmentStagingFailureMessage is the server's reason the serving environment
	// failed, set with EnvironmentStagingFailed when the server gives one.
	EnvironmentStagingFailureMessage string `json:"environment_staging_failure_message,omitempty"`
}

// registerPlan is the registration a dry run reports: what serves the checkpoint,
// command or dedicated, and the request that would register it. It has a key only
// when --idempotency-key gives one; otherwise a run generates it.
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
	// idempotencyKeySet records an explicit --idempotency-key, so an empty value
	// (say, from an unset shell variable) fails instead of registering anew.
	idempotencyKeySet  bool
	idempotencyKey     string
	retryFailedStaging bool
	timeout            time.Duration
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
into the version and waits until the version is ready. Registration is
idempotent: run it again with the idempotency key it prints to continue an
interrupted registration. To look up a YAML field, pass its path to -h as a
separate argument:

  databricks air models register -h config                 all fields, with examples
  databricks air models register -h config.engine          one section`,
		Example: `  # Register a checkpoint described in a file
  databricks air models register -f register.yaml

  # Register a checkpoint for dedicated inference
  databricks air models register --model-source /Volumes/main/weights/gemma4_e4b --uc-model main.serving.gemma4

  # Register a model a training run logged
  databricks air models register --model-source models:/m-0123456789abcdef0123456789abcdef --uc-model main.serving.fraud_scorer

  # Continue a registration that was interrupted
  databricks air models register -f register.yaml --idempotency-key 3f6c0b52-4c7e-4d0b-9b8e-0f7ad6a4c2d1`,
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
	cmd.Flags().StringVar(&opts.idempotencyKey, "idempotency-key", "", "Continue the registration that used this key, instead of registering another version")
	cmd.Flags().BoolVar(&opts.retryFailedStaging, "retry-failed-staging", false, "Stage the version again after staging failed, such as copying the checkpoint's weights")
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
		opts.idempotencyKeySet = cmd.Flags().Changed("idempotency-key")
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
		return validateUCModelName(opts.ucModel, "--"+ucModelFlag)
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
	if opts.idempotencyKeySet {
		if err := validateRegistrationKey(opts.idempotencyKey); err != nil {
			return withCode(codeInvalidArgs, false, err)
		}
	}
	// Without the failed registration's key, the flag would register another
	// version instead of copying the failed one's weights again.
	if opts.retryFailedStaging && !opts.idempotencyKeySet {
		return withCode(codeInvalidArgs, false, errors.New("--retry-failed-staging needs --idempotency-key: pass the key of the registration whose staging failed, which air models register printed"))
	}
	cfg, err := loadRegisterConfig(ctx, opts)
	if err != nil {
		return withCode(codeInvalidArgs, false, err)
	}

	jsonOut := root.OutputType(cmd) == flags.OutputJSON
	if opts.dryRun {
		return renderRegisterDryRun(ctx, cfg, opts, jsonOut)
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
		empty := field + " " + cfg.ModelSource + " is empty"
		// A registration continued with its key may have copied its weights already,
		// after which the folder is free to change. A new key can't be told from
		// one that is continued, so with a key this only warns.
		if !opts.idempotencyKeySet {
			return withCode(codeInvalidArgs, false, fmt.Errorf("%s: copy the checkpoint's files into it, then register", empty))
		}
		cmdio.LogString(ctx, fmt.Sprintf("Warning: %s. Unless this registration has copied its weights already, it fails when it copies them.", empty))
	}
	// Nothing has been registered yet, so there is nothing to continue.
	if stopped := stoppedWaiting(ctx, nil); stopped != nil {
		return fmt.Errorf("air models register %w before it registered anything", stopped)
	}

	key := effectiveIdempotencyToken(opts.idempotencyKey, nil)
	resp, err := registerVersion(ctx, w, cfg, opts, key, pollInterval, !jsonOut)
	if err != nil {
		return err
	}
	result := registerResult{
		Status:                           "READY",
		UCModel:                          cfg.UCModel,
		ModelVersion:                     resp.ModelVersion,
		ModelID:                          resp.ModelID,
		IdempotencyKey:                   key,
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
	fmt.Fprintf(cmd.OutOrStdout(), "Version %s of %s is ready. To serve it, run:\n  %s\n", stripControl(resp.ModelVersion), cfg.UCModel, strings.Join(serve, " "))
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
func renderRegisterDryRun(ctx context.Context, cfg *registerConfig, opts registerOptions, jsonOut bool) error {
	plan := registerPlan{Variant: cfg.variant(), Request: cfg.registrationRequest(opts.idempotencyKey)}
	plan.Request.RetryFailedStaging = opts.retryFailedStaging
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

// registerVersion registers the version and makes it ready to serve, showing
// progress on a spinner in a terminal, or as lines on a stderr that isn't one. Its
// errors say how to continue.
func registerVersion(ctx context.Context, w *databricks.WorkspaceClient, cfg *registerConfig, opts registerOptions, key string, pollInterval time.Duration, show bool) (*registerModelPackageResponse, error) {
	// Printed to stderr in every output mode, before the first request, so a run
	// that is killed can still be continued with this key.
	cmdio.LogString(ctx, fmt.Sprintf("Registering a version of %s with idempotency key %s", cfg.UCModel, key))
	req := cfg.registrationRequest(key)
	req.RetryFailedStaging = opts.retryFailedStaging

	display := newWaitDisplay(ctx, show, "Registering a version of "+cfg.UCModel)
	defer display.done()
	resp, err := registerAndFinalize(ctx, w, req, pollInterval, func(resp *registerModelPackageResponse) {
		display.update(registrationProgress(cfg, resp))
	})
	if err == nil {
		return resp, nil
	}
	resume := registerResumeCommand(w.Config.Profile, opts, key, !show, nil)
	if errors.Is(err, errStagingFailed) {
		retry := opts
		retry.retryFailedStaging = true
		command := registerResumeCommand(w.Config.Profile, retry, key, !show, nil)
		copying, files := "copying the weights in "+cfg.ModelSource, "every file in "+cfg.ModelSource
		if cfg.isLoggedModel() {
			copying, files = "copying the files of "+cfg.ModelSource, "the logged model's files"
		}
		failed := fmt.Sprintf("%s into version %s of %s failed%s", copying, stripControl(resp.ModelVersion), cfg.UCModel, stagingFailureReasons(resp))
		// The server's reason for the copy says what to do, so the check of the files is
		// left out. Without one, the server doesn't say why a copy failed, and it can fail
		// for reasons that aren't the files, so the files are what to check once a retry
		// failed too. The flag is the only sign of a retry: the server's answer doesn't say
		// whether the copy had failed before this request, so the error doesn't say "again".
		switch {
		case resp.weightsFailureReason() != "":
			return nil, withCode(codeStagingFailed, true, fmt.Errorf("%s To copy them again, run:\n  %s", failed, command))
		case opts.retryFailedStaging:
			return nil, withCode(codeStagingFailed, true, fmt.Errorf("%s Check that you can read %s, then run:\n  %s", failed, files, command))
		}
		return nil, withCode(codeStagingFailed, true, fmt.Errorf("%s To copy them again, run:\n  %s\nIf that fails too, check that you can read %s", failed, command, files))
	}
	if stopped := stoppedWaiting(ctx, err); stopped != nil {
		continuing := ""
		switch {
		case resp == nil:
		case resp.weightsState() == stagingStateSucceeded && cfg.isLoggedModel():
			continuing = " The model is staged, so continuing finalizes the version."
		case resp.weightsState() == stagingStateSucceeded:
			continuing = " The weights are copied, so continuing finalizes the version."
		case resp.weightsState() != "" && cfg.isLoggedModel():
			continuing = " Staging the model continues meanwhile."
		case resp.weightsState() != "":
			continuing = " Copying the weights continues meanwhile."
		}
		return nil, fmt.Errorf("air models register %w while registering a version of %s.%s To continue, run:\n  %s", stopped, cfg.UCModel, continuing, registerResumeCommand(w.Config.Profile, opts, key, !show, stopped))
	}
	if _, ok := errors.AsType[*finalizeError](err); ok {
		return nil, fmt.Errorf("finalizing version %s of %s failed: %w\n\nTo try again, run:\n  %s", stripControl(resp.ModelVersion), cfg.UCModel, err, resume)
	}
	failed := fmt.Errorf("registering a version of %s with idempotency key %s failed: %w", cfg.UCModel, key, err)
	// A retryable failure is retried with the same key, so no other version is
	// registered.
	if _, retryable := modelErrorCode(err); retryable {
		return nil, fmt.Errorf("%w\n\nTo try again, run:\n  %s", failed, resume)
	}
	return nil, failed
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
		return fmt.Sprintf("Registering version %s of %s…", stripControl(resp.ModelVersion), cfg.UCModel)
	case stagingStateSucceeded:
		return fmt.Sprintf("Finalizing version %s of %s…", stripControl(resp.ModelVersion), cfg.UCModel)
	}
	if cfg.isLoggedModel() {
		return fmt.Sprintf("Staging version %s of %s (%s)…", stripControl(resp.ModelVersion), cfg.UCModel, stripControl(state))
	}
	return fmt.Sprintf("Copying the weights into version %s of %s (%s)…", stripControl(resp.ModelVersion), cfg.UCModel, stripControl(state))
}

// registerResumeCommand is the command that continues this registration: the same
// config (by absolute path, so it runs from any directory), overrides, flags,
// output format and profile, with the registration's key. The inputs are part of
// the request the key was first used with, so they must be repeated. The timeout
// is repeated too, except one that ran out while shorter than the default, which
// the default replaces: see resumeTimeoutArgs.
func registerResumeCommand(profile string, opts registerOptions, key string, jsonOut bool, stopped error) string {
	args := []string{registerCommandPath}
	if opts.file != "" {
		file := opts.file
		if abs, err := filepath.Abs(file); err == nil {
			file = abs
		}
		args = append(args, "-f", shellquote.BashArg(filepath.ToSlash(file)))
	}
	for _, override := range opts.overrides {
		args = append(args, "--override", shellquote.BashArg(override))
	}
	if opts.modelSource != "" {
		args = append(args, "--model-source", shellquote.BashArg(opts.modelSource))
	}
	if opts.ucModel != "" {
		args = append(args, "--uc-model", shellquote.BashArg(opts.ucModel))
	}
	args = append(args, "--idempotency-key", shellquote.BashArg(key))
	if opts.retryFailedStaging {
		args = append(args, "--retry-failed-staging")
	}
	args = append(args, resumeTimeoutArgs(stopped, opts.timeout, defaultRegisterTimeout)...)
	if jsonOut {
		args = append(args, "-o", "json")
	}
	if profile != "" {
		args = append(args, "-p", shellquote.BashArg(profile))
	}
	return strings.Join(args, " ")
}
