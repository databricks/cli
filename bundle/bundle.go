// Package bundle is the top level package for Declarative Automation Bundles.
//
// A bundle is represented by the [Bundle] type. It consists of configuration
// and runtime state, such as a client to a Databricks workspace.
// Every mutation to a bundle's configuration or state is represented as a [Mutator].
// This interface makes every mutation observable and lets us reason about sequencing.
package bundle

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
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
	"github.com/databricks/cli/libs/databrickscfg"
	"github.com/databricks/cli/libs/diag"
	libsenv "github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/fakeworkspace"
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
	// has_<task_type> keys and the local.cache.* keys written by libs/cache.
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

	// fakeWorkspace is the fake standing in for the workspace, in fake workspace mode.
	fakeWorkspace *fakeworkspace.Session

	// Files that are synced to the workspace.file_path
	Files []fileset.File

	// FileCounts is how many files the deploy uploaded and deleted. Unlike Files,
	// which lists everything tracked, this counts only what actually changed.
	FileCounts libsync.FileCounts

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

	// AllowStarInResourceKey reports a resource key containing "*" as a warning instead
	// of an error. Set by bundle destroy, bundle deployment unbind and bundle summary so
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
	SkipLocalFileValidation bool

	// Tagging is used to normalize tag keys and values.
	// The implementation depends on the cloud being targeted.
	Tagging tags.Cloud

	// Cache is used for caching API responses (e.g., current user).
	// By default, caching is enabled. Set DATABRICKS_CACHE_ENABLED=false to disable caching.
	Cache *cache.Cache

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

func Load(ctx context.Context, path string) (*Bundle, error) {
	b := &Bundle{
		BundleRootPath: filepath.Clean(path),
		BundleRoot:     vfs.MustNew(path),
	}
	configFile, err := config.FileNames.FindInPath(path)
	if err != nil {
		return nil, err
	}
	log.Debugf(ctx, "Found bundle root at %s (file %s)", b.BundleRootPath, configFile)
	return b, nil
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

	logdiag.SetRoot(ctx, root)

	b, err := Load(ctx, root)
	if err != nil {
		logdiag.LogError(ctx, err)
		return nil
	}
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

	logdiag.SetRoot(ctx, root)

	b, err := Load(ctx, root)
	if err != nil {
		logdiag.LogError(ctx, err)
		return nil
	}
	return b
}

func (b *Bundle) initClientOnce(ctx context.Context) {
	b.getClient = sync.OnceValues(func() (*databricks.WorkspaceClient, error) {
		if fakeworkspace.GetMode(ctx).Enabled {
			w, session, err := b.Config.Workspace.FakeClient(ctx, b.BundleRootPath)
			if err != nil {
				return nil, fmt.Errorf("cannot resolve bundle auth configuration: %w", err)
			}
			b.SetFakeWorkspace(session)
			return w, nil
		}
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

// FakeWorkspace returns the fake standing in for the bundle's workspace, or nil outside fake
// workspace mode. It is set when the workspace client is built.
func (b *Bundle) FakeWorkspace() *fakeworkspace.Session {
	return b.fakeWorkspace
}

// SetFakeWorkspace sets the fake standing in for the bundle's workspace.
func (b *Bundle) SetFakeWorkspace(s *fakeworkspace.Session) {
	b.fakeWorkspace = s
}

// LocalStateDir returns directory to use for temporary files for this bundle without creating
// Scoped to the bundle's target.
func (b *Bundle) GetLocalStateDir(ctx context.Context, paths ...string) string {
	if b.Config.Bundle.Target == "" {
		panic("target not set")
	}

	// The mode comes from the environment, not from whether a session is set: a directory asked
	// for before the session exists must not be the real one.
	if fakeworkspace.GetMode(ctx).Enabled {
		return filepath.Join(append([]string{b.fakeLocalStateDir(ctx)}, paths...)...)
	}
	return b.RealLocalStateDir(ctx, paths...)
}

// RealLocalStateDir returns the target's local state directory of real deployments, whatever the
// mode: what GetLocalStateDir returns outside fake workspace mode. In fake workspace mode it is used
// only to read, and only to seed a new fake from a real deployment's state; nothing writes there.
func (b *Bundle) RealLocalStateDir(ctx context.Context, paths ...string) string {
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
			"bundle",
		)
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

// CheckFakeLocalState reports, in fake workspace mode, a target or DATABRICKS_BUNDLE_TMP that would
// mix the fake's local state with the real one. It needs no fake, so a command can call it as soon
// as the target is selected and fail with an error instead of the panic in fakeLocalStateDir.
func (b *Bundle) CheckFakeLocalState(ctx context.Context) error {
	if !fakeworkspace.GetMode(ctx).Enabled {
		return nil
	}
	target := b.Config.Bundle.Target
	if !isStrictlyWithin("bundle", filepath.Join("bundle", target)) {
		return fmt.Errorf("fake workspace mode: target name %q leads out of the fake workspace's directory; rename the target", target)
	}
	fakeRoot := filepath.Join(b.BundleRootPath, ".databricks", fakeworkspace.StateDirName)
	realDir := b.RealLocalStateDir(ctx)
	if pathsOverlap(realDir, fakeRoot) {
		return fmt.Errorf("fake workspace mode: %s overlaps %s, where the fake workspace keeps its state; unset it or point it elsewhere", env.TempDirVariable, fakeRoot)
	}
	return nil
}

// fakeLocalStateDir is the target's local state directory in fake workspace mode. It belongs to
// the fake the bundle's client talks to, so the client is built first if it has not been yet.
// DATABRICKS_BUNDLE_TMP is not used: the state stays next to the fake's world, which also keeps
// it apart from the real state that variable points to.
func (b *Bundle) fakeLocalStateDir(ctx context.Context) string {
	if b.fakeWorkspace == nil {
		_, err := b.WorkspaceClientE(ctx)
		if b.fakeWorkspace == nil {
			// There is no error to return here, and falling back to the real directory would
			// mix the fake's state with the real deployment's.
			msg := fmt.Sprintf("fake workspace mode: the local state of target %q was requested before the fake workspace was opened", b.Config.Bundle.Target)
			if err != nil {
				msg += ": " + err.Error()
			}
			panic(msg)
		}
	}
	dir := b.fakeWorkspace.BundleStateDir(b.Config.Bundle.Target)
	// A target name such as "../.." would otherwise lead out of the fake's directory, possibly
	// into the real state.
	targets := filepath.Dir(b.fakeWorkspace.BundleStateDir("x"))
	if !isStrictlyWithin(targets, dir) {
		panic(fmt.Sprintf("fake workspace mode: target %q leads out of the fake workspace's directory", b.Config.Bundle.Target))
	}
	// DATABRICKS_BUNDLE_TMP pointing into the fake's directory would mix the real state with the
	// fake's state or world.
	realDir := b.RealLocalStateDir(ctx)
	fakeDir := b.fakeWorkspace.Dir()
	if pathsOverlap(realDir, fakeDir) {
		panic(fmt.Sprintf("fake workspace mode: the local state of target %q would share %s with real deployments", b.Config.Bundle.Target, realDir))
	}
	return dir
}

// pathsOverlap reports whether a and b are the same directory or one lies below the other, after
// making both absolute, so that a relative and an absolute spelling of one path match. Symbolic links
// are not resolved.
func pathsOverlap(a, b string) bool {
	absA, errA := filepath.Abs(a)
	absB, errB := filepath.Abs(b)
	if errA != nil || errB != nil {
		// Cannot tell, so treat them as the same: this guards against mixing states.
		return true
	}
	return absA == absB || isStrictlyWithin(absA, absB) || isStrictlyWithin(absB, absA)
}

// isStrictlyWithin reports whether path lies below root, after making both absolute. Symbolic links
// are not resolved.
func isStrictlyWithin(root, path string) bool {
	root, err := filepath.Abs(root)
	if err != nil {
		return false
	}
	path, err = filepath.Abs(path)
	if err != nil {
		return false
	}
	rel, err := filepath.Rel(root, path)
	return err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// RealLocalStateRoots returns the directories that hold the local state of real deployments, for
// every target: what RealLocalStateDir uses, without the target.
func (b *Bundle) RealLocalStateRoots(ctx context.Context) []string {
	roots := []string{filepath.Join(b.BundleRootPath, ".databricks", "bundle")}
	if dir, ok := env.TempDir(ctx); ok && dir != "" {
		roots = append(roots, dir)
	}
	return roots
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
	list, err := libsync.NewFileList(ctx, b.WorktreeRoot, b.SyncRoot, b.Config.Sync.Paths, includes, b.GetSyncExcludePatterns(ctx))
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

// GetSyncExcludePatterns returns the user defined excludes plus the local state of the other mode:
// the fake workspace's directory outside fake workspace mode, and the real local state inside it.
// File sync never picks up .databricks on its own, but a user include such as ".databricks/**"
// would, and excludes win over includes.
func (b *Bundle) GetSyncExcludePatterns(ctx context.Context) []string {
	var other []string
	if fakeworkspace.GetMode(ctx).Enabled {
		// The target's directory as well as the roots: DATABRICKS_BUNDLE_TMP may be the sync
		// root itself, which cannot be left out as a whole.
		other = append(b.RealLocalStateRoots(ctx), b.RealLocalStateDir(ctx))
		// The CLI's config file holds credentials. Uploading it would send them to the fake, which
		// may be a server of its own.
		if cfgFile, err := databrickscfg.ResolveConfigFilePath(ctx, libsenv.Get(ctx, "DATABRICKS_CONFIG_FILE")); err == nil {
			other = append(other, cfgFile)
		}
	} else {
		other = []string{filepath.Join(b.BundleRootPath, ".databricks", fakeworkspace.StateDirName)}
	}

	excludes := slices.Clone(b.Config.Sync.Exclude)
	syncRoot, err := filepath.Abs(b.SyncRootPath)
	if err != nil {
		return excludes
	}
	for _, dir := range other {
		// A directory that does not exist holds nothing to leave out. Skipping it also spares
		// real mode, where it usually does not exist, a walk of the tree for the exclude.
		if _, err := os.Stat(dir); err != nil {
			continue
		}
		dir, err := filepath.Abs(dir)
		if err != nil {
			continue
		}
		if !isStrictlyWithin(syncRoot, dir) {
			// Outside the sync root, so never synced; or the sync root itself, which cannot be
			// left out.
			continue
		}
		rel, err := filepath.Rel(syncRoot, dir)
		if err != nil {
			continue
		}
		excludes = append(excludes, filepath.ToSlash(rel))
	}
	return excludes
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

	if mode := fakeworkspace.GetMode(ctx); mode.Enabled {
		return fakeworkspace.ChildEnv(mode, fakeworkspace.ChildIdentity(b.fakeWorkspace)), nil
	}
	return auth.Env(w.Config), nil
}

// ChildProcessEnv returns the environment of a process the bundle starts, such as a script or
// an artifact build, or nil for this process's environment. Only in fake workspace mode is it
// not nil: the Databricks authentication variables then point at no real workspace (see
// [fakeworkspace.ChildEnv]).
func (b *Bundle) ChildProcessEnv(ctx context.Context) []string {
	return b.ChildProcessEnvFrom(ctx, os.Environ())
}

// ChildProcessEnvFrom is ChildProcessEnv for a process whose environment would be base.
func (b *Bundle) ChildProcessEnvFrom(ctx context.Context, base []string) []string {
	mode := fakeworkspace.GetMode(ctx)
	if !mode.Enabled {
		return nil
	}
	return fakeworkspace.ChildEnviron(base, mode, fakeworkspace.ChildIdentity(b.fakeWorkspace))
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
