package rules

import (
	"context"
	"fmt"
	"maps"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/engine"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/bundle/libraries"
	"github.com/databricks/cli/bundle/permissions"
	"github.com/databricks/cli/libs/auth"
	"github.com/databricks/cli/libs/cache"
	"github.com/databricks/cli/libs/dbr"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/git"
	"github.com/databricks/cli/libs/iamutil"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/cli/libs/structs/structvar"
	"github.com/databricks/cli/libs/tags"
	"github.com/databricks/cli/libs/vfs"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/service/iam"
)

// The rules of the top-level sections of the configuration. A //spec:group line puts the rules
// below it in a group: one generated function, which initialize calls where the steps it replaces
// ran.

// The order initialize runs the groups in: a rule that reads a field another group writes sees
// its final value when that group runs before, and the value before it writes when it runs after.
//spec:sequence EntryChecks, Sync, Workspace, TargetMode, Fixups, Presets, ResourceKeys, PipelineDevelopment, Select, ManagedFields, Artifacts, Permissions

//spec:group EntryChecks

// The checks of the entry of initialize run on the configuration as the user wrote it, before
// variables are resolved and defaults are set. An error ends the run after the check that reports it.

// Fails if the user's configuration sets an internal resource type.
//
//spec:check resources
func rejectInternalResources(value config.Resources) diag.Diagnostics {
	if !value.HasInternalResources() {
		return nil
	}
	return diag.Diagnostics{{
		Severity: diag.Error,
		Summary:  "Internal resources cannot be set in bundle configuration",
	}}
}

// A resource declared without a body is nil, which a check on its type never sees (checks skip nil
// entries), so this one looks at every resource. Its diagnostics keep the paths and locations it sets.
//
//spec:check
//spec:arg resourceSet resources
//spec:arg root b.Config
func allResourcesHaveValues(resourceSet config.Resources, root config.Root) diag.Diagnostics {
	var diags diag.Diagnostics
	resourceSet.IterateAllResources(func(typ, rName string, res config.ConfigResource) bool {
		if res != nil {
			return true
		}
		// Type of the resource, stripped of the trailing 's' to make it singular.
		rType := strings.TrimSuffix(typ, "s")
		p := structpath.NewPath(nil, "resources", typ, rName)
		diags = append(diags, diag.Diagnostic{
			Severity:  diag.Error,
			Summary:   fmt.Sprintf("%s %s is not defined", rType, rName),
			Locations: root.GetLocationsOfExact(p),
			Paths:     []*structpath.PathNode{p},
		})
		return true
	})
	return diags
}

// The SDK reads these fields to authenticate before the bundle's variables are resolved. A field
// that is not a string (azure_use_msi) keeps a reference written there apart; @raw reads it.
//
//spec:check workspace.{host, profile, auth_type, metadata_service_url, client_id, google_service_account, azure_use_msi, azure_client_id, azure_tenant_id, azure_environment, azure_login_app_id, account_id, workspace_id}
//spec:arg raw value@raw
func noInterpolationInAuthField(raw string, path *structpath.PathNode) diag.Diagnostics {
	if !structvar.ContainsVariableReference(raw) {
		return nil
	}
	name, _ := path.StringKey()
	envVar, ok := auth.GetEnvFor(name)
	if !ok {
		return nil
	}
	return diag.Diagnostics{{
		Severity: diag.Warning,
		Summary:  "Variable interpolation is not supported for fields that configure authentication",
		Detail: fmt.Sprintf(`Interpolation is not supported for the field %s. Please set
the %s environment variable if you wish to configure this field at runtime.`, path.String(), envVar),
	}}
}

//spec:check bundle.name
func noInterpolationInBundleName(value string) diag.Diagnostics {
	if !structvar.ContainsVariableReference(value) {
		return nil
	}
	return diag.Diagnostics{{
		Severity: diag.Warning,
		Summary: `Please do not use variable interpolation in the name of your bundle. The name of your bundle
is a part of the path at which your bundle state is stored at by default. Parameterizing it at
runtime can have unexpected consequences like duplicate deployments or resources not being
cleaned up during bundle destroy.`,
	}}
}

// bundle.terraform is deprecated: the Terraform engine was removed, so the setting has no effect.
//
//spec:check bundle.terraform
//spec:arg root b.Config
func terraformDeprecated(value *config.Terraform, root config.Root) diag.Diagnostics {
	// A reference to a variable also allocates the section.
	if value == nil {
		return nil
	}
	p := structpath.NewPath(nil, "bundle", "terraform")
	return diag.Diagnostics{{
		Severity:  diag.Warning,
		Summary:   "bundle.terraform is deprecated and has no effect: " + engine.TerraformRemovedSummary,
		Locations: root.GetLocationsOfExact(p),
		Paths:     []*structpath.PathNode{p},
	}}
}

// The check sets its locations itself and keeps no path: its diagnostic points at bundle.engine.
//
//spec:check bundle.engine
//spec:arg allowTerraform b.AllowTerraformEngineConfig
func engineSetting(value engine.EngineType, location diag.Location, allowTerraform bool) diag.Diagnostics {
	if value == engine.EngineNotSet {
		return nil
	}
	parsed, ok := engine.Parse(string(value))
	if !ok {
		return diag.Diagnostics{{
			Severity:  diag.Error,
			Summary:   fmt.Sprintf("invalid value %q for bundle.engine (expected %q)", value, engine.EngineDirect),
			Locations: []diag.Location{location},
		}}
	}
	if parsed == engine.EngineTerraform {
		severity := diag.Error
		if allowTerraform {
			severity = diag.Warning
		}
		return diag.Diagnostics{{
			Severity:  severity,
			Summary:   engine.TerraformRemovedSummary,
			Detail:    engine.TerraformRemovedConfigDetail,
			Locations: []diag.Location{location},
		}}
	}
	return nil
}

// allowedEnvRefPrefixes are the variable prefixes that may appear in a
// script's "env:" section. These match the prefixes resolved before scripts
// execute (defaultPrefixes in resolve_variable_references.go); "var" is the
// shorthand for "variables".
var allowedEnvRefPrefixes = []string{"bundle", "workspace", "var", "variables"}

// The scripts are checked in the order of their keys. This check takes all of them, since a script
// without content is reported with its path and no locations.
//
//spec:check
//spec:arg scriptMap scripts
//spec:arg root b.Config
func scriptChecks(scriptMap map[string]config.Script, root config.Root) diag.Diagnostics {
	var diags diag.Diagnostics

	for _, k := range slices.Sorted(maps.Keys(scriptMap)) {
		script := scriptMap[k]
		contentPath := structpath.NewPath(nil, "scripts", k, "content")

		if script.Content == "" {
			diags = append(diags, diag.Diagnostic{
				Severity: diag.Error,
				Summary:  fmt.Sprintf("Script %s has no content", k),
				Paths:    []*structpath.PathNode{contentPath},
			})
			continue
		}

		diags = diags.Extend(validateScriptContent(root, k, script.Content, contentPath))
		diags = diags.Extend(validateScriptEnv(root, k, script.Env))
	}

	return diags
}

// validateScriptContent rejects any ${...} reference in a script's content.
// Content is passed to the shell as-is, so ${...} would be ambiguous with a
// bundle reference; reference a declared env entry with $NAME instead.
func validateScriptContent(root config.Root, key, content string, p *structpath.PathNode) diag.Diagnostics {
	ref, ok := structvar.NewRef(content)
	if !ok {
		return nil
	}

	first := ref.Matches[0][0]
	return diag.Diagnostics{{
		Severity: diag.Error,
		Summary:  fmt.Sprintf("Found %s in script %s.content. Interpolation syntax ${...} is not supported in script content", first, key),
		Detail: `The ${...} syntax is not allowed in script content. To use a bundle value,
declare an environment variable in the script's "env:" section and reference it
from "content" with $NAME:

  scripts:
    ` + key + `:
      env:
        MY_VAR: ${var.foo}
      content: echo "$MY_VAR"`,
		Locations: root.GetLocationsOfExact(p),
		Paths:     []*structpath.PathNode{p},
	}}
}

func validateScriptEnv(root config.Root, key string, env map[string]string) diag.Diagnostics {
	var diags diag.Diagnostics

	for _, name := range slices.Sorted(maps.Keys(env)) {
		ref, ok := structvar.NewRef(env[name])
		if !ok {
			continue
		}

		envValuePath := structpath.NewPath(nil, "scripts", key, "env", name)

		for _, refPath := range ref.References() {
			prefix, _, _ := strings.Cut(refPath, ".")
			if slices.Contains(allowedEnvRefPrefixes, prefix) {
				continue
			}
			diags = append(diags, diag.Diagnostic{
				Severity:  diag.Error,
				Summary:   fmt.Sprintf("${%s} cannot be used in scripts.%s.env.%s; only ${bundle.*}, ${workspace.*}, and ${var.*} are resolved before scripts execute", refPath, key, name),
				Locations: root.GetLocationsOfExact(envValuePath),
				Paths:     []*structpath.PathNode{envValuePath},
			})
		}
	}

	return diags
}

//spec:group Sync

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
//
//spec:let
//spec:arg defaulted sync.paths@defaulted
//spec:arg raw sync.paths@raw
//spec:arg root b.Config
//spec:arg bundleRoot b.BundleRootPath
func bundleRelativePaths(defaulted, raw []string, root config.Root, bundleRoot string) ([]string, diag.Diagnostics) {
	if raw == nil {
		return defaulted, nil
	}
	out, err := relativeToBundleRoot(root, bundleRoot, "paths", raw, false)
	return out, diag.FromErr(err)
}

//spec:let
//spec:arg raw sync.include@raw
//spec:arg root b.Config
//spec:arg bundleRoot b.BundleRootPath
func bundleRelativeInclude(raw []string, root config.Root, bundleRoot string) ([]string, diag.Diagnostics) {
	out, err := relativeToBundleRoot(root, bundleRoot, "include", raw, true)
	return out, diag.FromErr(err)
}

//spec:let
//spec:arg raw sync.exclude@raw
//spec:arg root b.Config
//spec:arg bundleRoot b.BundleRootPath
func bundleRelativeExclude(raw []string, root config.Root, bundleRoot string) ([]string, diag.Diagnostics) {
	out, err := relativeToBundleRoot(root, bundleRoot, "exclude", raw, true)
	return out, diag.FromErr(err)
}

// The default sync path is the bundle root, which the sync paths are relative to. A reference
// written in place of the sequence is resolved later, so the default is not set then.
//
//spec:default sync.paths
//spec:arg reference sync.paths@raw
func defaultSyncPaths(reference string) []string {
	if reference != "" {
		return nil
	}
	return []string{"."}
}

// computeSyncRoot finds the innermost path that contains the specified path. It traverses up the
// root path until it finds the innermost path. If the path does not exist, it returns an empty
// string.
//
// See "sync_test.go" for examples.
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
//
//spec:let
//spec:arg root b.Config
//spec:arg bundleRoot b.BundleRootPath
func syncRootOf(bundleRelativePaths []string, root config.Root, bundleRoot string) (syncRoot, diag.Diagnostics) {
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
//
//spec:rewrite sync.paths
func pathsRelativeToSyncRoot(bundleRelativePaths []string, syncRootOf syncRoot) []string {
	out := make([]string, len(bundleRelativePaths))
	for i, p := range bundleRelativePaths {
		out[i] = filepath.Join(syncRootOf.rel, p)
	}
	return out
}

// The include and exclude patterns are relative to the sync root, with Unix-style slashes: the file
// matching of include and exclude needs them.
//
//spec:rewrite sync.include
func includeRelativeToSyncRoot(bundleRelativeInclude []string, syncRootOf syncRoot) []string {
	return patternsRelativeToSyncRoot(bundleRelativeInclude, syncRootOf)
}

//spec:rewrite sync.exclude
func excludeRelativeToSyncRoot(bundleRelativeExclude []string, syncRootOf syncRoot) []string {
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
func syncRootFS(syncRootOf syncRoot) vfs.Path {
	return vfs.MustNew(syncRootOf.path)
}

//spec:output SyncRootPath
func syncRootPathOf(syncRootOf syncRoot) string {
	return syncRootOf.path
}

//spec:group Workspace

//spec:default workspace.current_user
func defaultCurrentUser(currentUser *config.User) *config.User {
	return currentUser
}

// Tagging is configured where the current user is read: that is where the workspace client is
// known to work.
//
//spec:output Tagging
//spec:arg user workspace.current_user@raw
func tagging(user *config.User, workspaceClient func() (*databricks.WorkspaceClient, error)) (tags.Cloud, bool) {
	if user != nil {
		return nil, false
	}
	w, err := workspaceClient()
	if err != nil {
		return nil, false
	}
	return tags.ForCloud(w.Config), true
}

//spec:group Workspace, Git

//spec:check
func gitWarning(gitDetails gitRepository) diag.Diagnostics {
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
//
//spec:set bundle.git
//spec:arg bundleRoot b.BundleRoot
func gitConfig(value config.Git, gitDetails gitRepository, worktreeRoot, bundleRoot vfs.Path) (config.Git, diag.Diagnostics) {
	info := gitDetails.info
	value.ActualBranch = info.CurrentBranch
	if value.Branch == "" {
		value.Branch = info.CurrentBranch
	}
	if value.Commit == "" {
		value.Commit = info.LatestCommit
	}
	if value.OriginURL == "" {
		value.OriginURL = info.OriginURL
	}
	rel, err := filepath.Rel(worktreeRoot.Native(), bundleRoot.Native())
	if err != nil {
		return value, diag.FromErr(err)
	}
	value.BundleRootPath = filepath.ToSlash(rel)
	return value, nil
}

//spec:group Workspace

var (
	syncModePath               = structpath.MustParsePath("workspace.sync_mode")
	sourceLinkedDeploymentPath = structpath.MustParsePath("presets.source_linked_deployment")
	immutableFolderPath        = structpath.MustParsePath("experimental.immutable_folder")
	filePathPath               = structpath.MustParsePath("workspace.file_path")
)

// syncModeDecision is the sync mode a deployment gets, and the telemetry of a source-linked one
// (nil when it is not).
type syncModeDecision struct {
	mode                       config.SyncMode
	sourceLinkedNonDevelopment *bool
}

// The sync mode: workspace.sync_mode, or the one the deprecated settings select. In-place is
// available only in the Databricks Workspace (overwrite elsewhere), and a development deployment
// there gets it by default.
//
//spec:let
//spec:arg syncMode     workspace.sync_mode@raw
//spec:arg filePath     workspace.file_path@raw
//spec:arg syncRootPath b.SyncRootPath
func syncModeChoice(ctx context.Context, syncMode config.SyncMode, experimentalImmutableFolder, presetsSourceLinkedDeployment *bool, bundleMode config.Mode, syncRootPath, filePath string) (syncModeDecision, diag.Diagnostics) {
	diags := deprecatedSyncModeWarnings(syncMode, experimentalImmutableFolder, presetsSourceLinkedDeployment)
	d := syncModeDecision{mode: syncMode}
	if syncMode != "" && !slices.Contains(syncMode.Values(), syncMode) {
		return d, diags.Append(diag.Diagnostic{
			Severity: diag.Error,
			Summary:  fmt.Sprintf("invalid value %q for workspace.sync_mode (expected one of %v)", syncMode, syncMode.Values()),
			Paths:    []*structpath.PathNode{syncModePath},
		})
	}
	mode := config.EffectiveSyncMode(syncMode, experimentalImmutableFolder, presetsSourceLinkedDeployment)
	if mode != "" && mode != config.SyncModeInPlace {
		return d, diags
	}
	isDatabricksWorkspace := dbr.RunsOnRuntime(ctx) && strings.HasPrefix(syncRootPath, "/Workspace/")
	if mode == config.SyncModeInPlace {
		path := syncModePath
		if syncMode == "" {
			path = sourceLinkedDeploymentPath
		}
		if !isDatabricksWorkspace {
			d.mode = config.SyncModeOverwrite
			return d, diags.Append(diag.Diagnostic{
				Severity: diag.Warning,
				Summary:  "source-linked deployment is available only in the Databricks Workspace",
				Paths:    []*structpath.PathNode{path},
			})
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
	if filePath != "" && config.EffectiveSyncMode(d.mode, experimentalImmutableFolder, presetsSourceLinkedDeployment) == config.SyncModeInPlace {
		diags = diags.Append(diag.Diagnostic{
			Severity: diag.Warning,
			Summary:  "workspace.file_path setting will be ignored in source-linked deployment mode",
			Detail:   "In source-linked deployment files are not copied to the destination and resources use source files instead",
			Paths:    []*structpath.PathNode{filePathPath},
		})
	}
	return d, diags
}

func deprecatedSyncModeWarnings(syncMode config.SyncMode, immutableFolder, sourceLinkedDeployment *bool) diag.Diagnostics {
	var diags diag.Diagnostics
	var override *structpath.PathNode
	if syncMode != "" {
		override = syncModePath
	}
	effective := config.EffectiveSyncMode(syncMode, immutableFolder, sourceLinkedDeployment)
	if config.IsExplicitlyEnabled(immutableFolder) {
		diags = diags.Append(deprecatedSyncModeWarning(immutableFolderPath, override, effective))
		if override == nil {
			override = immutableFolderPath
		}
	}
	if sourceLinkedDeployment != nil {
		diags = diags.Append(deprecatedSyncModeWarning(sourceLinkedDeploymentPath, override, effective))
	}
	return diags
}

func deprecatedSyncModeWarning(path, override *structpath.PathNode, effective config.SyncMode) diag.Diagnostic {
	summary := fmt.Sprintf("%s is deprecated, please set workspace.sync_mode to %q instead", path, effective)
	if override != nil {
		summary = fmt.Sprintf("%s is deprecated and ignored because %s is set, please remove it", path, override)
	}
	return diag.Diagnostic{
		Severity: diag.Warning,
		Summary:  summary,
		Paths:    []*structpath.PathNode{path},
	}
}

// __TEST_DATABRICKS_IMMUTABLE_FOLDER lets the full test suite run on the immutable folder code
// path without modifying any databricks.yml files.
//
//spec:set workspace.sync_mode
func syncMode(ctx context.Context, syncModeChoice syncModeDecision) config.SyncMode {
	if env.Get(ctx, "__TEST_DATABRICKS_IMMUTABLE_FOLDER") != "" {
		return config.SyncModeImmutable
	}
	return syncModeChoice.mode
}

//spec:output Telemetry.SourceLinkedSetForNonDevelopment
func sourceLinkedTelemetry(syncModeChoice syncModeDecision) (*bool, bool) {
	return syncModeChoice.sourceLinkedNonDevelopment, syncModeChoice.sourceLinkedNonDevelopment != nil
}

//spec:group Workspace

//spec:default workspace.root_path
func defaultRootPath(bundleName, bundleTarget string) (string, diag.Diagnostics) {
	if bundleName == "" {
		return "", diag.Errorf("unable to define default workspace root: bundle name not defined")
	}
	if bundleTarget == "" {
		return "", diag.Errorf("unable to define default workspace root: bundle target not selected")
	}
	return fmt.Sprintf("~/.bundle/%s/%s", bundleName, bundleTarget), nil
}

//spec:rewrite workspace.root_path
func rootPath(expandedRootPath string) string {
	return withWorkspacePrefix(expandedRootPath)
}

// Recorded before variable resolution: a path that only happens to end in the resolved name and
// target does not count.
//
//spec:output RootPathIsNameTargetScoped
//spec:arg root workspace.root_path@raw
func rootPathIsNameTargetScoped(root string) bool {
	return root == "" || strings.HasSuffix(strings.TrimSuffix(root, "/"), "${bundle.name}/${bundle.target}")
}

//spec:default workspace.file_path
func defaultFilePath(expandedRootPath string, immutableFolder bool) string {
	if immutableFolder {
		return resources.SnapshotFullPathRef + "/files"
	}
	return path.Join(expandedRootPath, "files")
}

//spec:default workspace.artifact_path
func defaultArtifactPath(expandedRootPath string, immutableFolder bool) string {
	if immutableFolder {
		return resources.SnapshotFullPathRef + "/artifacts"
	}
	return path.Join(expandedRootPath, "artifacts")
}

//spec:default workspace.resource_path
func defaultResourcePath(expandedRootPath string) string {
	return path.Join(expandedRootPath, "resources")
}

//spec:default workspace.state_path
func defaultStatePath(expandedRootPath string) string {
	return path.Join(expandedRootPath, "state")
}

//spec:rewrite workspace.{file_path, artifact_path, resource_path, state_path}
func workspacePath(value string) string {
	return withWorkspacePrefix(value)
}

func withWorkspacePrefix(p string) string {
	if !strings.HasPrefix(p, "/") || strings.HasPrefix(p, "/Workspace/") || strings.HasPrefix(p, "/Volumes/") {
		return p
	}
	return "/Workspace" + p
}

//spec:let
func immutableFolder(workspaceSyncMode config.SyncMode, experimentalImmutableFolder, presetsSourceLinkedDeployment *bool) bool {
	return config.EffectiveSyncMode(workspaceSyncMode, experimentalImmutableFolder, presetsSourceLinkedDeployment) == config.SyncModeImmutable
}

// The default paths below the root are taken from the root with "~/" expanded but before its
// /Workspace prefix; each of them gets the prefix on its own. So a root of /Workspace becomes
// /Workspace/Workspace while its files stay at /Workspace/files.
//
//spec:let
//spec:arg root     workspace.root_path@defaulted
//spec:arg userName workspace.current_user.userName
func expandedRootPath(root, userName string) (string, diag.Diagnostics) {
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

// The current user is read from the workspace once per user fingerprint (b.Cache).
//
//spec:effect
func currentUser(ctx context.Context, b *bundle.Bundle, workspaceClient *databricks.WorkspaceClient) (*config.User, error) {
	me, err := cache.GetOrCompute(ctx, b.Cache, b.GetUserFingerprint(ctx), func(ctx context.Context) (*iam.User, error) {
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

//spec:effect
func gitDetails(ctx context.Context, b *bundle.Bundle, workspaceClient *databricks.WorkspaceClient) (gitRepository, error) {
	info, err := git.FetchRepositoryInfo(ctx, b.BundleRoot.Native(), workspaceClient)
	return gitRepository{info: info, err: err}, nil
}

// Outside a Git repository the worktree is the sync root.
//
//spec:effect
//spec:arg syncRoot b.SyncRoot
func worktreeRoot(gitDetails gitRepository, syncRoot vfs.Path) (vfs.Path, error) {
	if gitDetails.info.WorktreeRoot == "" {
		return syncRoot, nil
	}
	return vfs.MustNew(gitDetails.info.WorktreeRoot), nil
}

//spec:group Select

// selectUsed records in telemetry that --select was used. It runs during initialize so that the
// metric is set even for a deploy that loads a prebuilt plan and so skips the plan run.
//
//spec:output Telemetry.SelectUsed
//spec:arg selectors b.Select
func selectUsed(selectors []string) (bool, bool) {
	return true, len(selectors) > 0
}

//spec:group Artifacts

// The artifacts_dynamic_version preset gives every whl artifact a dynamic version. The other
// artifacts keep their setting, and so does every artifact when the preset is off.
//
//spec:rewrite artifacts.*.dynamic_version
//spec:arg artifactType artifacts.*.type
//spec:arg presetEnabled presets.artifacts_dynamic_version
func artifactDynamicVersion(value *bool, valuePresent bool, artifactType config.ArtifactType, presetEnabled bool) *bool {
	if !presetEnabled || artifactType != "whl" {
		return value
	}
	return new(true)
}

//spec:group Permissions

// A bundle root in /Workspace/Shared is readable and writable by all workspace users, unless the
// top-level permissions give CAN_MANAGE to the users group. The root path is read as the rules of
// workspace.go left it, not as they found it.
//
//spec:check
//spec:arg rootPath workspace.root_path@raw
//spec:arg bundlePermissions permissions
func sharedRootPermissions(rootPath string, bundlePermissions []resources.Permission) diag.Diagnostics {
	if !libraries.IsWorkspaceSharedPath(rootPath) {
		return nil
	}
	for _, p := range bundlePermissions {
		if p.GroupName == "users" && p.Level == permissions.CAN_MANAGE {
			return nil
		}
	}
	return diag.Diagnostics{{
		Severity: diag.Warning,
		Summary:  fmt.Sprintf("the bundle root path %s is writable by all workspace users", rootPath),
		Detail:   "The bundle is configured to use /Workspace/Shared, which will give read/write access to all users. If this is intentional, add CAN_MANAGE for 'group_name: users' permission to your bundle configuration. If the deployment should be restricted, move it to a restricted folder such as /Workspace/Users/<username or principal name>. For more information, see https://docs.databricks.com/dev-tools/bundles/faqs#move-off-shared",
	}}
}
