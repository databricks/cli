package config

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"

	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/bundle/config/variable"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/dyn/convert"
	"github.com/databricks/cli/libs/dyn/dynloc"
	"github.com/databricks/cli/libs/dyn/dynref"
	"github.com/databricks/cli/libs/dyn/dynvar"
	"github.com/databricks/cli/libs/dyn/merge"
	"github.com/databricks/cli/libs/dyn/yamlloader"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/cli/libs/structs/structtag"
	"github.com/databricks/databricks-sdk-go/service/jobs"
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
	value dyn.Value
	depth int

	// Where each variable value came from, and the default or lookup a target override set.
	// Kept out of value so this metadata never enters the tree __locations is built from.
	variableProvenance map[string]variable.Provenance
	targetOverrides    map[string]variable.Provenance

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
	Locations *dynloc.Locations `json:"__locations,omitempty" bundle:"internal"`

	// References is an output-only field that holds, for every path whose value
	// was written with a ${...} reference, the string as written (left out for
	// sensitive paths), indexed by what it references.
	References *dynref.References `json:"__references,omitempty" bundle:"internal"`

	Scripts map[string]Script `json:"scripts,omitempty"`

	// Python configures loading of Python code defined with 'databricks-bundles' package.
	Python Python `json:"python,omitempty"`

	// Not supported, must not be set. Placeholder to give better diagnostics in for OSS pipelines case.
	Definitions any `json:"definitions,omitempty" bundle:"internal"`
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
	r := Root{}

	// Load configuration tree from YAML.
	v, diags, err := yamlloader.LoadYAMLWithDiagnostics(path, bytes.NewBuffer(raw))
	if err != nil {
		if le, ok := errors.AsType[*yamlloader.LocationError](err); ok {
			return nil, diags.Append(diag.Diagnostic{
				Severity:  diag.Error,
				Summary:   le.Summary,
				Locations: []diag.Location{le.Loc},
			})
		}
		return nil, diags.Extend(diag.Errorf("failed to load %s: %v", filepath.ToSlash(path), err))
	}

	if targetDiags := scalarTargetsError(v); targetDiags.HasError() {
		return nil, diags.Extend(targetDiags)
	}

	v = dropNullSections(v)

	// Rewrite configuration tree where necessary.
	v, err = rewriteShorthands(v)
	if err != nil {
		return nil, diags.Extend(diag.Errorf("failed to rewrite %s: %v", filepath.ToSlash(path), err))
	}
	v, inputDiags := rewriteForEachTaskInputs(v)
	diags = diags.Extend(inputDiags)
	if diags.HasError() {
		return nil, diags
	}

	// Normalize dynamic configuration tree according to configuration type.
	v, normalizeDiags := convert.Normalize(r, v)
	diags = diags.Extend(normalizeDiags)

	// After normalization, so that .inf in a string field, which becomes "+Inf", is accepted.
	if floatDiags := NonFiniteFloatErrors(v); floatDiags.HasError() {
		return nil, diags.Extend(floatDiags)
	}

	// Convert normalized configuration tree to typed configuration.
	err = r.updateWithDynamicValue(v)
	if err != nil {
		diags = diags.Extend(diag.Errorf("failed to load %s: %v", filepath.ToSlash(path), err))
		return nil, diags
	}
	return &r, diags
}

func (r *Root) initializeDynamicValue() error {
	// Many test cases initialize a config as a Go struct literal.
	// The value will be invalid and we need to populate it from the typed configuration.
	if r.value.IsValid() {
		return nil
	}

	nv, err := convert.FromTyped(r, dyn.NilValue)
	if err != nil {
		return err
	}

	r.value = nv
	return nil
}

func (r *Root) updateWithDynamicValue(nv dyn.Value) error {
	// Hack: restore state; it may be cleared by [ToTyped] if
	// the configuration equals nil (happens in tests). ToTyped zeroes the whole
	// struct, so the variable provenance is restored here as well.
	depth := r.depth
	provenance := r.variableProvenance
	targetOverrides := r.targetOverrides

	defer func() {
		r.depth = depth
		r.variableProvenance = provenance
		r.targetOverrides = targetOverrides
	}()

	// Convert normalized configuration tree to typed configuration.
	err := convert.ToTyped(r, nv)
	if err != nil {
		return err
	}

	// Assign the normalized configuration tree.
	r.value = nv
	return nil
}

// Mutate applies a transformation to the dynamic configuration value of a Root object.
//
// Parameters:
// - fn: A function that mutates a dyn.Value object
//
// Example usage, setting bundle.deployment.lock.enabled to false:
//
//	err := b.Config.Mutate(func(v dyn.Value) (dyn.Value, error) {
//	    return dyn.Map(v, "bundle.deployment.lock", func(_ dyn.Path, v dyn.Value) (dyn.Value, error) {
//	        return dyn.Set(v, "enabled", dyn.V(false))
//	    })
//	})
func (r *Root) Mutate(fn func(dyn.Value) (dyn.Value, error)) error {
	err := r.initializeDynamicValue()
	if err != nil {
		return err
	}
	nv, err := fn(r.value)
	if err != nil {
		return err
	}
	err = r.updateWithDynamicValue(nv)
	if err != nil {
		return err
	}
	return nil
}

func (r *Root) MarkMutatorEntry(ctx context.Context) error {
	err := r.initializeDynamicValue()
	if err != nil {
		return err
	}

	r.depth++

	// If we are entering a mutator at depth 1, we need to convert
	// the dynamic configuration tree to typed configuration.
	if r.depth == 1 {
		// Always run ToTyped upon entering a mutator.
		// Convert normalized configuration tree to typed configuration.
		err := r.updateWithDynamicValue(r.value)
		if err != nil {
			log.Warnf(ctx, "unable to convert dynamic configuration to typed configuration: %v", err)
			return err
		}

	} else {
		nv, err := convert.FromTyped(r, r.value)
		if err != nil {
			log.Warnf(ctx, "unable to convert typed configuration to dynamic configuration: %v", err)
			return err
		}

		// Re-run ToTyped to ensure that no state is piggybacked
		err = r.updateWithDynamicValue(nv)
		if err != nil {
			log.Warnf(ctx, "unable to convert dynamic configuration to typed configuration: %v", err)
			return err
		}
	}

	return nil
}

func (r *Root) MarkMutatorExit(ctx context.Context) error {
	r.depth--

	// If we are exiting a mutator at depth 0, we need to convert
	// the typed configuration to a dynamic configuration tree.
	if r.depth == 0 {
		nv, err := convert.FromTyped(r, r.value)
		if err != nil {
			log.Warnf(ctx, "unable to convert typed configuration to dynamic configuration: %v", err)
			return err
		}

		// Re-run ToTyped to ensure that no state is piggybacked
		err = r.updateWithDynamicValue(nv)
		if err != nil {
			log.Warnf(ctx, "unable to convert dynamic configuration to typed configuration: %v", err)
			return err
		}
	}

	return nil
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

func (r *Root) Merge(other *Root) error {
	// Merge dynamic configuration values.
	return r.Mutate(func(root dyn.Value) (dyn.Value, error) {
		return merge.Merge(root, other.value)
	})
}

func mergeField(rv, ov dyn.Value, name string) (dyn.Value, error) {
	path := dyn.NewPath(dyn.Key(name))
	reference, _ := dyn.GetByPath(rv, path)
	override, _ := dyn.GetByPath(ov, path)

	// Merge the override into the reference.
	var out dyn.Value
	var err error
	if reference.IsValid() && override.IsValid() {
		out, err = merge.Merge(reference, override)
		if err != nil {
			return dyn.InvalidValue, err
		}
	} else if reference.IsValid() {
		out = reference
	} else if override.IsValid() {
		out = override
	} else {
		return rv, nil
	}

	return dyn.SetByPath(rv, path, out)
}

// recordTargetOverride notes that the selected target sets the default (kind
// target_override) or the lookup (kind lookup) of varName. replaced is the base default
// the target drops; it is invalid or nil when the base has none.
func (r *Root) recordTargetOverride(varName string, kind variable.OriginKind, replaced, set dyn.Value) {
	p := variable.Provenance{Winner: variable.OriginAt(kind, set)}
	if replaced.Kind() != dyn.KindInvalid && replaced.Kind() != dyn.KindNil {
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
	var diags diag.Diagnostics
	root := r.value
	target, err := dyn.GetByPath(root, dyn.NewPath(dyn.Key("targets"), dyn.Key(name)))
	if err != nil {
		return diags, err
	}

	// Confirm validity of variable overrides.
	err = validateVariableOverrides(root, target)
	if err != nil {
		return diags, err
	}

	// Merge `variables`. This field must be overwritten if set, not merged.
	if v := target.Get("variables"); v.Kind() != dyn.KindInvalid {
		_, err = dyn.Map(v, ".", dyn.Foreach(func(p dyn.Path, targetVar dyn.Value) (dyn.Value, error) {
			varPath := dyn.MustPathFromString("variables").Append(p...)
			// Read the base default before it is replaced: its location is the only
			// record of the bundle default that the target override hides.
			replaced, _ := dyn.GetByPath(root, varPath.Append(dyn.Key("default")))

			vDefault := targetVar.Get("default")
			if vDefault.Kind() != dyn.KindInvalid {
				defaultPath := varPath.Append(dyn.Key("default"))
				r.recordTargetOverride(p[0].Key(), variable.OriginTargetOverride, replaced, vDefault)
				root, err = dyn.SetByPath(root, defaultPath, vDefault)
				if err != nil {
					return root, err
				}

				// If the target explicitly sets a default value, drop any lookup from the
				// root variable definition so SetVariables can assign this default.
				lookupPath := varPath.Append(dyn.Key("lookup"))
				root, err = dyn.SetByPath(root, lookupPath, dyn.NilValue)
			}

			vLookup := targetVar.Get("lookup")
			if vLookup.Kind() != dyn.KindInvalid {
				r.recordTargetOverride(p[0].Key(), variable.OriginLookup, replaced, vLookup)
				lookupPath := varPath.Append(dyn.Key("lookup"))
				root, err = dyn.SetByPath(root, lookupPath, vLookup)
				if err != nil {
					return root, err
				}

				// If the target explicitly sets a lookup, drop any default value from the
				// root variable definition so lookup resolution remains authoritative.
				defaultPath := varPath.Append(dyn.Key("default"))
				root, err = dyn.SetByPath(root, defaultPath, dyn.NilValue)
			}

			return root, err
		}))
		if err != nil {
			return diags, err
		}
	}

	// Merge fields that can be merged 1:1.
	fields := []string{
		"bundle",
		"workspace",
		"artifacts",
		"resources",
		"sync",
		"permissions",
		"presets",
	}

	// Runs after the `variables` merge, so the target's variable defaults apply.
	root, diags, err = inlineOverriddenComplexVariables(root, target, fields, variableValue)
	if err != nil {
		return diags, err
	}

	for _, f := range fields {
		if root, err = mergeField(root, target, f); err != nil {
			return diags, fmt.Errorf("failed to merge target=%s field=%s: %w", name, f, err)
		}
	}

	// Merge `run_as`. This field must be overwritten if set, not merged.
	if v := target.Get("run_as"); v.Kind() != dyn.KindInvalid {
		root, err = dyn.Set(root, "run_as", v)
		if err != nil {
			return diags, err
		}
	}

	// Below, we're setting fields on the bundle key, so make sure it is a map.
	// It is null when the key is present but empty, e.g. all its fields are commented out.
	if b := root.Get("bundle"); b.Kind() == dyn.KindInvalid || b.Kind() == dyn.KindNil {
		root, err = dyn.Set(root, "bundle", dyn.NewValue(map[string]dyn.Value{}, b.Locations()))
		if err != nil {
			return diags, err
		}
	}

	// Merge `mode`. This field must be overwritten if set, not merged.
	if v := target.Get("mode"); v.Kind() != dyn.KindInvalid {
		root, err = dyn.SetByPath(root, dyn.NewPath(dyn.Key("bundle"), dyn.Key("mode")), v)
		if err != nil {
			return diags, err
		}
	}

	// Merge `cluster_id`. This field must be overwritten if set, not merged.
	if v := target.Get("cluster_id"); v.Kind() != dyn.KindInvalid {
		root, err = dyn.SetByPath(root, dyn.NewPath(dyn.Key("bundle"), dyn.Key("cluster_id")), v)
		if err != nil {
			return diags, err
		}
	}

	// Merge `git`.
	if v := target.Get("git"); v.Kind() != dyn.KindInvalid {
		ref, err := dyn.GetByPath(root, dyn.NewPath(dyn.Key("bundle"), dyn.Key("git")))
		if err != nil {
			ref = dyn.V(map[string]dyn.Value{})
		}

		// Merge the override into the reference.
		out, err := merge.Merge(ref, v)
		if err != nil {
			return diags, err
		}

		// Set the merged value.
		root, err = dyn.SetByPath(root, dyn.NewPath(dyn.Key("bundle"), dyn.Key("git")), out)
		if err != nil {
			return diags, err
		}
	}

	// Convert normalized configuration tree to typed configuration.
	return diags, r.updateWithDynamicValue(root)
}

var allowedVariableDefinitions = []([]string){
	{"default", "type", "description"},
	{"default", "type"},
	{"default", "description"},
	{"lookup", "description"},
	{"default"},
	{"lookup"},
}

// isFullVariableOverrideDef checks if the given value is a full syntax variable override.
// A full syntax variable override is a map with either 1 of 2 keys.
// If it's 2 keys, the keys should be "default" and "type".
// If it's 1 key, the key should be one of the following keys: "default", "lookup".
func isFullVariableOverrideDef(v dyn.Value) bool {
	mv, ok := v.AsMap()
	if !ok {
		return false
	}

	// If the map has more than 3 keys, it is not a full variable override.
	if mv.Len() > 3 {
		return false
	}

	for _, keys := range allowedVariableDefinitions {
		if len(keys) != mv.Len() {
			continue
		}

		// Check if the keys are the same.
		match := true
		for _, key := range keys {
			if _, ok := mv.GetByString(key); !ok {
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

// variableDefinitionKeys returns the keys normalization accepts in a target variable override.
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

// isLegacyVariableOverrideDef reports whether normalization already applied v as a variable
// definition: it has "default" or "lookup", or it only has definition keys (e.g. {sensitive: false}).
func isLegacyVariableOverrideDef(v dyn.Value) bool {
	mv, ok := v.AsMap()
	if !ok {
		return false
	}
	if v.Get("default").IsValid() || v.Get("lookup").IsValid() {
		return true
	}
	for _, pair := range mv.Pairs() {
		if !slices.Contains(variableDefinitionKeys(), pair.Key.MustString()) {
			return false
		}
	}
	return true
}

// scalarTargetsError reports a "targets" value that is a scalar. It is an error, not a warning
// from normalization, because the bundle could otherwise silently fall back to the default target.
func scalarTargetsError(v dyn.Value) diag.Diagnostics {
	t := v.Get("targets")
	switch t.Kind() {
	case dyn.KindString, dyn.KindBool, dyn.KindInt, dyn.KindFloat, dyn.KindTime:
		return diag.Diagnostics{{
			Severity:  diag.Error,
			Summary:   fmt.Sprintf("expected %s, found %s", dyn.KindMap, t.Kind()),
			Locations: t.Locations(),
			Paths:     dyn.ToStructPaths(dyn.NewPath(dyn.Key("targets"))),
		}}
	case dyn.KindInvalid, dyn.KindNil, dyn.KindMap, dyn.KindSequence:
	}
	return nil
}

// NonFiniteFloatErrors rejects infinite and NaN numbers, such as the YAML values .inf and .nan
// or a string like "inf" resolved into a numeric field. JSON has no form for them, so a bundle
// holding one could not be printed with -o json or sent to the API.
func NonFiniteFloatErrors(v dyn.Value) diag.Diagnostics {
	var diags diag.Diagnostics
	_ = dyn.WalkReadOnly(v, func(p dyn.Path, v dyn.Value) error {
		f, ok := v.AsFloat()
		if ok && (math.IsInf(f, 0) || math.IsNaN(f)) {
			diags = diags.Append(diag.Diagnostic{
				Severity:  diag.Error,
				Summary:   fmt.Sprintf("%v is not supported: numbers must be finite", f),
				Locations: v.Locations(),
				Paths:     dyn.ToStructPaths(p),
			})
		}
		return nil
	})
	return diags
}

// nullableSections are the top-level sections that mutators and include checks read as maps. A null one,
// such as a "resources:" key with everything under it commented out, fails them with
// "expected a map ..., found nil"; it is dropped on load to mean the same as an absent one.
var nullableSections = []string{"resources", "targets", "workspace"}

func dropNullSections(v dyn.Value) dyn.Value {
	m, ok := v.AsMap()
	if !ok {
		return v
	}
	var pairs []dyn.Pair
	for _, pair := range m.Pairs() {
		if pair.Value.Kind() == dyn.KindNil && slices.Contains(nullableSections, pair.Key.MustString()) {
			continue
		}
		pairs = append(pairs, pair)
	}
	if len(pairs) == m.Len() {
		return v
	}
	return dyn.NewValue(dyn.NewMappingFromPairs(pairs), v.Locations())
}

// rewriteShorthands performs lightweight rewriting of the configuration
// tree where we allow users to write a shorthand and must rewrite to the full form.
func rewriteShorthands(v dyn.Value) (dyn.Value, error) {
	if v.Kind() != dyn.KindMap {
		return v, nil
	}

	// For each target, rewrite the variables block. "environments" is the deprecated name of
	// "targets"; it is renamed only after loading, so its variables need the same rewrite.
	for _, key := range []string{"targets", "environments"} {
		// "environments" was not rewritten before, so its other shapes are left to normalization,
		// which reports them at their location. "targets" keeps the rewrite and its errors in any shape.
		if key == "environments" && v.Get(key).Kind() != dyn.KindMap {
			continue
		}
		var err error
		v, err = dyn.Map(v, key, rewriteTargetShorthands(v, key == "environments"))
		if err != nil {
			return dyn.InvalidValue, err
		}
	}
	return v, nil
}

// rewriteTargetShorthands rewrites the variables of each target. "environments" was not rewritten
// at all before, so with legacy only what normalization used to drop is rewritten: scalars, and maps
// that are not variable definitions and are values of a complex variable. Everything else is left to
// normalization, as before.
func rewriteTargetShorthands(v dyn.Value, legacy bool) dyn.MapFunc {
	return dyn.Foreach(func(_ dyn.Path, target dyn.Value) (dyn.Value, error) {
		// Confirm it has a variables block.
		vars := target.Get("variables")
		if vars.Kind() == dyn.KindInvalid || (legacy && vars.Kind() != dyn.KindMap) {
			return target, nil
		}

		// For each variable, normalize its contents if it is a single string.
		return dyn.Map(target, "variables", dyn.Foreach(func(p dyn.Path, variable dyn.Value) (dyn.Value, error) {
			switch variable.Kind() {

			case dyn.KindString, dyn.KindBool, dyn.KindFloat, dyn.KindInt, dyn.KindTime:
				// Rewrite the variable to a map with a single key called "default".
				// This conforms to the variable type. Normalization back to the typed
				// configuration will convert this to a string if necessary.
				return dyn.NewValue(map[string]dyn.Value{
					"default": variable,
				}, variable.Locations()), nil

			case dyn.KindMap, dyn.KindSequence:
				// If it's a full variable definition, leave it as is.
				if isFullVariableOverrideDef(variable) || (legacy && isLegacyVariableOverrideDef(variable)) {
					return variable, nil
				}

				// Check if the original definition of variable has a type field.
				// If it has a type field, it means the shorthand is a value of a complex type.
				// Type might not be found if the variable overridden in a separate file
				// and configuration is not merged yet.
				typeV, err := dyn.GetByPath(v, p.Append(dyn.Key("type")))
				if typ, ok := typeV.AsString(); err == nil && ok && typ == "complex" {
					return dyn.NewValue(map[string]dyn.Value{
						"type":    typeV,
						"default": variable,
					}, variable.Locations()), nil
				}

				if legacy {
					return variable, nil
				}

				// If it's a shorthand, rewrite it to a full variable definition.
				return dyn.NewValue(map[string]dyn.Value{
					"default": variable,
				}, variable.Locations()), nil

			default:
				return variable, nil
			}
		}))
	})
}

// rewriteForEachTaskInputs encodes literal arrays before SDK string normalization.
// A resource-level any shadow cannot cover this nested SDK field, so this runs
// before typed normalization, unlike resource mutators after variable resolution.
// Other kinds use normal validation; array references fail here.
func rewriteForEachTaskInputs(v dyn.Value) (dyn.Value, diag.Diagnostics) {
	inputs := dyn.NewPattern(
		dyn.Key("resources"), dyn.Key("jobs"), dyn.AnyKey(),
		dyn.Key("tasks"), dyn.AnyIndex(), dyn.Key("for_each_task"), dyn.Key("inputs"),
	)
	paths := &dyn.TrieNode{}
	for _, prefix := range []dyn.Pattern{
		nil,
		dyn.NewPattern(dyn.Key("targets"), dyn.AnyKey()),
		dyn.NewPattern(dyn.Key("environments"), dyn.AnyKey()),
	} {
		if err := paths.Insert(prefix.Append(inputs...)); err != nil {
			return dyn.InvalidValue, diag.FromErr(fmt.Errorf("failed to match for_each_task.inputs: %w", err))
		}
	}
	var diags diag.Diagnostics
	v, err := dyn.Walk(v, func(p dyn.Path, input dyn.Value) (dyn.Value, error) {
		if input.Kind() != dyn.KindSequence {
			return input, nil
		}
		if _, ok := paths.SearchPath(p); !ok {
			return input, nil
		}

		array, err := dyn.Walk(input, func(relativePath dyn.Path, value dyn.Value) (dyn.Value, error) {
			diags = diags.Extend(validateForEachTaskInputReference(p.Append(relativePath...), value))
			if value.Kind() == dyn.KindMap {
				for _, pair := range value.MustMap().Pairs() {
					diags = diags.Extend(validateForEachTaskInputReference(p.Append(relativePath...).Append(dyn.Key(pair.Key.MustString())), pair.Key))
				}
			}
			if value.Kind() == dyn.KindTime {
				return dyn.NewValue(value.MustTime().String(), value.Locations()), nil
			}
			return value, nil
		})
		if err != nil {
			return dyn.InvalidValue, err
		}
		data, err := json.Marshal(array.AsAny())
		if err != nil {
			diags = diags.Append(diag.Diagnostic{
				Severity:  diag.Error,
				Summary:   fmt.Sprintf("failed to encode for_each_task.inputs: %v", err),
				Locations: input.Locations(),
				Paths:     dyn.ToStructPaths(p),
			})
			return input, nil
		}
		return dyn.NewValue(string(data), input.Locations()), nil
	})
	return v, diags.Extend(diag.FromErr(err))
}

func validateForEachTaskInputReference(p dyn.Path, value dyn.Value) diag.Diagnostics {
	if ref, ok := dynvar.NewRef(value); ok {
		return diag.Diagnostics{{
			Severity:  diag.Error,
			Summary:   fmt.Sprintf("contains variable reference ${%s} in a YAML array; use a JSON string for interpolated inputs", ref.References()[0]),
			Locations: value.Locations(),
			Paths:     dyn.ToStructPaths(p),
		}}
	}
	return nil
}

// validateVariableOverrides checks that all variables specified
// in the target override are also defined in the root.
func validateVariableOverrides(root, target dyn.Value) (err error) {
	var rv map[string]variable.Variable
	var tv map[string]variable.Variable

	// Collect variables from the root.
	if v := root.Get("variables"); v.Kind() != dyn.KindInvalid {
		err = convert.ToTyped(&rv, v)
		if err != nil {
			return fmt.Errorf("unable to collect variables from root: %w", err)
		}
	}

	// Collect variables from the target.
	if v := target.Get("variables"); v.Kind() != dyn.KindInvalid {
		err = convert.ToTyped(&tv, v)
		if err != nil {
			return fmt.Errorf("unable to collect variables from target: %w", err)
		}
	}

	// Check that all variables in the target exist in the root.
	for k := range tv {
		if _, ok := rv[k]; !ok {
			return fmt.Errorf("variable %s is not defined but is assigned a value", k)
		}
	}

	return nil
}

// Best effort to get the location of configuration value at the specified path.
// This function is useful to annotate error messages with the location, because
// we don't want to fail with a different error message if we cannot retrieve the location.
func (r Root) GetLocation(path string) diag.Location {
	v, err := dyn.Get(r.value, path)
	if err != nil {
		return diag.Location{}
	}
	return v.Location()
}

// Get all locations of the configuration value at the specified path. We need both
// this function and it's singular version (GetLocation) because some diagnostics just need
// the primary location and some need all locations associated with a configuration value.
func (r Root) GetLocations(path string) []diag.Location {
	v, err := dyn.Get(r.value, path)
	if err != nil {
		return nil
	}
	return v.Locations()
}

// GetLocationOf is [Root.GetLocation] for a path node.
func (r Root) GetLocationOf(path *structpath.PathNode) diag.Location {
	v, ok := r.valueOf(path)
	if !ok {
		return diag.Location{}
	}
	return v.Location()
}

// GetLocationsOf is [Root.GetLocations] for a path node.
func (r Root) GetLocationsOf(path *structpath.PathNode) []diag.Location {
	v, ok := r.valueOf(path)
	if !ok {
		return nil
	}
	return v.Locations()
}

func (r Root) valueOf(path *structpath.PathNode) (dyn.Value, bool) {
	p, ok := dyn.FromStructPath(path)
	if !ok {
		return dyn.InvalidValue, false
	}
	v, err := dyn.GetByPath(r.value, p)
	return v, err == nil
}

// GetNodeAndType and returns parent resource node and type of the resource in direct backend.
// Examples:
//
//	"resources.jobs.foo.name" -> ("resources.jobs.foo", "jobs")
//	"resources.jobs.foo.permissions[0].level -> ("resources.jobs.foo.permissions", "jobs.permissions")
func GetNodeAndType(path dyn.Path) (dyn.Path, string) {
	if len(path) < 3 {
		return nil, ""
	}

	if path[0].Key() != "resources" {
		return nil, ""
	}

	if len(path) >= 4 {
		if path[3].Key() == "permissions" || path[3].Key() == "grants" {
			return path[:4], path[1].Key() + "." + path[3].Key()
		}
	}

	return path[:3], path[1].Key()
}

// GetResourceTypeFromKey extracts the resource group from a resource path.
// For example, "resources.jobs.foo" returns "jobs".
// Returns empty string if the path is not in the expected format.
func GetResourceTypeFromKey(path string) string {
	dp, err := dyn.NewPathFromString(path)
	if err != nil {
		return ""
	}
	_, rType := GetNodeAndType(dp)
	return rType
}

// GetResourceConfig returns the configuration object for a given resource path.
// The path should be in the format "resources.group.name" (e.g., "resources.jobs.foo").
// The returned value is a pointer to the concrete struct that represents that resource type.
// When the path is invalid or resource is not found, the second return value is false.
func (r *Root) GetResourceConfig(path string) (any, error) {
	dynPath, err := dyn.NewPathFromString(path)
	if err != nil {
		return nil, err
	}

	// Extract and validate the resource group from the path
	node, resourceType := GetNodeAndType(dynPath)
	if resourceType == "" {
		return nil, fmt.Errorf("path does not correspond to resource: %q", path)
	}

	// Resolve the Go type that represents a single resource in this group.
	typ, ok := ResourcesTypes()[resourceType]
	if !ok {
		return nil, fmt.Errorf("no such resource type in the config: %q", resourceType)
	}

	// Fetch the raw value from the dynamic representation of the bundle config.
	v, err := dyn.GetByPath(r.Value(), node)
	if err != nil {
		if dyn.IsNoSuchKeyError(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("cannot fetch config for %s: %w", node, err)
	}

	typedConfigPtr := reflect.New(typ)

	err = convert.ToTyped(typedConfigPtr.Interface(), v)
	if err != nil {
		return nil, fmt.Errorf("cannot convert config to %s: %w", typ.String(), err)
	}

	return typedConfigPtr.Interface(), nil
}

// Value returns the dynamic configuration value of the root object. This value
// is the source of truth and is kept in sync with values in the typed configuration.
func (r Root) Value() dyn.Value {
	return r.value
}
