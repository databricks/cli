// Package bundle is the top level package for Declarative Automation Bundles.
//
// A bundle is represented by the [Bundle] type. It consists of configuration
// and runtime state, such as a client to a Databricks workspace.
// Every mutation to a bundle's configuration or state is represented as a [Mutator].
// This interface makes every mutation observable and lets us reason about sequencing.
package bundle

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"
	"uuid"

	"github.com/databricks/cli/bundle/bitmap"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/engine"
	"github.com/databricks/cli/bundle/direct"
	"github.com/databricks/cli/bundle/env"
	"github.com/databricks/cli/bundle/metadata"
	"github.com/databricks/cli/bundle/statemgmt/resourcestate"
	"github.com/databricks/cli/libs/auth"
	"github.com/databricks/cli/libs/cache"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/fileset"
	"github.com/databricks/cli/libs/locker"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/logdiag"
	libsync "github.com/databricks/cli/libs/sync"
	"github.com/databricks/cli/libs/tags"
	"github.com/databricks/cli/libs/telemetry/protos"
	"github.com/databricks/cli/libs/vfs"
	"github.com/databricks/databricks-sdk-go"
)

// InternalDirName is the name of the directory InternalDir returns, under the target's cache directory.
const InternalDirName = ".internal"

// QuietLevel is how much of the informational output to suppress, controlled by
// repeating -q. Warnings and errors are never suppressed.
type QuietLevel int

const (
	// QuietNone prints everything.
	QuietNone QuietLevel = iota

	// QuietSummary (-q) drops the per-resource action lines, keeping the summary.
	QuietSummary

	// QuietAll (-qq) also drops the summary and the progress lines ("Uploading
	// bundle files to ...", "Building ...", "Executing 'postdeploy' script"), so
	// only warnings and errors remain.
	QuietAll
)

// SuppressProgress reports whether progress and summary output should be skipped.
func (b *Bundle) SuppressProgress() bool {
	return b.Quiet >= QuietAll
}

// Filename where resources are stored for DATABRICKS_BUNDLE_ENGINE=direct
const ResourcesFilename = "resources.json"

// Filename where resources are stored for DATABRICKS_BUNDLE_ENGINE=terraform
const TerraformStateFilename = "terraform.tfstate"

// Filename the remote terraform state is moved to once the bundle uses DATABRICKS_BUNDLE_ENGINE=direct
const TerraformStateBackupFilename = TerraformStateFilename + ".backup"

// This struct is used as a communication channel to collect metrics
// from all over the bundle codebase to finally be emitted as telemetry.
type Metrics struct {
	ConfigurationFileCount int64
	TargetCount            int64
	DeploymentId           uuid.UUID
	// BoolValues holds bool keys that are not fields of Telemetry: the dynamic
	// has_<task_type> keys, the local.cache.* keys written by libs/cache, and
	// the identity_me.* keys written by the current-user shadow call.
	BoolValues               []protos.BoolMapEntry
	ExecutionTimes           []protos.IntMapEntry
	LocalCacheMeasurementsMs []protos.IntMapEntry // Local cache measurements stored as milliseconds

	// Number of resources added and updated by the Python mutator, keyed by resource type.
	PythonAddedResources   map[string]int64
	PythonUpdatedResources map[string]int64

	// Configuration section Python support is declared in.
	PythonConfigSection protos.PydabsConfigSection

	// StateEngine is the engine that ran (or would have run) the deploy. Set to the
	// requested engine as soon as it is resolved, then refined to the state's engine
	// once the state is pulled, so deploy telemetry reports it even when the deploy
	// fails or is canceled before applying resources. Empty only when the deploy
	// fails before the engine is resolved.
	StateEngine engine.EngineType

	// ResourceState is the direct engine's per-resource deployment state
	// captured right after the deploy. It carries each resource's state-size in
	// bytes so deploy telemetry can be derived without re-reading or re-parsing
	// the state file.
	ResourceState resourcestate.ExportedResourcesMap
}

// SetBoolValue sets the value of a boolean metric.
// If the metric does not exist, it is created.
// If the metric exists, it is updated.
// Ensures that the metric is unique
func (m *Metrics) SetBoolValue(key string, value bool) {
	for i, v := range m.BoolValues {
		if v.Key == key {
			m.BoolValues[i].Value = value
			return
		}
	}
	m.BoolValues = append(m.BoolValues, protos.BoolMapEntry{Key: key, Value: value})
}

// AddDurationValue sets the value of a duration metric in milliseconds.
// The value is added to the list of measurements.
func (m *Metrics) AddDurationValue(key string, value time.Duration) {
	valueMs := value.Milliseconds()
	m.LocalCacheMeasurementsMs = append(m.LocalCacheMeasurementsMs, protos.IntMapEntry{Key: key, Value: valueMs})
}

type Bundle struct {
	// BundleRootPath is the local path to the root directory of the bundle.
	// It is set when we instantiate a new bundle instance.
	BundleRootPath string

	// BundleRoot is a virtual filesystem path to [BundleRootPath].
	// Exclusively use this field for filesystem operations.
	BundleRoot vfs.Path

	// SelectedConfigFile is the root configuration file that DATABRICKS_BUNDLE_ROOT
	// selects in [BundleRootPath] when it is not the one of [config.FileNames] that
	// the directory alone loads. It is empty otherwise; [Bundle.RootConfigFile]
	// returns the file either way.
	SelectedConfigFile string

	// SyncRootPath is the local path to the root directory of files that are synchronized to the workspace.
	// By default, it is the same as [BundleRootPath].
	// If it is different, it must be an ancestor to [BundleRootPath].
	// That is, [SyncRootPath] must contain [BundleRootPath].
	SyncRootPath string

	// SyncRoot is a virtual filesystem path to [SyncRootPath].
	// Exclusively use this field for filesystem operations.
	SyncRoot vfs.Path

	// Path to the root of git worktree containing the bundle.
	// https://git-scm.com/docs/git-worktree
	WorktreeRoot vfs.Path

	// InGitRepo reports whether the bundle root is inside a git repository.
	// Nil when git detection did not run or failed.
	InGitRepo *bool

	// Config contains the bundle configuration.
	// It is loaded from the bundle configuration files and mutators may update it.
	Config config.Root

	// ResourceURLUnavailable records command-local URL lookup failures for summary
	// rendering, keyed by <plural>.<key> without the resources. prefix.
	// InitializeURLs and InitializeResourceURL replace it on every run.
	ResourceURLUnavailable map[string]bool

	// includePatterns holds the raw (unexpanded) 'include' patterns from the root
	// databricks.yml. ProcessRootIncludes overwrites Config.Include with the
	// expanded list of loaded files, so this preserves the original patterns for
	// IsFileIncluded. Set via SetIncludePatterns.
	includePatterns []string

	// ComputeIdWrittenIn lists where the deprecated bundle.compute_id was written
	// before ComputeIdToClusterId renamed it to cluster_id: "" for the root
	// configuration, otherwise the target's name. ClusterIdWrittenIn lists where
	// cluster_id was written next to it. The bundle bitmap counts what the user
	// wrote, not what the rename produced.
	ComputeIdWrittenIn []string
	ClusterIdWrittenIn []string

	// TargetComputeIdWarnings holds the compute_id deprecation warning of each
	// target that sets it. The rename runs for every target before one is
	// selected; SelectTarget reports only the selected target's warning.
	TargetComputeIdWarnings map[string]diag.Diagnostics

	// Target stores a snapshot of the Root.Bundle.Target configuration when it was selected by SelectTarget.
	Target *config.Target `json:"target_config,omitempty" bundle:"internal"`

	// RootPathIsNameTargetScoped reports whether workspace.root_path ends in the bundle
	// name and target. Recorded before variable resolution, so a path that only happens
	// to end in those two segments does not count.
	RootPathIsNameTargetScoped bool

	// JobRunValueTriggers maps each job_run's resolved on_value_change values to the
	// expressions that resolved to them, recorded around every variable resolution of
	// resources. ResolveJobRunValueTriggers keys triggers_state by these expressions.
	JobRunValueTriggers map[string]map[string][]string

	// JobRunValueTriggerExpressions holds, from SnapshotJobRunValueTriggers until
	// RecordJobRunValueTriggers, the unresolved on_value_change expressions per job_run
	// and trigger index.
	JobRunValueTriggerExpressions map[string]map[int]string

	// ResourceFilesLoaded maps a resource path, such as "resources.dashboards.foo",
	// to the file_path its content was loaded from. Resources that a Python mutator
	// updated are normalized again; their content is already loaded then.
	ResourceFilesLoaded map[string]string

	// Metadata about the bundle deployment. This is the interface Databricks services
	// rely on to integrate with bundles when they need additional information about
	// a bundle deployment.
	//
	// After deploy, a file containing the metadata (metadata.json) can be found
	// in the WSFS location containing the bundle state.
	Metadata metadata.Metadata

	// HasRemoteDeploymentState reports whether deploy.StatePull found the file-sync
	// deployment.json under workspace.state_path. It is false until StatePull runs.
	HasRemoteDeploymentState bool

	// Returns the workspace client, initializing it on first call.
	getClient func() (*databricks.WorkspaceClient, error)

	// Files that are synced to the workspace.file_path
	Files []fileset.File

	// FileCounts is how many files the deploy uploaded and deleted. Unlike Files,
	// which lists everything tracked, this counts only what actually changed.
	FileCounts libsync.FileCounts

	// DeletedFiles are the remote names, relative to workspace.file_path, that the
	// deploy's file sync deleted.
	DeletedFiles []string

	// Stores the locker responsible for acquiring/releasing a deployment lock.
	Locker *locker.Locker

	// (direct only) deployment implementation and state
	DeploymentBundle direct.DeploymentBundle

	// if true, we skip approval checks for deploy, destroy resources and delete
	// files
	AutoApprove bool

	// Select contains resource selectors passed via --select flag.
	// When non-empty, only the specified resources are included in deployment.
	Select []string

	// MigratingToDirect is set when the existing state still uses terraform, so it is
	// migrated to the direct engine in memory before the command runs (statemgmt.Migrate).
	// Deploy and destroy commit the migration (statemgmt.CommitMigration); other commands
	// leave the terraform state untouched.
	MigratingToDirect bool

	// AllowTerraformEngineConfig reports a terraform bundle.engine as a warning instead
	// of an error and skips the DATABRICKS_BUNDLE_ENGINE check. Set by read-only commands
	// (bundle summary) so users can still inspect a bundle that pins the removed engine.
	AllowTerraformEngineConfig bool

	// AllowStarInResourceKey reports a resource key containing "*", "." or "[", and a library
	// entry that sets no library type, as a warning instead of an error. Set by bundle destroy, bundle deployment unbind and bundle summary so
	// a bundle that already has such a resource can still be removed, unbound or inspected.
	AllowStarInResourceKey bool

	// Quiet is the output verbosity reduction requested via -q/--quiet, which is
	// repeatable: QuietSummary drops the per-resource lines, QuietAll additionally
	// drops the summary and progress lines, leaving warnings and errors.
	Quiet QuietLevel

	// SkipLocalFileValidation makes path translation tolerant of missing local files.
	// When set, TranslatePaths computes workspace paths without verifying files exist.
	// Used by config-remote-sync: a user may modify resource paths remotely (e.g.,
	// rename a pipeline root folder in the UI), and the updated paths may not exist
	// locally. Path translation is still needed to produce fully resolved paths for
	// comparison with remote state, but local file validation would incorrectly fail.
	// An artifact file that matches nothing is reported as a warning and kept as written.
	// Also used by destroy, which uploads nothing and must work from a checkout
	// where these files were deleted or never built.
	SkipLocalFileValidation bool

	// Tagging is used to normalize tag keys and values.
	// The implementation depends on the cloud being targeted.
	Tagging tags.Cloud

	// Cache is used for caching API responses (e.g., current user).
	// By default, caching is enabled. Set DATABRICKS_CACHE_ENABLED=false to disable caching.
	Cache *cache.Cache

	// CurrentUserReadFromSCIM records that the current-user read went to the
	// service rather than the cache. Deploy measures the identity/me shadow
	// call against it: a cache hit is nothing to measure.
	CurrentUserReadFromSCIM bool

	Metrics Metrics

	// Telemetry holds the boolean deploy telemetry flags; they feed both the
	// deploy event's bool_values and the bundle bitmap.
	Telemetry Telemetry

	// Bitmap holds the config bits of the bundle bitmap: what users configure,
	// not what the CLI derives. Loading with a target creates it from the files
	// with the target merged in, before flags or Initialize set any field; the
	// Python mutator adds the resources Python defines, and the end of Initialize
	// adds the values of fields set through ${var.*} references.
	Bitmap *bitmap.Builder
}

// Load loads the bundle at path: its root directory, or the root configuration
// file in it that DATABRICKS_BUNDLE_ROOT selects.
func Load(ctx context.Context, path string) (*Bundle, error) {
	root, selected := path, ""
	selectedStat, err := os.Stat(path)
	if err == nil && !selectedStat.IsDir() {
		root = config.FileDir(path)
		selected = filepath.Join(root, filepath.Base(path))
	}
	b := &Bundle{
		BundleRootPath: filepath.Clean(root),
		BundleRoot:     vfs.MustNew(root),
	}
	configFile, err := config.FileNames.FindInPath(root)
	// Compare files, not names: a symlink, or another case of the name on a
	// case-insensitive file system, still names the file the directory loads.
	if selected != "" && (err != nil || !isFile(configFile, selectedStat)) {
		b.SelectedConfigFile = selected
		configFile, err = selected, nil
	}
	if err != nil {
		return nil, err
	}
	log.Debugf(ctx, "Found bundle root at %s (file %s)", b.BundleRootPath, configFile)
	return b, nil
}

func isFile(path string, info os.FileInfo) bool {
	stat, err := os.Stat(path)
	return err == nil && os.SameFile(stat, info)
}

// RootConfigFile returns the path to the bundle's root configuration file.
func (b *Bundle) RootConfigFile() (string, error) {
	if b.SelectedConfigFile != "" {
		return b.SelectedConfigFile, nil
	}
	return config.FileNames.FindInPath(b.BundleRootPath)
}

// RootConfigFileName names the root configuration file in messages: the selected
// file, or databricks.yml, the usual name.
func (b *Bundle) RootConfigFileName() string {
	if b.SelectedConfigFile != "" {
		return filepath.Base(b.SelectedConfigFile)
	}
	return config.FileNames[0]
}

// SelectedFileName returns the name of the root configuration file that
// DATABRICKS_BUNDLE_ROOT selects, when it is not one of [config.FileNames], for
// telemetry to redact: unlike databricks.yml, the user chose it. Without a loaded
// bundle, it reads the variable.
func SelectedFileName(ctx context.Context, b *Bundle) string {
	path := ""
	if b != nil {
		path = b.SelectedConfigFile
	} else if root, ok := env.Root(ctx); ok && config.IsConfigFile(root) {
		path = root
	}
	if path == "" || slices.Contains(config.FileNames, filepath.Base(path)) {
		return ""
	}
	return filepath.Base(path)
}

// MustLoad returns a bundle configuration.
// The errors are recorded by logdiag, check with logdiag.HasError().
func MustLoad(ctx context.Context) *Bundle {
	root, diags := mustGetRoot(ctx)
	if diags.HasError() {
		for _, d := range diags {
			logdiag.LogDiag(ctx, d)
		}
		return nil
	}

	b, err := Load(ctx, root)
	if err != nil {
		logdiag.LogError(ctx, err)
		return nil
	}
	logdiag.SetRoot(ctx, b.BundleRootPath)
	return b
}

// TryLoad returns a bundle configuration if there is one, but doesn't fail if there isn't one.
// The errors are recorded by logdiag, check with logdiag.HasError().
// It returns a `nil` bundle if a bundle was not found.
func TryLoad(ctx context.Context) *Bundle {
	root, diags := tryGetRoot(ctx)
	if diags.HasError() {
		for _, d := range diags {
			logdiag.LogDiag(ctx, d)
		}
		return nil
	}

	// No root is fine in this function.
	if root == "" {
		return nil
	}

	b, err := Load(ctx, root)
	if err != nil {
		logdiag.LogError(ctx, err)
		return nil
	}
	logdiag.SetRoot(ctx, b.BundleRootPath)
	return b
}

// MarkResourceFileLoaded records that the content of the resource at path was
// loaded from filePath.
func (b *Bundle) MarkResourceFileLoaded(path, filePath string) {
	if b.ResourceFilesLoaded == nil {
		b.ResourceFilesLoaded = make(map[string]string)
	}
	b.ResourceFilesLoaded[path] = filePath
}

// ResourceFileLoaded returns the file_path the content of the resource at path
// was loaded from, if it was loaded.
func (b *Bundle) ResourceFileLoaded(path string) (string, bool) {
	filePath, ok := b.ResourceFilesLoaded[path]
	return filePath, ok
}

func (b *Bundle) initClientOnce(ctx context.Context) {
	b.getClient = sync.OnceValues(func() (*databricks.WorkspaceClient, error) {
		w, err := b.Config.Workspace.Client(ctx)
		if err != nil {
			return nil, fmt.Errorf("cannot resolve bundle auth configuration: %w", err)
		}
		return w, nil
	})
}

func (b *Bundle) WorkspaceClientE(ctx context.Context) (*databricks.WorkspaceClient, error) {
	if b.getClient == nil {
		b.initClientOnce(ctx)
	}
	return b.getClient()
}

func (b *Bundle) WorkspaceClient(ctx context.Context) *databricks.WorkspaceClient {
	client, err := b.WorkspaceClientE(ctx)
	if err != nil {
		panic(err)
	}

	return client
}

// SetWorkpaceClient sets the workspace client for this bundle.
// This is used to inject a mock client for testing.
func (b *Bundle) SetWorkpaceClient(w *databricks.WorkspaceClient) {
	b.getClient = func() (*databricks.WorkspaceClient, error) {
		return w, nil
	}
}

// ClearWorkspaceClient resets the workspace client cache, allowing
// WorkspaceClientE() to attempt client creation again on the next call.
func (b *Bundle) ClearWorkspaceClient(ctx context.Context) {
	b.initClientOnce(ctx)
}

// CacheDirName names the directory under the bundle root's .databricks that holds the
// local state and variable overrides of each target.
func (b *Bundle) CacheDirName() string {
	// A selected configuration file can sit next to another bundle's. State pull
	// prefers local state, so sharing the cache would deploy with the other's state.
	if b.SelectedConfigFile != "" {
		return "bundle-" + filepath.Base(b.SelectedConfigFile)
	}
	return "bundle"
}

// selectedFileKey identifies a selected file by its absolute path, with the links of
// its directory resolved, so that every spelling of the path gives the same key.
func selectedFileKey(path string) string {
	dir := filepath.Dir(path)
	if abs, err := filepath.Abs(dir); err == nil {
		dir = abs
	}
	if resolved, err := filepath.EvalSymlinks(dir); err == nil {
		dir = resolved
	}
	sum := sha256.Sum256([]byte(filepath.Join(dir, filepath.Base(path))))
	return hex.EncodeToString(sum[:4])
}

// LocalStateDir returns directory to use for temporary files for this bundle without creating
// Scoped to the bundle's target.
func (b *Bundle) GetLocalStateDir(ctx context.Context, paths ...string) string {
	if b.Config.Bundle.Target == "" {
		panic("target not set")
	}

	cacheDirName, exists := env.TempDir(ctx)
	if !exists || cacheDirName == "" {
		cacheDirName = filepath.Join(
			// Anchor at bundle root directory.
			b.BundleRootPath,
			// Static cache directory.
			".databricks",
			b.CacheDirName(),
		)
	} else if b.SelectedConfigFile != "" {
		// The same DATABRICKS_BUNDLE_TMP can be set for each entry file of a directory,
		// or for files of one name in several directories: the file's path keeps them apart.
		cacheDirName = filepath.Join(cacheDirName, b.CacheDirName()+"-"+selectedFileKey(b.SelectedConfigFile))
	}

	// Fixed components of the result path.
	parts := []string{
		cacheDirName,
		// Scope with target name.
		b.Config.Bundle.Target,
	}

	// Append dynamic components of the result path.
	parts = append(parts, paths...)

	// Make directory if it doesn't exist yet.
	dir := filepath.Join(parts...)
	return dir
}

// LocalStateDir returns directory to use for temporary files for this bundle.
// Directory is created and initialized with .gitignore
// Scoped to the bundle's target.
func (b *Bundle) LocalStateDir(ctx context.Context, paths ...string) (string, error) {
	dir := b.GetLocalStateDir(ctx, paths...)
	err := os.MkdirAll(dir, 0o700)
	if err != nil {
		return "", err
	}

	libsync.WriteGitIgnore(ctx, b.BundleRootPath)
	return dir, nil
}

// This directory is used to store and automaticaly sync internal bundle files, such as, f.e
// notebook trampoline files for Python wheel and etc.
func (b *Bundle) InternalDir(ctx context.Context) (string, error) {
	cacheDir, err := b.LocalStateDir(ctx)
	if err != nil {
		return "", err
	}

	dir := filepath.Join(cacheDir, InternalDirName)
	err = os.MkdirAll(dir, 0o700)
	if err != nil {
		return dir, err
	}

	return dir, nil
}

// GetSyncFiles lists files matching the bundle sync configuration.
func (b *Bundle) GetSyncFiles(ctx context.Context) ([]fileset.File, error) {
	includes, err := b.GetSyncIncludePatterns(ctx)
	if err != nil {
		return nil, err
	}
	list, err := libsync.NewFileList(ctx, b.WorktreeRoot, b.SyncRoot, b.Config.Sync.Paths, includes, b.Config.Sync.Exclude)
	if err != nil {
		return nil, err
	}
	return list.Files(ctx)
}

// RemoteFilePath returns the workspace root for bundle files:
// the sync root for in-place deployments, otherwise workspace.file_path.
func (b *Bundle) RemoteFilePath() string {
	if b.IsSourceLinkedDeployment() {
		return filepath.ToSlash(b.SyncRootPath)
	}
	return b.Config.Workspace.FilePath
}

// GetSyncIncludePatterns returns a list of user defined includes
// And also adds InternalDir folder to include list for sync command
// so this folder is always synced
func (b *Bundle) GetSyncIncludePatterns(ctx context.Context) ([]string, error) {
	internalDir, err := b.InternalDir(ctx)
	if err != nil {
		return nil, err
	}
	// File sync matches include patterns against paths relative to the sync root.
	internalDirRel, err := filepath.Rel(b.SyncRootPath, internalDir)
	if err != nil {
		return nil, err
	}
	includes := append(b.Config.Sync.Include, filepath.ToSlash(filepath.Join(internalDirRel, "*.*")))
	return includes, nil
}

// AuthEnv returns a map with environment variables and their values
// derived from the workspace client configuration that was resolved
// in the context of this bundle.
//
// This map can be used to configure authentication for tools that
// we call into from this bundle context.
func (b *Bundle) AuthEnv(ctx context.Context) (map[string]string, error) {
	w, err := b.WorkspaceClientE(ctx)
	if err != nil {
		return nil, err
	}

	return auth.Env(w.Config), nil
}

// StateFilenameDirect returns (relative remote path, relative local path) for direct engine resource state
func (b *Bundle) StateFilenameDirect(ctx context.Context) (string, string) {
	return ResourcesFilename, filepath.ToSlash(filepath.Join(b.GetLocalStateDir(ctx), ResourcesFilename))
}

func (b *Bundle) StateFilenameTerraform(ctx context.Context) (string, string) {
	return TerraformStateFilename, filepath.ToSlash(filepath.Join(b.GetLocalStateDir(ctx), "terraform", TerraformStateFilename))
}

// SyncMode returns workspace.sync_mode or, if it is not set, the sync mode selected by the
// deprecated experimental.immutable_folder or presets.source_linked_deployment setting, in that
// order of precedence. It returns "" if none of them is set.
func (b *Bundle) SyncMode() config.SyncMode {
	sourceLinked := b.Config.Presets.SourceLinkedDeployment
	switch {
	case b.Config.Workspace.SyncMode != "":
		return b.Config.Workspace.SyncMode
	case b.Config.Experimental != nil && config.IsExplicitlyEnabled(b.Config.Experimental.ImmutableFolder):
		return config.SyncModeImmutable
	case config.IsExplicitlyEnabled(sourceLinked):
		return config.SyncModeInPlace
	case config.IsExplicitlyDisabled(sourceLinked):
		return config.SyncModeOverwrite
	default:
		return ""
	}
}

// IsImmutableFolder reports whether bundle files and artifacts are deployed as an immutable snapshot.
func (b *Bundle) IsImmutableFolder() bool {
	return b.SyncMode() == config.SyncModeImmutable
}

// IsSourceLinkedDeployment reports whether deployed resources reference the source files in the
// workspace directly instead of uploaded copies.
func (b *Bundle) IsSourceLinkedDeployment() bool {
	return b.SyncMode() == config.SyncModeInPlace
}
