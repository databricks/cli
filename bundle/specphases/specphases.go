// Package specphases is the load and initialize phases through the spec engine
// (bundle/spec/engine), taken when DATABRICKS_BUNDLE_ENABLE_EXPERIMENTAL_SPEC_ENGINE is set, and
// the phases of bundle/phases otherwise.
//
// The engine does the config processing: it reads and merges the files, selects the target and
// runs the rules of initialize. What is not config processing stays here and runs around the engine
// in the order of the old phases: the script hooks, the workspace client and the current user, git,
// the bitmap and the telemetry facts. A rule the engine does not have yet
// (bundle/spec/uncovered.txt) is still checked by its mutator; each list below names why its
// members are there.
//
// It is a package of its own, and the session on bundle.Bundle is not typed, because the tests of
// the engine import bundle and bundle/phases to compare the engine with the mutators.
package specphases

import (
	"context"
	"errors"
	"fmt"
	"reflect"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/apps"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/mutator"
	"github.com/databricks/cli/bundle/config/mutator/resourcemutator"
	"github.com/databricks/cli/bundle/config/validate"
	"github.com/databricks/cli/bundle/config/variable"
	"github.com/databricks/cli/bundle/env"
	"github.com/databricks/cli/bundle/phases"
	"github.com/databricks/cli/bundle/scripts"
	"github.com/databricks/cli/bundle/spec/engine"
	"github.com/databricks/cli/bundle/trampoline"
	"github.com/databricks/cli/libs/diag"
	envlib "github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/git"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/logdiag"
	"github.com/databricks/cli/libs/vfs"
)

// Load is phases.Load: it loads the files and keeps every target.
func Load(ctx context.Context, b *bundle.Bundle) {
	if !specLoad(ctx, b, specSelection{}) {
		phases.Load(ctx, b)
	}
}

// LoadDefaultTarget is phases.LoadDefaultTarget.
func LoadDefaultTarget(ctx context.Context, b *bundle.Bundle) {
	if !specLoad(ctx, b, specSelection{selects: true}) {
		phases.LoadDefaultTarget(ctx, b)
	}
}

// LoadNamedTarget is phases.LoadNamedTarget.
func LoadNamedTarget(ctx context.Context, b *bundle.Bundle, target string) {
	if !specLoad(ctx, b, specSelection{selects: true, name: target}) {
		phases.LoadNamedTarget(ctx, b, target)
	}
}

// Initialize is phases.Initialize, through the engine for a bundle the engine loaded.
func Initialize(ctx context.Context, b *bundle.Bundle) {
	if b.SpecEngine == nil {
		phases.Initialize(ctx, b)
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

// specLoad loads the bundle with the spec engine. It reports false, having done nothing to b, when
// the bundle needs the old path: one that configures Python, whose phases run between the rules of
// initialize and are not in the engine.
func specLoad(ctx context.Context, b *bundle.Bundle, sel specSelection) bool {
	if !env.SpecEngine(ctx) {
		return false
	}
	log.Info(ctx, "Phase: load")
	in := engine.OpenInputs{Env: envlib.All(ctx)}
	se, diags := engine.Open(ctx, b.BundleRootPath, in)
	if specUsesPython(se.Result().Config) {
		log.Debugf(ctx, "spec engine: the bundle configures python, using the load and initialize mutators")
		return false
	}

	// The preinit script may write the files the includes name, so it runs between the root file and
	// the includes. The engine reads both in one call: after the script, they are read again.
	if specHasScript(se.Result().Config, config.ScriptPreInit) {
		specBridge(ctx, b, se)
		bundle.ApplyContext(ctx, b, scripts.Execute(config.ScriptPreInit))
		if logdiag.HasError(ctx) {
			return true
		}
		se, diags = engine.Open(ctx, b.BundleRootPath, in)
	}

	// The rules of the load below read the resources of every target, as does a command
	// that keeps every target.
	se.DecodeTargets()

	b.SpecEngine = &bundle.SpecEngineState{Session: se}
	specLog(ctx, diags)
	res := se.Result()
	b.SetIncludePatterns(res.IncludePatterns)
	b.Metrics.ConfigurationFileCount = int64(res.ConfigurationFileCount)
	b.ComputeIdWrittenIn, b.ClusterIdWrittenIn = res.ComputeIdWrittenIn, res.ClusterIdWrittenIn
	b.Telemetry.MarkYAMLDuplicateKeys(specPlain(diags))
	// Also after an error: a command that only needs the workspace of the bundle reads it.
	specBridge(ctx, b, se)
	if logdiag.HasError(ctx) {
		return true
	}

	// Rules of the load the engine does not have.
	bundle.ApplySeqContext(ctx, b,
		mutator.VerifyCliVersion(),
		validate.NoVariableReferenceInResourceKey(),
		validate.UniqueResourceKeys(),
	)
	if logdiag.HasError(ctx) || !sel.selects {
		return true
	}

	specLog(ctx, se.Select(engine.SelectInputs{Target: sel.name}))
	if logdiag.HasError(ctx) {
		// As after a failed SelectTarget: the configuration is the one of the load.
		return true
	}
	res = se.Result()
	b.Target = res.Target
	b.Metrics.TargetCount = int64(res.TargetCount)
	specBridge(ctx, b, se)
	if logdiag.HasError(ctx) {
		return true
	}
	phases.RecordConfig(ctx, b)
	return true
}

// specInitialize is Initialize for a bundle that specLoad loaded.
func specInitialize(ctx context.Context, b *bundle.Bundle) {
	// Variables have their final values at the end; see phases.Initialize.
	defer func() { b.Bitmap.ResolveVariables(b.Config.Value()) }()

	st := b.SpecEngine
	se := st.Session.(*engine.Session)

	bundle.ApplySeqContext(ctx, b,
		// Rules the engine does not have, on the configuration as written.
		resourcemutator.RejectConfiguredAppThumbnail(),
		validate.AllResourcesHaveValues(),
		validate.Scripts(),
		mutator.ValidateSecretValueIsVariable(),

		// The engine has this rule. It is checked here as well because the engine takes the current
		// user as an input: asking the workspace for it comes first, and a host that is a reference
		// would fail there with another error.
		validate.NoInterpolationInAuthConfig(),

		// Facts of the text before the references are resolved.
		mutator.CollectEscapeTelemetry(),
		mutator.SnapshotJobRunValueTriggers(),

		// The inputs of the engine that come from the workspace.
		mutator.InitializeCache(),
		mutator.PopulateCurrentUser(),
	)
	if logdiag.HasError(ctx) {
		return
	}
	specArtifactFacts(b)

	// As LoadGitDetails: the repository of the bundle root.
	info, err := git.FetchRepositoryInfo(ctx, b.BundleRoot.Native(), b.WorkspaceClient(ctx))
	if err != nil {
		for _, d := range diag.WarningFromErr(err) {
			logdiag.LogDiag(ctx, d)
		}
	} else {
		b.InGitRepo = new(info.WorktreeRoot != "")
	}
	var gitInfo *engine.GitInfo
	if info != (git.RepositoryInfo{}) {
		gitInfo = &engine.GitInfo{Worktree: info.WorktreeRoot, Branch: info.CurrentBranch, Commit: info.LatestCommit, OriginURL: info.OriginURL}
	}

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

	specLog(ctx, se.Init(engine.InitInputs{
		Command: st.Command,
		Vars:    st.Vars,
		Flags:   flags,
		Host:    b.WorkspaceClient(ctx).Config.Host,
		User:    b.Config.Workspace.CurrentUser.User,
		Git:     gitInfo,
		Lookup: func(ctx context.Context, l *variable.Lookup) (string, error) {
			return l.Resolve(ctx, b.WorkspaceClient(ctx))
		},
	}))
	specBridge(ctx, b, se)

	res := se.Result()
	b.RootPathIsNameTargetScoped = res.RootPathIsNameTargetScoped
	if res.SyncRootPath != "" {
		b.SyncRootPath = res.SyncRootPath
		b.SyncRoot = vfs.MustNew(res.SyncRootPath)
	}
	if info.WorktreeRoot == "" {
		b.WorktreeRoot = b.SyncRoot
	} else {
		b.WorktreeRoot = vfs.MustNew(info.WorktreeRoot)
	}
	if logdiag.HasError(ctx) {
		return
	}
	if b.SyncRoot == nil {
		// The mutators always have one; everything after initialize reads it.
		logdiag.LogError(ctx, errors.New("spec engine: no sync root"))
		return
	}
	specResourceFacts(b)

	// In the order of Initialize: what is not config processing, and the rules the engine does not
	// have, on the configuration the engine left.
	bundle.ApplySeqContext(ctx, b,
		mutator.ConfigureWSFS(),
		validate.NoPathSyntaxInResourceKey(),
		resourcemutator.CapturePipelineDependencies(),
		mutator.RecordJobRunValueTriggers(),
		mutator.ResolveJobRunValueTriggers(),
		mutator.MarkSelectUsed(),
		validate.Required(),
		validate.Enum(),
		validate.NoStarInResourceKey(),
		validate.PostgresDataApiSettings(),
		mutator.ValidateJobRunTriggers(),
		validate.LifecycleDependsOn(),
		validate.TFOnlyReferences(),
		resourcemutator.ConfigureAppThumbnail(),
		trampoline.WrapperWarning(),
		apps.Validate(),
		scripts.Execute(config.ScriptPostInit),
	)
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
