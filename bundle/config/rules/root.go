package rules

import (
	"context"
	"fmt"
	"maps"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/engine"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/bundle/libraries"
	"github.com/databricks/cli/bundle/permissions"
	"github.com/databricks/cli/libs/cache"
	"github.com/databricks/cli/libs/dbr"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/filer"
	"github.com/databricks/cli/libs/git"
	"github.com/databricks/cli/libs/iamutil"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/cli/libs/structs/structvar"
	"github.com/databricks/cli/libs/tags"
	"github.com/databricks/cli/libs/vfs"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/service/iam"
	"github.com/databricks/databricks-sdk-go/service/jobs"
)

// The rules of the top-level sections of the configuration. The generator puts each rule in a
// stage of initialize (README.md); an error of a check ends the run after the check.

// Auto-deploy reads the Git details of the bundle and nothing else of initialize: the sync root
// stands in for the repository root outside a Git repository.
//spec:entry Git bundle.git, InGitRepo, WorktreeRoot, checkGit

// The check of DATABRICKS_BUNDLE_ENGINE, which fails a command before initialize: the commands
// with JSON output report that error in it.
//spec:entry EngineEnv checkEngineFromEnv

// The check of bundle.engine alone, for the commands that skip initialize.
//spec:entry Engine checkEngine, checkTerraformEngineRemoved, checkEngineFromEnv

// The merges of the lists by key alone, for the code that reloads a configuration without
// initializing it.
//spec:entry Merges resources.jobs.*.job_clusters, resources.jobs.*.parameters, resources.jobs.*.tasks, resources.pipelines.*.clusters, resources.catalogs.*.grants, resources.schemas.*.grants, resources.external_locations.*.grants, resources.secrets.*.grants, resources.volumes.*.grants, resources.registered_models.*.grants, resources.vector_search_indexes.*.grants, resources.catalogs.*.grants[*].privileges, resources.schemas.*.grants[*].privileges, resources.external_locations.*.grants[*].privileges, resources.secrets.*.grants[*].privileges, resources.volumes.*.grants[*].privileges, resources.registered_models.*.grants[*].privileges, resources.vector_search_indexes.*.grants[*].privileges

// The sync settings alone, for the tests that load a bundle without initializing it.
//spec:entry Sync sync.paths, sync.include, sync.exclude, SyncRoot, SyncRootPath

// The checks of what the user wrote read it as written (@raw), before variables are resolved and
// defaults are set.

// A resource declared without a body is nil. It is reported as written, before the resources are
// read.
//
//spec:locations exact
func checkResourceDefined(
	defined bool, // presence(resources.*.*@raw)
	key string,
	path *structpath.PathNode,
) diag.Diagnostics {
	if defined {
		return nil
	}
	return failure(fmt.Sprintf("%s %s is not defined", strings.TrimSuffix(path.KeyAt(1), "s"), key), "")
}

// The SDK reads the fields that configure authentication before the variables are resolved, and
// does not read them again.
//spec:unresolved workspace.{host, profile, auth_type, metadata_service_url, client_id, google_service_account, azure_use_msi, azure_client_id, azure_tenant_id, azure_environment, azure_login_app_id, account_id, workspace_id}

// The bundle name is part of the default path of the state of a deployment.
//spec:noref bundle.name Do not use ${...} in the bundle name: it is part of the path of the bundle's state, and a name that changes at run time can deploy the bundle twice or leave resources behind on destroy.

//spec:deprecated bundle.terraform The Terraform deployment engine was removed in Databricks CLI v1.20.0: the setting has no effect. Remove it.

func checkEngine(
	configured engine.EngineType, // bundle.engine@raw
) diag.Diagnostics {
	if _, ok := engine.Parse(string(configured)); ok || configured == engine.EngineNotSet {
		return nil
	}
	return failure(fmt.Sprintf("invalid value %q for engine (expected %q)", configured, engine.EngineDirect), "")
}

// The Terraform engine was removed. The commands that only read a deployment (summary) or run
// what it deployed (run) still load a bundle that pins it.
//
//spec:disable summary, run
func checkTerraformEngineRemoved(
	configured engine.EngineType, // bundle.engine@raw
) diag.Diagnostics {
	if parsed, _ := engine.Parse(string(configured)); parsed != engine.EngineTerraform {
		return nil
	}
	return failure(engine.TerraformRemovedSummary, engine.TerraformRemovedConfigDetail)
}

// DATABRICKS_BUNDLE_ENGINE picks the engine when the configuration does not.
//
//spec:disable summary, run
func checkEngineFromEnv(
	engineEnv string, // env.DATABRICKS_BUNDLE_ENGINE
	configured engine.EngineType, // bundle.engine@raw
) diag.Diagnostics {
	if configured != engine.EngineNotSet {
		return nil
	}
	parsed, ok := engine.Parse(engineEnv)
	switch {
	case !ok:
		return diag.Errorf("unexpected setting for %s=%#v (expected 'direct')", engine.EnvVar, engineEnv)
	case parsed == engine.EngineTerraform:
		return failure(engine.TerraformRemovedSummary, engine.TerraformRemovedEnvDetail)
	}
	return nil
}

// warning and failure are the diagnostic of a check: the generator gives it the check's path and
// the locations of that path.
func warning(summary, detail string) diag.Diagnostics {
	return diag.Diagnostics{{Severity: diag.Warning, Summary: summary, Detail: detail}}
}

func failure(summary, detail string) diag.Diagnostics {
	return diag.Diagnostics{{Severity: diag.Error, Summary: summary, Detail: detail}}
}

// allowedEnvRefPrefixes are the variable prefixes that may appear in a
// script's "env:" section. These match the prefixes resolved before scripts
// execute (defaultPrefixes in resolve_variable_references.go); "var" is the
// shorthand for "variables".
var allowedEnvRefPrefixes = []string{"bundle", "workspace", "var", "variables"}

// A script needs content, without ${...} in it: the content goes to the shell as it is, where
// ${...} would be ambiguous with a bundle reference. The env section passes bundle values in, and
// takes only the references that are resolved before scripts run.
//
//spec:locations exact
func checkScript(
	raw config.Script, // scripts.*@raw
	key string,
	path *structpath.PathNode,
) diag.Diagnostics {
	contentPath := structpath.NewPath(path, "content")
	if raw.Content == "" {
		return diag.Diagnostics{{Severity: diag.Error, Summary: fmt.Sprintf("Script %s has no content", key), Paths: []*structpath.PathNode{contentPath}}}
	}
	var diags diag.Diagnostics
	if ref, ok := structvar.NewRef(raw.Content); ok {
		diags = append(diags, diag.Diagnostic{
			Severity: diag.Error,
			Summary:  fmt.Sprintf("Found %s in content. Interpolation syntax ${...} is not supported in script content", ref.Matches[0][0]),
			Detail: `The ${...} syntax is not allowed in script content. To use a bundle value,
declare an environment variable in the script's "env:" section and reference it
from "content" with $NAME:

  scripts:
    ` + key + `:
      env:
        MY_VAR: ${var.foo}
      content: echo "$MY_VAR"`,
			Paths: []*structpath.PathNode{contentPath},
		})
	}
	for _, name := range slices.Sorted(maps.Keys(raw.Env)) {
		ref, ok := structvar.NewRef(raw.Env[name])
		if !ok {
			continue
		}
		for _, refPath := range ref.References() {
			if prefix, _, _ := strings.Cut(refPath, "."); !slices.Contains(allowedEnvRefPrefixes, prefix) {
				diags = append(diags, diag.Diagnostic{
					Severity: diag.Error,
					Summary:  fmt.Sprintf("${%s} cannot be used in %s; only ${bundle.*}, ${workspace.*}, and ${var.*} are resolved before scripts execute", refPath, name),
					Paths:    []*structpath.PathNode{structpath.NewPath(path, "env", name)},
				})
			}
		}
	}
	return diags
}

// relativeToBundleRoot makes the values of the sync key (paths, include or exclude) relative to the
// bundle root: each is joined with the directory of the file it was defined in. toSlash gives
// Unix-style slashes, which the file matching of include and exclude needs.
//
// For example: the bundle root is /foo, the value is defined in /foo/bar/baz.yml, and the value is
// "somefile.*". The result is "bar/somefile.*".
func relativeToBundleRoot(root config.Root, bundleRoot, key string, values []string, toSlash bool) ([]string, error) {
	if values == nil {
		return nil, nil
	}
	out := make([]string, len(values))
	for i, v := range values {
		loc := root.GetLocationOfExact(structpath.NewPath(nil, "sync", key, i))
		rel, err := filepath.Rel(bundleRoot, filepath.Dir(loc.File))
		if err != nil {
			return nil, err
		}
		p := filepath.Join(rel, v)
		if toSlash {
			p = filepath.ToSlash(p)
		}
		out[i] = p
	}
	return out, nil
}

// The sync paths, relative to the bundle root. The paths the user sets are made relative to the bundle
// root (the file they are defined in); unset ones are the default, ["."], which already is.
func bundleRelativePaths(
	defaulted []string, // sync.paths@defaulted
	raw []string, // sync.paths@raw
	root config.Root, // b.Config
	bundleRoot string, // b.BundleRootPath
) ([]string, diag.Diagnostics) {
	if raw == nil {
		return defaulted, nil
	}
	out, err := relativeToBundleRoot(root, bundleRoot, "paths", raw, false)
	return out, diag.FromErr(err)
}

func bundleRelativeInclude(
	raw []string, // sync.include@raw
	root config.Root, // b.Config
	bundleRoot string, // b.BundleRootPath
) ([]string, diag.Diagnostics) {
	out, err := relativeToBundleRoot(root, bundleRoot, "include", raw, true)
	return out, diag.FromErr(err)
}

func bundleRelativeExclude(
	raw []string, // sync.exclude@raw
	root config.Root, // b.Config
	bundleRoot string, // b.BundleRootPath
) ([]string, diag.Diagnostics) {
	out, err := relativeToBundleRoot(root, bundleRoot, "exclude", raw, true)
	return out, diag.FromErr(err)
}

// The default sync path is the bundle root, which the sync paths are relative to. A reference
// written in place of the sequence is resolved later, so the default is not set then.
func defaultSyncPaths(
	reference string,
) (
	syncPaths []string, // sync.paths
) {
	if reference != "" {
		return nil
	}
	return []string{"."}
}

// computeSyncRoot finds the innermost path that contains the specified path. It traverses up the
// root path until it finds the innermost path. If the path does not exist, it returns an empty
// string.
//
// See root_test.go for examples.
func computeSyncRoot(path, root string) string {
	for !filepath.IsLocal(path) {
		// Break if we have reached the root of the filesystem.
		dir := filepath.Dir(root)
		if dir == root {
			return ""
		}

		// Update the sync path as we navigate up the directory tree.
		path = filepath.Join(filepath.Base(root), path)

		// Move up the directory tree.
		root = dir
	}

	return filepath.Clean(root)
}

// syncRoot is the root path of the files to synchronize, and the bundle root relative to it.
type syncRoot struct {
	path string
	rel  string
}

// syncRootOf infers the root path of all files to synchronize: the sync root may be the bundle root
// or an ancestor of it, but never a descendant. Every sync path must be below it. The sync paths are
// relative to the bundle root, so every path that escapes the filesystem is reported.
func syncRootOf(
	bundleRelativePaths []string,
	root config.Root, // b.Config
	bundleRoot string, // b.BundleRootPath
) (syncRoot, diag.Diagnostics) {
	// Use the bundle root path as the starting point for inferring the sync root path.
	bundleRootPath := filepath.Clean(bundleRoot)

	// Infer the sync root path by looking at each one of the sync paths.
	// Every sync path must be a descendant of the final sync root path.
	syncRootPath := bundleRootPath
	for _, path := range bundleRelativePaths {
		computedPath := computeSyncRoot(path, bundleRootPath)
		if computedPath == "" {
			continue
		}

		// Update sync root path if the computed root path is an ancestor of the current sync root path.
		if len(computedPath) < len(syncRootPath) {
			syncRootPath = computedPath
		}
	}

	// The new sync root path can only be an ancestor of the previous root path.
	// Compute the relative path from the sync root to the bundle root.
	rel, err := filepath.Rel(syncRootPath, bundleRootPath)
	if err != nil {
		return syncRoot{}, diag.FromErr(err)
	}

	// If during computation of the sync root path we hit the root of the filesystem,
	// then one or more of the sync paths are outside the filesystem.
	// Check if this happened by verifying that none of the paths escape the root
	// when joined with the sync root path.
	var diags diag.Diagnostics
	for i, path := range bundleRelativePaths {
		if filepath.IsLocal(filepath.Join(rel, path)) {
			continue
		}

		syncPath := structpath.NewPath(nil, "sync", "paths", i)
		diags = append(diags, diag.Diagnostic{
			Severity:  diag.Error,
			Summary:   fmt.Sprintf("invalid sync path %q", path),
			Locations: root.GetLocationsOf(syncPath),
			Paths:     []*structpath.PathNode{syncPath},
		})
	}
	return syncRoot{path: syncRootPath, rel: rel}, diags
}

// The sync paths are relative to the sync root.
func rewriteSyncPaths(
	bundleRelativePaths []string,
	syncRootOf syncRoot,
) (
	syncPaths []string, // sync.paths
) {
	out := make([]string, len(bundleRelativePaths))
	for i, p := range bundleRelativePaths {
		out[i] = filepath.Join(syncRootOf.rel, p)
	}
	return out
}

// The include and exclude patterns are relative to the sync root, with Unix-style slashes: the file
// matching of include and exclude needs them.
func rewriteSyncInclude(
	bundleRelativeInclude []string,
	syncRootOf syncRoot,
) (
	syncInclude []string, // sync.include
) {
	return patternsRelativeToSyncRoot(bundleRelativeInclude, syncRootOf)
}

func rewriteSyncExclude(
	bundleRelativeExclude []string,
	syncRootOf syncRoot,
) (
	syncExclude []string, // sync.exclude
) {
	return patternsRelativeToSyncRoot(bundleRelativeExclude, syncRootOf)
}

func patternsRelativeToSyncRoot(patterns []string, syncRootOf syncRoot) []string {
	out := make([]string, len(patterns))
	for i, p := range patterns {
		out[i] = filepath.ToSlash(filepath.Join(syncRootOf.rel, p))
	}
	return out
}

//spec:output SyncRoot
func syncRootFS(workspaceSyncRoot vfs.Path) vfs.Path {
	return workspaceSyncRoot
}

// On a Databricks Runtime (before serverless 2.5) a sync root in /Workspace is read through the
// workspace files API: the file system there does not show notebooks as files. It runs on the
// goroutine of the rules, as it creates the workspace client.
//
//spec:effect sync
func workspaceSyncRoot(ctx context.Context, b *bundle.Bundle, syncRootOf syncRoot) (vfs.Path, error) {
	root := syncRootOf.path
	if !strings.HasPrefix(root, "/Workspace/") || !dbr.RunsOnRuntime(ctx) {
		return vfs.MustNew(root), nil
	}
	if v := dbr.RuntimeVersion(ctx); v.Type == dbr.ClusterTypeServerless && (v.Major > 2 || v.Major == 2 && v.Minor >= 5) {
		return vfs.MustNew(root), nil
	}
	return vfs.NewFilerPath(ctx, root, func(path string) (filer.Filer, error) {
		return filer.NewReadOnlyWorkspaceFilesExtensionsClient(ctx, b.WorkspaceClient(ctx), path)
	})
}

//spec:output SyncRootPath
func syncRootPathOf(syncRootOf syncRoot) string {
	return syncRootOf.path
}

func defaultCurrentUser(
	currentUser *config.User,
) (
	user *config.User, // workspace.current_user
) {
	return currentUser
}

// Tagging is configured where the current user is read: that is where the workspace client is
// known to work.
//
//spec:output Tagging
func tagging(
	user *config.User, // workspace.current_user@raw
	workspaceClient func() (*databricks.WorkspaceClient, error),
) (tags.Cloud, bool) {
	if user != nil {
		return nil, false
	}
	w, err := workspaceClient()
	if err != nil {
		return nil, false
	}
	return tags.ForCloud(w.Config), true
}

func checkGit(gitDetails gitRepository) diag.Diagnostics {
	if gitDetails.err != nil {
		return diag.WarningFromErr(gitDetails.err)
	}
	return nil
}

// On an error the repository root is unknown, not absent, so InGitRepo stays unset.
//
//spec:output InGitRepo
func inGitRepo(gitDetails gitRepository) (*bool, bool) {
	if gitDetails.err != nil {
		return nil, false
	}
	return new(gitDetails.info.WorktreeRoot != ""), true
}

//spec:output WorktreeRoot
func worktree(worktreeRoot vfs.Path) vfs.Path {
	return worktreeRoot
}

// The branch, the commit and the origin URL come from the repository unless a file wrote them;
// the actual branch and the bundle's folder in the repository are always the repository's.
func setGit(
	gitConfig config.Git, // bundle.git
	gitDetails gitRepository,
	worktreeRoot vfs.Path,
	bundleRoot vfs.Path, // b.BundleRoot
) (
	bundleGit config.Git, // bundle.git
	diags diag.Diagnostics,
) {
	info := gitDetails.info
	gitConfig.ActualBranch = info.CurrentBranch
	if gitConfig.Branch == "" {
		gitConfig.Branch = info.CurrentBranch
	}
	if gitConfig.Commit == "" {
		gitConfig.Commit = info.LatestCommit
	}
	if gitConfig.OriginURL == "" {
		gitConfig.OriginURL = info.OriginURL
	}
	rel, err := filepath.Rel(worktreeRoot.Native(), bundleRoot.Native())
	if err != nil {
		return gitConfig, diag.FromErr(err)
	}
	gitConfig.BundleRootPath = filepath.ToSlash(rel)
	return gitConfig, nil
}

// The deprecated settings of the sync mode warn where they are set: ignored when a newer one is set
// (workspace.sync_mode, then experimental.immutable_folder), and otherwise with the sync mode to
// set instead.
func checkImmutableFolderDeprecated(
	immutable bool, // experimental.immutable_folder
	syncMode config.SyncMode, // workspace.sync_mode@raw
	sourceLinked *bool, // presets.source_linked_deployment
) diag.Diagnostics {
	if !immutable {
		return nil
	}
	return deprecatedSyncModeWarning("immutable_folder", syncModeOverride(syncMode, nil), config.EffectiveSyncMode(syncMode, &immutable, sourceLinked))
}

func checkSourceLinkedDeploymentDeprecated(
	sourceLinked *bool, // presets.source_linked_deployment
	syncMode config.SyncMode, // workspace.sync_mode@raw
	immutable *bool, // experimental.immutable_folder
) diag.Diagnostics {
	return deprecatedSyncModeWarning("source_linked_deployment", syncModeOverride(syncMode, immutable), config.EffectiveSyncMode(syncMode, immutable, sourceLinked))
}

// syncModeOverride is the setting that wins over a deprecated one, if any is set.
func syncModeOverride(syncMode config.SyncMode, immutableFolder *bool) string {
	switch {
	case syncMode != "":
		return "workspace.sync_mode"
	case config.IsExplicitlyEnabled(immutableFolder):
		return "experimental.immutable_folder"
	}
	return ""
}

func deprecatedSyncModeWarning(name, override string, effective config.SyncMode) diag.Diagnostics {
	if override != "" {
		return warning(fmt.Sprintf("%s is deprecated and ignored because %s is set, please remove it", name, override), "")
	}
	return warning(fmt.Sprintf("%s is deprecated, please set workspace.sync_mode to %q instead", name, effective), "")
}

func checkSyncMode(
	raw config.SyncMode, // workspace.sync_mode@raw
) diag.Diagnostics {
	if raw == "" || slices.Contains(raw.Values(), raw) {
		return nil
	}
	return failure(fmt.Sprintf("invalid value %q for sync_mode (expected one of %v)", raw, raw.Values()), "")
}

// syncModeDecision is the sync mode a deployment gets, and the telemetry of a source-linked one
// (nil when it is not).
type syncModeDecision struct {
	mode                       config.SyncMode
	sourceLinkedNonDevelopment *bool
}

// The sync mode: workspace.sync_mode, or the one the deprecated settings select. In-place is
// available only in the Databricks Workspace (overwrite elsewhere), and a development deployment
// there gets it by default. The warnings about it name the setting that asked for in-place.
func syncModeChoice(
	ctx context.Context,
	syncMode config.SyncMode, // workspace.sync_mode@raw
	immutable *bool, // experimental.immutable_folder
	sourceLinked *bool, // presets.source_linked_deployment
	bundleMode config.Mode, // bundle.mode
	syncRootPath string, // b.SyncRootPath
) (syncModeDecision, diag.Diagnostics) {
	d := syncModeDecision{mode: syncMode}
	mode := config.EffectiveSyncMode(syncMode, immutable, sourceLinked)
	if mode != "" && mode != config.SyncModeInPlace {
		return d, nil
	}
	var diags diag.Diagnostics
	isDatabricksWorkspace := dbr.RunsOnRuntime(ctx) && strings.HasPrefix(syncRootPath, "/Workspace/")
	if mode == config.SyncModeInPlace {
		path := structpath.MustParsePath("workspace.sync_mode")
		if syncMode == "" {
			path = structpath.MustParsePath("presets.source_linked_deployment")
		}
		if !isDatabricksWorkspace {
			d.mode = config.SyncModeOverwrite
			return d, diag.Diagnostics{{Severity: diag.Warning, Summary: "source-linked deployment is available only in the Databricks Workspace", Paths: []*structpath.PathNode{path}}}
		}
		d.sourceLinkedNonDevelopment = new(bundleMode != config.Development)
		if bundleMode != config.Development {
			diags = diags.Append(diag.Diagnostic{
				Severity: diag.Warning,
				Summary:  "source-linked deployment in non-development mode is deprecated and will not be supported in a future release",
				Paths:    []*structpath.PathNode{path},
			})
		}
	}
	if isDatabricksWorkspace && bundleMode == config.Development {
		d.mode = config.SyncModeInPlace
	}
	return d, diags
}

func checkFilePathIgnored(
	_ string, // workspace.file_path@raw
	syncModeChoice syncModeDecision,
	immutable *bool, // experimental.immutable_folder
	sourceLinked *bool, // presets.source_linked_deployment
) diag.Diagnostics {
	if config.EffectiveSyncMode(syncModeChoice.mode, immutable, sourceLinked) != config.SyncModeInPlace {
		return nil
	}
	return warning("file_path setting will be ignored in source-linked deployment mode",
		"In source-linked deployment files are not copied to the destination and resources use source files instead")
}

// __TEST_DATABRICKS_IMMUTABLE_FOLDER lets the full test suite run on the immutable folder code
// path without modifying any databricks.yml files.
func setSyncMode(
	syncModeChoice syncModeDecision,
	testImmutableFolder string, // env.__TEST_DATABRICKS_IMMUTABLE_FOLDER
) (
	syncMode config.SyncMode, // workspace.sync_mode
) {
	if testImmutableFolder != "" {
		return config.SyncModeImmutable
	}
	return syncModeChoice.mode
}

//spec:output Telemetry.SourceLinkedSetForNonDevelopment
func sourceLinkedTelemetry(syncModeChoice syncModeDecision) (*bool, bool) {
	return syncModeChoice.sourceLinkedNonDevelopment, syncModeChoice.sourceLinkedNonDevelopment != nil
}

func defaultRootPath(
	bundleName string, // bundle.name
	bundleTarget string, // bundle.target
) (
	rootPath string, // workspace.root_path
	diags diag.Diagnostics,
) {
	if bundleName == "" {
		return "", diag.Errorf("unable to define default workspace root: bundle name not defined")
	}
	if bundleTarget == "" {
		return "", diag.Errorf("unable to define default workspace root: bundle target not selected")
	}
	return fmt.Sprintf("~/.bundle/%s/%s", bundleName, bundleTarget), nil
}

func rewriteRootPath(
	expandedRootPath string,
) (
	rootPath string, // workspace.root_path
) {
	return withWorkspacePrefix(expandedRootPath)
}

// Recorded before variable resolution: a path that only happens to end in the resolved name and
// target does not count.
//
//spec:output RootPathIsNameTargetScoped
func rootPathIsNameTargetScoped(
	root string, // workspace.root_path@raw
) bool {
	return root == "" || strings.HasSuffix(strings.TrimSuffix(root, "/"), "${bundle.name}/${bundle.target}")
}

// The workspace paths are folders below the root. Those that the immutable folder mode moves are
// in the snapshot of the deployment.
func defaultWorkspacePath(
	key string,
	expandedRootPath string,
	immutableFolder bool,
) (
	workspacePath string, // workspace.{file_path, artifact_path, resource_path, state_path}
) {
	dir := map[string]string{"file_path": "files", "artifact_path": "artifacts", "resource_path": "resources", "state_path": "state"}[key]
	if immutableFolder && (key == "file_path" || key == "artifact_path") {
		return resources.SnapshotFullPathRef + "/" + dir
	}
	return path.Join(expandedRootPath, dir)
}

func rewriteWorkspacePath(
	configured string, // workspace.{file_path, artifact_path, resource_path, state_path}
) (
	workspacePath string, // workspace.{file_path, artifact_path, resource_path, state_path}
) {
	return withWorkspacePrefix(configured)
}

// /Volumes holds files, not a workspace: only workspace.artifact_path may be there. A root path
// there is reported alone, as the paths below it are there with it.
func checkRootPathOnVolume(
	rootPath string, // workspace.root_path
) diag.Diagnostics {
	return volumePathError("root_path", rootPath)
}

func checkWorkspacePathOnVolume(
	workspacePath string, // workspace.{file_path, state_path, resource_path}
	key string,
	rootPath string, // workspace.root_path
) diag.Diagnostics {
	if strings.HasPrefix(rootPath, "/Volumes/") {
		return nil
	}
	return volumePathError(key, workspacePath)
}

func volumePathError(key, p string) diag.Diagnostics {
	if !strings.HasPrefix(p, "/Volumes/") {
		return nil
	}
	return failure(fmt.Sprintf("workspace.%s %s starts with /Volumes. /Volumes can only be used with workspace.artifact_path.", key, p),
		"For more information, see https://docs.databricks.com/aws/en/dev-tools/bundles/settings#workspace")
}

func withWorkspacePrefix(p string) string {
	if !strings.HasPrefix(p, "/") || strings.HasPrefix(p, "/Workspace/") || strings.HasPrefix(p, "/Volumes/") {
		return p
	}
	return "/Workspace" + p
}

func immutableFolder(
	syncMode config.SyncMode, // workspace.sync_mode
	immutable *bool, // experimental.immutable_folder
	sourceLinked *bool, // presets.source_linked_deployment
) bool {
	return config.EffectiveSyncMode(syncMode, immutable, sourceLinked) == config.SyncModeImmutable
}

// The default paths below the root are taken from the root with "~/" expanded but before its
// /Workspace prefix; each of them gets the prefix on its own. So a root of /Workspace becomes
// /Workspace/Workspace while its files stay at /Workspace/files.
func expandedRootPath(
	root string, // workspace.root_path@defaulted
	userName string, // workspace.current_user.userName
) (string, diag.Diagnostics) {
	if userName == "" {
		return "", diag.Errorf("unable to expand workspace root: current user not set")
	}
	if strings.HasPrefix(root, "~/") {
		return path.Join("/Workspace/Users/"+userName, root[2:]), nil
	}
	return root, nil
}

// The other effects take the client from here: b.WorkspaceClientE creates it on the first call
// and is not safe to call from two effects at once. It runs on the goroutine of the rules: it
// reads the whole workspace section, which the rules write.
//
//spec:effect sync
func workspaceClient(ctx context.Context, b *bundle.Bundle) (*databricks.WorkspaceClient, error) {
	return b.WorkspaceClientE(ctx)
}

// The current user is read from the workspace once per user fingerprint: the cache of the user is
// on disk, and counts its hits in the bundle's metrics.
func currentUser(ctx context.Context, b *bundle.Bundle, workspaceClient *databricks.WorkspaceClient) (*config.User, error) {
	users := cache.NewCache(ctx, "user", 30*time.Minute, &b.Metrics)
	me, err := cache.GetOrCompute(ctx, users, b.GetUserFingerprint(ctx), func(ctx context.Context) (*iam.User, error) {
		// Deploy measures the identity/me shadow call against this read, but
		// starts it itself once its context carries the state lineage; a read
		// served from the cache is nothing to measure.
		b.CurrentUserReadFromSCIM = true
		return iamutil.GetCurrentUser(ctx, workspaceClient)
	})
	if err != nil {
		return nil, err
	}
	return &config.User{
		ShortName:          iamutil.GetShortUserName(me),
		DomainFriendlyName: iamutil.GetShortUserDomainFriendlyName(me),
		User:               me,
	}, nil
}

// gitRepository is what the bundle's Git repository says. A repository that cannot be read is a
// warning (err), not a failure: the bundle is then not known to be in one.
type gitRepository struct {
	info git.RepositoryInfo
	err  error
}

func gitDetails(ctx context.Context, b *bundle.Bundle, workspaceClient *databricks.WorkspaceClient) (gitRepository, error) {
	info, err := git.FetchRepositoryInfo(ctx, b.BundleRoot.Native(), workspaceClient)
	return gitRepository{info: info, err: err}, nil
}

// Outside a Git repository the worktree is the sync root, on the local file system.
func worktreeRoot(
	gitDetails gitRepository,
	syncRootOf syncRoot,
) (vfs.Path, error) {
	if gitDetails.info.WorktreeRoot == "" {
		return vfs.MustNew(syncRootOf.path), nil
	}
	return vfs.MustNew(gitDetails.info.WorktreeRoot), nil
}

// selectUsed records in telemetry that --select was used. It runs during initialize so that the
// metric is set even for a deploy that loads a prebuilt plan and so skips the plan run.
//
//spec:output Telemetry.SelectUsed
func selectUsed(
	selectors []string, // b.Select
) (bool, bool) {
	return true, len(selectors) > 0
}

// The artifacts_dynamic_version preset gives every whl artifact a dynamic version. The other
// artifacts keep their setting, and so does every artifact when the preset is off.
func setArtifactDynamicVersion(
	dynamic bool, // artifacts.*.dynamic_version
	hasDynamic bool,
	artifactType config.ArtifactType, // artifacts.*.type
	preset bool, // presets.artifacts_dynamic_version
) (
	dynamicVersion bool, // artifacts.*.dynamic_version
	present bool,
) {
	if !preset || artifactType != "whl" {
		return dynamic, hasDynamic
	}
	return true, true
}

// A bundle root in /Workspace/Shared is readable and writable by all workspace users, unless the
// top-level permissions give CAN_MANAGE to the users group.
func checkSharedRootPermissions(
	workspaceRootPath string, // workspace.root_path
	bundlePermissions []resources.Permission, // permissions
) diag.Diagnostics {
	if !libraries.IsWorkspaceSharedPath(workspaceRootPath) {
		return nil
	}
	for _, p := range bundlePermissions {
		if p.GroupName == "users" && p.Level == permissions.CAN_MANAGE {
			return nil
		}
	}
	return warning(fmt.Sprintf("the bundle root path %s is writable by all workspace users", workspaceRootPath),
		"The bundle is configured to use /Workspace/Shared, which will give read/write access to all users. If this is intentional, add CAN_MANAGE for 'group_name: users' permission to your bundle configuration. If the deployment should be restricted, move it to a restricted folder such as /Workspace/Users/<username or principal name>. For more information, see https://docs.databricks.com/dev-tools/bundles/faqs#move-off-shared")
}

// The top-level permissions should give the deploying identity CAN_MANAGE, and let the run_as
// identity read what is deployed.
//
//spec:locations effective
func checkPermissions(
	_ bool, // presence(permissions)
	bundlePermissions []resources.Permission, // permissions
	runAs *jobs.JobRunAs, // run_as
	user *config.User, // workspace.current_user
	syncMode config.SyncMode, // workspace.sync_mode
	immutable *bool, // experimental.immutable_folder
	sourceLinked *bool, // presets.source_linked_deployment
	filePath string, // workspace.file_path
) diag.Diagnostics {
	inPlace := config.EffectiveSyncMode(syncMode, immutable, sourceLinked) == config.SyncModeInPlace
	return permissions.Diagnostics(bundlePermissions, runAs, user, inPlace, filePath)
}
