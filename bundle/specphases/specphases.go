// Package specphases is the load and initialize phases of the bundle commands, through the spec
// engine (bundle/spec/engine).
//
// The engine does the config processing: it reads and merges the files, selects the target and
// runs the rules of initialize. What is not config processing stays here and runs around the engine
// in the order of the old phases: the script hooks, the workspace client and the current user, git,
// the bitmap and the telemetry facts. A rule the engine does not have yet is still checked by its
// old mutator (standins.go).
//
// It is a package of its own, and the session on bundle.Bundle is not typed, because the tests of
// the engine import bundle.
package specphases

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"sync/atomic"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/mutator"
	"github.com/databricks/cli/bundle/config/variable"
	"github.com/databricks/cli/bundle/phases"
	"github.com/databricks/cli/bundle/scripts"
	"github.com/databricks/cli/bundle/spec/engine"
	"github.com/databricks/cli/libs/cache"
	"github.com/databricks/cli/libs/diag"
	envlib "github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/git"
	"github.com/databricks/cli/libs/iamutil"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/logdiag"
	"github.com/databricks/cli/libs/tags"
	"github.com/databricks/cli/libs/vfs"
	"github.com/databricks/databricks-sdk-go/service/iam"
)

// pythonUnavailable is reported for a bundle that configures Python: its phases run between the
// rules of initialize and the engine does not have them.
const pythonUnavailable = "Python support (PyDABs) is not available in this build of the CLI"

// errNotLoaded is reported by Initialize for a bundle that no load of this package loaded.
var errNotLoaded = errors.New("the bundle configuration was not loaded")

// Load loads the files and keeps every target.
func Load(ctx context.Context, b *bundle.Bundle) {
	specLoad(ctx, b, specSelection{})
}

// LoadDefaultTarget loads the files and selects the default target.
func LoadDefaultTarget(ctx context.Context, b *bundle.Bundle) {
	specLoad(ctx, b, specSelection{selects: true})
}

// LoadNamedTarget loads the files and selects the target of that name.
func LoadNamedTarget(ctx context.Context, b *bundle.Bundle, target string) {
	specLoad(ctx, b, specSelection{selects: true, name: target})
}

// Initialize runs the rules of initialize on a bundle one of the loads above loaded.
func Initialize(ctx context.Context, b *bundle.Bundle) {
	if b.SpecEngine == nil {
		logdiag.LogError(ctx, errNotLoaded)
		return
	}
	log.Info(ctx, "Phase: initialize")
	specInitialize(ctx, b)
}

// specSelection says which target a load selects.
type specSelection struct {
	// selects is false for a load that keeps every target (Load).
	selects bool
	// name is --target, "" for the default target.
	name string
}

func specLoad(ctx context.Context, b *bundle.Bundle, sel specSelection) {
	log.Info(ctx, "Phase: load")
	in := engine.OpenInputs{Env: envlib.All(ctx)}
	se, diags := engine.Open(ctx, b.BundleRootPath, in)
	if specUsesPython(se.Config()) {
		specLog(ctx, diags)
		logdiag.LogDiag(ctx, diag.Diagnostic{Severity: diag.Error, Summary: pythonUnavailable})
		return
	}

	// The preinit script may write the files the includes name, so it runs between the root file and
	// the includes. The engine reads both in one call: after the script, they are read again.
	if specHasScript(se.Config(), config.ScriptPreInit) {
		specBridge(ctx, b, se)
		bundle.ApplyContext(ctx, b, scripts.Execute(config.ScriptPreInit))
		if logdiag.HasError(ctx) {
			return
		}
		se, diags = engine.Open(ctx, b.BundleRootPath, in)
	}

	b.SpecEngine = &bundle.SpecEngineState{Session: se}
	specLog(ctx, diags)
	b.Telemetry.MarkYAMLDuplicateKeys(specPlain(diags))
	if logdiag.HasError(ctx) || !sel.selects {
		// The whole tree, every target with it: a command that only needs the workspace of a
		// broken bundle reads it, and a load without a selection keeps the targets.
		specLoadFacts(b, se.Result())
		specBridge(ctx, b, se)
		return
	}

	// No Result() before Select: it would decode the resources of every target.
	specLog(ctx, se.Select(engine.SelectInputs{Target: sel.name}))
	res := se.Result()
	specLoadFacts(b, res)
	if logdiag.HasError(ctx) {
		// As after a failed SelectTarget: the configuration is the one of the load, which the
		// session no longer has. The files are read again; their diagnostics are already logged.
		loaded, _ := engine.Open(ctx, b.BundleRootPath, in)
		specBridge(ctx, b, loaded)
		return
	}
	b.Target = res.Target
	b.Metrics.TargetCount = int64(res.TargetCount)
	specBridge(ctx, b, se)
	if logdiag.HasError(ctx) {
		return
	}
	phases.RecordConfig(ctx, b)
}

// specLoadFacts records what Open found.
func specLoadFacts(b *bundle.Bundle, res engine.Result) {
	b.SetIncludePatterns(res.IncludePatterns)
	b.Metrics.ConfigurationFileCount = int64(res.ConfigurationFileCount)
	b.ComputeIdWrittenIn, b.ClusterIdWrittenIn = res.ComputeIdWrittenIn, res.ClusterIdWrittenIn
}

// specInitialize is Initialize for a bundle that specLoad loaded.
func specInitialize(ctx context.Context, b *bundle.Bundle) {
	// Variables have their final values at the end; see phases.Initialize.
	defer func() { b.Bitmap.ResolveVariables(b.Config.Value()) }()

	st := b.SpecEngine
	se := st.Session.(*engine.Session)

	bundle.ApplySeqContext(ctx, b, standInsBeforeInit()...)
	if logdiag.HasError(ctx) {
		return
	}
	bundle.ApplyContext(ctx, b, mutator.InitializeCache())
	if logdiag.HasError(ctx) {
		return
	}
	specArtifactFacts(b)

	// What the command wrote to the configuration since the target was selected: the profile and the
	// normalized host, and the values of its flags. The engine's tree is its own.
	cfg := se.Result().Config
	flags := map[string]string{}
	if b.Config.Bundle.ClusterId != cfg.Bundle.ClusterId {
		flags["cluster-id"] = b.Config.Bundle.ClusterId
	}
	cfg.Workspace = b.Config.Workspace
	cfg.Bundle.Force = b.Config.Bundle.Force
	cfg.Bundle.Deployment = b.Config.Bundle.Deployment

	// A current user already set wins, as in PopulateCurrentUser.
	var user *iam.User
	if b.Config.Workspace.CurrentUser != nil {
		user = b.Config.Workspace.CurrentUser.User
	}
	var readFromSCIM, userFetched atomic.Bool
	specLog(ctx, se.Init(engine.InitInputs{
		Command: st.Command,
		Vars:    st.Vars,
		Flags:   flags,
		Host:    b.WorkspaceClient(ctx).Config.Host,
		User:    user,
		// The calls of PopulateCurrentUser and LoadGitDetails. They run while the rules do; a rule
		// that fails before one is read means it is not waited for.
		CurrentUser: func(ctx context.Context) (*iam.User, error) {
			w := b.WorkspaceClient(ctx)
			me, err := cache.GetOrCompute(ctx, b.Cache, b.GetUserFingerprint(ctx), func(ctx context.Context) (*iam.User, error) {
				// Deploy measures the identity/me shadow call against this read; a read served
				// from the cache is nothing to measure.
				readFromSCIM.Store(true)
				return iamutil.GetCurrentUser(ctx, w)
			})
			userFetched.Store(err == nil)
			return me, err
		},
		GitDetails: func(ctx context.Context) (*engine.GitInfo, error) {
			info, err := git.FetchRepositoryInfo(ctx, b.BundleRoot.Native(), b.WorkspaceClient(ctx))
			if err != nil || info == (git.RepositoryInfo{}) {
				return nil, err
			}
			return &engine.GitInfo{Worktree: info.WorktreeRoot, Branch: info.CurrentBranch, Commit: info.LatestCommit, OriginURL: info.OriginURL}, nil
		},
		Lookup: func(ctx context.Context, l *variable.Lookup) (string, error) {
			return l.Resolve(ctx, b.WorkspaceClient(ctx))
		},
	}))
	b.CurrentUserReadFromSCIM = b.CurrentUserReadFromSCIM || readFromSCIM.Load()
	if userFetched.Load() {
		// As PopulateCurrentUser: the client is known to be valid once the user is read.
		b.Tagging = tags.ForCloud(b.WorkspaceClient(ctx).Config)
	}
	specBridge(ctx, b, se)

	res := se.Result()
	b.RootPathIsNameTargetScoped = res.RootPathIsNameTargetScoped
	if res.SyncRootPath != "" {
		b.SyncRootPath = res.SyncRootPath
		b.SyncRoot = vfs.MustNew(res.SyncRootPath)
	}
	// As LoadGitDetails; the engine reported an error of the call as warnings.
	if res.GitErr == nil {
		b.InGitRepo = new(res.Git != nil && res.Git.Worktree != "")
	}
	if res.Git == nil || res.Git.Worktree == "" {
		b.WorktreeRoot = b.SyncRoot
	} else {
		b.WorktreeRoot = vfs.MustNew(res.Git.Worktree)
	}
	// Also after an error: the old mutators that record these ran before the checks that fail.
	specResourceFacts(b)
	b.Telemetry.HasTfOnlyReferences = res.Facts.HasTfOnlyReferences
	b.Telemetry.ResourceKeyHasStar = res.Facts.ResourceKeyHasStar
	if logdiag.HasError(ctx) {
		return
	}
	if b.SyncRoot == nil {
		// The mutators always have one; everything after initialize reads it.
		logdiag.LogError(ctx, errors.New("spec engine: no sync root"))
		return
	}

	// In the order of Initialize; the engine's checks of the schema stand where validate.Enum was.
	bundle.ApplySeqContext(ctx, b, append([]bundle.Mutator{mutator.ConfigureWSFS()}, standInsBeforeCheck()...)...)
	if logdiag.HasError(ctx) {
		return
	}
	specLog(ctx, se.Check())
	if logdiag.HasError(ctx) {
		return
	}
	bundle.ApplySeqContext(ctx, b, append(standInsAfterCheck(), scripts.Execute(config.ScriptPostInit))...)
}

// specUsesPython reports whether the bundle loads resources or mutators from Python
// (bundle/config/mutator/python getOpts).
func specUsesPython(cfg *config.Root) bool {
	if !reflect.DeepEqual(cfg.Python, config.Python{}) {
		return true
	}
	ex := cfg.Experimental
	return ex != nil && (!reflect.DeepEqual(ex.Python, config.Python{}) || ex.PyDABs.Enabled != nil)
}

func specHasScript(cfg *config.Root, hook config.ScriptHook) bool {
	return cfg.Experimental != nil && cfg.Experimental.Scripts[hook] != ""
}

// specResourceFacts records what the mutators of the resources record for telemetry
// (apply_presets.go, run_as.go). They run only for a bundle that has a resource
// (resourcemutator applyNormalizeMutators), so the facts are absent for one without.
func specResourceFacts(b *bundle.Bundle) {
	hasResource := false
	for _, group := range b.Config.Resources.AllResources() {
		hasResource = hasResource || len(group.Resources) > 0
	}
	if !hasResource {
		return
	}
	b.Telemetry.PresetsNamePrefixIsSet = new(b.Config.Presets.NamePrefix != "")
	b.Telemetry.UseLegacyRunAs = new(b.Config.Experimental != nil && config.IsExplicitlyEnabled(b.Config.Experimental.UseLegacyRunAs))
	b.Telemetry.RunAsSet = new(b.Config.Value().Get("run_as").IsValid())
}

// specArtifactFacts records what artifacts.Prepare records of the artifacts as written, before
// the rules give them their defaults.
func specArtifactFacts(b *bundle.Bundle) {
	for _, artifact := range b.Config.Artifacts {
		if artifact == nil {
			continue
		}
		b.Telemetry.ArtifactBuildCommandIsSet.SetBool(artifact.BuildCommand != "")
		b.Telemetry.ArtifactFilesIsSet.SetBool(len(artifact.Files) != 0)
	}
}

// specBridge makes the engine's tree the configuration of the bundle: the typed tree and the
// dynamic value with its locations. See config.Root.SetSpecEngineResult.
func specBridge(ctx context.Context, b *bundle.Bundle, se *engine.Session) {
	res := se.Result()
	encoded, err := engine.AppendJSON(nil, res.Config, res.Meta, false)
	if err == nil {
		err = b.Config.SetSpecEngineResult(encoded, res.Meta.Locate)
	}
	if err != nil {
		logdiag.LogError(ctx, fmt.Errorf("spec engine: %w", err))
	}
}

func specLog(ctx context.Context, diags engine.Diagnostics) {
	for _, d := range diags {
		logdiag.LogDiag(ctx, d.Diagnostic)
	}
}

func specPlain(diags engine.Diagnostics) diag.Diagnostics {
	out := make(diag.Diagnostics, len(diags))
	for i, d := range diags {
		out[i] = d.Diagnostic
	}
	return out
}
