package engine

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/spec/rt"
)

// These are the spec functions and lets the generator hands over (see handBuiltins in the
// generator). Each one is a hand-written version of a spec body the skeleton does not compile.

// varFlag is var_flag(key): the value of a --var k=v flag, the text after its first "=".
func (s *state) varFlag(key rt.Opt[string]) rt.Opt[any] {
	if !key.Ok {
		return rt.Opt[any]{}
	}
	for _, kv := range s.in.Vars {
		k, v, ok := strings.Cut(kv, "=")
		if ok && k == key.V {
			return rt.Some(any(v))
		}
	}
	return rt.Opt[any]{}
}

// overridesFile is overrides_file: the JSON object in .databricks/bundle/<target>/variable-overrides.json,
// absent when the file is missing. A value that is not a JSON object is not checked here.
func (s *state) overridesFile() rt.Opt[any] {
	target := s.cfg.Bundle.Target
	if target == "" {
		return rt.Opt[any]{}
	}
	b, err := os.ReadFile(filepath.Join(s.dir, ".databricks", "bundle", target, "variable-overrides.json"))
	if err != nil {
		return rt.Opt[any]{}
	}
	dec := json.NewDecoder(strings.NewReader(string(b)))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return rt.Opt[any]{}
	}
	return rt.Some(v)
}

// inWorkspace is in_ws. It is false here: the sync root it also needs is not modeled, and the
// engine does not run on a Databricks runtime.
func (s *state) inWorkspace() rt.Opt[bool] {
	return rt.Bool(false)
}

// bundleRoot is bundle_root: the folder that holds the root bundle file, as the caller gave it.
func (s *state) bundleRoot() rt.Opt[string] {
	return rt.Some(s.dir)
}

// keyText is a map key of a path, for a diagnostic.
func keyText(k rt.Opt[string]) string {
	return k.V
}

// setCurrentUser writes the effect user into the tree, as the old pipeline sets it before Initialize.
// The fields the rules read are marked as written, so the accessors see them; the short names are
// not copied: the rules of workspace.current_user derive them from the effect.
func (s *state) setCurrentUser() {
	if s.in.User == nil {
		s.cfg.Workspace.CurrentUser = nil
		return
	}
	s.cfg.Workspace.CurrentUser = &config.User{User: s.in.User}
	if s.root.WorkspaceMeta == nil {
		s.root.WorkspaceMeta = &WorkspaceMeta{}
	}
	um := &UserMeta{Self: FieldMeta{Pres: Set}}
	if s.in.User.UserName != "" {
		um.F[fUser_UserName].Pres = Set
	}
	if s.in.User.DisplayName != "" {
		um.F[fUser_DisplayName].Pres = Set
	}
	s.root.WorkspaceMeta.CurrentUserMeta = um
}
