package main

import (
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/databricks/cli/bundle/spec/dspec"
)

// sliceNodes are the node patterns this skeleton compiles, after expansion (see expandHeader). A
// header that names none of them is skipped and counted. workspace.current_user is not here: the
// engine sets the current user from its input, and the rules read it through meField.
var sliceNodes = []string{
	"bundle.target",
	"bundle.environment",
	"bundle.mode",
	"bundle.cluster_id",
	"bundle",
	"workspace",
	"resources",
	"sync",
	"presets",
	"workspace.sync_mode",
	"workspace.root_path",
	"workspace.file_path",
	"workspace.artifact_path",
	"workspace.resource_path",
	"workspace.state_path",
	"presets.name_prefix",
	"presets.jobs_max_concurrent_runs",
	"presets.trigger_pause_status",
	"variables.*.value",
	"resources.jobs.*.name",
	"resources.jobs.*.max_concurrent_runs",
	"resources.jobs.*.queue",
	"resources.jobs.*.schedule.pause_status",
	"resources.jobs.*.continuous.pause_status",
	"resources.jobs.*.trigger.pause_status",
}

// handBuiltin is a spec function or let the engine implements in Go, because its body needs a
// construct this skeleton does not compile: a list of pairs folded into a map (var_flag), the file
// and folder lookups of the bundle root, and the sync root, which needs the provenance of the sync
// paths (in_ws). Each one is named in the report.
type handBuiltin struct{ method, ty string }

var handBuiltins = map[string]handBuiltin{
	"var_flag":       {"s.varFlag", "any"},
	"overrides_file": {"s.overridesFile", "any"},
	"bundle_root":    {"s.bundleRoot", "string"},
	"in_ws":          {"s.inWorkspace", "bool"},
}

// compiler turns the rules of the slice into Go. It inlines lets and functions at the AST level, so
// the output has only accessors (get, has, ref, set, keys) and one helper per macro.
type compiler struct {
	schema    *Schema
	emit      *emitter
	lets      map[string]dspec.Def
	funcs     map[string]dspec.Def
	known     map[string]bool
	methods   []string
	getters   map[string]string
	emitted   map[string]bool
	usedNames map[string]bool
	regexps   map[string]string
	regOrd    []string
	nextID    int
	// reads are the shapes of the paths the node being compiled reads, for ordering. refReads are
	// the values a reference in the node may name: a soft edge, dropped when it would close a cycle.
	reads    map[string]bool
	refReads map[string]bool
	// sawMerge is set by a compiled target merge, so its node is a stage-target node.
	sawMerge bool
}

// val is a compiled expression: a Go expression of type rt.Opt[ty] (scalar), or a path into the
// tree, possibly under a condition, or the list of a path's keys.
type val struct {
	opt  string
	ty   string
	path *ppath
	cond string
	keys bool
	null bool
}

// ppath is a path from the root: field and key segments. leaf is the scalar field it ends at.
type ppath struct {
	segs []pseg
	unit *Unit
	leaf *Field
}

type pseg struct {
	field *Field
	owner *Unit
	key   string
	isKey bool
}

// shape is the static part of a path: JSON names, with "*" for each key.
func (p *ppath) shape() string {
	var parts []string
	for _, s := range p.segs {
		if s.isKey {
			parts = append(parts, "*")
		} else {
			parts = append(parts, s.field.JSON)
		}
	}
	return strings.Join(parts, ".")
}

// keyArgs are the Go key expressions of the path, in order.
func (p *ppath) keyArgs() []string {
	var out []string
	for _, s := range p.segs {
		if s.isKey {
			out = append(out, s.key)
		}
	}
	return out
}

// nodeRules groups the executable rules of one node pattern, in file order.
type nodeRules struct {
	pattern string
	rules   []dspec.Result
	// merge is true for a node that merges the selected target into the tree (stage target).
	merge bool
	reads map[string]bool
	// refReads are the soft reads of references (see compiler.refReads)
	refReads map[string]bool
}

// expandHeader turns a header of the spec into the node patterns it names. Relative headers of the
// resources section ("jobs.*.x") get their root, a type wildcard becomes the slice's type, and braces
// expand as a list.
func expandHeader(h string) []string {
	h = strings.TrimSpace(h)
	if i := strings.Index(h, " : "); i >= 0 {
		h = h[:i]
	}
	h = strings.ReplaceAll(h, "†", "")
	var out []string
	for _, alt := range expandBraces(h) {
		for p := range strings.SplitSeq(alt, ",") {
			p = strings.TrimSpace(p)
			if p == "" {
				continue
			}
			if strings.HasPrefix(p, "jobs.") {
				p = "resources." + p
			}
			if after, ok := strings.CutPrefix(p, "resources.*.*."); ok {
				p = "resources.jobs.*." + after
			}
			out = append(out, p)
		}
	}
	return out
}

var braceRE = regexp.MustCompile(`\{([^{}]*)\}`)

// expandBraces expands the first brace group of a header into its alternatives, recursively.
func expandBraces(h string) []string {
	loc := braceRE.FindStringSubmatchIndex(h)
	if loc == nil {
		return []string{h}
	}
	var out []string
	for alt := range strings.SplitSeq(h[loc[2]:loc[3]], ",") {
		out = append(out, expandBraces(h[:loc[0]]+strings.TrimSpace(alt)+h[loc[1]:])...)
	}
	return out
}

// skipLines are executable rules of a slice node that this skeleton does not compile, by spec line,
// with the reason. They are counted in the generator's output.
var skipLines = map[int]string{
	335: "permissions.exists: a macro over the root permissions list (a list of objects) is not compiled",
	365: "origin(.): the provenance of a variable value (flag, env, file) is not modeled",
	366: "origin(.): the provenance of a variable value is not modeled",
}

// selectRules groups the executable rules by slice node. Rules outside the slice and rules of kinds
// this skeleton does not compile (alias, expand, fill) are counted, not compiled.
func selectRules(results []dspec.Result) (nodes []*nodeRules, skipped int) {
	byPattern := map[string]*nodeRules{}
	for _, r := range results {
		if r.Status != dspec.X || r.Rule.Kind == "let" || r.Rule.Field == "" || r.Rule.Kind == "alias" || r.Rule.Kind == "expand" || r.Rule.Kind == "fill" {
			skipped++
			continue
		}
		if _, skip := skipLines[r.Rule.Line]; skip || isDeferredSkip(r.Rule.Text) {
			// deferred: skip queues the check for plan time, when the value is known
			skipped++
			continue
		}
		matched := false
		for _, pat := range expandHeader(r.Rule.Field) {
			if !contains(sliceNodes, pat) {
				continue
			}
			matched = true
			n := byPattern[pat]
			if n == nil {
				n = &nodeRules{pattern: pat}
				byPattern[pat] = n
				nodes = append(nodes, n)
			}
			n.rules = append(n.rules, r)
		}
		if !matched {
			skipped++
		}
	}
	return nodes, skipped
}

func contains(xs []string, s string) bool {
	return slices.Contains(xs, s)
}

func newCompiler(spec *dspec.File, s *Schema, e *emitter) *compiler {
	c := &compiler{
		schema: s, emit: e, lets: map[string]dspec.Def{}, funcs: map[string]dspec.Def{}, known: map[string]bool{},
		getters: map[string]string{}, emitted: map[string]bool{}, usedNames: map[string]bool{}, regexps: map[string]string{},
	}
	for _, d := range spec.Lets {
		c.lets[d.Name] = d
	}
	for _, d := range spec.Funcs {
		c.funcs[d.Name] = d
		c.known[d.Name] = true
	}
	return c
}

// emitRules compiles the slice and returns the body of gen_rules.go.
func emitRules(spec *dspec.File, s *Schema, e *emitter) (string, error) {
	results := dspec.Classify(spec)
	nodes, skipped := selectRules(results)
	c := newCompiler(spec, s, e)
	var bodies []string
	for _, n := range nodes {
		c.reads = map[string]bool{}
		c.refReads = map[string]bool{}
		c.sawMerge = false
		body, err := c.compileNode(n)
		if err != nil {
			return "", fmt.Errorf("node %s: %w", n.pattern, err)
		}
		n.merge = c.sawMerge
		n.reads = c.reads
		n.refReads = c.refReads
		bodies = append(bodies, body)
	}
	ordered, err := orderNodes(nodes)
	if err != nil {
		return "", err
	}
	fmt.Printf("rules: %d nodes compiled, %d rules skipped (outside the slice, English, alias, expand or fill)\n", len(nodes), skipped)
	// The target stage is the prefix of the order that ends at the last target merge: the state
	// after target selection. The init stage runs the rest.
	cut := -1
	for i, n := range ordered {
		if n.merge {
			cut = i
		}
	}
	var sb strings.Builder
	sb.WriteString("// runTargetRules runs the nodes up to the target merge, in dependency order (stage target).\n")
	sb.WriteString("func (s *state) runTargetRules() {\n")
	writeRuleCalls(&sb, c, ordered[:cut+1])
	sb.WriteString("}\n\n")
	sb.WriteString("// runRules runs the rest of the nodes, after the target stage (stage init). A node over a map runs once per key.\n")
	sb.WriteString("func (s *state) runRules() {\n\ts.runTargetRules()\n")
	writeRuleCalls(&sb, c, ordered[cut+1:])
	sb.WriteString("}\n\n")
	for _, b := range bodies {
		sb.WriteString(b)
	}
	sb.WriteString(c.refLookupFunc())
	for _, m := range c.methods {
		sb.WriteString(m)
	}
	for _, name := range c.regOrd {
		fmt.Fprintf(&sb, "var %s = sync.OnceValue(func() *regexp.Regexp { return regexp.MustCompile(%s) })\n\n", name, c.regexps[name])
	}
	return sb.String(), nil
}

// writeRuleCalls writes one call per node, looping over the keys of a node over a map.
func writeRuleCalls(sb *strings.Builder, c *compiler, nodes []*nodeRules) {
	for _, n := range nodes {
		call := "s.rule_" + ident(n.pattern)
		keys := strings.Count(n.pattern, "*")
		if keys == 0 {
			fmt.Fprintf(sb, "\t%s()\n", call)
			continue
		}
		fmt.Fprintf(sb, "\tfor _, k0 := range %s.V {\n", keysCallFor(n, c))
		fmt.Fprintf(sb, "\t\t%s(rt.Some(k0))\n\t}\n", call)
	}
}

// keysCallFor is the call that lists the keys a wildcard node loops over: the keys of its map.
func keysCallFor(n *nodeRules, c *compiler) string {
	path, _, err := c.nodePath(n.pattern)
	if err != nil {
		panic(err)
	}
	// the map is the field before the node's key slot: resources.jobs for resources.jobs.*.name
	keyAt := -1
	for i, s := range path.segs {
		if s.isKey {
			keyAt = i
			break
		}
	}
	mapPath := &ppath{segs: path.segs[:keyAt]}
	return c.keysFunc(mapPath) + "(" + strings.Join(mapPath.keyArgs(), ", ") + ")"
}

// ident makes a Go identifier from a node pattern.
func ident(p string) string {
	r := strings.NewReplacer(".", "_", "*", "x")
	return r.Replace(p)
}

// orderNodes orders the nodes by what they read: a node runs after the nodes of the paths its rules
// read. A cycle is a generate-time error.
func orderNodes(nodes []*nodeRules) ([]*nodeRules, error) {
	byPattern := map[string]*nodeRules{}
	for _, n := range nodes {
		byPattern[n.pattern] = n
	}
	// A read depends on the most specific node that owns the path it reads: the longest node pattern
	// that is the path or one of its parents. Less specific nodes would make a cycle with their parts.
	owner := func(shape string) string {
		best := ""
		for _, other := range nodes {
			if (shape == other.pattern || strings.HasPrefix(shape, other.pattern+".")) && len(other.pattern) > len(best) {
				best = other.pattern
			}
		}
		return best
	}
	deps := map[string][]string{}
	for _, n := range nodes {
		set := map[string]bool{}
		for shape := range n.reads {
			if o := owner(shape); o != "" && o != n.pattern {
				set[o] = true
			}
		}
		var ds []string
		for d := range set {
			ds = append(ds, d)
		}
		sort.Strings(ds)
		deps[n.pattern] = ds
	}
	// A merge copies a target's object into the root's, so it runs before the nodes under that object.
	// The merge's own inputs (bundle.target) are not made to wait for it.
	var merges []*nodeRules
	for _, n := range nodes {
		for _, r := range n.rules {
			if strings.Contains(r.Rule.Text, "merge(.") {
				merges = append(merges, n)
				break
			}
		}
	}
	var reach func(from, to string, seen map[string]bool) bool
	reach = func(from, to string, seen map[string]bool) bool {
		if from == to {
			return true
		}
		if seen[from] {
			return false
		}
		seen[from] = true
		for _, d := range deps[from] {
			if reach(d, to, seen) {
				return true
			}
		}
		return false
	}
	for _, n := range nodes {
		for _, m := range merges {
			under := n.pattern == m.pattern || strings.HasPrefix(n.pattern, m.pattern+".")
			if under && m.pattern != n.pattern && !reach(m.pattern, n.pattern, map[string]bool{}) {
				deps[n.pattern] = append(deps[n.pattern], m.pattern)
			}
		}
	}
	for _, n := range nodes {
		for shape := range n.refReads {
			if o := owner(shape); o != "" && o != n.pattern && !reach(o, n.pattern, map[string]bool{}) {
				deps[n.pattern] = append(deps[n.pattern], o)
			}
		}
	}
	var out []*nodeRules
	done := map[string]bool{}
	visiting := map[string]bool{}
	var visit func(name string) error
	visit = func(name string) error {
		if done[name] {
			return nil
		}
		if visiting[name] {
			return fmt.Errorf("cycle between rules through %s", name)
		}
		visiting[name] = true
		for _, d := range deps[name] {
			if err := visit(d); err != nil {
				return err
			}
		}
		visiting[name] = false
		done[name] = true
		out = append(out, byPattern[name])
		return nil
	}
	for _, n := range nodes {
		if err := visit(n.pattern); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// isDeferredSkip is whether a rule (any of its lines) says deferred: skip.
func isDeferredSkip(text string) bool {
	for l := range strings.SplitSeq(text, "\n") {
		if dspec.Deferred(l) == "skip" {
			return true
		}
	}
	return false
}
