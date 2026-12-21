package main

import (
	"fmt"
	"maps"
	"reflect"
	"regexp"
	"slices"
	"strings"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/spec/dspec"
)

// sliceNodes are the node patterns this skeleton compiles, after expansion (see expandHeader). A
// header that names none of them is skipped and counted. The engine copies the effect user into
// workspace.current_user at init; the rules derive its short names from the effect.
var sliceNodes = []string{
	"targets",
	"include",
	"include[*]",
	"bundle.target",
	"bundle.environment",
	"bundle.mode",
	"bundle.cluster_id",
	"bundle.engine",
	"bundle.terraform",
	"bundle.name",
	"bundle.databricks_cli_version",
	"bundle",
	"resources.dashboards.*.parent_path",
	"resources.genie_spaces.*.parent_path",
	"resources.genie_agents.*.parent_path",
	"sync.paths",
	"sync.include",
	"sync.exclude",
	"bundle.git.branch",
	"bundle.git.commit",
	"bundle.git.origin_url",
	"bundle.git.actual_branch",
	"bundle.git.bundle_root_path",
	"workspace",
	"workspace.current_user.short_name",
	"workspace.current_user.domain_friendly_name",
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
	"presets.tags",
	"resources.clusters.*.custom_tags",
	"resources.instance_pools.*.custom_tags",
	"resources.jobs.*.tags",
	"resources.pipelines.*.tags",
	"resources.models.*.tags",

	// group 2: local paths (translate_paths.go). The list elements (tasks, libraries, environments) are
	// element slots; the † header names the same paths under for_each_task.task.
	"resources.jobs.*.tasks[*].notebook_task.notebook_path",
	"resources.jobs.*.tasks[*].for_each_task.task.notebook_task.notebook_path",
	"resources.pipelines.*.libraries[*].notebook.path",
	"resources.jobs.*.tasks[*].spark_python_task.python_file",
	"resources.jobs.*.tasks[*].for_each_task.task.spark_python_task.python_file",
	"resources.jobs.*.tasks[*].sql_task.file.path",
	"resources.jobs.*.tasks[*].for_each_task.task.sql_task.file.path",
	"resources.jobs.*.tasks[*].alert_task.workspace_path",
	"resources.jobs.*.tasks[*].for_each_task.task.alert_task.workspace_path",
	"resources.jobs.*.tasks[*].libraries[*].requirements",
	"resources.jobs.*.tasks[*].for_each_task.task.libraries[*].requirements",
	"resources.jobs.*.tasks[*].libraries[*].whl",
	"resources.jobs.*.tasks[*].for_each_task.task.libraries[*].whl",
	"resources.jobs.*.tasks[*].libraries[*].jar",
	"resources.jobs.*.tasks[*].for_each_task.task.libraries[*].jar",
	"resources.jobs.*.tasks[*].dbt_task.project_directory",
	"resources.jobs.*.tasks[*].for_each_task.task.dbt_task.project_directory",
	"resources.pipelines.*.libraries[*].file.path",
	"resources.pipelines.*.libraries[*].glob.include",
	"resources.pipelines.*.testing.sources[*].glob.include",
	"resources.jobs.*.environments[*].spec.project_environment",
	"resources.jobs.*.environments[*].spec.dependencies[*]",
	"resources.pipelines.*.environment.dependencies[*]",
	"resources.pipelines.*.testing.environment.dependencies[*]",

	// group 2: scalar local paths (translate_paths.go)
	"resources.apps.*.source_code_path",
	"resources.apps.*.thumbnail_path",
	"resources.pipelines.*.root_path",
	"resources.dashboards.*.file_path",
	"resources.alerts.*.file_path",
	"artifacts.*.path",
	"resources.volumes.*.volume_path",
	"resources.dashboards.*.serialized_dashboard",
	"resources.genie_spaces.*.serialized_space",
	"resources.experiments.*.tags",
	"experimental.immutable_folder",
	"presets.source_linked_deployment",
	"presets.jobs_max_concurrent_runs",
	"presets.trigger_pause_status",
	"variables.*.value",
	"variables.*.default",

	"resources.jobs.*.name",
	"resources.jobs.*.max_concurrent_runs",
	"resources.jobs.*.queue",
	"resources.jobs.*.schedule.pause_status",
	"resources.jobs.*.continuous.pause_status",
	"resources.jobs.*.trigger.pause_status",

	// group 4: managed job and pipeline fields, and the defaults of the other resource types
	"resources.jobs.*.deployment",
	"resources.jobs.*.format",
	"resources.jobs.*.edit_mode",
	"resources.pipelines.*.edition",
	"resources.pipelines.*.channel",
	"resources.pipelines.*.deployment",
	"resources.sql_warehouses.*.auto_stop_mins",
	"resources.sql_warehouses.*.enable_photon",
	"resources.sql_warehouses.*.max_num_clusters",
	"resources.sql_warehouses.*.spot_instance_policy",
	"resources.clusters.*.autotermination_minutes",
	"resources.volumes.*.volume_type",
	"resources.apps.*.description",
	"resources.dashboards.*.embed_credentials",
	"bundle.deployment.lock.enabled",

	// group 7: presets and the development defaults of pipelines and jobs
	"presets.pipelines_development",
	"resources.pipelines.*.development",
	"resources.pipelines.*.continuous",
	"resources.jobs.*.schedule",
	"resources.jobs.*.continuous",
	"resources.jobs.*.trigger",
	"resources.*.*.name",
	"resources.*.*.display_name",
	"resources.*.*.title",
	"resources.*.*.cluster_name",
	"resources.*.*.instance_pool_name",

	// the source of a task of a job with a git source (Go resource_mutator.go defaults)
	"resources.jobs.*.tasks[*].dbt_task.source",
	"resources.jobs.*.tasks[*].for_each_task.task.dbt_task.source",
	"resources.jobs.*.tasks[*].gen_ai_compute_task.source",
	"resources.jobs.*.tasks[*].for_each_task.task.gen_ai_compute_task.source",
	"resources.jobs.*.tasks[*].notebook_task.source",
	"resources.jobs.*.tasks[*].for_each_task.task.notebook_task.source",
	"resources.jobs.*.tasks[*].spark_python_task.source",
	"resources.jobs.*.tasks[*].for_each_task.task.spark_python_task.source",
	"resources.jobs.*.tasks[*].sql_task.file.source",
	"resources.jobs.*.tasks[*].for_each_task.task.sql_task.file.source",

	// the cluster override (Go override_compute.go)
	"resources.jobs.*.tasks[*].existing_cluster_id",
	"resources.jobs.*.tasks[*].for_each_task.task.existing_cluster_id",
	"resources.jobs.*.tasks[*].new_cluster",
	"resources.jobs.*.tasks[*].for_each_task.task.new_cluster",
	// the single node warning (Go validate/single_node_cluster.go): the clusters of the tasks are
	// the two new_cluster nodes above
	"resources.clusters.*",
	"resources.jobs.*.job_clusters[*].new_cluster",
	"resources.pipelines.*.clusters[*]",
	"resources.jobs.*.tasks[*].job_cluster_key",
	"resources.jobs.*.tasks[*].for_each_task.task.job_cluster_key",
	"resources.jobs.*.tasks[*].environment_key",
	"resources.jobs.*.tasks[*].for_each_task.task.environment_key",

	// checks and defaults that need nothing the skeleton does not have: parent paths, schedules of
	// monitors, managed ids, the fields of authentication, and the checks of single resource types
	"resources.alerts.*.parent_path",
	"resources.quality_monitors.*.schedule",
	"resources.data_quality_monitors.*.data_profiling_config.schedule",
	"resources.secret_scopes.*.permissions[*]",
	"resources.dashboards.*",
	"resources.genie_spaces.*",
	"resources.sql_warehouses.*",
	"resources.jobs.*.deployment.deployment_id",
	"resources.pipelines.*.deployment.deployment_id",
	"resources.jobs.*.deployment.version_id",
	"resources.pipelines.*.deployment.version_id",
	"resources.apps.*.config.env[*]",
	"resources.model_serving_endpoints.*.config.served_entities",
	"experimental.python_wheel_wrapper",
	"resources.cluster_policies.*.definition",
	"resources.job_runs.*.idempotency_token",
	"resources.job_runs.*.resolved_job_id",
	"workspace.host",
	"workspace.profile",
	"workspace.auth_type",
	"workspace.metadata_service_url",
	"workspace.client_id",
	"workspace.google_service_account",
	"workspace.azure_workspace_resource_id",
	"workspace.azure_client_id",
	"workspace.azure_tenant_id",
	"workspace.azure_environment",
	"workspace.azure_login_app_id",
	"workspace.account_id",
	"workspace.workspace_id",

	// the key of an element of a keyed list
	"resources.jobs.*.tasks[*]",
	"resources.jobs.*.job_clusters[*]",
	"resources.jobs.*.parameters[*]",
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
	"res_ref":        {"s.resRef", "string"},
	"satisfies":      {"s.satisfies", "bool"},
	"cli_version":    {"s.cliVersion", "string"},
	"cli_is_dev":     {"s.cliIsDev", "bool"},
	"command":        {"s.command", "string"},
}

// compiler turns the rules of the slice into Go. It inlines lets and functions at the AST level, so
// the output has only accessors (get, has, ref, set, keys) and one helper per macro.
type compiler struct {
	schema *Schema
	// severalNodes is set while a rule whose header names several nodes is compiled.
	severalNodes bool
	emit         *emitter
	lets         map[string]dspec.Def
	funcs        map[string]dspec.Def
	known        map[string]bool
	methods      []string
	getters      map[string]string
	emitted      map[string]bool
	usedNames    map[string]bool
	regexps      map[string]string
	regOrd       []string
	nextID       int
	// closedLets are the lets by name, compiled as a method or not (lets.go); letFields are the
	// fields of state.lets of the ones that are.
	closedLets map[string]*closedLet
	letFields  []string
	// preLists are the lists read with @resolved that their node keeps (genPreList): the field of
	// state.pre by the shape of the path.
	preLists map[string]string
	// keyCaches counts the maps whose sorted keys the state keeps (genKeys).
	keyCaches int
	// helpers are the helper methods of expressions, by their parameters and body (see helper).
	helpers map[string]string
	// reads are the shapes of the paths the node being compiled reads, for ordering. refReads are
	// the values a reference in the node may name: a soft edge, dropped when it would close a cycle.
	reads    map[string]bool
	refReads map[string]bool
	// preReads are the shapes read before their field's xform (@resolved), see noteRead.
	preReads map[string]bool
	// strReads are the string leaves the node reads through a getter, by shape (see strata.go).
	strReads map[string]*ppath
	// once numbers the nodes that run once, by pattern (see strata.go).
	once map[string]int
	// defaultSet is set while a default's value is written: Go writes a default through the typed
	// struct access, which lists an omitempty field with an empty value in ForceSendFields. Other
	// rules assign the field directly, so their sets do not list it.
	defaultSet bool
	// inputSet is set while the value of an input rule is written: it is the input of a field
	// the files wrote (genSet).
	inputSet bool
	// phase is the phase of the node being compiled.
	phase string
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
	// effect is the name of an effect value ("user", "git"): its fields are read through the
	// engine's effect accessors, and it is never a path in the tree.
	effect string
	// elemMeta is the Go expression of the meta of a list element that keeps its location, for file_of.
	elemMeta string
	// raw is the Go bool expression of a boolean that is always set (rawBool), or "".
	raw string
}

// ppath is a path from the root: field and key segments. leaf is the scalar field it ends at.
type ppath struct {
	// pre is set for a path read with @resolved: its value is the one before its field's own xform.
	pre bool
	// user is set for a path read with @userconfig: the value counts only when a file wrote it, with a
	// location (Go's Locations() test). A rule write leaves the value without a location.
	user bool
	segs []pseg
	unit *Unit
	leaf *Field
}

// pseg is one segment of a path: a field, a map key, or an element of the list the previous field
// names (isIdx; its key is the slot's Go name, an int).
type pseg struct {
	field *Field
	owner *Unit
	key   string
	isKey bool
	isIdx bool
}

// shape is the static part of a path: JSON names, with "*" for each key and "[*]" for each element.
func (p *ppath) shape() string {
	var parts []string
	for _, s := range p.segs {
		switch {
		case s.isKey:
			parts = append(parts, "*")
		case s.isIdx:
			parts = append(parts, "[*]")
		default:
			parts = append(parts, s.field.JSON)
		}
	}
	return strings.Join(parts, ".")
}

// keyArgs are the Go slot expressions of the path, in order: a map key or an element index. A path
// under an anchor of the node passes the anchor's entry in place of the slots that lead to it.
func (p *ppath) keyArgs() []string {
	var out []string
	segs := p.segs
	if a := anchorOf(p); a != nil {
		out = append(out, a.c, a.m)
		segs = segs[len(a.segs):]
	}
	for _, s := range segs {
		if s.isKey || s.isIdx {
			out = append(out, s.key)
		}
	}
	return out
}

// Phases of a node, in the order the old pipeline runs them: load (DefaultMutators: the files are
// complete, and the defaults that do not depend on the selected target), select (SelectTarget: the
// merge of the target and what reads it), and post (Initialize). A pattern has one node per phase.
const (
	phaseLoad   = "load"
	phaseSelect = "select"
	phasePost   = "post"
	// phaseFinal is the steps that check the config the others left: they run at the end of Init,
	// when no error was reported (runFinalRules).
	phaseFinal = "final"
)

// nodeRules groups the executable rules of one node pattern, in file order.
type nodeRules struct {
	pattern string
	phase   string
	rules   []dspec.Result
	reads   map[string]bool
	// refReads are the soft reads of references (see compiler.refReads)
	refReads map[string]bool
	// preReads are the shapes read before their field's xform (@resolved), see noteRead.
	preReads map[string]bool
	// strReads are the string leaves the node reads (see compiler.strReads)
	strReads map[string]*ppath
	// step is set for a hand-written step (steps.go); stepReads and writes are the patterns it
	// declares to read and to write.
	step      *stepDecl
	stepReads []string
	writes    []string
	before    []string
}

// expandHeader turns a header of the spec into the node patterns it names. Relative headers of the
// resources section ("jobs.*.x") get their root, a type wildcard becomes the slice's type, and braces
// expand as a list.
// resourceGroups are the resource groups (config.Resources fields by JSON name), set by emitRules.
var resourceGroups = map[string]bool{}

// groupUnits are the element structs of the resource groups, by group name, set by emitRules. A
// header "resources.*.*.f" names field f of every group whose elements have it (a type wildcard).
var groupUnits = map[string]*Unit{}

// groupOf splits a resource pattern "resources.<group>.<rest>" into its group and rest, or "" when the
// pattern is not one.
func groupOf(pat string) (group, rest string) {
	after, ok := strings.CutPrefix(pat, "resources.")
	if !ok {
		return "", ""
	}
	group, rest, ok = strings.Cut(after, ".")
	if !ok || !resourceGroups[group] {
		return "", ""
	}
	return group, rest
}

// inSlice reports whether a node pattern is in sliceNodes, either by its name or as an expansion of a
// type wildcard ("resources.*.*.f" lists every group with f).
func inSlice(pat string) bool {
	if contains(sliceNodes, pat) {
		return true
	}
	if _, rest := groupOf(pat); rest != "" {
		return contains(sliceNodes, "resources.*.*."+strings.TrimPrefix(rest, "*."))
	}
	return false
}

func expandHeader(h string) []string {
	h = strings.TrimSpace(h)
	if i := strings.Index(h, " : "); i >= 0 {
		h = h[:i]
	}
	var out []string
	for _, alt := range expandBraces(h) {
		for p := range strings.SplitSeq(alt, ",") {
			p = strings.TrimSpace(p)
			if p == "" {
				continue
			}
			// "†" marks a path that also applies under for_each_task.task (a job's task, Go's
			// for-each task). Both locations are patterns of their own.
			pats := []string{p}
			if before, after, ok := strings.Cut(p, "†"); ok {
				pats = []string{before + after, before + ".for_each_task.task" + after}
			}
			for _, q := range pats {
				// a brace group inside an alternative expands the whole header once per name, so the
				// other alternatives come back each time: a pattern is named once
				for _, e := range expandPattern(q) {
					if !slices.Contains(out, e) {
						out = append(out, e)
					}
				}
			}
		}
	}
	return out
}

// expandPattern is one header alternative with its resource prefix and type wildcard expanded.
func expandPattern(p string) []string {
	// the spec writes a resource group without its "resources." prefix, as the bundle YAML nests it
	if first, _, _ := strings.Cut(p, "."); resourceGroups[first] {
		p = "resources." + p
	}
	after, ok := strings.CutPrefix(p, "resources.*.*.")
	if !ok {
		return []string{p}
	}
	var out []string
	for _, g := range slices.Sorted(maps.Keys(groupUnits)) {
		first, _, _ := strings.Cut(strings.TrimSuffix(after, "[*]"), ".")
		if fieldByJSON(groupUnits[g], first) != nil {
			out = append(out, "resources."+g+".*."+after)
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

// skipTexts are executable rules of a slice node that this skeleton does not compile, by a text the
// rule contains, with the reason. They are counted in the generator's output. Matching the text
// keeps the table valid when the spec's line numbers move.
var skipTexts = []struct{ text, reason string }{
	{"permissions.exists(p, p.group_name", "permissions.exists: a macro over the root permissions list (a list of objects) is not compiled"},
	{"is_present(environments@userconfig)", "both environments and targets set: checked by runAliases, with the alias fold of environments"},
	{"glob_in(bundle_root, .) == match_entry", "Δ41 W: list equality of the two match lists is not compiled; a literal name with glob characters is not reported"},
	{"!has_ref(read(", "has_ref of a file's content (an alert file with a reference) is not compiled"},
	{"file_resources(f)", "R: the resources an included file defines (file_resources) need the files decoded per kind; not compiled"},
}

// skipReason is the reason a rule's text is not compiled, or "" when it is.
func skipReason(text string) string {
	for _, sk := range skipTexts {
		if strings.Contains(text, sk.text) {
			return sk.reason
		}
	}
	return ""
}

// selectFields are the fields Go sets in SelectTarget, wherever they are written (bundle.target and
// bundle.environment are set only when the target exists).
var selectFields = map[string]bool{
	"bundle.target":      true,
	"bundle.environment": true,
	"bundle.mode":        true,
	"bundle.cluster_id":  true,
}

// initRules are the select fields whose rules, except the input rule, are of the initialize phase:
// the cluster of the bundle is set from the flag of the command, which is given after the target
// is selected, and checked in Go's OverrideCompute.
var initRules = map[string]bool{
	"bundle.cluster_id": true,
}

// selectText is a rule that reads the selected target, so it runs in the select phase.
var selectText = []string{"merge(.", "tgt", "target_name", "bundle.target"}

// inputSection is the spec's INPUT section and its "### input" subsection, by line: the rules there
// run before the target is selected (spec §3 and §8 input).
func inputSection(src string) func(line int) bool {
	type span struct{ from, to int }
	var spans []span
	open := 0
	for i, l := range strings.Split(src, "\n") {
		n := i + 1
		switch {
		case strings.HasPrefix(l, "## 3 "):
			open = n
		case strings.HasPrefix(l, "## 4 ") && open > 0:
			spans = append(spans, span{open, n})
			open = 0
		case strings.HasPrefix(l, "### input"):
			open = n
		case strings.HasPrefix(l, "### ") && open > 0:
			spans = append(spans, span{open, n})
			open = 0
		}
	}
	return func(line int) bool {
		for _, sp := range spans {
			if line >= sp.from && line < sp.to {
				return true
			}
		}
		return false
	}
}

// compiledLines are the spec lines of the rules selectRules puts in a node.
var compiledLines = map[int]bool{}

// compiledPatterns are the node patterns each rule is compiled for, by spec line. coverageOf and
// ownedBody are the rule coverage and the body of gen_owned.go, set by emitRules.
var (
	compiledPatterns = map[int][]string{}
	coverageOf       *coverage
	ownedBody        string
)

// selectRules groups the executable rules by slice node. Rules outside the slice and rules of kinds
// this skeleton does not compile (alias, expand, fill) are counted, not compiled.
func selectRules(results []dspec.Result, inInput func(int) bool) (nodes []*nodeRules, skipped int) {
	byPattern := map[string]*nodeRules{}
	for _, r := range results {
		if r.Status != dspec.X || r.Rule.Kind == "let" || r.Rule.Field == "" || r.Rule.Kind == "alias" || r.Rule.Kind == "expand" {
			skipped++
			continue
		}
		if dspec.Phase(r.Rule.Text) != "" {
			// a rule of a later phase (plan, validate) is outside this engine
			skipped++
			continue
		}
		if skipReason(r.Rule.Text) != "" {
			skipped++
			continue
		}
		pre := r.Rule.Kind == "input" || inInput(r.Rule.Line)
		matched := false
		for _, pat := range expandHeader(r.Rule.Field) {
			if !inSlice(pat) {
				continue
			}
			matched = true
			phase := phasePost
			switch {
			case selectFields[pat] && (!initRules[pat] || pre) || pre && textHasAny(r.Rule.Text, selectText):
				phase = phaseSelect
			case pre:
				phase = phaseLoad
			}
			key := pat + "|" + phase
			n := byPattern[key]
			if n == nil {
				n = &nodeRules{pattern: pat, phase: phase}
				byPattern[key] = n
				nodes = append(nodes, n)
			}
			n.rules = append(n.rules, r)
			compiledPatterns[r.Rule.Line] = append(compiledPatterns[r.Rule.Line], pat)
		}
		if !matched {
			skipped++
		} else {
			compiledLines[r.Rule.Line] = true
		}
	}
	return nodes, skipped
}

func textHasAny(text string, subs []string) bool {
	for _, s := range subs {
		if strings.Contains(text, s) {
			return true
		}
	}
	return false
}

func contains(xs []string, s string) bool {
	return slices.Contains(xs, s)
}

func newCompiler(spec *dspec.File, s *Schema, e *emitter) *compiler {
	c := &compiler{
		schema: s, emit: e, lets: map[string]dspec.Def{}, funcs: map[string]dspec.Def{}, known: map[string]bool{},
		getters: map[string]string{}, emitted: map[string]bool{}, usedNames: map[string]bool{}, regexps: map[string]string{},
		preLists: map[string]string{}, closedLets: map[string]*closedLet{},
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

// emitRules compiles the slice and returns the body of gen_rules.go. The pre-target nodes run in
// runTargetRules (stage target: the state after target selection), the rest in runRules (stage init).
func emitRules(spec *dspec.File, src string, s *Schema, e *emitter) (string, error) {
	resourceGroups = map[string]bool{}
	groupUnits = map[string]*Unit{}
	rt := reflect.TypeFor[config.Resources]()
	for f := range rt.Fields() {
		if key := jsonKey(f); key != "" {
			resourceGroups[key] = true
		}
	}
	for _, f := range s.Units["config.Root"].Fields {
		if f.JSON != "resources" || f.Unit == nil {
			continue
		}
		for _, g := range f.Unit.Fields {
			if g.Kind == KMap && g.Elem != nil && g.Elem.Unit != nil {
				groupUnits[g.JSON] = g.Elem.Unit
			}
		}
	}
	results := dspec.Classify(spec)
	nodes, skipped := selectRules(results, inputSection(src))
	c := newCompiler(spec, s, e)
	var bodies []string
	for _, n := range nodes {
		c.reads = map[string]bool{}
		c.refReads = map[string]bool{}
		c.preReads = map[string]bool{}
		c.strReads = map[string]*ppath{}
		c.phase = n.phase
		body, err := c.compileNode(n)
		if err != nil {
			return "", fmt.Errorf("node %s: %w", n.pattern, err)
		}
		n.reads = c.reads
		n.refReads = c.refReads
		n.preReads = c.preReads
		n.strReads = c.strReads
		bodies = append(bodies, body)
	}
	for _, n := range stepNodes() {
		nodes = append(nodes, n)
		bodies = append(bodies, stepBody(n))
	}
	aliases, err := aliasStep(spec, s)
	if err != nil {
		return "", err
	}
	cov, err := cover(results, compiledPatterns)
	if err != nil {
		return "", err
	}
	coverageOf, ownedBody = cov, ownedFile(nodes, cov)
	ordered := map[string][]*nodeRules{}
	var postDeps map[string][]string
	for _, phase := range []string{phaseLoad, phaseSelect, phasePost, phaseFinal} {
		var set []*nodeRules
		for _, n := range nodes {
			if n.phase == phase {
				set = append(set, n)
			}
		}
		o, deps, err := orderNodes(set, nodes)
		if err != nil {
			return "", err
		}
		ordered[phase] = o
		if phase == phasePost {
			postDeps = deps
		}
	}
	// The post nodes run in two strata around the rounds of reference resolution (strata.go).
	early, late := c.strata(ordered[phasePost], postDeps)
	for i, n := range nodes {
		bodies[i] = c.withPrelude(n, bodies[i], early, postDeps)
	}
	fmt.Printf("rules: %d nodes compiled (load %d, select %d, post %d); %d rules compiled (distinct spec lines); %d results skipped (outside the slice, English, alias, expand, fill or lets)\n",
		len(nodes), len(ordered[phaseLoad]), len(ordered[phaseSelect]), len(ordered[phasePost]), len(compiledLines), skipped)
	var sb strings.Builder
	sb.WriteString("// runLoadRules runs the load-phase nodes (stage load), after the step that folds the old names. Like\n")
	sb.WriteString("// the old pipeline it stops at the first error.\n")
	sb.WriteString("func (s *state) runLoadRules() {\n")
	sb.WriteString("\ts.runAliases()\n\ts.epoch++\n\tif s.failed() {\n\t\treturn\n\t}\n")
	writeRuleCalls(&sb, c, ordered[phaseLoad], true)
	sb.WriteString("}\n\n")
	sb.WriteString("// runSelectRules selects the target: the nodes that read it, after the load phase (stage target).\n")
	sb.WriteString("func (s *state) runSelectRules() {\n\ts.epoch++\n")
	writeRuleCalls(&sb, c, ordered[phaseSelect], true)
	sb.WriteString("}\n\n")
	sb.WriteString("// runRules runs the rest of the nodes, after target selection (stage init). A node over a map runs once per key.\n")
	sb.WriteString("// The nodes that make the values a reference can name run first, then the rounds of reference\n")
	sb.WriteString("// resolution, then the nodes that read the resolved config.\n")
	sb.WriteString("func (s *state) runRules() {\n\ts.epoch++\n")
	writeRuleCalls(&sb, c, early, false)
	sb.WriteString("\ts.resolveRefs()\n\ts.mergeResolvedKeys()\n\ts.epoch++\n")
	// The nodes of the rules marked `stop: last` are of the steps after Go's last check: they run
	// when every other node has, and not at all after an error (spec G5).
	var rest, last []*nodeRules
	for _, n := range late {
		if slices.ContainsFunc(n.rules, func(r dspec.Result) bool { return dspec.Stop(r.Rule.Text) == "last" }) {
			last = append(last, n)
		} else {
			rest = append(rest, n)
		}
	}
	writeRuleCalls(&sb, c, rest, false)
	if len(last) > 0 {
		sb.WriteString("\tif s.failed() {\n\t\treturn\n\t}\n")
		writeRuleCalls(&sb, c, last, false)
	}
	sb.WriteString("}\n\n")
	sb.WriteString("// runFinalRules runs the steps that check the config the other nodes left, at the end of Init when\n")
	sb.WriteString("// no error was reported. Like the old pipeline they stop at the first error.\n")
	sb.WriteString("func (s *state) runFinalRules() {\n")
	writeRuleCalls(&sb, c, ordered[phaseFinal], true)
	sb.WriteString("}\n\n")
	sb.WriteString(c.ensureFunc(early))
	sb.WriteString(c.preTypes())
	sb.WriteString(c.letTypes())
	sb.WriteString(aliases)
	for _, b := range bodies {
		for shape, f := range c.preLists {
			b = strings.ReplaceAll(b, savePreMark(shape), "\ts.savePre"+f+"()\n")
		}
		sb.WriteString(savePreLine.ReplaceAllString(b, ""))
	}
	fns, err := c.stepFuncs()
	if err != nil {
		return "", err
	}
	sb.WriteString(fns)
	sb.WriteString(c.refLookupFuncs(src))
	sb.WriteString(c.refWalkers())
	sb.WriteString(c.dropEmptyWalkers())
	for _, m := range c.methods {
		sb.WriteString(m)
	}
	for _, name := range c.regOrd {
		fmt.Fprintf(&sb, "var %s = sync.OnceValue(func() *regexp.Regexp { return regexp.MustCompile(%s) })\n\n", name, c.regexps[name])
	}
	return sb.String(), nil
}

// savePreLine is a savePreMark that no read with @resolved claimed.
var savePreLine = regexp.MustCompile(`(?m)^\t//savepre .*\n`)

// fnName is the Go function of a node: rule_<phase>_<pattern>, or rule_<pattern> after selection.
func fnName(n *nodeRules) string {
	if n.phase == phasePost {
		return "rule_" + ident(n.pattern)
	}
	return "rule_" + n.phase + "_" + ident(n.pattern)
}

// writeRuleCalls writes one call per node, looping over the keys of a node over a map.
// stopOnError makes the calls stop at the first error (the pre-target phase).
func writeRuleCalls(sb *strings.Builder, c *compiler, nodes []*nodeRules, stopOnError bool) {
	stop := func(indent string) {
		if stopOnError {
			fmt.Fprintf(sb, "%sif s.failed() {\n%s\treturn\n%s}\n", indent, indent, indent)
		}
	}
	for _, n := range nodes {
		if n.step != nil {
			// a step may add and remove entries of a map in one go, which the count does not show
			fmt.Fprintf(sb, "\ts.%s()\n\ts.keys = [keyCaches]keyCache{}\n\ts.epoch++\n", fnName(n))
			stop("\t")
			continue
		}
		call := "s." + fnName(n)
		path, slots, err := c.nodePath(n.pattern)
		if err != nil {
			panic(err)
		}
		if len(slots) == 0 {
			fmt.Fprintf(sb, "\t%s()\n", call)
			stop("\t")
			continue
		}
		c.nodeLoops(sb, path, call, stop)
	}
}

// aliasStep writes runAliases: each alias rule of a root map folds its old name into the field, as
// the first pre-target step (Go EnvironmentsToTargets). The field is set only when it is not, and an
// alias with the field both set is an error, which stops the pipeline (spec §8 targets, alias).
func aliasStep(spec *dspec.File, s *Schema) (string, error) {
	root := s.Units["config.Root"]
	var sb strings.Builder
	sb.WriteString("// runAliases folds the old names of the root into their fields (spec §8 alias), before target\n")
	sb.WriteString("// selection. Only a root map is folded, as a whole.\n")
	sb.WriteString("func (s *state) runAliases() {\n")
	for _, r := range dspec.Classify(spec) {
		if r.Rule.Kind != "alias" || strings.Contains(r.Rule.Field, ".") {
			continue
		}
		field := headerPath(r.Rule.Field)
		words := strings.Fields(dspec.SplitTail(r.Rule.Text))
		if len(words) != 1 {
			continue
		}
		alias := words[0]
		f, a := fieldByJSON(root, field), fieldByJSON(root, alias)
		if f == nil || a == nil || f.Kind != KMap || a.Kind != KMap || f.Elem == nil || a.Elem == nil || f.Elem.Unit == nil || f.Elem.Unit != a.Elem.Unit {
			// an alias of another shape (a variable, a field below the root) is not compiled: it is counted as skipped
			continue
		}
		fmt.Fprintf(&sb, "\t// spec line %d: alias %s is folded into %s when %s is not set\n", r.Rule.Line, alias, field, field)
		fmt.Fprintf(&sb, "\tif s.cfg.%s != nil {\n", a.Access)
		fmt.Fprintf(&sb, "\t\tif s.cfg.%s != nil {\n", f.Access)
		fmt.Fprintf(&sb, "\t\t\ts.report(%s, diag.Error, \"both '%s' and '%s' are specified; only '%s' should be used\", Pos{}, %q)\n\t\t\treturn\n\t\t}\n", ruleLit(r.Rule), alias, field, field, alias)
		fmt.Fprintf(&sb, "\t\ts.cfg.%s, s.meta.Root.%sMeta = s.cfg.%s, s.meta.Root.%sMeta\n", f.Access, f.Access, a.Access, a.Access)
		fmt.Fprintf(&sb, "\t\ts.cfg.%s, s.meta.Root.%sMeta = nil, nil\n", a.Access, a.Access)
		fmt.Fprintf(&sb, "\t\ts.meta.Root.F[fRoot_%s], s.meta.Root.F[fRoot_%s] = s.meta.Root.F[fRoot_%s], FieldMeta{}\n\t}\n", f.Access, a.Access, a.Access)
		// The fold is this alias rule, and its error is the check that both names are not written.
		compiledPatterns[r.Rule.Line] = append(compiledPatterns[r.Rule.Line], field)
		for _, o := range dspec.Classify(spec) {
			if o.Rule.Kind == "check" && headerPath(o.Rule.Field) == field && strings.Contains(o.Rule.Text, "is_present("+alias+"@userconfig)") {
				compiledPatterns[o.Rule.Line] = append(compiledPatterns[o.Rule.Line], field)
			}
		}
	}
	sb.WriteString("}\n\n")
	return sb.String(), nil
}

// ident makes a Go identifier from a node pattern.
func ident(p string) string {
	r := strings.NewReplacer("[*]", "_each", ".", "_", "*", "x")
	return r.Replace(p)
}

// orderNodes orders the nodes by what they read: a node runs after the nodes of the paths its rules
// read. A cycle is a generate-time error.
//
// ordering is over the nodes of one phase (set): all holds every node, so a pre-target read of a
// value that only a later phase writes is an error, not a silent gap.
func orderNodes(nodes, all []*nodeRules) ([]*nodeRules, map[string][]string, error) {
	byPattern := map[string]*nodeRules{}
	for _, n := range nodes {
		byPattern[n.pattern] = n
	}
	// A node reads only values of its own phase or an earlier one: the old pipeline has not run the
	// later phases yet. An owner is any node whose pattern is the read path or one of its parents.
	if len(nodes) > 0 && nodes[0].phase != phasePost {
		rank := phaseRank[nodes[0].phase]
		for _, n := range nodes {
			for shape := range n.reads {
				earliest := -1
				for _, other := range all {
					if (shape == other.pattern || strings.HasPrefix(shape, other.pattern+".")) && (earliest < 0 || phaseRank[other.phase] < earliest) {
						earliest = phaseRank[other.phase]
					}
				}
				if earliest > rank {
					return nil, nil, fmt.Errorf("%s rule %s reads %s, which is set in a later phase", nodes[0].phase, n.pattern, shape)
				}
			}
		}
	}
	// A read depends on the most specific node that owns the path it reads: the longest node pattern
	// that is the path or one of its parents. Less specific nodes would make a cycle with their parts.
	owner := func(shape string) string {
		best := ""
		for _, other := range nodes {
			if other.step != nil {
				// the edges of a step are added by stepDeps
				continue
			}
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
		slices.Sort(ds)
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
	// A pre-xform read is the reverse edge: the field's node waits for the reader.
	for _, n := range nodes {
		for shape := range n.preReads {
			if o := owner(shape); o != "" && o != n.pattern && !reach(n.pattern, o, map[string]bool{}) {
				deps[o] = append(deps[o], n.pattern)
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
	if err := stepDeps(nodes, deps); err != nil {
		return nil, nil, err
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
			return nil, nil, err
		}
	}
	return out, deps, nil
}

// phaseRank orders the phases: a node reads the values of its own phase and of the earlier ones.
var phaseRank = map[string]int{phaseLoad: 0, phaseSelect: 1, phasePost: 2, phaseFinal: 3}

// isDeferredSkip is whether a rule (any of its lines) says deferred: skip.
func isDeferredSkip(text string) bool {
	for l := range strings.SplitSeq(text, "\n") {
		if dspec.Deferred(l) == "skip" {
			return true
		}
	}
	return false
}
