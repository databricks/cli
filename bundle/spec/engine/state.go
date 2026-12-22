package engine

import (
	"context"
	"strings"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/spec/rt"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/databricks-sdk-go/service/iam"
)

// Inputs are the values the rules read from outside the files: the command line, the environment
// and the effects of the spec (§6). The engine makes no call of its own; the caller gives both the
// old pipeline and the engine the same values.
type Inputs struct {
	// Target is --target, or "" when not given.
	Target string
	// Command is the CLI command being run (validate, deploy, destroy, summary, unbind, ...): the spec's
	// command(). "" when the caller runs the phases outside a command.
	Command string
	// Vars are the --var k=v flags.
	Vars []string
	// Flags are the other flags a rule reads, by name, when given: cluster-id, compute-id.
	Flags map[string]string
	// Env is the process environment the engine reads (DATABRICKS_*, BUNDLE_VAR_*).
	Env map[string]string
	// Host is the effect host: the workspace host the SDK resolves for this run (the file's
	// workspace.host, else DATABRICKS_HOST, else the profile), as the config carries it after
	// URL normalization. Its cloud picks the tag charset (spec §12 tag_key). "" when none.
	Host string
	// User is the effect user: the current user as the workspace reports it. nil when unknown.
	User *iam.User
	// Git is the effect git: the repository of the bundle root. nil when the folder is not in one.
	Git *GitInfo
	// Lookup is the effect behind a variable with a lookup. nil when the caller has no workspace:
	// such a variable then has no value.
	Lookup LookupFunc
	// ScriptExit is the effect proc: the exit status of a script hook by its name (preinit,
	// postinit), the spec's script_exit(hook). nil when the caller runs no hook.
	ScriptExit map[string]int
	// CLIVersion is the version of the CLI of this run, the spec's cli_version(). "" is the version
	// of the build.
	CLIVersion string
}

// state is what the generated rules run on: the typed tree and its meta, the inputs and the
// diagnostics. The rules mutate cfg in place; a diagnostic is added at the location of the value.
type state struct {
	// ctx is the context of the load, for the functions of the CLI that log.
	ctx  context.Context
	cfg  *config.Root
	meta *Meta
	root *RootMeta
	in   Inputs
	dir  string // the folder of the bundle root file
	// sep is the path separator of the machine the paths come from; 0 is this machine's. A test sets
	// it to feed the paths of another OS through the rules.
	sep   rune
	diags Diagnostics
	// The state of reference resolution (refs.go): the queue of updates of one round, the path of
	// the value the walkers are at, the errors and the warnings of the round, the error of the lookup
	// in progress, and the start of a chain of keys.
	refUpd     []func()
	refPath    []pathPart
	refErrs    []refError
	refWarns   Diagnostics
	refFailure refError
	refSeen    []string
	// refDropList is the list whose elements the round last dropped, and refDrops how many.
	refDropList string
	refDrops    int
	// refSite is set while the walkers list the strings that hold a reference (refSites).
	refSite func(text string)
	// refVolumes is set during the rounds that resolve only the references to the path of a volume.
	refVolumes bool
	// ran marks the nodes that run once, on demand or in their turn (gen/strata.go).
	ran [onceNodes]bool
	// lets are the kept values of the lets, ver the count of the rule writes under each field of the
	// root, and epoch the count of the changes that are not placed (gen/lets.go).
	lets  letValues
	ver   [len(RootMeta{}.F)]uint32
	epoch uint64
	// pre are the lists kept as they were before the rewrite of their field (gen/access.go, @resolved).
	pre preValues
	// keys are the sorted keys of the maps the nodes loop over, one per map at a fixed path.
	keys [keyCaches]keyCache
	// targetComputeID is where each target wrote the old name compute_id (step_compute_id.go).
	targetComputeID map[string]Pos
	// facts are what the rules found for the telemetry of the command (Result.Facts).
	facts Facts
	// targetRefKeys are the resources of the targets whose key holds a reference (step_keys.go).
	targetRefKeys []refKey
	// ovr is the variable overrides file of the selected target (step_variables.go).
	ovr overrides
	// addedArtifact is set when stepPythonArtifact added the artifact of a wheel project.
	addedArtifact bool
	// perm is the state of the permission steps (step_permissions.go).
	perm permChain
	// order is the list of positions a step sorts (step_jobs.go), reused from one list to the next.
	order []int
	// eff are the effect calls of Init (effects.go).
	eff effects
}

// keyCache is the sorted keys of a map and the sizes of the map and of its meta when they were
// listed. The generated rules add entries to a map and never remove one, so the keys hold while the
// sizes do; after a step, which may do both, the caches are dropped. The list is shared: a reader
// does not change it.
type keyCache struct {
	keys  []string
	n, nm int
}

// letMemo is the kept value of a let: v is good while the counts of what the let reads add up to
// stamp (gen/lets.go).
type letMemo[T any] struct {
	ok    bool
	stamp uint64
	v     rt.Opt[T]
}

// preList is a list of strings as it was before the rewrite of its field, with the metas of its
// elements; saved is false until the node of the field has kept it.
type preList struct {
	saved bool
	v     rt.Opt[[]string]
	m     []FieldMeta
}

// env reads an environment variable: absent when it is not set.
func (s *state) env(name string) rt.Opt[string] {
	v, ok := s.in.Env[name]
	return rt.Opt[string]{V: v, Ok: ok}
}

// flag reads a command line flag by name: the target, or a flag of the command (InitInputs.Flags).
// The repeated var flag is read by the step of the variables.
func (s *state) flag(name string) rt.Opt[string] {
	if name == "target" {
		return rt.Opt[string]{V: s.in.Target, Ok: s.in.Target != ""}
	}
	v, ok := s.in.Flags[name]
	return rt.Opt[string]{V: v, Ok: ok}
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

// report adds a diagnostic for a rule. The location is pos, or without one the place of the value
// at the path, when a file wrote one there: the old mutators ask the tree for the location of the
// path they report.
func (s *state) report(rule Rule, sev diag.Severity, summary string, pos Pos, parts ...any) {
	node := pathOf(parts)
	d := Diagnostic{Severity: sev, Summary: summary, Paths: []*structpath.PathNode{node}, Rule: rule}
	if pos.Line > 0 {
		file, line, col := s.meta.Loc(pos)
		d.Locations = []diag.Location{{File: file, Line: line, Column: col}}
	} else if node != nil {
		// a diagnostic of the whole bundle has no place
		d.Locations = s.meta.Locate(node)
	}
	if rule.NoPath {
		d.Paths = nil
	}
	if rule.NoLocation {
		d.Locations = nil
	}
	if rule.Detail != "" && !strings.Contains(rule.Detail, "\x00") {
		d.Detail = rule.Detail
	}
	s.diags = append(s.diags, d)
}

// detail gives the diagnostic reported last its detail: the paragraph Go prints below the summary
// and the location.
func (s *state) detail(text string) {
	s.diags[len(s.diags)-1].Detail = text
}

// reportAt is report for a diagnostic whose location is the first place of the value at another
// path than the one it is reported at, or none when at is empty.
func (s *state) reportAt(rule Rule, sev diag.Severity, summary string, at []any, parts ...any) {
	s.report(rule, sev, summary, Pos{}, parts...)
	d := &s.diags[len(s.diags)-1]
	d.Locations = nil
	if len(at) == 0 {
		return
	}
	if locs := s.meta.Locate(pathOf(at)); len(locs) > 0 {
		d.Locations = locs[:1]
	}
}

// pathOf is the path of a field from its parts: a string is a field name or a map key, an int the
// index of an element.
func pathOf(parts []any) *structpath.PathNode {
	var node *structpath.PathNode
	for _, p := range parts {
		switch p := p.(type) {
		case string:
			// a key that is not a field name is written in brackets, as Go writes the path
			node = structpath.NewStringKey(node, p)
		case int:
			node = structpath.NewIndex(node, p)
		default:
			panic("a path part is a field name or an element index")
		}
	}
	return node
}

// fieldPath is the spec's field: the path of a field as text.
func fieldPath(parts ...any) string {
	return pathOf(parts).String()
}
