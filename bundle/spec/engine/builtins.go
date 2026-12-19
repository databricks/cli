package engine

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"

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
	b, err := os.ReadFile(filepath.Join(s.in.BundleRoot, ".databricks", "bundle", target, "variable-overrides.json"))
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

// bundleRoot is the folder that holds the root bundle file, as the caller gave it.
func (s *state) bundleRoot() rt.Opt[string] {
	return rt.Some(s.in.BundleRoot)
}

// inWorkspace is in_ws. It is false here: the sync root it also needs is not modeled, and the
// engine does not run on a Databricks runtime.
func (s *state) inWorkspace() rt.Opt[bool] {
	return rt.Bool(false)
}

// meField reads a field of the current user: user_name and display_name from the input, and the
// short name and the domain name derived from them (spec short_name and domain_name, ASCII only).
func (s *state) meField(name string) rt.Opt[string] {
	if s.in.User == nil || s.in.User.User == nil {
		return rt.Opt[string]{}
	}
	switch name {
	case "user_name":
		return rt.Some(s.in.User.UserName)
	case "display_name":
		return rt.Some(s.in.User.DisplayName)
	case "short_name":
		return rt.Some(shortName(s.in.User.UserName))
	case "domain_friendly_name":
		return rt.Some(strings.ToLower(nonAlnum.ReplaceAllString(shortName(s.in.User.UserName), "-")))
	}
	return rt.Opt[string]{}
}

var (
	nonAlnum       = regexp.MustCompile(`[^a-zA-Z0-9]`)
	nonAlnumOrSign = regexp.MustCompile(`[^a-zA-Z0-9]+`)
)

// shortName is short_name(u): the user name before its "@", snake cased.
func shortName(user string) string {
	name, _, _ := strings.Cut(user, "@")
	name = strings.ToLower(nonAlnumOrSign.ReplaceAllString(name, "_"))
	return strings.Trim(name, "_")
}

// keyText is a map key of a path, for a diagnostic.
func keyText(k rt.Opt[string]) string {
	return k.V
}

// setCurrentUser writes the current user into the tree, as the workspace.current_user rule does.
func (s *state) setCurrentUser() {
	if s.in.User == nil {
		return
	}
	s.cfg.Workspace.CurrentUser = s.in.User
}
