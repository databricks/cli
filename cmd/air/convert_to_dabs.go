package aircmd

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/aitools/mcpconfig"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/dyn/yamlsaver"
	"github.com/databricks/cli/libs/filer"
	"github.com/databricks/cli/libs/shellquote"
	"github.com/spf13/cobra"
	"go.yaml.in/yaml/v4"
)

// convert_to_dabs turns an AIR CLI run YAML into a Databricks Asset Bundle so a
// workload authored for `air run` can be deployed and managed as a bundle.
//
// It is a purely local, syntactic translation: it maps the run config onto a
// schema-valid ai_runtime_task (the SDK jobs.AiRuntimeTask — experiment +
// deployments[].{command_path,compute} + code_source_path, with framework fields
// like retries/timeout on the surrounding task) and writes command.sh plus the
// env_vars.json / secret_env_vars.json / hyperparameters.yaml sidecars into
// generated_artifacts/. It does NOT package, snapshot, or upload anything.
//
// The code_source is emitted as a `tgz` artifact (the DABs artifact snapshotter):
// DABs builds the tarball from the source directory at deploy and code_source_path
// points at the built tarball — so convert never touches the code. A git ref or
// include_paths just add `git` / a narrowed `include` to the same artifact.
// Dependencies are folded into the job's environments[] spec, which the runtime
// installs from directly; no requirements.yaml is emitted.

// jobsMaxConcurrentRunsLimit is the highest max_concurrent_runs the Jobs API accepts.
const jobsMaxConcurrentRunsLimit = 1000

// usagePolicyVariableName is the bundle variable that resolves usage_policy_name
// to a policy id at deploy, through the same lookup `air run` uses.
const usagePolicyVariableName = "usage_policy_id"

// dabsTargetName is the single default target emitted; a development-mode target
// is the conventional starting point for a generated bundle.
const dabsTargetName = "dev"

// generatedArtifactsDir holds command.sh and the env/secret/param sidecars, kept
// apart from the user's tree so sync.paths can list it without the code directory.
// The server derives the sidecar paths from command_path's parent, so they must
// stay beside command.sh.
const generatedArtifactsDir = "generated_artifacts"

const bundleFileName = "databricks.yml"

// codeSourceArtifactKey names the `tgz` artifact convert emits for a git/include
// snapshot. codeSourceTgzArtifact is where DABs writes the built tarball — kept out of
// sync.paths so it is uploaded once via the artifact path, not also synced.
const (
	codeSourceArtifactKey = "code_source"
	codeSourceTgzArtifact = "dist/code_source.tgz"
)

func newConvertToDabsCommand() *cobra.Command {
	var (
		outputDir string
		force     bool
	)

	cmd := &cobra.Command{
		Use:   "convert-to-dabs YAML_PATH",
		Args:  root.ExactArgs(1),
		Short: "Convert a workload YAML into a Databricks Asset Bundle",
		Long: `Convert an AI Runtime workload YAML into a Databricks Asset Bundle (DABs).

The emitted bundle can be deployed with the standard DABs workflow:

    databricks bundle validate
    databricks bundle deploy

bundle deploy uploads the code source and launch scripts for you, so no manual
upload step is required. This command performs a purely local translation and
does not contact the workspace.`,
	}

	cmd.Flags().StringVar(&outputDir, "output-dir", "", "Directory to write the bundle into (default: the input YAML's directory). Must contain the code_source. Accepts an absolute or relative path.")
	cmd.Flags().BoolVar(&force, "force", false, "Overwrite the generated bundle files if they already exist.")

	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		ctx := cmd.Context()
		yamlPath := args[0]

		cfg, err := loadRunConfig(yamlPath)
		if err != nil {
			return err
		}

		// Default the bundle to the input YAML's directory. The bundle's sync root
		// must contain the code_source so the `tgz` artifact can package it, and
		// root_path is resolved relative to the YAML, so the YAML's dir is the natural
		// bundle root. An explicit --output-dir overrides.
		dir := outputDir
		if dir == "" {
			dir = filepath.Dir(yamlPath)
		}

		written, err := writeBundle(ctx, cfg, yamlPath, dir, force)
		if err != nil {
			return err
		}

		printConvertNextSteps(ctx, dir, written, bundleResourceKey(cfg.ExperimentName))
		if note := retryDefaultsNote(cfg); note != "" {
			cmdio.LogString(ctx, "")
			cmdio.LogString(ctx, note)
		}
		return nil
	}

	return cmd
}

// convertToDabs builds the DABs bundle value and the loose launch artifacts for a
// run config. It reads only what the run path's buildArtifacts reads, so the
// mapping is unit-testable in isolation. Returns the bundle root as a
// map[string]dyn.Value (ready for yamlsaver) and the loose artifacts (command.sh +
// env/secret/param sidecars) to write under generated_artifacts/. It does not touch the
// code_source; the emitted `tgz` artifact packages it at deploy.
func convertToDabs(ctx context.Context, cfg *runConfig, configPath, bundleDir string) (map[string]dyn.Value, []uploadItem, error) {
	// idempotency_token is intentionally not mapped: it dedups a single runs/submit
	// call, which has no analog for a persistent, repeatedly-runnable bundle job.

	// A lookup name is resolved for bundle references and then looked up as is, so
	// neither "${" nor an escaped "$${" reaches the policy lookup as `air run` sends it.
	if cfg.UsagePolicyName != nil && strings.Contains(*cfg.UsagePolicyName, "${") {
		return nil, nil, errors.New("usage_policy_name contains \"${\", which the bundle would resolve as a variable reference; set usage_policy_id instead")
	}
	if len(cfg.Containers) > 0 {
		return nil, nil, errors.New("containers are not yet supported by convert-to-dabs; run this config with 'databricks air run'")
	}
	if snap := codeSnapshot(cfg); snap != nil {
		// remote_volume points the code archive at a specific UC Volume. The bundle's
		// artifact location is set bundle-wide via workspace.artifact_path, not
		// per-code-source, so a per-source Volume isn't representable here.
		if snap.RemoteVolume != nil {
			return nil, nil, errors.New("remote_volume in code_source is not supported by convert-to-dabs; set workspace.artifact_path in the bundle instead")
		}
	}

	// The source dir relative to the bundle, used as the `tgz` artifact's `path`
	// (see codeArtifactFor); code_source_path points at the tarball the artifact builds.
	codeDirPath, err := bundleCodeSourcePath(ctx, cfg, configPath, bundleDir)
	if err != nil {
		return nil, nil, err
	}
	codeSourcePath := codeDirPath
	art, err := codeArtifactFor(ctx, cfg, codeDirPath, bundleDir)
	if err != nil {
		return nil, nil, err
	}
	if art != nil {
		// The artifact snapshotter builds the tarball; code_source_path points at it.
		codeSourcePath = art.tgzPath
	}

	// buildArtifacts emits command.sh plus the training_config / hyperparameters /
	// env / secret sidecars, all co-located so the Jobs run-output page can derive
	// their paths from command_path. It no longer produces a requirements.yaml —
	// file-form deps are folded into the environments[] spec — so there is nothing to
	// filter out here.
	artifacts, err := buildArtifacts(cfg)
	if err != nil {
		return nil, nil, err
	}

	root := buildBundleValue(ctx, cfg, configPath, codeSourcePath, art)
	return root, artifacts, nil
}

// runtimeCodeSourceRoot is where the launcher extracts an AI Runtime task's
// code_source; the tarball's top-level dir lands directly under it, and the launcher
// exports it (plus the component subdir) as $CODE_SOURCE_PATH. The user's command is
// responsible for cd-ing there (every air command does), so convert copies the command
// verbatim rather than injecting a cd.
const runtimeCodeSourceRoot = "/databricks/code_source"

// codeArtifact is the `tgz` artifact convert emits when a snapshot pins a git ref or
// narrows to include_paths. path/include follow the artifact snapshotter's semantics
// (entries relative to `path`); tgzPath is the built tarball code_source_path points at.
type codeArtifact struct {
	path      string // artifact `path`: the code dir's parent, relative to the bundle
	include   []string
	tgzPath   string
	gitBranch *string
	gitCommit *string
}

// codeArtifactFor returns the `tgz` artifact to emit for a code_source, or nil when
// there is no code_source. Every code_source is packaged as a `tgz` artifact and built
// and uploaded through the standard artifact path; a git ref / include_paths just add
// `git` / narrowed `include` to the same artifact. It errors when the code dir resolves
// to the bundle root (no basename to nest under). codeDirPath is the source dir relative
// to the bundle ("./"-prefixed); bundleDir is the bundle directory itself.
//
// The artifact snapshotter names entries relative to `path`, and the runtime extracts
// to /databricks/code_source/<dir>, so the code dir's basename must be the top-level
// entry. To get that, emit path = the code dir's parent and include = basename-prefixed
// subpaths, so entries come out as "<basename>/..." — the layout the air CLI produced.
func codeArtifactFor(ctx context.Context, cfg *runConfig, codeDirPath, bundleDir string) (*codeArtifact, error) {
	snap := codeSnapshot(cfg)
	if snap == nil {
		return nil, nil
	}
	codeDirRel := strings.TrimPrefix(codeDirPath, "./")
	// A code dir that resolves to the bundle root has no basename to nest under: the
	// archive would sit directly at /databricks/code_source (no <dir>), and an include
	// rooted at "." would also sweep the bundle's own generated files (databricks.yml,
	// generated_artifacts/, the output tarball) into it. Reject rather than emit that.
	if codeDirRel == "." {
		remedy := "move the code into a subdirectory (for example ./src) and point root_path at it"
		if parentOutputDirWorks(ctx, snap, bundleDir) {
			remedy += ", or pass --output-dir with a dedicated parent directory that contains the code directory"
		}
		return nil, fmt.Errorf("code_source root_path %q resolves to the bundle root, so there is no code directory to nest under %s/<dir>; %s", snap.RootPath, runtimeCodeSourceRoot, remedy)
	}
	dirName := path.Base(codeDirRel)
	art := &codeArtifact{
		path:    path.Dir(codeDirRel),
		tgzPath: localBundlePath(codeSourceTgzArtifact),
	}
	if len(snap.IncludePaths) > 0 {
		for _, inc := range snap.IncludePaths {
			art.include = append(art.include, path.Join(dirName, inc))
		}
	} else {
		art.include = []string{dirName}
	}
	if snap.Git != nil {
		art.gitBranch = snap.Git.Branch
		art.gitCommit = snap.Git.Commit
	}
	return art, nil
}

// codeSnapshot returns the snapshot code source config, or nil if none.
func codeSnapshot(cfg *runConfig) *snapshotSourceConfig {
	if cfg.CodeSource == nil {
		return nil
	}
	return cfg.CodeSource.Snapshot
}

// bundleCodeSourcePath resolves the code_source directory to a "./"-prefixed path
// relative to the bundle dir, used as the `tgz` artifact's `path`. Returns "" when the
// config has no code_source. The path must be inside the bundle (the artifact
// snapshotter only packages in-bundle dirs).
func bundleCodeSourcePath(ctx context.Context, cfg *runConfig, configPath, bundleDir string) (string, error) {
	snap := codeSnapshot(cfg)
	if snap == nil {
		return "", nil
	}
	root, err := resolveRootPath(ctx, snap.RootPath, filepath.Dir(configPath))
	if err != nil {
		return "", err
	}
	bundleAbs, err := filepath.Abs(bundleDir)
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(bundleAbs, root)
	if err != nil || !filepath.IsLocal(rel) {
		return "", codeOutsideBundleError(ctx, snap, root, bundleDir, cfg.ExperimentName)
	}
	return localBundlePath(filepath.ToSlash(rel)), nil
}

// parentOutputDirWorks reports whether a bundle rooted at the code directory's parent
// can package the snapshot. A working-tree snapshot is archived from the bundle, so any
// parent works. A git snapshot is archived from the bundle root, so the parent must be
// inside the repository too, which holds exactly when the code directory is not the
// repository's top level (`git rev-parse --show-prefix` is non-empty). A code directory
// outside any repository can't be archived from a git ref at all, so no parent is offered.
func parentOutputDirWorks(ctx context.Context, snap *snapshotSourceConfig, codeDir string) bool {
	if snap.Git == nil {
		return true
	}
	prefix, err := newGitRepo(codeDir).repoRelativePrefix(ctx)
	return err == nil && prefix != ""
}

// codeOutsideBundleError explains a code directory outside the bundle directory. When
// a bundle at the code directory's parent would work (parentOutputDirWorks), it names
// that parent as an --output-dir, unless the parent already holds a bundle: sibling
// workloads that share a code directory would each be sent there and replace one
// another's bundle.
func codeOutsideBundleError(ctx context.Context, snap *snapshotSourceConfig, root, bundleDir, experimentName string) error {
	remedy := "move the code inside the bundle directory"
	if parentOutputDirWorks(ctx, snap, root) {
		parent := filepath.Dir(root)
		if name := bundleFileIn(parent); name != "" {
			remedy = fmt.Sprintf("%s already holds a bundle (%s), and converting there would replace it; pass --output-dir with another directory that contains the code directory, or %s", quotedPath(parent), name, remedy)
			if quoted, ok := shellquote.Arg(runtime.GOOS, parent); ok && isWorkloadBundle(parent, experimentName) {
				remedy = fmt.Sprintf("pass --output-dir %s --force to replace this workload's bundle, or move the code inside the bundle directory", quoted)
			}
		} else if quoted, ok := shellquote.Arg(runtime.GOOS, parent); ok {
			remedy = fmt.Sprintf("pass --output-dir %s to write the bundle to the code directory's parent, or %s", quoted, remedy)
		} else {
			remedy = "pass --output-dir with the code directory's parent, or " + remedy
		}
	}
	return fmt.Errorf("code_source root_path %q (%s) is not inside the bundle directory %q, and convert-to-dabs can package only code inside the bundle directory; %s", snap.RootPath, quotedPath(root), bundleDir, remedy)
}

// isWorkloadBundle requires a single databricks.yml because writeBundle replaces only that file.
func isWorkloadBundle(dir, experimentName string) bool {
	path, err := config.FileNames.FindInPath(dir)
	if err != nil || filepath.Base(path) != bundleFileName || experimentName == "" {
		return false
	}
	return existingBundleName(path) == experimentName
}

// existingBundleName returns the bundle.name declared by the bundle file at path, or
// "" when it declares none or does not parse (such as a hand-edited stub).
func existingBundleName(path string) string {
	existing, _ := config.Load(path)
	if existing == nil {
		return ""
	}
	return existing.Bundle.Name
}

// quotedPath quotes a local path the way the --output-dir suggestion does, so a
// Windows path keeps single backslashes instead of the doubled ones %q prints. It
// falls back to %q for a path the user's shell can't quote, such as one with
// control characters.
func quotedPath(path string) string {
	if quoted, ok := shellquote.Arg(runtime.GOOS, path); ok {
		return quoted
	}
	return fmt.Sprintf("%q", path)
}

// bundleFileIn returns the first existing bundle filename in dir, or "" if none exists.
func bundleFileIn(dir string) string {
	for _, name := range config.FileNames {
		if _, err := os.Stat(filepath.Join(dir, name)); err == nil {
			return name
		}
	}
	return ""
}

// nv builds a dyn.Value at "position" n: yamlsaver orders a map's keys by their
// Location line, so assigning ascending n values fixes the emitted key order.
// It routes through dyn.V so nested Go maps/slices are converted recursively,
// then stamps the ordering location.
func nv(v any, n int) dyn.Value {
	return dyn.V(v).WithLocations([]diag.Location{{Line: n}})
}

// localBundlePath renders a bundle-relative path with a leading "./" so bundle
// deploy classifies it as a local artifact to upload (see IsLibraryLocal). It is
// built from path.Join (forward slashes) so the emitted YAML is identical across
// operating systems.
func localBundlePath(p string) string {
	return "./" + p
}

// buildBundleValue assembles the bundle root as an ordered map[string]dyn.Value.
// codeSourcePath is the "./"-prefixed code_source dir relative to the bundle (empty
// when the config has no code_source); command.sh is a bundle-local artifact.
func buildBundleValue(ctx context.Context, cfg *runConfig, configPath, codeSourcePath string, art *codeArtifact) map[string]dyn.Value {
	name := cfg.ExperimentName

	// ai_runtime_task: experiment + one deployment (command_path + compute) +
	// code_source_path and task-level runtime settings. Only the fields the strict
	// schema allows.
	//
	// command_path is "./"-prefixed so bundle deploy treats it as LOCAL and uploads
	// it: libraries.IsLibraryLocal classifies a bare, extensionless path as a PyPI
	// package name, which would deploy a path the backend can't resolve.
	compute := map[string]dyn.Value{
		"accelerator_type":  nv(cfg.Compute.AcceleratorType, 1),
		"accelerator_count": nv(cfg.Compute.NumAccelerators, 2),
	}
	if poolID := cfg.Compute.AcceleratorPoolID; poolID != nil {
		compute["accelerator_pool_id"] = nv(*poolID, 3)
	}
	deployment := map[string]dyn.Value{
		"command_path": nv(localBundlePath(path.Join(generatedArtifactsDir, commandScriptName)), 1),
		"compute":      nv(compute, 2),
	}

	aiRuntimeTask := map[string]dyn.Value{
		"experiment":  nv(name, 1),
		"deployments": nv([]dyn.Value{dyn.V(deployment)}, 2),
	}
	line := 3
	if codeSourcePath != "" {
		// Points at the `tgz` artifact's built tarball; deploy uploads it and rewrites
		// this to the uploaded workspace path.
		aiRuntimeTask["code_source_path"] = nv(codeSourcePath, line)
		line++
	}
	if cfg.MLflowRunName != nil {
		aiRuntimeTask["mlflow_run"] = nv(*cfg.MLflowRunName, line)
		line++
	}
	if cfg.MLflowExperimentDirectory != nil {
		aiRuntimeTask["mlflow_experiment_directory"] = nv(*cfg.MLflowExperimentDirectory, line)
		line++
	}
	if cfg.MLflowArtifactLocation != nil {
		aiRuntimeTask["mlflow_artifact_location"] = nv(*cfg.MLflowArtifactLocation, line)
		line++
	}
	if cfg.Compute.PriorityClass != nil {
		aiRuntimeTask["priority_class"] = nv(*cfg.Compute.PriorityClass, line)
		line++
	}
	if cfg.Environment != nil && cfg.Environment.UnityCatalogImage != "" {
		aiRuntimeTask["unity_catalog_image_path"] = nv(cfg.Environment.UnityCatalogImage, line)
	}

	// Task wrapper: task_key + framework fields (retries/timeout) + env key +
	// the ai_runtime_task. Framework fields live here per the schema, not inside
	// ai_runtime_task.
	task := map[string]dyn.Value{
		"task_key":        nv(name, 1),
		"environment_key": nv(aiRuntimeEnvironmentKey, 2),
	}
	taskLine := 3
	maxRetries := cfg.maxRetries()
	task["max_retries"] = nv(maxRetries, taskLine)
	taskLine++
	task["retry_on_timeout"] = nv(maxRetries > 0, taskLine)
	taskLine++
	if cfg.TimeoutMinutes != nil {
		task["timeout_seconds"] = nv(cfg.timeoutSeconds(), taskLine)
		taskLine++
	}
	// jobs_api delivery: the scheduler reads AI Runtime native ingress only from
	// task env, so the plain set also rides the job, as on runs/submit.
	if cfg.deliversEnvVariablesInline() {
		task["environment_variables_key"] = nv(aiRuntimeEnvironmentKey, taskLine)
		taskLine++
	}
	task["ai_runtime_task"] = nv(aiRuntimeTask, taskLine)

	// environments[]: version + the dependency set. The runtime installs deps from this
	// spec directly, so the full dependency set (whether authored inline or in a
	// requirements file) must live here — convert emits no requirements.yaml of its
	// own. Resolve the version
	// through the same path `air run` uses (config, else env override, else the
	// default channel) so a config without an explicit version still pins the version
	// the workload would have run with — not an empty spec.
	envVersion, deps := bundleEnvironmentDeps(ctx, cfg)
	envSpec := map[string]dyn.Value{}
	if strings.HasPrefix(envVersion, databricksAIPrefix) {
		envSpec["base_environment"] = nv(workspaceBaseEnvironmentPrefix+envVersion, 1)
	} else {
		envSpec["environment_version"] = nv(envVersion, 1)
	}
	if len(deps) > 0 {
		depVals := make([]dyn.Value, len(deps))
		for i, d := range deps {
			depVals[i] = dyn.V(d)
		}
		envSpec["dependencies"] = nv(depVals, 2)
	}
	environment := map[string]dyn.Value{
		"environment_key": nv(aiRuntimeEnvironmentKey, 1),
		"spec":            nv(envSpec, 2),
	}

	job := map[string]dyn.Value{
		"name":         nv(name, 1),
		"tasks":        nv([]dyn.Value{dyn.V(task)}, 3),
		"environments": nv([]dyn.Value{dyn.V(environment)}, 4),
	}
	if cfg.deliversEnvVariablesInline() {
		job["environment_variables"] = nv([]dyn.Value{buildEnvironmentVariablesValue(cfg.EnvVariables)}, 5)
	}
	// usage_policy_id is an already-resolved policy id and maps directly to the
	// job's budget_policy_id; usage_policy_name resolves through a lookup variable.
	if cfg.UsagePolicyID != nil {
		job["budget_policy_id"] = nv(*cfg.UsagePolicyID, 6)
	}
	if cfg.UsagePolicyName != nil {
		job["budget_policy_id"] = nv("${var."+usagePolicyVariableName+"}", 6)
	}
	if perms := buildPermissionsValue(cfg.Permissions); perms.Kind() != dyn.KindInvalid {
		job["permissions"] = nv(perms.MustSequence(), 7)
	}

	rootValue := map[string]dyn.Value{
		"bundle": nv(map[string]dyn.Value{
			"name": nv(name, 1),
		}, 1),
		// Each `air run` is its own runs/submit run, so launches never wait on each
		// other. Without this preset a bundle job runs 4 at a time in development
		// mode and 1 otherwise, and further launches queue behind the running ones.
		// A preset, unlike a job field, still lets each target set a lower limit.
		"presets": nv(map[string]dyn.Value{
			"jobs_max_concurrent_runs": nv(jobsMaxConcurrentRunsLimit, 1),
		}, 3),
		// sync.paths replaces the default of syncing the whole bundle root. The code
		// directory is omitted deliberately: the `tgz` artifact packages it, so syncing
		// it too would upload the tree twice.
		"sync": nv(map[string]dyn.Value{
			"paths": nv([]dyn.Value{nv(generatedArtifactsDir, 1)}, 1),
		}, 4),
		"targets": nv(map[string]dyn.Value{
			dabsTargetName: nv(map[string]dyn.Value{
				"mode":    nv("development", 1),
				"default": nv(true, 2),
			}, 1),
		}, 6),
		"resources": nv(map[string]dyn.Value{
			"jobs": nv(map[string]dyn.Value{
				bundleResourceKey(name): nv(job, 1),
			}, 1),
		}, 7),
	}
	if cfg.UsagePolicyName != nil {
		rootValue["variables"] = nv(map[string]dyn.Value{
			usagePolicyVariableName: nv(map[string]dyn.Value{
				"lookup": nv(map[string]dyn.Value{
					"usage_policy": nv(*cfg.UsagePolicyName, 1),
				}, 1),
			}, 1),
		}, 2)
	}
	// The `tgz` artifact that packages the code_source (nil only when there is none).
	if art != nil {
		rootValue["artifacts"] = nv(buildArtifactsValue(art), 5)
	}
	return rootValue
}

// createPrivateFile makes path an owner-only file before content is written to
// it: a new file is created with mode 0600 (failing if it appeared since the
// preflight, unless force), and an existing one is restricted to 0600.
func createPrivateFile(path string, force bool) error {
	flags := os.O_WRONLY | os.O_CREATE
	if !force {
		flags |= os.O_EXCL
	}
	f, err := os.OpenFile(path, flags, 0o600)
	if err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Chmod(path, 0o600)
}

// buildEnvironmentVariablesValue builds the job's environment_variables entry for
// jobs_api delivery, keyed like the task's environment_variables_key. Keys are
// sorted so the emitted YAML is stable.
func buildEnvironmentVariablesValue(vars map[string]string) dyn.Value {
	spec := map[string]dyn.Value{}
	// runs/submit omits an empty variables map; so does the bundle.
	if len(vars) > 0 {
		variables := map[string]dyn.Value{}
		for i, k := range slices.Sorted(maps.Keys(vars)) {
			// Escape "${" so bundle variable resolution leaves the value as `air run`
			// sends it; deploy turns "$${" back into "${".
			variables[k] = nv(strings.ReplaceAll(vars[k], "${", "$${"), i+1)
		}
		spec["variables"] = nv(variables, 1)
	}
	return dyn.V(map[string]dyn.Value{
		"environment_variables_key": nv(aiRuntimeEnvironmentKey, 1),
		"spec":                      nv(spec, 2),
	})
}

// buildArtifactsValue builds the `artifacts` block for the code_source: a
// single `tgz` artifact whose `path` is the code-source root, carrying the git ref
// and/or include subpaths, and whose `files` output is the tarball code_source_path
// points at.
func buildArtifactsValue(art *codeArtifact) map[string]dyn.Value {
	a := map[string]dyn.Value{
		"type": nv("tgz", 1),
		"path": nv(art.path, 2),
	}
	fileLine := 3
	if art.gitCommit != nil || art.gitBranch != nil {
		g := map[string]dyn.Value{}
		// commit wins over branch, matching the artifact builder.
		if art.gitCommit != nil {
			g["commit"] = nv(*art.gitCommit, 1)
		} else {
			g["branch"] = nv(*art.gitBranch, 1)
		}
		a["git"] = nv(g, fileLine)
		fileLine++
	}
	// include is always set: the basename (whole dir) or basename-prefixed subpaths.
	vals := make([]dyn.Value, len(art.include))
	for i, p := range art.include {
		vals[i] = dyn.V(p)
	}
	a["include"] = nv(vals, fileLine)
	fileLine++
	a["files"] = nv([]dyn.Value{
		dyn.V(map[string]dyn.Value{"source": nv(art.tgzPath, 1)}),
	}, fileLine)
	return map[string]dyn.Value{codeSourceArtifactKey: nv(a, 1)}
}

// bundleEnvironmentDeps resolves the runtime version and the inline dependency
// list to emit in the bundle's environments[] spec. The runtime installs deps from
// that spec, so the whole set must be here. Dependencies are inline-only (a
// requirements-file path is rejected at config load), so an unset list yields none.
func bundleEnvironmentDeps(ctx context.Context, cfg *runConfig) (version string, deps []string) {
	cfgVersion, _ := cfg.runtimeVersion()
	version = dlRuntimeImage(ctx, cfgVersion)

	if inline, ok := cfg.inlineDependencies(); ok {
		return version, inline
	}
	return version, nil
}

// bundleResourceKey is the job resource key for an experiment name: the name
// itself. quoteJobKey quotes it in the emitted YAML when it would otherwise load
// as a non-string scalar.
func bundleResourceKey(name string) string {
	return name
}

// quoteJobKey rewrites the emitted job resource key as a quoted YAML key when the
// name would otherwise load as a non-string scalar. yamlsaver emits map keys
// unquoted, and the bundle loader rejects a key that types as something other than
// a string ("12345" -> !!int, "true" -> !!bool) with "invalid key tag". The other
// keys convert emits are fixed schema field names, except the user-chosen keys under
// a `variables` map (bundle variables and jobs_api env var names such as TRUE), which
// the saver's `variables` style already quotes.
func quoteJobKey(bundlePath, key string) error {
	if !yamlKeyNeedsQuoting(key) {
		return nil
	}
	data, err := os.ReadFile(bundlePath)
	if err != nil {
		return err
	}
	// The key is emitted by buildBundleValue at a known depth under resources.jobs,
	// so the indented "<key>:" line is unambiguous.
	old := []byte("\n    " + key + ":\n")
	updated := bytes.Replace(data, old, []byte("\n    \""+key+"\":\n"), 1)
	if bytes.Equal(data, updated) {
		return fmt.Errorf("could not quote job key %q in %s", key, bundlePath)
	}
	return os.WriteFile(bundlePath, updated, 0o600)
}

// yamlKeyNeedsQuoting reports whether an unquoted YAML key would load as a
// non-string scalar. experiment_name allows only [alphanumeric, -, _], so the
// cases are numbers and the bool/null words.
func yamlKeyNeedsQuoting(key string) bool {
	switch strings.ToLower(key) {
	case "true", "false", "null", "yes", "no", "on", "off", "~":
		return true
	}
	if _, err := strconv.ParseFloat(key, 64); err == nil {
		return true
	}
	if _, err := strconv.ParseInt(key, 0, 64); err == nil {
		return true
	}
	return false
}

// buildPermissionsValue maps run-config permissions to DABs job permissions
// (level → principal). Returns an invalid value when there are none.
func buildPermissionsValue(perms []permission) dyn.Value {
	if len(perms) == 0 {
		return dyn.InvalidValue
	}
	out := make([]dyn.Value, 0, len(perms))
	for _, p := range perms {
		m := map[string]dyn.Value{"level": nv(p.Level, 1)}
		switch {
		case p.UserName != nil:
			m["user_name"] = nv(*p.UserName, 2)
		case p.GroupName != nil:
			m["group_name"] = nv(*p.GroupName, 2)
		case p.ServicePrincipalName != nil:
			m["service_principal_name"] = nv(*p.ServicePrincipalName, 2)
		}
		out = append(out, dyn.V(m))
	}
	return dyn.V(out)
}

type bundlePathStatus int

const (
	bundlePathFree bundlePathStatus = iota
	bundlePathOverwritable
	bundlePathMustMove
)

type bundlePathKind int

const (
	bundleRootPath bundlePathKind = iota
	bundleAlternateRootPath
	bundleArtifactDirectoryPath
	bundleSidecarPath
)

// existingBundlePath classifies an output using the caller's path kind.
func existingBundlePath(dir, name string, kind bundlePathKind) (bundlePathStatus, error) {
	filename := filepath.Join(dir, name)
	info, err := os.Stat(filename)
	if errors.Is(err, os.ErrNotExist) {
		// A dangling link still occupies the name even though Stat cannot find its target.
		info, err = os.Lstat(filename)
	}
	switch {
	case errors.Is(err, os.ErrNotExist):
		return bundlePathFree, nil
	case err != nil:
		// Stat and Lstat return a PathError; normalize only its displayed path.
		pathErr, _ := errors.AsType[*os.PathError](err)
		pathErr.Path = filepath.ToSlash(pathErr.Path)
		return bundlePathFree, pathErr
	case kind == bundleArtifactDirectoryPath && info.IsDir():
		return bundlePathFree, nil
	case info.Mode().IsRegular() && (kind == bundleRootPath || kind == bundleSidecarPath):
		return bundlePathOverwritable, nil
	default:
		// Alternate roots and non-regular outputs cannot be replaced with --force.
		return bundlePathMustMove, nil
	}
}

func checkBundleOutputPaths(dir, experimentName string, artifacts []uploadItem, force bool) error {
	rootStatus, err := existingBundlePath(dir, bundleFileName, bundleRootPath)
	if err != nil {
		return err
	}
	if rootStatus == bundlePathOverwritable {
		// Replacing another workload's bundle would plan deletion of its job from shared state.
		if owner := existingBundleName(filepath.Join(dir, bundleFileName)); owner != "" && owner != experimentName {
			return fmt.Errorf("%s in %s belongs to bundle %q, not to this workload's bundle %q; pass --output-dir with another directory that contains the code directory", bundleFileName, filepath.ToSlash(dir), owner, experimentName)
		}
	}
	type outputPath struct {
		name string
		kind bundlePathKind
	}
	paths := make([]outputPath, 0, len(config.FileNames)+1+len(artifacts))
	for _, name := range config.FileNames {
		kind := bundleAlternateRootPath
		if name == bundleFileName {
			kind = bundleRootPath
		}
		paths = append(paths, outputPath{name, kind})
	}
	paths = append(paths, outputPath{generatedArtifactsDir, bundleArtifactDirectoryPath})
	for _, item := range artifacts {
		paths = append(paths, outputPath{path.Join(generatedArtifactsDir, item.name), bundleSidecarPath})
	}

	var conflicts []string
	canForce := true
	for _, output := range paths {
		status := rootStatus
		if output.kind != bundleRootPath {
			status, err = existingBundlePath(dir, output.name, output.kind)
			if err != nil {
				return err
			}
		}
		if status == bundlePathFree || (force && status == bundlePathOverwritable) {
			continue
		}
		conflicts = append(conflicts, output.name)
		canForce = canForce && status == bundlePathOverwritable
		if output.kind == bundleArtifactDirectoryPath {
			// A blocked parent must be moved before any of its children can exist.
			break
		}
	}
	if len(conflicts) == 0 {
		return nil
	}
	verb, pronoun := "exist", "them"
	if len(conflicts) == 1 {
		verb, pronoun = "exists", "it"
	}
	hint := "move or remove " + pronoun + " before converting"
	if canForce {
		hint = "pass --force to overwrite or remove " + pronoun
	}
	return fmt.Errorf("%s already %s in %s; %s", strings.Join(conflicts, ", "), verb, filepath.ToSlash(dir), hint)
}

// writeBundle writes the bundle into dir: databricks.yml plus the loose launch
// artifacts (command.sh + env/secret/param sidecars). It does not touch the code
// source — the emitted `tgz` artifact packages it at deploy. Unless force is set
// it refuses to overwrite existing files, so a re-run can't silently clobber a
// bundle the user has edited. Returns the relative paths written, for the
// next-steps message.
func writeBundle(ctx context.Context, cfg *runConfig, configPath, dir string, force bool) ([]string, error) {
	root, artifacts, err := convertToDabs(ctx, cfg, configPath, dir)
	if err != nil {
		return nil, err
	}

	if err := checkBundleOutputPaths(dir, cfg.ExperimentName, artifacts, force); err != nil {
		return nil, err
	}

	// The sidecars may contain literal environment variable values.
	artifactDir := filepath.Join(dir, generatedArtifactsDir)
	if err := os.MkdirAll(artifactDir, 0o700); err != nil {
		return nil, err
	}
	bundlePath := filepath.Join(dir, bundleFileName)
	// Quote everything under the variables maps (bundle variables and jobs_api env
	// vars): an unquoted "null" or "TRUE" would no longer load as the string it was.
	saver := yamlsaver.NewSaverWithStyle(map[string]yaml.Style{
		"variables": yaml.DoubleQuotedStyle,
	})
	// Under jobs_api delivery the bundle carries the env var values too, so it is
	// made private before any value is written (the saver keeps an existing mode).
	if cfg.deliversEnvVariablesInline() {
		if err := createPrivateFile(bundlePath, force); err != nil {
			return nil, err
		}
		force = true
	}
	if err := saver.SaveAsYAML(root, bundlePath, force); err != nil {
		return nil, err
	}
	if err := quoteJobKey(bundlePath, bundleResourceKey(cfg.ExperimentName)); err != nil {
		return nil, err
	}
	written := []string{bundleFileName}

	local, err := filer.NewLocalClient(artifactDir)
	if err != nil {
		return nil, err
	}
	// Only --force may overwrite a sidecar that appeared after the preflight.
	modes := []filer.WriteMode{0o600}
	if force {
		modes = append(modes, filer.OverwriteIfExists)
	}
	for _, item := range artifacts {
		if err := local.Write(ctx, item.name, bytes.NewReader(item.data), modes...); err != nil {
			return nil, fmt.Errorf("failed to write %s: %w", item.name, err)
		}
		written = append(written, path.Join(generatedArtifactsDir, item.name))
	}

	// A forced re-conversion may write fewer sidecars than the previous one (for
	// example after dropping env_variables). sync.paths uploads the whole directory,
	// so remove the generated names it no longer writes rather than ship stale ones.
	if force {
		for _, name := range optionalLaunchArtifacts {
			if slices.ContainsFunc(artifacts, func(item uploadItem) bool { return item.name == name }) {
				continue
			}
			if err := os.Remove(filepath.Join(artifactDir, name)); err != nil && !errors.Is(err, os.ErrNotExist) {
				return nil, fmt.Errorf("failed to remove stale %s: %w", name, err)
			}
		}
	}

	return written, nil
}

// printConvertNextSteps tells the user what was written and the exact deploy
// sequence, since the value of the command is a one-command deploy afterwards.
//
// It also spells out cleanup. This matters specifically for AIR users: `air run`
// submits an ephemeral runs/submit workload that the platform reaps on its own,
// whereas `bundle deploy` creates a *persistent* job that lingers until explicitly
// destroyed — DABs has no automatic GC. A user migrating from `air run` will not
// expect a durable resource, so we call out `bundle destroy` explicitly.
func printConvertNextSteps(ctx context.Context, dir string, written []string, jobKey string) {
	cmdio.LogString(ctx, fmt.Sprintf("Wrote a Databricks Asset Bundle to %s:", dir))
	for _, w := range written {
		cmdio.LogString(ctx, "  "+w)
	}

	// Name this binary rather than a bare "databricks": ai_runtime_task is only
	// understood by a CLI carrying it, and an older one on PATH drops the field with
	// just a warning, deploying a job with no AI task at all.
	self := cliInvocation(dir != ".")
	steps := convertNextSteps(runtime.GOOS, dir, self, jobKey)

	cmdio.LogString(ctx, "")
	cmdio.LogString(ctx, "To deploy and run this workload as a bundle:")
	for i, s := range steps {
		cmdio.LogString(ctx, fmt.Sprintf("  %d. %s", i+1, s))
	}
	cmdio.LogString(ctx, "")
	cmdio.LogString(ctx, "bundle deploy uploads the code source and launch scripts automatically.")
	cmdio.LogString(ctx, "To see what it deployed and where: "+self+" bundle summary")
	cmdio.LogString(ctx, "")
	cmdio.LogString(ctx, "Unlike `air run` (which submits an ephemeral run), bundle deploy creates a")
	cmdio.LogString(ctx, "persistent job that is not garbage-collected. When you are done, remove the")
	cmdio.LogString(ctx, "job and its uploaded files with:")
	cmdio.LogString(ctx, "  "+self+" bundle destroy")
}

// retryDefaultsNote explains retry settings the bundle carries but the YAML omits:
// `air run` applies them implicitly, so written down they look invented by the
// conversion. Returns "" when the YAML sets max_retries.
func retryDefaultsNote(cfg *runConfig) string {
	if cfg.MaxRetries != nil {
		return ""
	}
	return fmt.Sprintf("Note: the YAML does not set max_retries, so the job uses the `air run` default\n(max_retries: %d, retry_on_timeout: %t). Edit databricks.yml to change it.", defaultMaxRetries, defaultMaxRetries > 0)
}

// convertNextSteps are the commands that deploy and run the bundle in dir, with the CLI spelled
// self. The bundle is written next to the input YAML by default, so a cd step is only worth
// printing when the user has to leave the current directory; dir is quoted for goos's shell when
// it can be.
func convertNextSteps(goos, dir, self, jobKey string) []string {
	var steps []string
	if dir != "." {
		quoted, ok := shellquote.Arg(goos, dir)
		if !ok {
			quoted = dir
		}
		steps = append(steps, "cd "+quoted)
	}
	return append(steps,
		self+" bundle validate",
		self+" bundle deploy",
		self+" bundle run "+jobKey+" --no-wait",
	)
}

// cliArg0 is argv[0]: the path or name the shell ran this binary by, which PowerShell expands to a
// full path. Tests set it, since the test binary's own path would otherwise show up in every hint.
var cliArg0 = invokedAs()

// invokedAs is argv[0], or "" for an empty argv, which then spells the CLI "databricks".
func invokedAs() string {
	if len(os.Args) == 0 {
		return ""
	}
	return os.Args[0]
}

// cliInvocation is how the user should spell this binary in a follow-up command, quoted for
// pasting into this platform's shell. A path the shell can't run as printed is still named as
// typed: the next steps need this build, not whichever databricks is on PATH. When the steps
// leave the current directory, a relative path is made absolute, since it no longer resolves. It
// is joined to the working directory as written, so a ".." after a symlink resolves as the OS
// resolves it.
func cliInvocation(leavesCwd bool) string {
	arg0 := cliArg0
	if leavesCwd && relativeCLIPath(runtime.GOOS, arg0) {
		if abs, err := mcpconfig.AbsoluteAsWritten(arg0); err == nil {
			arg0 = abs
		}
	}
	return spellCLI(runtime.GOOS, arg0, exec.LookPath)
}

// spellCLI is cliInvocationFor, except that an argv[0] that is the databricks found on PATH is
// spelled "databricks": a shell such as PowerShell passes a PATH command's full path as argv[0].
func spellCLI(goos, arg0 string, lookPath func(string) (string, error)) string {
	if found, err := lookPath("databricks"); err == nil && sameFile(found, arg0) {
		return "databricks"
	}
	spelled, _ := cliInvocationFor(goos, arg0)
	return spelled
}

// sameFile reports whether paths a and b name the same file, through any symlinks.
func sameFile(a, b string) bool {
	fa, err := os.Stat(a)
	if err != nil {
		return false
	}
	fb, err := os.Stat(b)
	return err == nil && os.SameFile(fa, fb)
}

// cliPathSeparators are the characters that make argv[0] a path on goos rather than a name the
// shell looked up on PATH.
func cliPathSeparators(goos string) string {
	if goos == "windows" {
		return `/\:`
	}
	return "/"
}

// cliInvocationFor spells arg0 for a follow-up command on goos, and reports whether the shell runs
// it as printed. A path-qualified argv[0] (./dbcli, ../dbcli, .\dbcli.exe) is kept as typed; a
// bare name resolved via PATH is reported as "databricks". A path no quoting keeps literal, or on
// Windows one that needs quotes, is returned as typed and not runnable: PowerShell runs a quoted
// program name only after `&`, which cmd.exe reads as a separator.
func cliInvocationFor(goos, arg0 string) (string, bool) {
	if !strings.ContainsAny(arg0, cliPathSeparators(goos)) {
		return "databricks", true
	}
	quoted, ok := shellquote.Arg(goos, arg0)
	if !ok || (goos == "windows" && quoted != arg0) {
		return arg0, false
	}
	return quoted, true
}
