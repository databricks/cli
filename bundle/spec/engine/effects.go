package engine

import (
	"context"
	"maps"
	"slices"

	"github.com/databricks/cli/bundle/spec/rt"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/databricks-sdk-go/service/iam"
)

// GitInfo is the effect git: the repository the bundle root is in, as git reports it. Its fields
// are "" when unknown. Branch is the branch checked out now; a user value for bundle.git.branch wins
// over it in the config, but not in the actual branch.
type GitInfo struct {
	// Worktree is the root of the worktree.
	Worktree  string
	Branch    string
	Commit    string
	OriginURL string
}

// hostValue is the effect host (spec `host`): the resolved workspace host, absent when unknown.
func (s *state) hostValue() rt.Opt[string] {
	return nonEmpty(s.in.Host)
}

// userField is a field of the effect user (spec `user`). Its fields are read here, and every
// derived value is a rule of the spec.
func (s *state) userField(name string) rt.Opt[string] {
	s.ensureUser()
	if s.in.User == nil {
		return rt.Opt[string]{}
	}
	switch name {
	case "user_name":
		return nonEmpty(s.in.User.UserName)
	case "display_name":
		return nonEmpty(s.in.User.DisplayName)
	}
	return rt.Opt[string]{}
}

// gitField is a field of the effect git (spec `git`).
func (s *state) gitField(name string) rt.Opt[string] {
	s.ensureGit()
	if s.in.Git == nil {
		return rt.Opt[string]{}
	}
	switch name {
	case "worktree":
		return nonEmpty(s.slash(s.in.Git.Worktree))
	case "branch":
		return nonEmpty(s.in.Git.Branch)
	case "commit":
		return nonEmpty(s.in.Git.Commit)
	case "origin_url":
		return nonEmpty(s.in.Git.OriginURL)
	}
	return rt.Opt[string]{}
}

// nonEmpty is a value that is written: "" is absent, as the JSON of the old config omits it.
func nonEmpty(v string) rt.Opt[string] {
	if v == "" {
		return rt.Opt[string]{}
	}
	return rt.Some(v)
}

// CurrentUserFunc is the effect user: the current user as the workspace reports it. The command
// gives a call of the SCIM Me API with its workspace client; a test gives a fake.
type CurrentUserFunc func(ctx context.Context) (*iam.User, error)

// GitFunc is the effect git: the repository of the bundle root, nil when the folder is in none. An
// error is reported as warnings, as Go's LoadGitDetails does, and the bundle has no git details.
type GitFunc func(ctx context.Context) (*GitInfo, error)

// The effects run in parallel with the rules and with each other; the rules stay sequential. An
// effect is a future: launching it starts one goroutine for its call and returns, and reading the
// result blocks only until it has arrived. Each one is launched where its request is final, and
// awaited where a rule first reads its result:
//
//   - the current user and the git details need nothing of the tree: they start with Init. The user
//     is awaited by the first read of workspace.current_user or of the effect user (ensureUser), the
//     git details by the first read of the effect git (ensureGit), and both by the end of Init.
//   - a lookup needs its names and whether the variable has a value from the command line or the
//     environment. The lookups whose names hold no reference are final at the start of Init too:
//     they start then, in one pass over the variables. stepLookupVariables starts the others once
//     their names are resolved (a name may refer to the current user), then awaits all of them.
//
// A goroutine only fills its own future. A result enters the tree only at an await, on the
// goroutine of the rules, in the order of the rules, and the errors are reported there in the
// order they always were (by variable key), so the result does not depend on the order in which the
// calls complete. A configuration error that Go finds before it asks the workspace (a rule with
// stop: entry) means the result is not needed: the await does not wait, and the calls are
// cancelled when Init returns.

// future is the result of an effect call that runs on its own goroutine.
type future[T any] struct {
	done chan struct{}
	v    T
	err  error
}

// launch starts f(ctx) on a goroutine.
func launch[T any](ctx context.Context, f func(context.Context) (T, error)) *future[T] {
	fu := &future[T]{done: make(chan struct{})}
	go func() {
		defer close(fu.done)
		fu.v, fu.err = f(ctx)
	}()
	return fu
}

// await is the result of the call, once it has arrived.
func (f *future[T]) await() (T, error) {
	<-f.done
	return f.v, f.err
}

// effects is the state of the effect calls of one Init.
type effects struct {
	ctx    context.Context
	cancel context.CancelFunc
	// mark is the first diagnostic of Init: a configuration error is one from there on.
	mark int
	user *future[*iam.User]
	// userSet is set once the tree has the current user (or never will: a file wrote it, or the
	// call was not awaited).
	userSet bool
	git     *future[*GitInfo]
	gitSet  bool
	// lookups are the lookups started, by variable key.
	lookups map[string]*future[string]
	// gitErr is the error of the git call, for Result.
	gitErr error
	// abortAt is set when the user was not awaited because of an error: the diagnostics up to it
	// are those of the phase. 0 is not set.
	abortAt int
}

// startEffects launches the effects whose requests are final before any rule runs.
func (s *state) startEffects(in InitInputs) {
	e := &s.eff
	e.ctx, e.cancel = context.WithCancel(s.ctx)
	e.mark = len(s.diags)
	if in.CurrentUser != nil && in.User == nil && !s.fileWroteUser() {
		e.user = launch(e.ctx, func(ctx context.Context) (*iam.User, error) { return in.CurrentUser(ctx) })
	} else {
		// a value given, or no call: the tree takes it before the rules, as it always did
		s.ensureUser()
	}
	if in.GitDetails != nil && in.Git == nil {
		e.git = launch(e.ctx, func(ctx context.Context) (*GitInfo, error) { return in.GitDetails(ctx) })
	} else {
		e.gitSet = true
	}
	for _, k := range slices.Sorted(maps.Keys(s.cfg.Variables)) {
		if l := s.cfg.Variables[k]; l != nil && l.Lookup != nil && s.lookupFinal(k) {
			s.launchLookup(k)
		}
	}
}

// stopEffects cancels the calls that are still running: their results are not read.
func (s *state) stopEffects() {
	if s.eff.cancel != nil {
		s.eff.cancel()
	}
}

// configErrorBeforeEffects reports whether a rule reported an error before the result of an
// effect is read: Go stops at its first error, so it would not have made the call, and its result
// is not waited for.
func (s *state) configErrorBeforeEffects() bool {
	for _, d := range s.diags[s.eff.mark:] {
		if d.Severity == diag.Error {
			return true
		}
	}
	return false
}

// fileWroteUser reports whether a file wrote the current user: it is the current user as it
// stands, and the workspace is not asked (bundle/config/mutator/populate_current_user.go).
func (s *state) fileWroteUser() bool {
	wm := s.root.WorkspaceMeta
	return wm != nil && wm.CurrentUserMeta != nil && s.cfg.Workspace.CurrentUser != nil
}

// ensureUser awaits the current user, if it was launched, and puts it into the tree. A call that
// fails is Go's error of PopulateCurrentUser, which ends the phase before anything is written.
func (s *state) ensureUser() {
	e := &s.eff
	if e.userSet {
		return
	}
	e.userSet = true
	if e.user != nil {
		if s.configErrorBeforeEffects() {
			// Go ends at the error, before it asks for the user: the phase ends here (Init cuts
			// what the rules report after this point and goes back to the tree of the selection)
			e.cancel()
			s.in.User = nil
			e.abortAt = len(s.diags)
		} else if u, err := e.user.await(); err != nil {
			// Go's PopulateCurrentUser fails, and the phase ends with it (diag.FromErr)
			s.diags = append(s.diags, Diagnostic{Diagnostic: diag.Diagnostic{Severity: diag.Error, Summary: err.Error()}})
			e.abortAt = len(s.diags)
		} else {
			s.in.User = u
		}
	}
	s.setCurrentUser()
}

// ensureGit awaits the git details, if they were launched. An error is a warning per line of it,
// as Go's (diag.WarningFromErr), and no details.
func (s *state) ensureGit() {
	e := &s.eff
	if e.gitSet {
		return
	}
	e.gitSet = true
	if s.configErrorBeforeEffects() {
		e.cancel()
		return
	}
	g, err := e.git.await()
	if err != nil {
		e.gitErr = err
		for _, d := range diag.WarningFromErr(err) {
			s.diags = append(s.diags, Diagnostic{Diagnostic: d})
		}
		return
	}
	s.in.Git = g
}

// lookupFinal reports whether the request of the lookup of variable k is final: the variable gets
// its value from it (no value written, none from --var or the environment), it names exactly one
// object, and its names hold no reference.
func (s *state) lookupFinal(k string) bool {
	v := s.cfg.Variables[k]
	if vm := s.root.VariablesMeta[k]; vm != nil && vm.F[fVariable_Value].Pres() != Absent || v.Value != nil {
		return false
	}
	if s.varFlag(rt.Some(k)).Ok || s.env("BUNDLE_VAR_"+k).Ok || lookupFields(v.Lookup) != 1 {
		return false
	}
	for _, p := range lookupNames(v.Lookup) {
		if rt.HasRefText(*p) {
			return false
		}
	}
	return true
}

// launchLookup starts the lookup of variable k, unless there is no effect or it was started.
func (s *state) launchLookup(k string) {
	if s.in.Lookup == nil {
		return
	}
	if _, ok := s.eff.lookups[k]; ok {
		return
	}
	if s.eff.lookups == nil {
		s.eff.lookups = map[string]*future[string]{}
	}
	l, lookup := s.cfg.Variables[k].Lookup, s.in.Lookup
	s.eff.lookups[k] = launch(s.eff.ctx, func(ctx context.Context) (string, error) { return lookup(ctx, l) })
}
