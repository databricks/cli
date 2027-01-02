package config

import (
	"bytes"
	"errors"
	"fmt"
	"iter"
	"maps"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"

	"github.com/databricks/cli/bundle/config/loctable"
	"github.com/databricks/cli/bundle/config/reftable"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/bundle/config/variable"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/cli/libs/structs/structtag"
	"github.com/databricks/cli/libs/structs/structvar"
	"github.com/databricks/databricks-sdk-go/service/jobs"
	"go.yaml.in/yaml/v4"
)

type Script struct {
	// Content of the script to be executed.
	Content string `json:"content"`

	// Env is a map of environment variables exported when running the script.
	// Values may reference ${bundle.*}, ${workspace.*}, ${var.*} (or
	// ${variables.*}); other prefixes are rejected at validation time.
	// Use this to pass bundle configuration into a script's shell environment
	// without polluting the script content with DABs interpolation syntax.
	Env map[string]string `json:"env,omitempty"`
}

type Root struct { //nolint:recvcheck // value receivers for read-only accessors, pointer for mutators
	// refs holds the pure variable references in fields that cannot hold a string
	// (e.g. `max_retries: ${var.n}`, where the typed field is zero), keyed by path.
	refs map[string]string

	// refKeys are the keys of refs in order, for [Root.ReferencesUnder].
	refKeys *sortedRefKeys

	// locations holds the source locations of the values.
	locations *structvar.Locations

	// Where each variable value came from, and the default or lookup a target override set.
	// Kept out of the configuration so this metadata never enters the tree __locations is built from.
	variableProvenance map[string]variable.Provenance
	targetOverrides    map[string]variable.Provenance

	// inlinedReferences are the references to complex variables that the last
	// MergeTargetOverrides replaced with their values (see RestoreInlinedReferences).
	inlinedReferences []inlinedReference

	// Contains user defined variables
	Variables map[string]*variable.Variable `json:"variables,omitempty"`

	// Bundle contains details about this bundle, such as its name,
	// version of the spec (TODO), default cluster, default warehouse, etc.
	Bundle Bundle `json:"bundle,omitempty"`

	// Include specifies a list of patterns of file names to load and
	// merge into the this configuration. Only includes defined in the root
	// `databricks.yml` are processed. Defaults to an empty list.
	Include []string `json:"include,omitempty"`

	// Workspace contains details about the workspace to connect to
	// and paths in the workspace tree to use for this bundle.
	Workspace Workspace `json:"workspace,omitempty"`

	// Artifacts contains a description of all code artifacts in this bundle.
	Artifacts Artifacts `json:"artifacts,omitempty"`

	// Resources contains a description of all Databricks resources
	// to deploy in this bundle (e.g. jobs, pipelines, etc.).
	Resources Resources `json:"resources,omitempty"`

	// Targets can be used to differentiate settings and resources between
	// bundle deployment targets (e.g. development, staging, production).
	// Note that this field is set to 'nil' by the SelectTarget mutator;
	// use bundle.Bundle.Target to access the selected target configuration.
	Targets map[string]*Target `json:"targets,omitempty"`

	// DEPRECATED. Left for backward compatibility with Targets
	Environments map[string]*Target `json:"environments,omitempty"`

	// Sync section specifies options for files synchronization
	Sync Sync `json:"sync,omitempty"`

	// RunAs section allows to define an execution identity for jobs and pipelines runs
	RunAs *jobs.JobRunAs `json:"run_as,omitempty"`

	// Presets applies preset transformations throughout the bundle, e.g.
	// adding a name prefix to deployed resources.
	Presets Presets `json:"presets,omitempty"`

	Experimental *Experimental `json:"experimental,omitempty"`

	// Permissions section allows to define permissions which will be
	// applied to all resources defined in bundle
	Permissions []resources.Permission `json:"permissions,omitempty"`

	// Locations is an output-only field that holds configuration location
	// information for every path in the configuration tree.
	Locations *loctable.Locations `json:"__locations,omitempty" bundle:"internal"`

	// ReferenceTable is an output-only field that holds, for every path whose value
	// was written with a ${...} reference, the string as written (left out for
	// sensitive paths), indexed by what it references.
	ReferenceTable *reftable.References `json:"__references,omitempty" bundle:"internal"`

	Scripts map[string]Script `json:"scripts,omitempty"`

	// Python configures loading of Python code defined with 'databricks-bundles' package.
	Python Python `json:"python,omitempty"`

	// Not supported, must not be set. Placeholder to give better diagnostics in for OSS pipelines case.
	Definitions any `json:"definitions,omitempty" bundle:"internal"`
}

// loadError returns the diagnostics for the error of loading the file at path.
func loadError(path string, diags diag.Diagnostics, err error) diag.Diagnostics {
	if le, ok := errors.AsType[*structvar.LocationError](err); ok {
		return diags.Append(diag.Diagnostic{
			Severity:  diag.Error,
			Summary:   le.Summary,
			Locations: []diag.Location{le.Loc},
		})
	}
	return diags.Extend(diag.Errorf("failed to load %s: %v", filepath.ToSlash(path), err))
}

// Load loads the bundle configuration file at the specified path.
func Load(path string) (*Root, diag.Diagnostics) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, diag.FromErr(err)
	}

	return LoadFromBytes(path, raw)
}

func LoadFromBytes(path string, raw []byte) (*Root, diag.Diagnostics) {
	node, err := structvar.ParseYAML(bytes.NewReader(raw))
	if err != nil {
		return nil, diag.Errorf("failed to load %s: %v", filepath.ToSlash(path), err)
	}

	// Duplicate keys are warnings, also when loading fails below.
	diags := structvar.DuplicateKeyWarnings(path, node)

	// Report the errors of the YAML first: the rewrite below follows merge keys and aliases.
	if err := structvar.ValidateYAMLNode(path, node); err != nil {
		return nil, loadError(path, diags, err)
	}

	if targetDiags := scalarTargetsError(path, node); targetDiags.HasError() {
		return nil, diags.Extend(targetDiags)
	}

	// Rewrite configuration tree where necessary.
	node, err = rewriteShorthands(node)
	if err != nil {
		return nil, diags.Extend(diag.Errorf("failed to rewrite %s: %v", filepath.ToSlash(path), err))
	}

	var r Root
	sv, decodeDiags, err := structvar.DecodeYAMLNode(path, node, &r, nil)
	diags = diags.Extend(decodeDiags)
	if err != nil {
		return nil, loadError(path, diags, err)
	}
	// After decoding, so that .inf in a string field, which becomes "+Inf", is accepted.
	if floatDiags := NonFiniteFloatErrors(sv.View(), nil); floatDiags.HasError() {
		return nil, diags.Extend(floatDiags)
	}
	r.store(sv)
	return &r, diags
}

// LoadFromNode decodes the parsed configuration document node (nil if it is empty),
// recording the locations mapLocations returns (if not nil) instead of the locations in
// the file.
func LoadFromNode(path string, node *yaml.Node, mapLocations structvar.LocationMapper) (*Root, diag.Diagnostics, error) {
	var root Root
	sv, diags, err := structvar.DecodeYAMLNode(path, node, &root, mapLocations)
	if err != nil {
		return nil, diags, err
	}
	root.store(sv)
	return &root, diags, nil
}

// vars returns the configuration as a [structvar.StructVar]; use [Root.store] to
// keep changes made to its references and locations.
func (r *Root) vars() *structvar.StructVar {
	sv := &structvar.StructVar{Value: r, Refs: r.refs, Locations: r.locations}
	if r.refKeys != nil && reflect.ValueOf(r.refKeys.refs).UnsafePointer() == reflect.ValueOf(r.refs).UnsafePointer() {
		sv.UseSortedRefKeys(r.refKeys.get)
	}
	return sv
}

func (r *Root) store(sv *structvar.StructVar) {
	// A StructVar copies the map before it changes it, so the same map has the same keys.
	if r.refKeys == nil || reflect.ValueOf(r.refKeys.refs).UnsafePointer() != reflect.ValueOf(sv.Refs).UnsafePointer() {
		r.refKeys = newSortedRefKeys(sv.Refs)
	}
	r.refs = sv.Refs
	r.locations = sv.Locations
}

// sortedRefKeys sorts the keys of refs once, when they are first needed.
type sortedRefKeys struct {
	refs map[string]string
	get  func() []string
}

func newSortedRefKeys(refs map[string]string) *sortedRefKeys {
	return &sortedRefKeys{refs: refs, get: sync.OnceValue(func() []string { return slices.Sorted(maps.Keys(refs)) })}
}

// Initializes variables using values passed from the command line flag
// Input has to be a string of the form `foo=bar`. In this case the variable with
// name `foo` is assigned the value `bar`
func (r *Root) InitializeVariables(vars []string) error {
	for _, assignment := range vars {
		parsedVariable := strings.SplitN(assignment, "=", 2)
		if len(parsedVariable) != 2 {
			return fmt.Errorf("unexpected flag value for variable assignment: %s", assignment)
		}
		name := parsedVariable[0]
		val := parsedVariable[1]

		if _, ok := r.Variables[name]; !ok {
			return fmt.Errorf("variable %s has not been defined", name)
		}

		if r.Variables[name].IsComplex() {
			return fmt.Errorf("setting variables of complex type via --var flag is not supported: %s", name)
		}

		err := r.Variables[name].Set(val)
		if err != nil {
			return fmt.Errorf("failed to assign %s to %s: %w", val, name, err)
		}
		r.RecordVariableProvenance(name, variable.Provenance{Winner: variable.Origin{Kind: variable.OriginFlag}})
	}
	return nil
}

// Merge merges the other configurations into this one, in order.
func (r *Root) Merge(others ...*Root) error {
	for _, other := range others {
		// Files merge as written: a zero in a field that ForceSendFields cannot record
		// (e.g. `root_path: ""`) replaces the value of an earlier file.
		if err := r.MergeAt(nil, other.View().WrittenAll()); err != nil {
			return err
		}
	}
	return nil
}

var bundleGitPath = structpath.NewPath(nil, "bundle", "git")

// recordTargetOverride notes that the selected target sets the default (kind
// target_override) or the lookup (kind lookup) of varName. replaced is the base default
// the target drops; it is invalid or nil when the base has none.
func (r *Root) recordTargetOverride(varName string, kind variable.OriginKind, replaced, set structvar.View) {
	p := variable.Provenance{Winner: variable.OriginAt(kind, set)}
	if replaced.IsValid() && replaced.Kind() != structvar.KindNil {
		// Only a default written in a file has a position to report.
		if at := variable.OriginAt(variable.OriginBundleDefault, replaced); at.File != "" {
			p.ReplacedDefault = &variable.OriginLocation{File: at.File, Line: at.Line, Column: at.Column}
		}
	}
	if r.targetOverrides == nil {
		r.targetOverrides = map[string]variable.Provenance{}
	}
	r.targetOverrides[varName] = p
}

// TargetOverrideProvenance returns the provenance of the default or lookup that a target
// override set for varName, or nil when no target override set one.
func (r *Root) TargetOverrideProvenance(varName string) *variable.Provenance {
	p, ok := r.targetOverrides[varName]
	if !ok {
		return nil
	}
	return &p
}

// RecordVariableProvenance records the winning origin of the value of varName.
func (r *Root) RecordVariableProvenance(varName string, p variable.Provenance) {
	if r.variableProvenance == nil {
		r.variableProvenance = map[string]variable.Provenance{}
	}
	r.variableProvenance[varName] = p
}

// VariableProvenance returns the recorded winning origin of each variable whose value
// came from a known input. Variables with no recorded winner are absent.
func (r *Root) VariableProvenance() map[string]variable.Provenance {
	return r.variableProvenance
}

// MergeTargetOverrides merges the named target into the root configuration.
// variableValue gives a complex variable's value; it is called only when the target
// overrides a value set to a complex variable.
func (r *Root) MergeTargetOverrides(name string, variableValue VariableValueFunc) (diag.Diagnostics, error) {
	targetPath := structpath.NewPath(nil, "targets", name)
	target := r.View().Lookup(targetPath)
	if !target.IsValid() {
		return nil, fmt.Errorf("target %s not found", name)
	}

	// Confirm validity of variable overrides.
	err := validateVariableOverrides(r.Variables, r.Targets[name])
	if err != nil {
		return nil, err
	}

	// Fields that can be merged 1:1.
	fields := []string{
		"bundle",
		"workspace",
		"artifacts",
		"resources",
		"sync",
		"permissions",
		"presets",
	}

	inlined, diags, err := r.inlinedComplexVariables(target, fields, variableValue)
	if err != nil {
		return diags, err
	}

	// Check all merges first so that a failed merge leaves the configuration unchanged.
	bases, err := r.withInlined(fields, inlined)
	if err != nil {
		return diags, err
	}
	for _, f := range fields {
		if err := structvar.CheckMerge(bases[f], target.Get(f)); err != nil {
			return diags, fmt.Errorf("failed to merge target=%s field=%s: %w", name, f, err)
		}
	}
	if err := structvar.CheckMerge(r.View().Lookup(bundleGitPath), target.Get("git")); err != nil {
		return diags, err
	}
	r.inlinedReferences = nil
	for _, in := range inlined {
		if _, err := r.assignWithoutValues(in.path, in.value); err != nil {
			return diags, err
		}
		r.inlinedReferences = append(r.inlinedReferences, inlinedReference{path: in.path, ref: in.ref, inRefs: in.inRefs, locs: in.locs})
	}
	for _, f := range fields {
		if err := r.MergeAt(structpath.NewStringKey(nil, f), target.Get(f)); err != nil {
			return diags, fmt.Errorf("failed to merge target=%s field=%s: %w", name, f, err)
		}
	}

	// Merge `variables`. This field must be overwritten if set, not merged.
	if err := r.mergeTargetVariables(target, true); err != nil {
		return diags, err
	}

	// Merge `run_as`. This field must be overwritten if set, not merged.
	if v := target.Get("run_as"); v.IsValid() {
		if err := r.Assign(structpath.NewStringKey(nil, "run_as"), v); err != nil {
			return diags, err
		}
	}

	// Merge `mode`. This field must be overwritten if set, not merged.
	if v := target.Get("mode"); v.IsValid() {
		if err := r.Assign(structpath.NewPath(nil, "bundle", "mode"), v); err != nil {
			return diags, err
		}
	}

	// Merge `cluster_id`. This field must be overwritten if set, not merged.
	if v := target.Get("cluster_id"); v.IsValid() {
		if err := r.Assign(structpath.NewPath(nil, "bundle", "cluster_id"), v); err != nil {
			return diags, err
		}
	}

	// Merge `git`.
	return diags, r.MergeAt(bundleGitPath, target.Get("git"))
}

// inlinedComplexVariables returns the references to complex variables in fields that
// target overrides with a map or a sequence, with the variables' values (see
// [complexVariableInliner]). The values are those of the variables with the target's
// variable overrides. It doesn't change the configuration.
func (r *Root) inlinedComplexVariables(target structvar.View, fields []string, variableValue VariableValueFunc) ([]inlinedVariable, diag.Diagnostics, error) {
	if variableValue == nil {
		return nil, nil, nil
	}
	var variables Root
	variablesPath := structpath.NewStringKey(nil, "variables")
	if err := variables.Assign(variablesPath, r.View().Get("variables")); err != nil {
		return nil, nil, err
	}
	if err := variables.mergeTargetVariables(target, false); err != nil {
		return nil, nil, err
	}
	c := complexVariableInliner{root: r, variables: variables.View().Get("variables"), variableValue: variableValue}
	inlined, err := c.inline(target, fields)
	return inlined, c.diags, err
}

// withInlined returns the views of fields, with the inlined values in place of the
// references they replace. It doesn't change the configuration.
func (r *Root) withInlined(fields []string, inlined []inlinedVariable) (map[string]structvar.View, error) {
	bases := map[string]structvar.View{}
	var scratch Root
	for _, f := range fields {
		bases[f] = r.View().Get(f)
		path := structpath.NewStringKey(nil, f)
		copied := false
		for _, in := range inlined {
			if !in.path.HasPrefix(path) {
				continue
			}
			if !copied {
				if err := scratch.Assign(path, bases[f]); err != nil {
					return nil, err
				}
				copied = true
			}
			if _, err := scratch.assignWithoutValues(in.path, in.value); err != nil {
				return nil, err
			}
		}
		if copied {
			bases[f] = scratch.View().Get(f)
		}
	}
	return bases, nil
}

// mergeTargetVariables overwrites the variable defaults and lookups that target sets.
// With record, it records the overrides for the variables' origins.
func (r *Root) mergeTargetVariables(target structvar.View, record bool) error {
	for varName, targetVar := range target.Get("variables").MapItems() {
		varPath := structpath.NewPath(nil, "variables", varName)
		// Read the base default before it is replaced: its location is the only
		// record of the bundle default that the target override hides.
		replaced := r.View().Lookup(structpath.NewStringKey(varPath, "default"))

		if vDefault := targetVar.Get("default"); vDefault.IsValid() {
			if record {
				r.recordTargetOverride(varName, variable.OriginTargetOverride, replaced, vDefault)
			}
			if err := r.Assign(structpath.NewStringKey(varPath, "default"), vDefault); err != nil {
				return err
			}

			// If the target explicitly sets a default value, drop any lookup from the
			// root variable definition so SetVariables can assign this default.
			if err := r.Delete(structpath.NewStringKey(varPath, "lookup")); err != nil {
				return err
			}
		}

		if vLookup := targetVar.Get("lookup"); vLookup.IsValid() {
			if record {
				r.recordTargetOverride(varName, variable.OriginLookup, replaced, vLookup)
			}
			if err := r.Assign(structpath.NewStringKey(varPath, "lookup"), vLookup); err != nil {
				return err
			}

			// If the target explicitly sets a lookup, drop any default value from the
			// root variable definition so lookup resolution remains authoritative.
			if err := r.Delete(structpath.NewStringKey(varPath, "default")); err != nil {
				return err
			}
		}
	}
	return nil
}

var allowedVariableDefinitions = []([]string){
	{"default", "type", "description"},
	{"default", "type"},
	{"default", "description"},
	{"lookup", "description"},
	{"default"},
	{"lookup"},
}

// isFullVariableOverrideDef checks if a mapping with the given keys is a full syntax
// variable override. A full syntax variable override is a map with either 1 of 2 keys.
// If it's 2 keys, the keys should be "default" and "type".
// If it's 1 key, the key should be one of the following keys: "default", "lookup".
func isFullVariableOverrideDef(keys []string) bool {
	// If the map has more than 3 keys, it is not a full variable override.
	if len(keys) > 3 {
		return false
	}

	for _, allowed := range allowedVariableDefinitions {
		if len(allowed) != len(keys) {
			continue
		}

		// Check if the keys are the same.
		match := true
		for _, key := range allowed {
			if !slices.Contains(keys, key) {
				match = false
				break
			}
		}

		if match {
			return true
		}
	}

	return false
}

// dealias returns the node an alias refers to, or node itself.
func dealias(node *yaml.Node) *yaml.Node {
	for node != nil && node.Kind == yaml.AliasNode {
		node = node.Alias
	}
	return node
}

// mappingValue returns the value of key in the YAML mapping node (following aliases).
func mappingValue(node *yaml.Node, key string) *yaml.Node {
	node = dealias(node)
	if node == nil || node.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(node.Content); i += 2 {
		if node.Content[i].Value == key {
			return dealias(node.Content[i+1])
		}
	}
	return nil
}

// expandMergeKeys returns a copy of the mapping node with "<<" merge keys replaced
// by the pairs they merge in and duplicate keys dropped (the last one wins), so the pairs
// can be rewritten individually.
func expandMergeKeys(node *yaml.Node) *yaml.Node {
	var merged, explicit []*yaml.Node
	for i := 0; i+1 < len(node.Content); i += 2 {
		if node.Content[i].Value != "<<" || node.Content[i].ShortTag() != "!!merge" {
			explicit = append(explicit, node.Content[i], node.Content[i+1])
			continue
		}
		sources := []*yaml.Node{dealias(node.Content[i+1])}
		if sources[0].Kind == yaml.SequenceNode {
			sources = sources[0].Content
		}
		for _, src := range sources {
			if src = dealias(src); src.Kind == yaml.MappingNode {
				merged = append(merged, expandMergeKeys(src).Content...)
			}
		}
	}
	// Like the YAML decoder, a later merged map takes precedence over an earlier one and
	// keys set explicitly take precedence over all merged maps.
	out := *node
	out.Content = nil
	for _, kvs := range [][]*yaml.Node{merged, explicit} {
		for i := 0; i+1 < len(kvs); i += 2 {
			setMappingValue(&out, kvs[i], kvs[i+1])
		}
	}
	return &out
}

// setMappingValue replaces the value of key in the mapping node, or appends the pair.
func setMappingValue(node, key, value *yaml.Node) {
	for i := 0; i+1 < len(node.Content); i += 2 {
		if node.Content[i].Value == key.Value {
			node.Content[i+1] = value
			return
		}
	}
	node.Content = append(node.Content, key, value)
}

func mappingKeys(node *yaml.Node) []string {
	var keys []string
	for i := 0; i+1 < len(node.Content); i += 2 {
		keys = append(keys, node.Content[i].Value)
	}
	return keys
}

// mappingNode returns a mapping node with the given keys and values, at the location of at.
func mappingNode(at *yaml.Node, kvs ...any) *yaml.Node {
	out := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map", Line: at.Line, Column: at.Column}
	for i := 0; i < len(kvs); i += 2 {
		out.Content = append(out.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: kvs[i].(string)}, kvs[i+1].(*yaml.Node))
	}
	return out
}

// effectiveMapping returns the mapping node an alias or mapping node stands for, with merge
// keys expanded and duplicate keys dropped, or nil if it is not a mapping. It never changes
// node: anchors are shared with the rest of the document.
func effectiveMapping(node *yaml.Node) *yaml.Node {
	node = dealias(node)
	if node == nil || node.Kind != yaml.MappingNode {
		return nil
	}
	return expandMergeKeys(node)
}

// withMappingValue returns a copy of the mapping node with the value of key replaced.
func withMappingValue(node *yaml.Node, key string, value *yaml.Node) *yaml.Node {
	out := *node
	out.Content = append([]*yaml.Node(nil), node.Content...)
	for i := 0; i+1 < len(out.Content); i += 2 {
		if out.Content[i].Value == key {
			out.Content[i+1] = value
		}
	}
	return &out
}

// NonFiniteFloatErrors rejects infinite and NaN numbers in v, the value at path, such as
// the YAML values .inf and .nan or a string like "inf" resolved into a numeric field. JSON has
// no form for them, so a bundle holding one could not be printed with -o json or sent to the API.
func NonFiniteFloatErrors(v structvar.View, path *structpath.PathNode) diag.Diagnostics {
	var diags diag.Diagnostics
	_ = structvar.Walk(v, func(p *structpath.PathNode, v structvar.View) error {
		f, ok := v.AsFloat()
		if ok && (math.IsInf(f, 0) || math.IsNaN(f)) {
			diags = diags.Append(diag.Diagnostic{
				Severity:  diag.Error,
				Summary:   fmt.Sprintf("%v is not supported: numbers must be finite", f),
				Locations: v.Locations(),
				Paths:     []*structpath.PathNode{structpath.Join(path, p.AsSlice()...)},
			})
		}
		return nil
	})
	return diags
}

// rewriteShorthands performs lightweight rewriting of the configuration tree where we
// allow users to write a shorthand and must rewrite to the full form: the value of a
// variable in a target. It returns the rewritten tree, sharing what it did not change.
// "environments" is the deprecated name of "targets"; it is renamed only after loading,
// so its variables need the same rewrite. It keeps what normalization applied there
// before it was rewritten (legacy): only a map is rewritten, and a variables block that
// is not a map, or a map that is already a definition, is left as it is.
func rewriteShorthands(root *yaml.Node) (*yaml.Node, error) {
	top := effectiveMapping(root)
	if top == nil {
		return root, nil
	}
	changed := false
	for _, key := range []string{"targets", "environments"} {
		legacy := key == "environments"
		targets := dealias(mappingValue(top, key))
		if targets == nil || legacy && targets.Kind != yaml.MappingNode {
			continue
		}
		if err := expectContainer(targets); err != nil {
			return nil, err
		}
		rewritten, ok, err := rewriteTargets(top, targets, legacy)
		if err != nil {
			return nil, err
		}
		if ok {
			top = withMappingValue(top, key, rewritten)
			changed = true
		}
	}
	if !changed {
		return root, nil
	}
	return top, nil
}

// rewriteTargets rewrites the variables of every target in targets, a mapping of
// targets or a sequence of them, and reports whether it changed anything.
func rewriteTargets(top, targets *yaml.Node, legacy bool) (*yaml.Node, bool, error) {
	var positions []int
	switch targets.Kind {
	case yaml.MappingNode:
		targets = expandMergeKeys(targets)
		for i := 1; i < len(targets.Content); i += 2 {
			positions = append(positions, i)
		}
	case yaml.SequenceNode:
		for i := range targets.Content {
			positions = append(positions, i)
		}
	default:
		return targets, false, nil
	}
	out := *targets
	out.Content = append([]*yaml.Node(nil), targets.Content...)
	changed := false
	for _, i := range positions {
		target := effectiveMapping(out.Content[i])
		if target == nil {
			continue
		}
		vars := dealias(mappingValue(target, "variables"))
		if vars == nil || legacy && vars.Kind != yaml.MappingNode {
			continue
		}
		if err := expectContainer(vars); err != nil {
			return nil, false, err
		}
		variables := effectiveMapping(vars)
		if variables == nil {
			continue
		}
		rewritten := *variables
		rewritten.Content = append([]*yaml.Node(nil), variables.Content...)
		for j := 0; j+1 < len(rewritten.Content); j += 2 {
			if v := rewriteVariable(top, rewritten.Content[j].Value, rewritten.Content[j+1], legacy); v != nil {
				rewritten.Content[j+1] = v
			}
		}
		out.Content[i] = withMappingValue(target, "variables", &rewritten)
		changed = true
	}
	return &out, changed, nil
}

// rewriteVariable returns the full form of the override of variable name, or nil if it
// is left as it is.
func rewriteVariable(top *yaml.Node, name string, node *yaml.Node, legacy bool) *yaml.Node {
	variable := dealias(node)
	switch {
	case variable.Kind == yaml.ScalarNode && isShorthandScalar(variable):
		// Rewrite the variable to a map with a single key called "default".
		// This conforms to the variable type. Normalization back to the typed
		// configuration will convert this to a string if necessary.
		return mappingNode(variable, "default", variable)

	case variable.Kind == yaml.MappingNode || variable.Kind == yaml.SequenceNode:
		// If it's a full variable definition, leave it as is.
		if m := effectiveMapping(variable); m != nil {
			keys := mappingKeys(m)
			if isFullVariableOverrideDef(keys) || legacy && isLegacyVariableOverrideDef(keys) {
				return nil
			}
		}

		// Check if the original definition of variable has a type field.
		// If it has a type field, it means the shorthand is a value of a complex type.
		// Type might not be found if the variable overridden in a separate file
		// and configuration is not merged yet.
		typeV := dealias(mappingValue(effectiveMapping(mappingValue(effectiveMapping(mappingValue(top, "variables")), name)), "type"))
		if typeV != nil && typeV.Kind == yaml.ScalarNode && typeV.ShortTag() == "!!str" && typeV.Value == "complex" {
			return mappingNode(variable, "type", typeV, "default", variable)
		}
		if legacy {
			return nil
		}

		// If it's a shorthand, rewrite it to a full variable definition.
		return mappingNode(variable, "default", variable)
	default:
		return nil
	}
}

// variableDefinitionKeys returns the keys of a target variable override.
var variableDefinitionKeys = sync.OnceValue(func() []string {
	var keys []string
	for f := range reflect.TypeFor[variable.TargetVariable]().Fields() {
		name := structtag.JSONTag(f.Tag.Get("json")).Name()
		if name != "" && name != "-" {
			keys = append(keys, name)
		}
	}
	return keys
})

// isLegacyVariableOverrideDef reports whether normalization applied the override with
// keys as a variable definition before "environments" was rewritten: it has "default"
// or "lookup", or only definition keys (e.g. {sensitive: false}).
func isLegacyVariableOverrideDef(keys []string) bool {
	if slices.Contains(keys, "default") || slices.Contains(keys, "lookup") {
		return true
	}
	for _, k := range keys {
		if !slices.Contains(variableDefinitionKeys(), k) {
			return false
		}
	}
	return true
}

// scalarTargetsError reports a "targets" value that is a scalar. It is an error, not a
// warning from normalization, because the bundle could otherwise silently fall back to
// the default target.
func scalarTargetsError(path string, root *yaml.Node) diag.Diagnostics {
	t := dealias(mappingValue(effectiveMapping(root), "targets"))
	if t == nil || t.Kind != yaml.ScalarNode {
		return nil
	}
	kind, ok := scalarKinds[t.ShortTag()]
	if !ok {
		return nil
	}
	return diag.Diagnostics{{
		Severity:  diag.Error,
		Summary:   "expected map, found " + kind,
		Locations: []diag.Location{{File: path, Line: t.Line, Column: t.Column}},
		Paths:     []*structpath.PathNode{structpath.NewPath(nil, "targets")},
	}}
}

// scalarKinds names the kinds of YAML scalars as the configuration names them.
var scalarKinds = map[string]string{
	"!!str":       "string",
	"!!bool":      "bool",
	"!!int":       "int",
	"!!float":     "float",
	"!!timestamp": "time",
}

// expectContainer returns an error if node (following aliases) is a scalar other than null.
func expectContainer(node *yaml.Node) error {
	node = dealias(node)
	if node == nil || node.Kind != yaml.ScalarNode {
		return nil
	}
	kind, ok := scalarKinds[node.ShortTag()]
	if !ok {
		return nil
	}
	return fmt.Errorf("expected a map or sequence, found %s", kind)
}

// isShorthandScalar reports whether the scalar is a string, bool, int, float or timestamp,
// the kinds a variable can be set to directly. A null is not a shorthand.
func isShorthandScalar(n *yaml.Node) bool {
	switch n.ShortTag() {
	case "!!str", "!!bool", "!!int", "!!float", "!!timestamp":
		return true
	default:
		return false
	}
}

// validateVariableOverrides checks that all variables specified
// in the target override are also defined in the root.
func validateVariableOverrides(root map[string]*variable.Variable, target *Target) error {
	if target == nil {
		return nil
	}
	for k := range target.Variables {
		if _, ok := root[k]; !ok {
			return fmt.Errorf("variable %s is not defined but is assigned a value", k)
		}
	}
	return nil
}

// Set sets value at path (see [structvar.StructVar.Set]).
func (r *Root) Set(path *structpath.PathNode, value any) error {
	sv := r.vars()
	defer r.store(sv)
	return sv.Set(path, value)
}

// SetReference records the pure reference ref at path, a field that cannot hold a string.
func (r *Root) SetReference(path *structpath.PathNode, ref string) error {
	sv := r.vars()
	defer r.store(sv)
	return sv.SetReference(path, ref)
}

// Assign sets the value described by v at path, with its locations and references.
func (r *Root) Assign(path *structpath.PathNode, v structvar.View) error {
	_, err := r.Decode(path, v)
	return err
}

// Decode sets the value described by v at path, converting it to the type at path;
// the diagnostics explain values that could not be converted and were dropped.
func (r *Root) Decode(path *structpath.PathNode, v structvar.View) (diag.Diagnostics, error) {
	sv := r.vars()
	defer r.store(sv)
	return sv.Assign(path, v)
}

// Update calls fn with the [structvar.StructVar] of the configuration in a
// [structvar.StructVar.Batch], so that a series of writes copies the references and the
// locations of the maps it writes below once rather than on every write. fn must not
// use r.
func (r *Root) Update(fn func(sv *structvar.StructVar)) {
	sv := r.vars()
	defer r.store(sv)
	sv.Batch(func() { fn(sv) })
}

// Delete removes the value at path (see [structvar.StructVar.Delete]).
func (r *Root) Delete(path *structpath.PathNode) error {
	sv := r.vars()
	defer r.store(sv)
	return sv.Delete(path)
}

// MergeAt merges the value described by v into the value at path (see [structvar.StructVar.Merge]).
func (r *Root) MergeAt(path *structpath.PathNode, v structvar.View) error {
	sv := r.vars()
	defer r.store(sv)
	return sv.Merge(path, v)
}

// MergeElementsByKey merges the elements of the sequence at path that have the same
// key (see [structvar.StructVar.MergeElementsByKey]).
func (r *Root) MergeElementsByKey(path *structpath.PathNode, keyField string, keyFn func(structvar.View) string, sortKeys bool) error {
	sv := r.vars()
	defer r.store(sv)
	return sv.MergeElementsByKey(path, keyField, keyFn, sortKeys)
}

// SetLocations sets the locations of the value at path and all values below it.
func (r *Root) SetLocations(path *structpath.PathNode, locs []diag.Location) {
	sv := r.vars()
	sv.SetLocations(path, locs)
	r.store(sv)
}

// CopyMetadata replaces the locations and references of the value at path with those in
// src (see [structvar.StructVar.CopyMetadata]).
func (r *Root) CopyMetadata(src *Root, paths ...*structpath.PathNode) {
	sv := r.vars()
	srcVars := src.vars()
	sv.Batch(func() {
		for _, path := range paths {
			sv.CopyMetadata(srcVars, path)
		}
	})
	r.store(sv)
}

// MoveMetadata moves the locations and references of the value at path from to the
// path to (see [structvar.StructVar.MoveMetadata]).
func (r *Root) MoveMetadata(from, to *structpath.PathNode) {
	sv := r.vars()
	sv.MoveMetadata(from, to)
	r.store(sv)
}

// CopyMetadataAt copies the locations and references of the value at path from to the
// path to (see [structvar.StructVar.CopyMetadataAt]).
func (r *Root) CopyMetadataAt(from, to *structpath.PathNode) {
	sv := r.vars()
	sv.CopyMetadataAt(from, to)
	r.store(sv)
}

// UpdateSequence records that the elements of the sequence at path were rebuilt from
// the old ones (see [structvar.StructVar.UpdateSequence]).
func (r *Root) UpdateSequence(path *structpath.PathNode, sources [][]int) {
	sv := r.vars()
	sv.UpdateSequence(path, sources)
	r.store(sv)
}

// GetLocation is [Root.GetLocationOf] for a path string.
func (r Root) GetLocation(path string) diag.Location {
	p, err := structpath.ParseKey(path)
	if err != nil {
		return diag.Location{}
	}
	return r.GetLocationOf(p)
}

// GetLocations is [Root.GetLocationsOf] for a path string.
func (r Root) GetLocations(path string) []diag.Location {
	p, err := structpath.ParseKey(path)
	if err != nil {
		return nil
	}
	return r.GetLocationsOf(p)
}

// GetLocationsOf returns the locations of the configuration value at path or, if it
// has none (e.g. it was set by a mutator), those of its closest ancestor that has some.
// Use it to point diagnostics at the most specific place there is; use
// [Root.GetLocationsOfExact] to find where a value is written.
func (r Root) GetLocationsOf(path *structpath.PathNode) []diag.Location {
	return r.locations.Nearest(path)
}

// GetLocationOf returns the primary location of [Root.GetLocationsOf].
func (r Root) GetLocationOf(path *structpath.PathNode) diag.Location {
	return firstLocation(r.GetLocationsOf(path))
}

// GetLocationsOfExact returns the locations the configuration value at path is written at,
// or none if it was set by a mutator.
func (r Root) GetLocationsOfExact(path *structpath.PathNode) []diag.Location {
	return r.locations.Exact(path)
}

// IsWrittenAt reports whether the configuration value at path is written somewhere: whether
// [Root.GetLocationsOfExact] has any.
func (r Root) IsWrittenAt(path *structpath.PathNode) bool {
	return r.locations.HasExact(path)
}

// GetLocationOfExact returns the primary location of [Root.GetLocationsOfExact].
func (r Root) GetLocationOfExact(path *structpath.PathNode) diag.Location {
	return firstLocation(r.GetLocationsOfExact(path))
}

func firstLocation(locs []diag.Location) diag.Location {
	if len(locs) == 0 {
		return diag.Location{}
	}
	return locs[0]
}

// GetNodeAndType and returns parent resource node and type of the resource in direct backend.
// Examples:
//
//	"resources.jobs.foo.name" -> ("resources.jobs.foo", "jobs")
//	"resources.jobs.foo.permissions[0].level -> ("resources.jobs.foo.permissions", "jobs.permissions")
func GetNodeAndType(path *structpath.PathNode) (*structpath.PathNode, string) {
	if path.Len() < 3 {
		return nil, ""
	}

	if path.KeyAt(0) != "resources" {
		return nil, ""
	}

	if path.Len() >= 4 {
		if k := path.KeyAt(3); k == "permissions" || k == "grants" {
			return path.Prefix(4), path.KeyAt(1) + "." + k
		}
	}

	return path.Prefix(3), path.KeyAt(1)
}

// GetResourceTypeFromKey extracts the resource group from a resource path.
// For example, "resources.jobs.foo" returns "jobs".
// Returns empty string if the path is not in the expected format.
func GetResourceTypeFromKey(path string) string {
	p, err := structpath.ParseKey(path)
	if err != nil {
		return ""
	}
	_, rType := GetNodeAndType(p)
	return rType
}

// GetResourceConfig returns the configuration object for a given resource path.
// The path should be in the format "resources.group.name" (e.g., "resources.jobs.foo").
// The returned value is a pointer to the concrete struct that represents that resource type.
// When the path is invalid or resource is not found, the second return value is false.
func (r *Root) GetResourceConfig(path string) (any, error) {
	p, err := structpath.ParseKey(path)
	if err != nil {
		return nil, err
	}

	// Extract and validate the resource group from the path
	node, resourceType := GetNodeAndType(p)
	if resourceType == "" {
		return nil, fmt.Errorf("path does not correspond to resource: %q", path)
	}

	// Resolve the Go type that represents a single resource in this group.
	typ, ok := ResourcesTypes()[resourceType]
	if !ok {
		return nil, fmt.Errorf("no such resource type in the config: %q", resourceType)
	}

	// Copy the value, so that the caller can't change the configuration through it.
	v := r.View().Lookup(node)
	if !v.IsValid() {
		return nil, nil
	}

	typedConfigPtr := reflect.New(typ)

	_, err = (&structvar.StructVar{Value: typedConfigPtr.Interface()}).Assign(nil, v)
	if err != nil {
		return nil, fmt.Errorf("cannot convert config to %s: %w", typ.String(), err)
	}

	return typedConfigPtr.Interface(), nil
}

// IsReferenceAt is [Root.IsReference] for a path node.
func (r Root) IsReferenceAt(path *structpath.PathNode) bool {
	_, ok := r.refs[path.String()]
	return ok
}

// ReferenceAt returns the pure variable reference held by the field at path that
// cannot hold a string, or "" if there is none.
func (r Root) ReferenceAt(path *structpath.PathNode) string {
	return r.refs[path.String()]
}

// References returns all pure variable references in fields that cannot hold a string,
// keyed by path. References in string fields are part of their value.
func (r Root) References() iter.Seq2[*structpath.PathNode, string] {
	return r.ReferencesUnder(nil)
}

// ReferencesUnder returns the pure variable references (see [Root.References]) at path
// and below it, in path order. References below a value that a mutator removed (e.g. a
// cleared new_cluster) are skipped: only those in the typed value are returned.
func (r Root) ReferencesUnder(path *structpath.PathNode) iter.Seq2[*structpath.PathNode, string] {
	return func(yield func(*structpath.PathNode, string) bool) {
		prefix := path.String()
		var sorted []string
		if r.refKeys != nil && reflect.ValueOf(r.refKeys.refs).UnsafePointer() == reflect.ValueOf(r.refs).UnsafePointer() {
			sorted = r.refKeys.get()
		} else {
			sorted = slices.Sorted(maps.Keys(r.refs))
		}
		// The keys under prefix all start with it, so they are next to each other.
		start, _ := slices.BinarySearch(sorted, prefix)
		var keys []string
		for _, k := range sorted[start:] {
			if !strings.HasPrefix(k, prefix) {
				break
			}
			if prefix == "" || k == prefix || strings.HasPrefix(k, prefix+".") || strings.HasPrefix(k, prefix+"[") {
				keys = append(keys, k)
			}
		}
		view := r.View()
		for _, k := range keys {
			p, ok := structvar.ParseRefKey(k)
			if !ok {
				continue
			}
			// The view shows a present reference as a string. A reference below or at a
			// nil pointer (even a forced one), a missing map key or an index out of range
			// is gone.
			if view.Lookup(p).Kind() != structvar.KindString {
				continue
			}
			if !yield(p, r.refs[k]) {
				return
			}
		}
	}
}

// LocationTree returns the tree of the source locations of the configuration values.
func (r *Root) LocationTree() *structvar.Locations {
	return r.locations
}

// View returns the read-only view of the configuration tree as it was written: a zero
// value written in a field that ForceSendFields cannot record (e.g. `enabled: false` of
// a job queue) is present (see [structvar.View.Written]).
func (r *Root) View() structvar.View {
	return structvar.NewView(r, r.refs, r.locations).Written()
}

// Override replaces the configuration with the result of plan (see [structvar.PlanOverride]).
// Replacing the whole Root zeroes it, so the variable provenance and the inlined
// references, which are kept out of the configuration, are restored.
func (r *Root) Override(plan *structvar.OverridePlan) error {
	provenance, targetOverrides, inlined := r.variableProvenance, r.targetOverrides, r.inlinedReferences
	defer func() {
		r.variableProvenance, r.targetOverrides, r.inlinedReferences = provenance, targetOverrides, inlined
	}()
	sv := r.vars()
	defer r.store(sv)
	return sv.Override(plan)
}
