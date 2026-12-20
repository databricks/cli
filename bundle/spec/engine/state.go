package engine

import (
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/spec/rt"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/structs/structpath"
)

// Inputs are the values the rules read from outside the files: the command line, the
// environment and the current user. The engine never calls an API for the user.
type Inputs struct {
	// Target is --target, or "" when not given.
	Target string
	// Vars are the --var k=v flags.
	Vars []string
	// Env is the process environment the engine reads (DATABRICKS_*, BUNDLE_VAR_*).
	Env map[string]string
	// User is the current user, with its user name and display name (the fields of config.User).
	User *config.User
	// BundleRoot is the folder that holds the root bundle file.
	BundleRoot string
}

// state is what the generated rules run on: the typed tree and its meta, the inputs and the
// diagnostics. The rules mutate cfg in place; a diagnostic is added at the location of the value.
type state struct {
	cfg   *config.Root
	meta  *Meta
	root  *RootMeta
	in    Inputs
	diags diag.Diagnostics
}

// env reads an environment variable: absent when it is not set.
func (s *state) env(name string) rt.Opt[string] {
	v, ok := s.in.Env[name]
	return rt.Opt[string]{V: v, Ok: ok}
}

// flag reads a command line flag by name: the target, or the repeated var flag.
func (s *state) flag(name string) rt.Opt[string] {
	if name == "target" && s.in.Target != "" {
		return rt.Some(s.in.Target)
	}
	return rt.Opt[string]{}
}

// failed reports whether an error has been reported: the old pipeline stops at the first one.
func (s *state) failed() bool {
	for _, d := range s.diags {
		if d.Severity == diag.Error {
			return true
		}
	}
	return false
}

// report adds a diagnostic for a rule. The location is the value's, when it was written.
func (s *state) report(sev diag.Severity, summary string, pos Pos, parts ...string) {
	var node *structpath.PathNode
	for _, p := range parts {
		node = structpath.NewDotString(node, p)
	}
	d := diag.Diagnostic{Severity: sev, Summary: summary, Paths: []*structpath.PathNode{node}}
	if pos.Line > 0 {
		file, line, col := s.meta.Loc(pos)
		d.Locations = []diag.Location{{File: file, Line: line, Column: col}}
	}
	s.diags = append(s.diags, d)
}
