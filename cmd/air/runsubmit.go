package aircmd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path"
	"strconv"
	"strings"
	"time"
	"uuid"

	"github.com/databricks/cli/cmd/air/internal/airio"
	"github.com/databricks/cli/libs/auth"
	"github.com/databricks/cli/libs/cache"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/filer"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/usagepolicy"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/client"
	"github.com/databricks/databricks-sdk-go/service/compute"
	"github.com/databricks/databricks-sdk-go/service/jobs"
	"golang.org/x/sync/errgroup"
)

// dlRuntimeImageEnv overrides the default deep-learning runtime image.
const dlRuntimeImageEnv = "DATABRICKS_DL_RUNTIME_IMAGE"

const defaultDlRuntimeImage = "CLIENT-GPU-6"

// aiRuntimeEnvironmentKey ties the task to the serverless environment that
// carries the runtime channel.
const aiRuntimeEnvironmentKey = "default"

// workspaceBaseEnvironmentPrefix is the name prefix of every workspace base
// environment, for example the Databricks-provided databricks_ai_v6 or a custom
// dbe_<uuid>.
const workspaceBaseEnvironmentPrefix = "workspace-base-environments/"

// dlRuntimeImage resolves the bare runtime channel (config version, else env,
// else default), always stripping the CLIENT-GPU- prefix.
func dlRuntimeImage(ctx context.Context, runtimeVersion string) string {
	img := runtimeVersion
	if img == "" {
		img = env.Get(ctx, dlRuntimeImageEnv)
	}
	if img == "" {
		img = defaultDlRuntimeImage
	}
	return strings.TrimPrefix(img, "CLIENT-GPU-")
}

func buildRunEnvironment(dlImage string, deps []string) *compute.Environment {
	environment := &compute.Environment{}
	if strings.HasPrefix(dlImage, databricksAIPrefix) {
		environment.BaseEnvironment = workspaceBaseEnvironmentPrefix + dlImage
	} else {
		environment.EnvironmentVersion = dlImage
	}
	if len(deps) > 0 {
		environment.Dependencies = deps
	}
	return environment
}

// buildSubmitPayload assembles the runs/submit payload. commandPath is the
// workspace path of the uploaded command.sh; dlImage is the runtime channel;
// usagePolicyID is the already-resolved policy id ("" when the run has none);
// deps is the user's declared dependencies (nil when none are declared).
//
// max_retries is always sent (including 0) so the user's YAML value is honored:
// setting it to 0 explicitly disables retries rather than falling back to the
// server default. retry_on_timeout is sent only when retries are allowed, and is
// omitempty so the wire form matches the Python CLI (which never emits a bare
// "false"). Jobs performs the retries — each attempt is a fresh AI Runtime
// workload.
func buildSubmitPayload(cfg *runConfig, commandPath, dlImage, usagePolicyID string, snap snapshotResult, deps []string) jobs.SubmitRun {
	deployment := jobs.DeploymentSpec{
		Compute: jobs.ComputeSpec{
			AcceleratorType:  jobs.ComputeSpecAcceleratorType(cfg.Compute.AcceleratorType),
			AcceleratorCount: cfg.Compute.NumAccelerators,
		},
	}
	// A run with containers has no command of its own; each container carries its command_path.
	if cfg.Command != nil {
		deployment.CommandPath = commandPath
	}
	task := jobs.AiRuntimeTask{
		Experiment:     cfg.ExperimentName,
		Deployments:    []jobs.DeploymentSpec{deployment},
		CodeSourcePath: snap.CodeSourcePath,
	}
	if cfg.MLflowRunName != nil {
		task.MlflowRun = *cfg.MLflowRunName
	}
	if cfg.MLflowExperimentDirectory != nil {
		task.MlflowExperimentDirectory = *cfg.MLflowExperimentDirectory
	}
	if cfg.MLflowArtifactLocation != nil {
		task.MlflowArtifactLocation = *cfg.MLflowArtifactLocation
	}

	maxRetries := cfg.maxRetries()
	st := jobs.SubmitTask{
		TaskKey:        cfg.ExperimentName,
		RunIf:          jobs.RunIfAllSuccess,
		AiRuntimeTask:  &task,
		EnvironmentKey: aiRuntimeEnvironmentKey,
		MaxRetries:     maxRetries,
		// retry_on_timeout only makes sense when retries are allowed; otherwise
		// omit it (matches Python's native path, which sets retry_on_timeout only
		// under the same > 0 gate).
		RetryOnTimeout:  maxRetries > 0,
		ForceSendFields: []string{"MaxRetries"},
	}

	// Carry the user's declared deps inline on spec.dependencies; the AI Runtime
	// backend installs them via --deps-config. The SDK marshaler drops nil and empty
	// slices, so a no-deps run omits the key.
	envSpec := buildRunEnvironment(dlImage, deps)

	// Plain env vars ride the inline entry only under jobs_api delivery: the
	// scheduler reads AI Runtime native ingress only from task env. Jobs-API
	// delivery suppresses the plain sidecar, so the complete set is sent
	// (validated at load); secrets keep flowing via secret_env_vars.json.
	var inlineEnvVars []jobs.JobEnvironmentVariables
	if cfg.deliversEnvVariablesInline() {
		st.EnvironmentVariablesKey = aiRuntimeEnvironmentKey
		inlineEnvVars = []jobs.JobEnvironmentVariables{{
			EnvironmentVariablesKey: aiRuntimeEnvironmentKey,
			Spec:                    &jobs.JobEnvironmentVariablesSpec{Variables: cfg.EnvVariables},
		}}
	}

	return jobs.SubmitRun{
		RunName: cfg.ExperimentName,
		// budget_policy_id matches what the Python CLI and `ssh connect` send;
		// usage_policy_id is the newer alias for the same thing on SubmitRun.
		BudgetPolicyId:       usagePolicyID,
		TimeoutSeconds:       cfg.timeoutSeconds(),
		Tasks:                []jobs.SubmitTask{st},
		EnvironmentVariables: inlineEnvVars,
		Environments: []jobs.JobEnvironment{{
			EnvironmentKey: aiRuntimeEnvironmentKey,
			Spec:           envSpec,
		}},
	}
}

type submittedContainer struct {
	Name                  string
	CommandPath           string
	Ranks                 []int
	UnityCatalogImagePath string
}

func submitRun(ctx context.Context, w *databricks.WorkspaceClient, payload jobs.SubmitRun, poolID, priorityClass, unityCatalogImagePath string, containers []submittedContainer, interactive *interactiveSettings) (int64, error) {
	// Pool selection and other fields need the raw /api/2.2 body. Priority is
	// also injected there instead of being set on the typed task.
	if poolID == "" && priorityClass == "" && unityCatalogImagePath == "" && len(containers) == 0 && interactive == nil {
		wait, err := w.Jobs.Submit(ctx, payload)
		if err != nil {
			return 0, err
		}
		return wait.RunId, nil
	}

	raw, err := json.Marshal(payload)
	if err != nil {
		return 0, fmt.Errorf("failed to marshal AIR submit payload: %w", err)
	}
	var body map[string]any
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if err := decoder.Decode(&body); err != nil {
		return 0, fmt.Errorf("failed to decode AIR submit payload: %w", err)
	}
	if err := injectPoolFields(body, poolID, priorityClass); err != nil {
		return 0, err
	}
	if unityCatalogImagePath != "" {
		aiRuntimeTask, err := aiRuntimeTaskFromSubmitBody(body)
		if err != nil {
			return 0, err
		}
		aiRuntimeTask["unity_catalog_image_path"] = unityCatalogImagePath
	}
	if len(containers) > 0 {
		if err := injectContainers(body, containers); err != nil {
			return 0, err
		}
	}
	if interactive != nil {
		aiRuntimeTask, err := aiRuntimeTaskFromSubmitBody(body)
		if err != nil {
			return 0, err
		}
		aiRuntimeTask["interactive"] = interactive.body()
	}

	apiClient, err := client.New(w.Config)
	if err != nil {
		return 0, fmt.Errorf("failed to create API client: %w", err)
	}
	var response jobs.SubmitRunResponse
	err = apiClient.Do(ctx, http.MethodPost, "/api/2.2/jobs/runs/submit", auth.WorkspaceIDHeaders(w.Config), nil, body, &response)
	if err != nil {
		return 0, err
	}
	return response.RunId, nil
}

func injectContainers(body map[string]any, containers []submittedContainer) error {
	aiRuntimeTask, err := aiRuntimeTaskFromSubmitBody(body)
	if err != nil {
		return err
	}
	deployments, ok := aiRuntimeTask["deployments"].([]any)
	if !ok || len(deployments) != 1 {
		return errors.New("AIR submit payload must contain exactly one deployment")
	}
	deployment, ok := deployments[0].(map[string]any)
	if !ok {
		return errors.New("AIR submit payload deployment has an invalid shape")
	}
	// The SDK's DeploymentSpec marshals its required command_path even when
	// empty. Container runs have their own commands, so omit that wire field.
	delete(deployment, "command_path")
	raw := make([]any, 0, len(containers))
	for _, container := range containers {
		ranks := make([]any, len(container.Ranks))
		for i, rank := range container.Ranks {
			ranks[i] = rank
		}
		raw = append(raw, map[string]any{
			"name":                     container.Name,
			"command_path":             container.CommandPath,
			"ranks":                    ranks,
			"unity_catalog_image_path": container.UnityCatalogImagePath,
		})
	}
	deployment["containers"] = raw
	return nil
}

// injectPoolFields sets pool-only fields on the decoded submit body:
// priority_class rides directly on the ai_runtime_task, while
// accelerator_pool_id rides on the deployment's compute spec. Each is set only
// when non-empty.
func injectPoolFields(body map[string]any, poolID, priorityClass string) error {
	aiRuntimeTask, err := aiRuntimeTaskFromSubmitBody(body)
	if err != nil {
		return err
	}
	if priorityClass != "" {
		aiRuntimeTask["priority_class"] = priorityClass
	}
	if poolID != "" {
		deployments, ok := aiRuntimeTask["deployments"].([]any)
		if !ok || len(deployments) != 1 {
			return errors.New("AIR submit payload must contain exactly one deployment")
		}
		deployment, ok := deployments[0].(map[string]any)
		if !ok {
			return errors.New("AIR submit payload deployment has an invalid shape")
		}
		computeSpec, ok := deployment["compute"].(map[string]any)
		if !ok {
			return errors.New("AIR submit payload is missing deployment compute")
		}
		computeSpec["accelerator_pool_id"] = poolID
	}
	return nil
}

// aiRuntimeTaskFromSubmitBody navigates a decoded runs/submit body to its single
// ai_runtime_task map, erroring if the payload isn't the expected single-task shape.
func aiRuntimeTaskFromSubmitBody(body map[string]any) (map[string]any, error) {
	tasks, ok := body["tasks"].([]any)
	if !ok || len(tasks) != 1 {
		return nil, errors.New("AIR submit payload must contain exactly one task")
	}
	task, ok := tasks[0].(map[string]any)
	if !ok {
		return nil, errors.New("AIR submit payload task has an invalid shape")
	}
	aiRuntimeTask, ok := task["ai_runtime_task"].(map[string]any)
	if !ok {
		return nil, errors.New("AIR submit payload is missing ai_runtime_task")
	}
	return aiRuntimeTask, nil
}

// effectiveIdempotencyToken resolves the token sent to validation and submit:
// the --idempotency-key flag wins, then the config's token, else a generated one.
func effectiveIdempotencyToken(flag string, configured *string) string {
	token := flag
	if token == "" && configured != nil {
		token = *configured
	}
	if token == "" {
		token = uuid.New().String()
	}
	return token
}

// validateIdempotencyToken keeps the CLI's submission guard as a fallback when
// backend validation is unavailable or does not yet enforce the same rule.
func validateIdempotencyToken(token string) error {
	if len(token) > 64 {
		return fmt.Errorf("idempotency token must be 64 characters or less, got %d", len(token))
	}
	return nil
}

func withSpinner(ctx context.Context, show bool, msg string, fn func() error) error {
	return airio.WithSpinner(ctx, show, msg, fn)
}

// stageRunArtifacts uploads the launch files and optional code snapshot in
// parallel. It returns only after both branches complete, so callers can safely
// build and submit a payload that references their remote paths. Snapshot
// sidecar writes must keep CreateParentDirectories because launch-directory
// creation is concurrent, not ordered before snapshot staging.
func stageRunArtifacts(ctx context.Context, launchWriter fileWriter, items []uploadItem, stageSnapshot func(context.Context) (snapshotResult, error)) (snapshotResult, error) {
	group, groupCtx := errgroup.WithContext(ctx)
	group.Go(func() error {
		return uploadArtifacts(groupCtx, launchWriter, items)
	})

	var snap snapshotResult
	if stageSnapshot != nil {
		group.Go(func() error {
			var err error
			snap, err = stageSnapshot(groupCtx)
			return err
		})
	}

	err := group.Wait()
	// Preserve measurements from attempted snapshot phases even if staging fails.
	return snap, err
}

// submitWorkload runs the submit happy path: validate the config while uploading
// the launch artifacts, ensure the experiment directory, assemble the Jobs
// payload, and submit it. It
// returns the new run_id and its dashboard URL, which carries the ?o= workspace
// hint only when the workspace ID could be resolved. showProgress enables the stderr
// staging spinner (text mode only).
func submitWorkload(ctx context.Context, w *databricks.WorkspaceClient, cfg *runConfig, configPath, idempotencyKey string, showProgress bool) (runID int64, runURL string, err error) {
	start := time.Now()
	var snap snapshotResult
	defer func() { logRunEvent(ctx, cfg, snap, runID, time.Since(start), err) }()

	items, err := buildArtifacts(cfg)
	if err != nil {
		return 0, "", err
	}
	token := effectiveIdempotencyToken(idempotencyKey, cfg.IdempotencyToken)
	deps, _ := cfg.inlineDependencies()
	override, err := workspaceDirOverride(ctx, w)
	if err != nil {
		return 0, "", err
	}

	// Start the experiment directory read now so it overlaps Me. If the directory is
	// missing, ensureExperimentDirectory creates it later, once validation and staging
	// have succeeded. Every return cancels the read.
	experimentDir := ""
	if cfg.MLflowExperimentDirectory != nil {
		experimentDir = *cfg.MLflowExperimentDirectory
	}
	readCtx, cancelExperimentDirRead := context.WithCancel(ctx)
	defer cancelExperimentDirRead()
	experimentDirRead := startExperimentDirectoryRead(readCtx, w, experimentDir)

	// Without a snapshot, a relaunch with identical files can reuse the launch dir
	// an earlier launch from this machine uploaded. A first launch of any content
	// takes the unchanged path below, with no extra server call.
	cacheable := cfg.CodeSource == nil || cfg.CodeSource.Snapshot == nil
	launchIndex := newLaunchIndex(ctx)
	var indexKey *launchIndexKey
	var record launchIndexRecord
	if cacheable {
		key := launchIndexKey{Host: w.Config.Host, Content: launchContentHash(items)}
		indexKey = &key
		record, _ = cache.Get[launchIndexRecord](ctx, launchIndex, key)
	}

	// The last home's dir is checked before Me returns: a probe and a dry run, both
	// reads. Me then confirms the home, and every write and the submit wait for it.
	// Without an override, that is the only dir worth checking before Me.
	var spec *launchChecks
	defer func() { spec.abort() }()
	if last, ok := record.Homes[record.Last]; ok && record.Last != "" && override == "" {
		spec = startLaunchChecks(ctx, w, cfg, items, last.Dir, last.UploadedAt, true, token)
	}

	base, err := userWorkspaceDir(ctx, w)
	if err != nil {
		return 0, "", err
	}
	// A remembered entry for this home, if any, is reused. The speculative checks
	// count only when they were started on that same entry.
	var reuse *launchIndexEntry
	if entry, ok := record.Homes[base]; ok && cacheable {
		reuse = &entry
	}
	launchDir := launchDirFor(base, cfg)
	if reuse != nil {
		launchDir = reuse.Dir
	}
	checks := spec
	if checks != nil && (reuse == nil || record.Last != base) {
		// Started on another home's dir: discard it and check this home's own dir.
		checks.abort()
		checks = nil
	}
	if checks == nil {
		var uploadedAt int64
		if reuse != nil {
			uploadedAt = reuse.UploadedAt
		}
		checks = startLaunchChecks(ctx, w, cfg, items, launchDir, uploadedAt, reuse != nil, token)
		defer checks.abort()
	}

	// Package and upload the code snapshot, if any; the remote code_source_path
	// rides the ai_runtime_task. A run with no code_source leaves it empty.
	// Snapshot is the only code_source type.
	snapshotArtifactPath := path.Join(base, ".air", "repo_snapshots")

	// Validation and staging run together, and submission waits for both, so an
	// invalid config is never submitted. The first failure cancels the other side.
	group, stagingCtx := errgroup.WithContext(ctx)
	var unavailable, staged bool
	var uploadedAt int64
	var workspaceID int64
	group.Go(func() (err error) {
		unavailable, workspaceID, err = checks.validated()
		return err
	})
	group.Go(func() error {
		return withSpinner(ctx, showProgress, "Staging run artifacts…", func() error {
			// Only the probe decides whether the dir is staged; validation may still be
			// running. A miss, including a 404 for a dir that was deleted, uploads into
			// a fresh dir. The recorded dir belongs to an earlier run, whose command_path
			// may point there, so it is never written to.
			if checks.staged() {
				staged = true
				return nil
			}
			if reuse != nil {
				launchDir = launchDirFor(base, cfg)
			}
			fc, err := filer.NewWorkspaceFilesClient(w, launchDir)
			if err != nil {
				return err
			}
			var stageSnapshot func(context.Context) (snapshotResult, error)
			if cfg.CodeSource != nil && cfg.CodeSource.Snapshot != nil {
				// Default snapshot tarballs land in the user's shared repo_snapshots dir;
				// uploadSnapshot replaces this when remote_volume is configured.
				stageSnapshot = func(ctx context.Context) (snapshotResult, error) {
					// Sidecars land in the run's launch dir via fc, next to command.sh.
					return uploadSnapshot(ctx, w, cfg.CodeSource.Snapshot, configPath, snapshotArtifactPath, fc, launchDir)
				}
			}
			var stageErr error
			snap, stageErr = stageRunArtifacts(stagingCtx, fc, items, stageSnapshot)
			if stageErr != nil {
				// Stop the dry run now rather than let the error wait out its timeout.
				checks.abort()
				return stageErr
			}
			// Taken before validation finishes, so an edit made after the upload still
			// reads as newer than it.
			uploadedAt = time.Now().UnixMilli()
			return nil
		})
	})
	if err := group.Wait(); err != nil {
		return 0, "", err
	}
	commandPath := path.Join(launchDir, commandScriptName)
	containers := submittedContainers(cfg, launchDir)
	// Refresh the entry only after an upload: a probe hit changed nothing, so its
	// TTL should keep counting from the upload that created the dir.
	if indexKey != nil && !staged {
		if record.Homes == nil {
			record.Homes = map[string]launchIndexEntry{}
		}
		record.Homes[base] = launchIndexEntry{Dir: launchDir, UploadedAt: uploadedAt}
		record.Last = base
		cache.Put(ctx, launchIndex, *indexKey, record)
	}
	// Warn only after staging so the warning doesn't interleave with the spinner.
	if unavailable && cmdio.HasIO(ctx) {
		cmdio.LogString(ctx, "Warning: server-side config validation was unavailable; continuing with submission.")
	}

	// Retain the local guard after backend validation so an unavailable endpoint
	// cannot let a bad key reach submission.
	if err := validateIdempotencyToken(token); err != nil {
		return 0, "", err
	}

	// Resolve the usage policy to its id next, so a bad name fails with a clear
	// (caller-fixable) message before submission. Validation guarantees name and
	// id are mutually exclusive: a literal id is used as-is, a name is resolved
	// against the workspace.
	usagePolicyID := ""
	if cfg.UsagePolicyID != nil {
		usagePolicyID = strings.TrimSpace(*cfg.UsagePolicyID)
	}
	if cfg.UsagePolicyName != nil {
		usagePolicyID, err = usagepolicy.ResolveIDByName(ctx, w, *cfg.UsagePolicyName)
		if err != nil {
			return 0, "", err
		}
	}

	if err := ensureExperimentDirectory(ctx, w, experimentDir, <-experimentDirRead); err != nil {
		return 0, "", err
	}

	runtimeVersion, _ := cfg.runtimeVersion()
	payload := buildSubmitPayload(cfg, commandPath, dlRuntimeImage(ctx, runtimeVersion), usagePolicyID, snap, deps)
	payload.IdempotencyToken = token

	poolID := ""
	if selectedPoolID := cfg.Compute.AcceleratorPoolID; selectedPoolID != nil {
		poolID = *selectedPoolID
	}
	priorityClass := ""
	if cfg.Compute.PriorityClass != nil {
		priorityClass = *cfg.Compute.PriorityClass
	}
	// Submit returns as soon as the run is created; we don't wait for it to finish.
	// Permissions are granted by the caller, after the submit result is shown, so
	// the best-effort grant never delays the success line.
	// The submit request itself isn't interrupted: Jobs may create the run before a canceled
	// request returns, and then nobody would know its ID to cancel it. Callers without an
	// interrupt handler are unaffected, since a Ctrl-C ends the process either way.
	runID, err = submitRun(context.WithoutCancel(ctx), w, payload, poolID, priorityClass, cfg.unityCatalogImagePath(), containers, cfg.interactive)
	if err != nil {
		return 0, "", err
	}

	return runID, dashboardURL(w.Config.Host, runID, workspaceID), nil
}

// workspaceIDLookupTimeout caps workspaceIDForRunLink.
const workspaceIDLookupTimeout = 10 * time.Second

// workspaceIDForRunLink returns the workspace ID for the run link's ?o= hint,
// or 0 when it cannot be resolved. The link is a convenience, so the lookup
// never fails a submission; it is capped, and callers run it before creating
// the run, so that it cannot hold back a new run's ID either.
func workspaceIDForRunLink(ctx context.Context, w *databricks.WorkspaceClient) int64 {
	ctx, cancel := context.WithTimeout(ctx, workspaceIDLookupTimeout)
	defer cancel()
	id, err := auth.ResolveWorkspaceID(ctx, w)
	if err != nil {
		log.Debugf(ctx, "could not resolve workspace ID for the run link: %v", err)
		return 0
	}
	workspaceID, err := strconv.ParseInt(id, 10, 64)
	if err != nil {
		log.Debugf(ctx, "workspace ID %q for the run link is not numeric", id)
		return 0
	}
	return workspaceID
}

func submittedContainers(cfg *runConfig, funcDir string) []submittedContainer {
	containers := make([]submittedContainer, 0, len(cfg.Containers))
	for _, container := range cfg.Containers {
		containers = append(containers, submittedContainer{
			Name:                  container.Name,
			CommandPath:           path.Join(funcDir, "containers", container.Name, commandScriptName),
			Ranks:                 container.Ranks,
			UnityCatalogImagePath: container.UnityCatalogImage,
		})
	}
	return containers
}
