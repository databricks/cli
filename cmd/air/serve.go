package aircmd

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/cli/libs/shellquote"
	"github.com/databricks/cli/libs/textutil"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/service/catalog"
	"github.com/databricks/databricks-sdk-go/service/serving"
	"github.com/spf13/cobra"
)

// defaultServeTimeout bounds the wait for the endpoint: for an update in progress
// that the new one waits behind, and with --watch, for the endpoint to be ready.
const defaultServeTimeout = time.Hour

// slowUpdateNoticeAfter is how long an update may run, with its served version not
// ready, before the wait says where its logs are. A slow start and a crash loop look the
// same this early. A variable so tests can shorten it.
var slowUpdateNoticeAfter = 10 * time.Minute

// Statuses of a served version: the endpoint serves it and is ready, or is still
// updating to serve it.
const (
	serveStatusReady    = "READY"
	serveStatusUpdating = "UPDATING"
)

// serveResult is the JSON payload for `air serve`.
type serveResult struct {
	Status       string     `json:"status"`
	DryRun       bool       `json:"dry_run,omitempty"`
	Plan         *servePlan `json:"plan,omitempty"`
	UCModel      string     `json:"uc_model,omitempty"`
	ModelVersion string     `json:"model_version,omitempty"`
	Endpoint     string     `json:"endpoint,omitempty"`
	EndpointURL  string     `json:"endpoint_url,omitempty"`
}

// servePlan is what a dry run reports. A dry run makes no request, so the version
// isn't read: the plan has the compute the config asks for, which serving checks
// against the version.
type servePlan struct {
	UCModel  string `json:"uc_model"`
	Endpoint string `json:"endpoint_name"`
	// ModelVersion is empty when the newest READY version is served, picked when
	// serving.
	ModelVersion string `json:"model_version,omitempty"`
	// Engine is the config's engine block; nil when the endpoint starts the command
	// the version was registered with.
	Engine *serveEngineConfig `json:"engine,omitempty"`
	// Compute is the config's compute block as written, before serving fills in its
	// defaults; nil when the config has none.
	Compute *serveComputeConfig `json:"compute,omitempty"`
	// DefaultCompute is the compute a new endpoint, or one serving nothing, gets when
	// the config names none: the default of each kind of version. What an endpoint that
	// serves the model keeps depends on the endpoint, which a dry run doesn't read, so
	// the text states that instead. Nil when the config names some compute.
	DefaultCompute *defaultCompute `json:"default_compute,omitempty"`
	// Warnings are plain sentences about the endpoint name: the rules serving applies
	// when it creates an endpoint, which the name breaks.
	Warnings []string `json:"warnings,omitempty"`
}

// serveOptions are the `air serve` flags.
type serveOptions struct {
	file         string
	overrides    []string
	ucModel      string
	endpoint     string
	modelVersion string
	// flagsSet records which of the model, endpoint and version flags were passed, so
	// an empty value (say, from an unset shell variable) fails instead of falling back
	// to the file or the newest version.
	flagsSet map[string]bool
	watch    bool
	dryRun   bool
	timeout  time.Duration
}

func newServeCommand() *cobra.Command {
	var opts serveOptions
	cmd := &cobra.Command{
		Use:   "serve",
		Args:  noModelArgs,
		Short: "Serve a model version on a Model Serving endpoint",
		// Hidden while air models register is, since the two ship together.
		Hidden: true,
		Long: `Serve a version of a Unity Catalog model on a Model Serving endpoint.

Describe the endpoint in a YAML file (see --file), or name the model and the
endpoint with --uc-model and --endpoint-name. It serves the newest READY
version unless model_version names one, and creates the endpoint if it doesn't
exist. The kind of compute follows from how the version was registered:
dedicated inference for a checkpoint registered without engine, and replicas
for any other version. Without compute in the config, an endpoint that serves
one version of the model keeps the compute it has, and a new endpoint, or one
serving nothing, gets the default for the version; if the endpoint's compute
can't be kept, air serve asks for compute instead of changing it. With compute
in the config, anything it leaves out takes a default.

For a version registered with engine, engine.command starts the model server
with another command, without registering the version again. The version keeps
its registered command, which the endpoint starts again once air serve runs
without engine.command.

Updating an existing endpoint replaces its configuration instead of merging
into it: the endpoint then serves only this version, on the config's compute if
it names any, and environment variables set on it, for example in the UI, are
removed.

air serve returns once the endpoint accepts the update; with --watch it waits
until the endpoint is ready. If the endpoint has another update in progress, air
serve first waits for that one to end, with or without --watch. --timeout bounds
the whole command, both waits included. To look up a YAML field, pass its path
to -h as a separate argument:

  databricks air serve -h config                 all fields, with examples
  databricks air serve -h config.compute         one section`,
		Example: `  # Serve the newest READY version, and wait until the endpoint is ready
  databricks air serve --uc-model main.serving.qwen30b_sglang --endpoint-name qwen3-30b --watch

  # Serve a version on the compute a file describes
  databricks air serve -f serve.yaml

  # Start the version's model server with another command, without registering it again
  databricks air serve -f serve.yaml --override engine.command="python -m vllm.entrypoints.openai.api_server --model base --max-model-len 16384 --host 0.0.0.0 --port 8080"

  # Validate the config without changing anything
  databricks air serve -f serve.yaml --dry-run`,
	}
	cmd.SetHelpFunc(schemaHelp(serveSchema, serveCommandPath, false, nil))
	cmd.SetFlagErrorFunc(modelFlagErrorFunc)

	// List flags in declaration order (most used first) rather than alphabetically.
	cmd.Flags().SortFlags = false
	cmd.Flags().StringVarP(&opts.file, "file", "f", "", "Path to the serving YAML config")
	cmd.Flags().StringVar(&opts.ucModel, ucModelFlag, "", "Unity Catalog model to serve, overriding the file's uc_model")
	cmd.Flags().StringVar(&opts.endpoint, endpointNameFlag, "", "Serving endpoint to serve on, overriding the file's endpoint_name")
	cmd.Flags().StringVar(&opts.modelVersion, modelVersionFlag, "", "Version to serve, overriding the file's model_version (default: the newest READY version)")
	cmd.Flags().BoolVar(&opts.watch, "watch", false, "Wait until the endpoint is ready")
	cmd.Flags().StringArrayVar(&opts.overrides, "override", nil, "Set a config field, over the file's or without a file, e.g. compute.gpu.max_replicas=4 (repeatable)")
	cmd.Flags().BoolVar(&opts.dryRun, "dry-run", false, "Validate the config without changing anything")
	cmd.Flags().DurationVar(&opts.timeout, "timeout", defaultServeTimeout, "How long to wait for the endpoint")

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
		opts.flagsSet = changedFlags(cmd, ucModelFlag, endpointNameFlag, modelVersionFlag)
		return renderModelError(cmd, runServe(cmd, opts))
	}
	return cmd
}

// validateServeFlags checks the model, endpoint and version flags that were passed,
// naming the flag in the error.
func validateServeFlags(opts serveOptions) error {
	for _, flag := range []struct{ name, value string }{{ucModelFlag, opts.ucModel}, {endpointNameFlag, opts.endpoint}, {modelVersionFlag, opts.modelVersion}} {
		if opts.flagsSet[flag.name] && strings.TrimSpace(flag.value) == "" {
			return fmt.Errorf("--%s cannot be empty", flag.name)
		}
	}
	if opts.ucModel != "" {
		if err := validateUCModelName(opts.ucModel, "--"+ucModelFlag, servedVersionHint); err != nil {
			return err
		}
	}
	if opts.modelVersion != "" && !modelVersionRe().MatchString(opts.modelVersion) {
		return fmt.Errorf("--%s must be a model version number such as 3, got %q", modelVersionFlag, opts.modelVersion)
	}
	return nil
}

// loadServeConfig reads the config from --file, if set, then applies the
// --uc-model, --endpoint-name and --model-version flags over it, and validates
// the result.
func loadServeConfig(ctx context.Context, opts serveOptions) (*serveConfig, error) {
	if err := validateServeFlags(opts); err != nil {
		return nil, err
	}
	cfg := &serveConfig{}
	blankVersion := false
	switch {
	// Without a file, the --override entries alone make up the config.
	case opts.file != "" || len(opts.overrides) > 0:
		loaded, document, err := loadModelConfig[serveConfig](ctx, opts.file, opts.overrides, serveSchema(), serveCommandPath)
		if err != nil {
			return nil, err
		}
		// YAML reads a model_version with no value as no model_version, which would
		// serve the newest READY version in place of the one a template left blank.
		// This field picks which version is served, and the newest one changes with
		// every registration.
		node, _ := mappingValue(document.Content[0], "model_version")
		blankVersion = loaded.ModelVersion == nil && node != nil && opts.modelVersion == ""
		// YAML reads an engine whose fields are all commented out as no engine, which
		// would start the registered command, also on an endpoint that starts another.
		if engine, _ := mappingValue(document.Content[0], "engine"); loaded.Engine == nil && engine != nil {
			return nil, errors.New("engine is empty: set engine.command, or remove engine to start the command the version was registered with")
		}
		cfg = loaded
	}
	if opts.ucModel != "" {
		cfg.UCModel = opts.ucModel
	}
	if opts.endpoint != "" {
		cfg.Endpoint = opts.endpoint
	}
	if opts.modelVersion != "" {
		cfg.ModelVersion = &opts.modelVersion
	}
	if opts.file == "" && (cfg.UCModel == "" || cfg.Endpoint == "") {
		return nil, errors.New("set --file, or both --uc-model and --endpoint-name")
	}
	if err := cfg.validate(); err != nil {
		return nil, err
	}
	if blankVersion {
		return nil, errors.New("model_version is empty: set it to a version number such as 3, pass --model-version, or remove it to serve the newest READY version")
	}
	return cfg, nil
}

func runServe(cmd *cobra.Command, opts serveOptions) error {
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
	cfg, err := loadServeConfig(ctx, opts)
	if err != nil {
		return withCode(codeInvalidArgs, false, err)
	}

	jsonOut := root.OutputType(cmd) == flags.OutputJSON
	if opts.dryRun {
		return renderServeDryRun(ctx, cfg, jsonOut)
	}

	w := cmdctx.WorkspaceClient(ctx)
	ctx, cancel := context.WithTimeout(ctx, opts.timeout)
	defer cancel()
	ctx, stop := notifyStop(ctx)
	defer stop()

	version, err := resolveModelVersion(ctx, w, cfg)
	if err != nil {
		return stoppedBeforeServing(ctx, cfg, err)
	}
	if !jsonOut && cfg.ModelVersion == nil {
		cmdio.LogString(ctx, fmt.Sprintf("Serving version %s, the newest READY version of %s.", version, cfg.UCModel))
	}
	pkg, err := readVersionPackage(ctx, w, cfg.UCModel, version)
	if err != nil {
		return stoppedBeforeServing(ctx, cfg, err)
	}
	entity, err := cfg.servedEntity(version, pkg)
	if err != nil {
		return withCode(codeInvalidArgs, false, err)
	}

	var seen waitView
	ready, err := serveVersion(ctx, w, cfg.Endpoint, entity, opts.watch, !jsonOut, &seen)
	resume := serveResumeCommand(w.Config.Profile, opts, version, jsonOut, nil)
	if err != nil {
		// An update the endpoint reports as failed is the result, even when a stop came during the
		// reads that describe it: those reads can't replace it.
		if !isUpdateFailure(err) {
			if stopped := stoppedWaiting(ctx, err); stopped != nil {
				stoppedResume := serveResumeCommand(w.Config.Profile, opts, version, jsonOut, stopped)
				if detail := stoppedWaitDetail(cfg.Endpoint, seen, w.Config.Profile); detail != "" {
					return fmt.Errorf("air serve %w while serving on endpoint %s. Any update it started keeps going.%s\nTo continue, run:\n  %s", stopped, cfg.Endpoint, detail, stoppedResume)
				}
				return fmt.Errorf("air serve %w while serving on endpoint %s. Any update it started keeps going; to continue, run:\n  %s", stopped, cfg.Endpoint, stoppedResume)
			}
		}
		if errors.Is(err, errEndpointNotReady) {
			return err
		}
		failed := fmt.Errorf("serving version %s of %s on endpoint %s failed: %w", version, cfg.UCModel, cfg.Endpoint, err)
		// A failure the same request would meet again, such as an endpoint serving
		// another model, gets no retry command.
		if _, retryable := modelErrorCode(err); !retryable {
			return failed
		}
		return fmt.Errorf("%w\n\nTo try again, run:\n  %s", failed, resume)
	}
	result := serveResult{
		Status:       serveStatusUpdating,
		UCModel:      cfg.UCModel,
		ModelVersion: version,
		Endpoint:     cfg.Endpoint,
		EndpointURL:  endpointQueryURL(w.Config.Host, cfg.Endpoint, pkg.task),
	}
	if ready {
		result.Status = serveStatusReady
	}
	if jsonOut {
		return renderEnvelope(ctx, result)
	}
	out := cmd.OutOrStdout()
	if ready {
		fmt.Fprintf(out, "Endpoint %s serves version %s of %s.\nQuery it at: %s\n", cfg.Endpoint, version, cfg.UCModel, result.EndpointURL)
		return nil
	}
	fmt.Fprintf(out, "Endpoint %s is updating to serve version %s of %s, at %s once it's ready. To wait for it, run:\n  %s\n", cfg.Endpoint, version, cfg.UCModel, result.EndpointURL, resume)
	return nil
}

// renderServeDryRun reports what a valid config serves, without changing anything.
func renderServeDryRun(ctx context.Context, cfg *serveConfig, jsonOut bool) error {
	plan := servePlan{UCModel: cfg.UCModel, Endpoint: cfg.Endpoint, Engine: cfg.Engine, Compute: cfg.Compute, Warnings: endpointNameWarnings(cfg.Endpoint)}
	if cfg.ModelVersion != nil {
		plan.ModelVersion = *cfg.ModelVersion
	}
	if !cfg.namesCompute() {
		defaults := defaultComputeForKinds()
		plan.DefaultCompute = &defaults
	}
	if jsonOut {
		return renderEnvelope(ctx, serveResult{Status: "DRY_RUN_OK", DryRun: true, Plan: &plan})
	}
	version := "the newest READY version"
	if plan.ModelVersion != "" {
		version = "version " + plan.ModelVersion
	}
	if plan.DefaultCompute == nil {
		// A dry run doesn't read the version, so the compute's kind is checked
		// against it only when serving.
		cmdio.LogString(ctx, fmt.Sprintf("Dry run: would serve %s of %s on endpoint %s, on the compute in the config. Serving checks that the version can run on it.", version, cfg.UCModel, cfg.Endpoint))
	} else {
		cmdio.LogString(ctx, describeServeWithoutCompute(version, cfg))
	}
	if cfg.Engine != nil {
		cmdio.LogString(ctx, "Dry run: engine.command would start the model server, in place of the command the version was registered with. Serving checks that the version was registered with one.")
	}
	for _, warning := range plan.Warnings {
		cmdio.LogString(ctx, warning)
	}
	cmdio.LogString(ctx, fmt.Sprintf("Dry run: configuration for endpoint %q is valid; nothing was changed.", cfg.Endpoint))
	return nil
}

// describeServeWithoutCompute says what serving does when the config names no compute,
// one case to a line. The defaults are indented under the line that introduces them.
func describeServeWithoutCompute(version string, cfg *serveConfig) string {
	lines := []string{
		fmt.Sprintf("Dry run: would serve %s of %s on endpoint %s. Without compute in the config:", version, cfg.UCModel, cfg.Endpoint),
		fmt.Sprintf("  An endpoint that serves one version of %s on the same kind of compute keeps its compute.", cfg.UCModel),
		"  A new endpoint, or one serving nothing, gets the default for the version's kind:",
	}
	for _, kind := range describeDefaultCompute() {
		lines = append(lines, "    "+kind)
	}
	lines = append(lines,
		fmt.Sprintf("  Serving refuses an endpoint that serves another model, or more than one version of %s.", cfg.UCModel),
		"  Serving also refuses one that serves "+cfg.UCModel+" on the other kind of compute: dedicated inference or replicas.",
		"  When the endpoint's compute can't be kept for the version, serving asks for compute instead of changing the endpoint.",
		"  Serving checks that the version can run on the endpoint's compute.",
	)
	return strings.Join(lines, "\n")
}

// resolveModelVersion returns the version to serve: the one the config names, which
// must be READY, else the highest-numbered READY version of the model.
func resolveModelVersion(ctx context.Context, w *databricks.WorkspaceClient, cfg *serveConfig) (string, error) {
	if cfg.ModelVersion != nil {
		return *cfg.ModelVersion, checkVersionReady(ctx, w, cfg.UCModel, *cfg.ModelVersion)
	}
	versions, err := w.ModelVersions.ListAll(ctx, catalog.ListModelVersionsRequest{FullName: cfg.UCModel})
	if errors.Is(err, apierr.ErrNotFound) || errors.Is(err, apierr.ErrResourceDoesNotExist) {
		// The server's text, when it sends one, says what is missing: the model, or its
		// schema or catalog.
		return "", fmt.Errorf("listing the versions of %s: %w\nCheck the model name. If the model doesn't exist yet, register a version of it with %s", cfg.UCModel, describeEmptyAPIError(err), registerCommandPath)
	}
	if err != nil {
		return "", fmt.Errorf("listing the versions of %s: %w", cfg.UCModel, describeEmptyAPIError(err))
	}
	newest := 0
	for _, v := range versions {
		if v.Status == catalog.ModelVersionInfoStatusReady && v.Version > newest {
			newest = v.Version
		}
	}
	if newest == 0 {
		return "", withCode(codeInvalidArgs, false, fmt.Errorf("%s has no READY version to serve; register one with %s, or set model_version", cfg.UCModel, registerCommandPath))
	}
	return strconv.Itoa(newest), nil
}

// checkVersionReady fails unless version of model is READY: an endpoint can't
// serve a version still registering, or one whose registration failed.
func checkVersionReady(ctx context.Context, w *databricks.WorkspaceClient, model, version string) error {
	// version matched modelVersionRe when the config was loaded.
	number, _ := strconv.Atoi(version)
	info, err := w.ModelVersions.Get(ctx, catalog.GetModelVersionRequest{FullName: model, Version: number})
	if errors.Is(err, apierr.ErrNotFound) || errors.Is(err, apierr.ErrResourceDoesNotExist) {
		return withCode(codeInvalidArgs, false, fmt.Errorf("version %s of %s doesn't exist; register one with %s, or leave out model_version to serve the newest READY version", version, model, registerCommandPath))
	}
	if err != nil {
		return fmt.Errorf("reading version %s of %s: %w", version, model, describeEmptyAPIError(err))
	}
	if info.Status != catalog.ModelVersionInfoStatusReady {
		return withCode(codeInvalidArgs, false, fmt.Errorf("version %s of %s is %s, not READY, so it can't be served; register one with %s, or leave out model_version to serve the newest READY version", version, model, textutil.EscapeControlOneLine(string(info.Status)), registerCommandPath))
	}
	return nil
}

// serveVersion serves entity on the endpoint, waiting until it's ready when watch
// is set, and showing the endpoint's state on a spinner in a terminal, or as lines
// on a stderr that isn't one. It says when it waits behind another update, and
// warns before an update replaces the endpoint's configuration. It reports whether
// the endpoint serves entity and is ready. Each poll of this command's own update sets
// seen.
func serveVersion(ctx context.Context, w *databricks.WorkspaceClient, name string, entity servedEntity, watch, show bool, seen *waitView) (bool, error) {
	if show {
		line := fmt.Sprintf("Serving version %s of %s on endpoint %s", entity.EntityVersion, entity.EntityName, name)
		if entity.Command != "" {
			line += ", started by engine.command in place of the command it was registered with"
		}
		cmdio.LogString(ctx, line)
	}
	display := newWaitDisplay(ctx, show, "Waiting for endpoint "+name)
	defer display.done()
	// Printed to stderr in every output mode, before the update is sent.
	beforeUpdate := func(endpoint *servingEndpoint) {
		display.note(replaceWarning(name, entity, endpoint))
	}
	// Printed to stderr in every output mode: the wait lasts as long as the other
	// update does, and the spinner shows only on a terminal.
	behindUpdate := func(endpoint *servingEndpoint) {
		display.note(waitingNotice(name, endpoint))
	}
	// base is when the time shown for this command's own update counts from: its first
	// poll, or the server's start for it when that is earlier (see ownClockFrom). Until
	// then, and while waiting behind another update, the time shown is the time this
	// command has waited, as it always was.
	var base time.Time
	aged := false
	noticed := false
	return serveOnEndpoint(ctx, w, name, entity, watch, behindUpdate, beforeUpdate, func(endpoint *servingEndpoint, own bool) {
		if endpoint.State == nil {
			return
		}
		// Behind another update the wait shows the endpoint's state, as it always did. The
		// other update's message, start and logs aren't this command's to report.
		if !own {
			display.update(fmt.Sprintf("Waiting for endpoint %s (%s)…", name, stateOf(endpoint)))
			return
		}
		now := time.Now()
		if base.IsZero() {
			base = now
		}
		view := viewOf(endpoint, entity)
		*seen = view
		var detail string
		if view.entity != nil {
			if !aged {
				if start, ok := ownClockFrom(base, updateStart(endpoint), now); ok {
					base, aged = start, true
				}
			}
			detail = truncate(view.message, waitMessageWidth)
		}
		display.update(fmt.Sprintf("Waiting for endpoint %s (%s)…", name, view.state))
		display.annotate(detail, base)
		if noticed || !updating(endpoint) {
			return
		}
		if notice := slowUpdateNotice(name, view, time.Since(base), w.Config.Profile); notice != "" {
			noticed = true
			display.note(notice)
		}
	})
}

// waitView is what a wait saw of an endpoint on its last poll: the endpoint's states,
// and this command's served version, if the endpoint has it pending, with the server's
// message on that version's deployment.
type waitView struct {
	// state is the endpoint's ready and config update states, as "NOT_READY, IN_PROGRESS".
	state string
	// entity is the pending served entity of this command's version. Nil when the endpoint
	// has none pending, as when another update is in progress.
	entity *observedEntity
	// dedicated is set when this command's version is served on dedicated compute, a model-units
	// endpoint, which has no logs to read.
	dedicated bool
	// logs is set when the logs commands can name entity (see logsNameable).
	logs bool
	// message is the server's message on entity's deployment, on one line; "" when the
	// server sends none.
	message string
}

// stateOf is the endpoint's ready and config update states, as "NOT_READY, IN_PROGRESS".
func stateOf(endpoint *servingEndpoint) string {
	return textutil.EscapeControlOneLine(string(endpoint.State.Ready)) + ", " + textutil.EscapeControlOneLine(string(endpoint.State.ConfigUpdate))
}

// viewOf is what a wait shows of endpoint for the version entity (see waitView).
func viewOf(endpoint *servingEndpoint, entity servedEntity) waitView {
	view := waitView{state: stateOf(endpoint)}
	pending := pendingEntities(endpoint)
	for i := range pending {
		if strings.EqualFold(pending[i].EntityName, entity.EntityName) && pending[i].EntityVersion == entity.EntityVersion {
			view.entity = &pending[i]
			view.dedicated = entity.Dedicated != nil
			view.logs = logsNameable(endpoint, pending[i], view.dedicated)
			break
		}
	}
	if view.entity != nil && view.entity.State != nil {
		view.message = textutil.EscapeControlOneLine(strings.Join(strings.Fields(view.entity.State.DeploymentStateMessage), " "))
	}
	return view
}

// updateStart is when the endpoint's pending update started, as pending_config.start_time
// says, or the zero time when the server sends none.
func updateStart(endpoint *servingEndpoint) time.Time {
	if endpoint.PendingConfig == nil || endpoint.PendingConfig.StartTime <= 0 {
		return time.Time{}
	}
	return time.UnixMilli(endpoint.PendingConfig.StartTime)
}

// ownClockFrom is the instant the own update's time counts from, given the instant its own
// wait began (base) and the update's start from the server. A start that is set and not in
// the future counts from the instant it was, on the monotonic clock, and the earlier of that
// and base is kept: the own update's time is then at least the time its own wait has run,
// even when the update's start is a little after the wait began. ok is false when the server
// sent no start, or one in the future (clock skew).
func ownClockFrom(base, start, now time.Time) (time.Time, bool) {
	if start.IsZero() || start.After(now) {
		return base, false
	}
	if began := now.Add(-now.Sub(start)); began.Before(base) {
		return began, true
	}
	return base, true
}

// waitMessageWidth is how much of the server's message a wait line shows, in columns. It
// does not count the state before the message, which grows with the endpoint's name, so a
// line can still be wider than a terminal. The timeout and interrupt messages show the
// message whole.
const waitMessageWidth = 50

// waitLogsHint is what a wait names to read the logs of its served entity on endpoint: the
// service and build logs where the logs commands can name it (see logsNameable). A
// model-units endpoint, or an entity with no name, has no logs to read, so nothing is named
// for it. A named entity the commands can't name, because the current config runs its name
// or the name can't be quoted, gets the Serving UI instead.
func waitLogsHint(endpoint string, view waitView, profile string) string {
	entity := view.entity
	if entity == nil || view.dedicated || entity.Name == "" {
		return ""
	}
	if view.logs {
		if hint := servedModelLogsHint(runtime.GOOS, profile, endpoint, entity.Name); hint != "" {
			return hint
		}
	}
	return servingUIPointer(false)
}

// slowUpdateNotice is what a wait says once its update has run for slowUpdateNoticeAfter
// with this command's version not ready, given the time the wait has run for it. It is
// empty when there's nothing to say yet: the version isn't this command's, is ready, or has
// no name to read its logs by.
func slowUpdateNotice(endpoint string, view waitView, elapsed time.Duration, profile string) string {
	entity := view.entity
	if entity == nil || elapsed < slowUpdateNoticeAfter {
		return ""
	}
	if entity.State != nil && entity.State.Deployment == serving.ServedModelStateDeploymentDeploymentReady {
		return ""
	}
	// Without a hint there is no logs to point to, so no notice: an unnamed entity's, or a
	// model-units endpoint's.
	hint := waitLogsHint(endpoint, view, profile)
	if hint == "" {
		return ""
	}
	return fmt.Sprintf("Endpoint %s: version %s of %s hasn't become ready after %d minutes. Its logs may show what it is doing.\n%s",
		endpoint, textutil.EscapeControlOneLine(entity.EntityVersion), textutil.EscapeControlOneLine(entity.EntityName), int(elapsed.Round(time.Minute).Minutes()), hint)
}

// stoppedWaitDetail says what a wait stopped by --timeout or an interrupt last saw of this
// command's version, and the commands that read its logs, if it can name them. It is empty
// when the wait saw none of it, as when another update is in progress or the wait stopped
// before its first poll: the message then says only what it always did.
func stoppedWaitDetail(endpoint string, seen waitView, profile string) string {
	if seen.entity == nil {
		return ""
	}
	detail := " Last seen: endpoint " + seen.state + "."
	if seen.message != "" {
		detail += fmt.Sprintf(" Version %s of %s: %s", textutil.EscapeControlOneLine(seen.entity.EntityVersion), textutil.EscapeControlOneLine(seen.entity.EntityName), seen.message)
	}
	if hint := waitLogsHint(endpoint, seen, profile); hint != "" {
		detail += "\n" + hint
	}
	return detail
}

// waitingNotice says that the endpoint, as current reports it, has another update
// in progress, which air serve waits out before it sends its own. That update can
// be to the same version on other compute, so the notice doesn't name what air
// serve sends.
func waitingNotice(name string, current *servingEndpoint) string {
	other := "has another update in progress"
	if pending := pendingEntities(current); len(pending) > 0 {
		other = "is being updated to serve " + describeEntities(pending)
	}
	return fmt.Sprintf("Endpoint %s %s. An endpoint takes one update at a time, so air serve waits for that one to end before it sends its own. Nothing is changed until then, and if --timeout passes first, air serve stops without changing the endpoint.", textutil.EscapeControlOneLine(name), other)
}

// replaceWarning says that updating endpoint, which serves what current reports,
// replaces its configuration, and names the environment variables that are removed.
// Values aren't shown: they can reference secrets. The command's variable isn't in
// the list of removed variables; the warning names the command that will start the
// server instead.
func replaceWarning(name string, entity servedEntity, current *servingEndpoint) string {
	warning := fmt.Sprintf("Warning: updating endpoint %s replaces its configuration instead of merging into it. It will serve only version %s of %s", textutil.EscapeControlOneLine(name), entity.EntityVersion, entity.EntityName)
	switch {
	case !entity.KeepCompute:
		warning += ", on the config's compute"
	case len(currentEntities(current)) == 1:
		warning += ", on the compute it has now"
	}
	var vars []string
	hasCommand := false
	for _, served := range currentEntities(current) {
		for key := range served.EnvironmentVars {
			if key == commandOverrideEnvVar {
				hasCommand = true
				continue
			}
			vars = append(vars, textutil.EscapeControlOneLine(key))
		}
	}
	// With a command, the endpoint keeps one environment variable: the command's.
	other := ""
	switch {
	case entity.Command != "":
		warning += ", started by engine.command"
		other = "other "
	case hasCommand:
		warning += ", started as it was registered, not by the command the endpoint has now"
	}
	if len(vars) == 0 {
		return warning + ", with no " + other + "environment variables."
	}
	slices.Sort(vars)
	return fmt.Sprintf("%s, and its %senvironment variables %s are removed.", warning, other, strings.Join(slices.Compact(vars), ", "))
}

// stoppedBeforeServing reports err from a step before the endpoint changes: as an
// interruption or timeout when that is why the step stopped, since nothing was
// changed and the same command can run again.
func stoppedBeforeServing(ctx context.Context, cfg *serveConfig, err error) error {
	if stopped := stoppedWaiting(ctx, err); stopped != nil {
		return fmt.Errorf("air serve %w before changing endpoint %s, which is unchanged", stopped, cfg.Endpoint)
	}
	return err
}

// serveResumeCommand is the command that waits for this update: the same config
// (by absolute path, so it runs from any directory), overrides, flags, output
// format and profile, with the version served, so a newer one registered
// meanwhile isn't picked. The timeout is repeated too, except one that ran out
// while shorter than the default, which the default replaces: see
// resumeTimeoutArgs.
func serveResumeCommand(profile string, opts serveOptions, version string, jsonOut bool, stopped error) string {
	args := []string{serveCommandPath}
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
	if opts.ucModel != "" {
		args = append(args, "--uc-model", shellquote.BashArg(opts.ucModel))
	}
	if opts.endpoint != "" {
		args = append(args, "--endpoint-name", shellquote.BashArg(opts.endpoint))
	}
	args = append(args, "--model-version", shellquote.BashArg(version), "--watch")
	args = append(args, resumeTimeoutArgs(stopped, opts.timeout, defaultServeTimeout)...)
	if jsonOut {
		args = append(args, "-o", "json")
	}
	if profile != "" {
		args = append(args, "-p", shellquote.BashArg(profile))
	}
	return strings.Join(args, " ")
}

// endpointQueryURL is the REST URL that queries the endpoint: an audio model's
// audio route, which takes a multipart upload, or invocations for any other model.
func endpointQueryURL(host, name, task string) string {
	base := strings.TrimSuffix(host, "/") + "/serving-endpoints/" + name
	switch task {
	case taskAudioTranscriptions:
		return base + "/audio/transcriptions"
	case taskAudioTranslations:
		return base + "/audio/translations"
	}
	return base + "/invocations"
}
