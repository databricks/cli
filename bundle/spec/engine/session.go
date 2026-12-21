package engine

import (
	"context"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/databricks-sdk-go/service/iam"
)

// A Session is a load in stages, for a caller that learns its inputs as it goes: a command knows the
// workspace host, the profile and the current user only after the target is selected, since the
// target may set them.
//
//	se, diags := engine.Open(ctx, root, engine.OpenInputs{Env: env})
//	diags = se.Select(engine.SelectInputs{Target: target})
//	// read se.Config().Workspace, make the client, ask it for the user
//	diags = se.Init(engine.InitInputs{Command: "deploy", Host: host, User: user, Git: git})
//	res := se.Result()
//
// Each stage continues on the tree of the one before; nothing is loaded or merged twice. A stage
// returns the diagnostics it added. After an error the later stages do nothing and return nil, as
// the old phases stop at the first failing mutator; Config and Result still give what was
// loaded, which is all a command that only needs the workspace of a bundle reads.
//
// A Session is not safe for concurrent use. The caller may write fields of Config between the
// stages (the profile of a flag, the host without its query). The rules find a field through its
// meta, so they do not see such a write; the JSON encoder does, since a value that is not zero is
// written whatever its meta says.
type Session struct {
	s *state
	// done is the number of stages that ran: 1 after Open, 2 after Select, 3 after Init, 4 after
	// Check.
	done int
	// loadErr is set when the files could not be read: there are no rules to run on the tree.
	loadErr bool
	res     Result
	// targets and environments are the sections Select took out of the tree when it selected a
	// target (dropped). The rules of Init read what the selected target wrote, so Init puts them
	// back while it runs.
	dropped      bool
	targets      map[string]*config.Target
	environments map[string]*config.Target
	// dec is the decoder of the load, which still holds the resources of the targets: the selection
	// decodes those of its target, and lets go of the rest.
	dec *sdec
}

// OpenInputs are the inputs of the load of the files.
type OpenInputs struct {
	// Env is the process environment the engine reads (DATABRICKS_*, BUNDLE_VAR_*), for every stage.
	Env map[string]string
	// CLIVersion is the version the constraint of bundle.databricks_cli_version is checked against;
	// "" is the version of this build.
	CLIVersion string
}

// SelectInputs are the inputs of the target selection.
type SelectInputs struct {
	// Target is --target, or "" when not given: the environment or the default target decides.
	Target string
}

// InitInputs are the inputs of the rules that run once the target is selected. See Inputs for
// each of them.
type InitInputs struct {
	Command string
	Vars    []string
	Flags   map[string]string
	Host    string
	// User and Git are the results of the effects user and git when the caller has them already;
	// CurrentUser and GitDetails are the calls that get them, which run in parallel with the rules
	// (effects.go). A value given wins over its call.
	User        *iam.User
	Git         *GitInfo
	CurrentUser CurrentUserFunc
	GitDetails  GitFunc
	Lookup      LookupFunc
}

// Result is what a load gives besides its diagnostics: the tree, its meta, and the values the old
// phases keep on bundle.Bundle for the code that runs after them. A field is filled by the stage
// named in its comment and is zero before it.
type Result struct {
	// Config is the typed tree, and Meta the presence and the location of its values.
	Config *config.Root
	Meta   *Meta

	// IncludePatterns are the include patterns as the root file wrote them, before the tree's list
	// is replaced by the files they matched (Open; bundle.Bundle.SetIncludePatterns).
	IncludePatterns []string
	// ConfigurationFileCount is the number of files read, the root file included (Open;
	// bundle.Metrics.ConfigurationFileCount).
	ConfigurationFileCount int
	// ComputeIdWrittenIn and ClusterIdWrittenIn name where bundle.compute_id and bundle.cluster_id
	// were written: "" for the top level, else the target, in the order of the target names (Open;
	// the fields of the same names on bundle.Bundle).
	ComputeIdWrittenIn []string
	ClusterIdWrittenIn []string

	// Target is the selected target as its files wrote it, and TargetMeta its meta; nil when the
	// selection failed (Select; bundle.Bundle.Target). The tree itself has no targets by then.
	Target     *config.Target
	TargetMeta *TargetMeta
	// TargetCount is the number of targets the bundle defines (Select; bundle.Metrics.TargetCount).
	TargetCount int

	// Facts are what the rules of Init found that the telemetry of a command reports.
	Facts Facts

	// Git is the repository of the bundle root the effect git gave, nil when it gave none, and
	// GitErr the error of its call (Init). The command keeps the worktree on bundle.Bundle.
	Git    *GitInfo
	GitErr error

	// SyncRootPath is the folder the sync paths are relative to, with the separators of this
	// machine; "" when the sync paths have no common root (Init; bundle.Bundle.SyncRootPath).
	SyncRootPath string
	// RootPathIsNameTargetScoped is whether workspace.root_path is the default one or was written
	// ending in the references to the bundle name and target (Init; the field of the same name on
	// bundle.Bundle).
	RootPathIsNameTargetScoped bool
}

// Facts are observations of the rules that change nothing in the tree: the old phases keep them on
// bundle.Bundle for the telemetry of the command.
type Facts struct {
	// ResourceKeyHasStar: a resource key holds "*" (bundle.Telemetry.ResourceKeyHasStar).
	ResourceKeyHasStar bool
	// HasTfOnlyReferences: a reference names a field only the Terraform provider had
	// (bundle.Telemetry.HasTfOnlyReferences).
	HasTfOnlyReferences bool
	// EmbeddedReferenceToNull: a reference inside a longer string resolved to null, which writes
	// "<nil>" into the string (bundle.Telemetry.EmbeddedReferenceToNull).
	EmbeddedReferenceToNull bool
	// ArtifactsReferenceUsed: the resolution met a reference to artifacts
	// (bundle.Telemetry.ArtifactsReferenceUsed).
	ArtifactsReferenceUsed bool
}

// nameTargetSuffix is the end of a workspace.root_path that is scoped to the bundle and the target
// (bundle/config/mutator/default_workspace_root.go).
const nameTargetSuffix = "${bundle.name}/${bundle.target}"

// Open reads the root file of the bundle at bundleRoot and its includes, merges them as events,
// decodes the merged events once and runs the rules of the load. The tree it leaves has every target
// in it; the resources of a target are decoded when it is selected (see DecodeTargets). The session
// is never nil: when the files cannot be read it holds what was merged before the error.
func Open(ctx context.Context, bundleRoot string, in OpenInputs) (*Session, Diagnostics) {
	l, err := loadFiles(bundleRoot)
	s := &state{ctx: ctx, cfg: l.cfg, meta: l.meta, root: l.meta.Root, in: Inputs{Env: in.Env, CLIVersion: in.CLIVersion}, dir: bundleRoot}
	se := &Session{s: s, done: 1, dec: l.dec}
	for _, d := range l.diags {
		s.diags = append(s.diags, Diagnostic{Diagnostic: d})
	}
	se.res = Result{
		Config:                 l.cfg,
		Meta:                   l.meta,
		IncludePatterns:        l.patterns,
		ConfigurationFileCount: len(l.meta.Files) - 1,
	}
	if err != nil {
		se.loadErr = true
		s.diags = append(s.diags, Diagnostic{Diagnostic: diag.Errorf("%s", err)[0]})
		return se, se.since(0)
	}
	if l.dec != nil {
		s.targetRefKeys = l.dec.refKeys
	}
	// the facts are read before the rules fold the old name into cluster_id
	se.computeIdFacts()
	s.runLoadRules()
	// The include list is replaced by the files it named only when its checks passed: the checks read
	// the entries as written, and the old loader keeps them when it fails.
	if !s.failed() {
		l.cfg.Include = l.inc.expanded(l.cfg.Include)
	}
	return se, se.since(0)
}

// since are the diagnostics reported from mark on. The slice has no spare capacity, so a caller that
// appends to it does not write into the session's list.
func (se *Session) since(mark int) Diagnostics {
	d := se.s.diags
	return d[mark:len(d):len(d)]
}

// computeIdFacts records where the cluster of the bundle was written, under its name and under the
// deprecated one (bundle/config/mutator/compute_id_compat.go). A key written with a null counts.
func (se *Session) computeIdFacts() {
	root := se.s.root
	if bm := root.BundleMeta; bm != nil {
		if bm.F[fBundle_ComputeId].Pres() != Absent {
			se.res.ComputeIdWrittenIn = append(se.res.ComputeIdWrittenIn, "")
		}
		if bm.F[fBundle_ClusterId].Pres() != Absent {
			se.res.ClusterIdWrittenIn = append(se.res.ClusterIdWrittenIn, "")
		}
	}
	for _, name := range slices.Sorted(maps.Keys(root.TargetsMeta)) {
		tm := root.TargetsMeta[name]
		if tm == nil {
			continue
		}
		if tm.F[fTarget_ComputeId].Pres() != Absent {
			se.res.ComputeIdWrittenIn = append(se.res.ComputeIdWrittenIn, name)
		}
		if tm.F[fTarget_ClusterId].Pres() != Absent {
			se.res.ClusterIdWrittenIn = append(se.res.ClusterIdWrittenIn, name)
		}
	}
}

// Select selects the target and merges it into the tree. The targets are removed from the tree
// when one is selected; a failed selection leaves them. After it the caller reads the workspace of
// the tree (host, profile, the auth fields) to make its client: no later rule writes them.
func (se *Session) Select(in SelectInputs) Diagnostics {
	if se.done != 1 {
		panic("engine: Select runs once, after Open")
	}
	s := se.s
	if s.failed() {
		return nil
	}
	se.done = 2
	mark := len(s.diags)
	s.in.Target = in.Target
	se.res.TargetCount = len(s.cfg.Targets)
	// The rules merge the resources of the target they select: its name is known before they run.
	if name := s.let_target_name(); name.Ok && se.dec != nil {
		if t := s.cfg.Targets[name.V]; t != nil {
			se.dec.decodePending(t)
		} else if t := s.cfg.Environments[name.V]; t != nil {
			se.dec.decodePending(t)
		}
	}
	se.dec = nil
	s.runSelectRules()
	for i := mark; i < len(s.diags); i++ {
		if s.diags[i].Rule.Line == ruleNoSuchTarget {
			s.diags[i].ID = diag.NoSuchTarget
		}
	}
	if name := s.cfg.Bundle.Target; name != "" {
		se.res.Target, se.res.TargetMeta = s.cfg.Targets[name], s.root.TargetsMeta[name]
		se.dropTargets()
	}
	return se.since(mark)
}

// dropTargets takes the targets out of the tree, as the old loader does once one is selected: they
// are not part of the configuration a command prints.
func (se *Session) dropTargets() {
	cfg := se.s.cfg
	se.dropped = true
	se.targets, se.environments = cfg.Targets, cfg.Environments
	cfg.Targets, cfg.Environments = nil, nil
}

// Init runs the rules of the initialize phase on the tree of the selected target.
func (se *Session) Init(in InitInputs) Diagnostics {
	if se.done >= 3 {
		panic("engine: Init runs once")
	}
	s := se.s
	if s.failed() {
		return nil
	}
	if se.done != 2 {
		panic("engine: Init runs after Select")
	}
	se.done = 3
	mark := len(s.diags)
	s.in.Command, s.in.Vars, s.in.Flags = in.Command, in.Vars, in.Flags
	s.in.Host, s.in.User, s.in.Git, s.in.Lookup = in.Host, in.User, in.Git, in.Lookup
	// The reference to the name and the target is looked for in the text as written: the rules
	// resolve it.
	written := s.cfg.Workspace.RootPath
	se.res.RootPathIsNameTargetScoped = written == "" || strings.HasSuffix(strings.TrimSuffix(written, "/"), nameTargetSuffix)
	if se.dropped {
		s.cfg.Targets, s.cfg.Environments = se.targets, se.environments
	}
	// the old pipeline sets the current user just before Initialize, not during the load: the calls
	// start here, and the tree takes the user where a rule first reads it
	s.startEffects(in)
	defer s.stopEffects()
	s.foldKeyedLists()
	s.runRules()
	if !s.failed() {
		s.resolveVolumePathRefs()
	}
	s.ensureUser()
	s.ensureGit()
	se.res.Git, se.res.GitErr = s.in.Git, s.eff.gitErr
	if se.dropped {
		se.dropTargets()
	}
	se.res.Facts = s.facts
	if at := s.eff.abortAt; at > 0 {
		// an error before the current user was needed: Go has stopped there
		s.diags = s.diags[:at]
		se.stopAt(StopEntry, at)
		return se.since(mark)
	}
	if point := stopPoint(s.diags[mark:]); point != StopNone {
		se.stopAt(point, mark)
		return se.since(mark)
	}
	s.nativePaths()
	if !s.failed() {
		if root := s.let_sync_root(); root.Ok {
			se.res.SyncRootPath = filepath.FromSlash(root.V)
		}
	}
	return se.since(mark)
}

// Check runs the checks of the config that Init left, which Go runs after every other step of the
// initialize phase: the required fields and the enum values of the schema (validate.Required and
// validate.Enum). It does nothing after an error, and it runs once, after Init.
func (se *Session) Check() Diagnostics {
	s := se.s
	if s.failed() {
		return nil
	}
	if se.done != 3 {
		panic("engine: Check runs once, after Init")
	}
	se.done = 4
	mark := len(s.diags)
	s.runFinalRules()
	return se.since(mark)
}

// stopPoint is the first stop point at which a rule reported an error, or StopNone (spec G5).
func stopPoint(diags Diagnostics) Stop {
	point := StopNone
	for _, d := range diags {
		if d.Severity == diag.Error && d.Rule.Stop != StopNone && d.Rule.Stop != StopLast && (point == StopNone || d.Rule.Stop < point) {
			point = d.Rule.Stop
		}
	}
	return point
}

// stopAt ends the initialize phase at a stop point, where a rule of the first steps of Go's
// Initialize reported an error (spec G5). The diagnostics of the phase are those of the rules marked
// for the point or an earlier one. The tree is the tree of the target selection, which is loaded
// again since the rules wrote into this one, with what Go has written by then: from StopUser on the
// current user, bundle.git and sync as the rules made them, at StopRoot the workspace root too.
func (se *Session) stopAt(point Stop, mark int) {
	s := se.s
	kept := s.diags[:mark:mark]
	for _, d := range s.diags[mark:] {
		if d.Rule.Stop != StopNone && d.Rule.Stop <= point {
			kept = append(kept, d)
		}
	}
	s.diags = kept
	fresh, _ := Open(s.ctx, s.dir, OpenInputs{Env: s.in.Env, CLIVersion: s.in.CLIVersion})
	if fresh.loadErr || fresh.s.failed() {
		return
	}
	fresh.Select(SelectInputs{Target: s.in.Target})
	if fresh.s.failed() {
		return
	}
	// The meta of the new tree goes into the tables of this load, which hold the same entries in the
	// same order and after them those of the rules, so the metas taken over below stay valid.
	was, wasRoot := *s.cfg, *s.root
	*s.cfg = *fresh.s.cfg
	s.meta.Root = fresh.s.meta.Root
	s.root = s.meta.Root
	se.targets, se.environments = fresh.targets, fresh.environments
	se.res.Target, se.res.TargetMeta = fresh.res.Target, fresh.res.TargetMeta
	if point < StopUser {
		return
	}
	cfg, root := s.cfg, s.root
	cfg.Bundle.Git, cfg.Sync, cfg.Workspace.CurrentUser = was.Bundle.Git, was.Sync, was.Workspace.CurrentUser
	root.F[fRoot_Sync], root.SyncMeta = wasRoot.F[fRoot_Sync], wasRoot.SyncMeta
	if wb := wasRoot.BundleMeta; wb != nil {
		if root.BundleMeta == nil {
			root.BundleMeta = &BundleMeta{}
		}
		root.BundleMeta.F[fBundle_Git], root.BundleMeta.GitMeta = wb.F[fBundle_Git], wb.GitMeta
	}
	if ww := wasRoot.WorkspaceMeta; ww != nil {
		if root.WorkspaceMeta == nil {
			root.WorkspaceMeta = &WorkspaceMeta{}
		}
		wm := root.WorkspaceMeta
		wm.F[fWorkspace_CurrentUser], wm.CurrentUserMeta = ww.F[fWorkspace_CurrentUser], ww.CurrentUserMeta
		if point >= StopRoot {
			cfg.Workspace.RootPath, wm.F[fWorkspace_RootPath] = was.Workspace.RootPath, ww.F[fWorkspace_RootPath]
		}
	}
}

// DecodeTargets decodes the resources of every target. Open leaves them to Select, which decodes
// those of the target it selects; Result and a caller that reads the resources of the targets
// through Config before a target is selected call this first.
func (se *Session) DecodeTargets() {
	if se.dec == nil {
		return
	}
	for t := range se.dec.pending {
		se.dec.decodePending(t)
	}
}

// Config is the typed tree as the last stage left it.
func (se *Session) Config() *config.Root { return se.s.cfg }

// Diagnostics are the diagnostics of every stage so far, in the order they were reported.
func (se *Session) Diagnostics() Diagnostics { return se.since(0) }

// Failed reports whether a stage reported an error. The later stages do nothing then.
func (se *Session) Failed() bool { return se.s.failed() }

// Result is the outcome of the stages that ran. Its tree is whole: asked for between Open and
// Select, it has the resources of every target (DecodeTargets). A caller that selects a target
// without asking in between pays for the resources of that target only.
func (se *Session) Result() Result {
	se.DecodeTargets()
	return se.res
}
