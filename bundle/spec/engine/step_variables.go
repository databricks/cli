package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/databricks/cli/bundle/config/variable"
	"github.com/databricks/cli/bundle/spec/rt"
	"github.com/databricks/cli/libs/diag"
)

// LookupFunc is the effect behind variables.*.lookup: the id of the one workspace object a lookup
// names. The command gives variable.Lookup.Resolve with its workspace client; a test gives a fake.
type LookupFunc func(ctx context.Context, l *variable.Lookup) (string, error)

// stepTargetVariables is the part of the target merge that is about variables (Go
// Root.MergeTargetOverrides): a variable the target gives a value must be defined, and the lookup
// of the target replaces the root's, as its default does. A default of the target drops the lookup
// of the root, so that the default is the value.
//
//spec:phase select
//spec:claims variables#check#1
//spec:claims variables.*.lookup#input#1
//spec:reads targets bundle.target
//spec:writes variables.*.lookup
func (s *state) stepTargetVariables() {
	name := s.cfg.Bundle.Target
	t, tm := s.cfg.Targets[name], s.root.TargetsMeta[name]
	if t == nil || tm == nil {
		return
	}
	for _, k := range slices.Sorted(maps.Keys(t.Variables)) {
		if _, ok := s.cfg.Variables[k]; !ok {
			s.report(stepRule("variables#check#1"), diag.Error, fmt.Sprintf("failed to perform target override for target=%s: variable %s is not defined but is assigned a value", name, k), Pos{})
		}
	}
	if s.failed() {
		return
	}
	for k, tv := range t.Variables {
		v, vm, tvm := s.cfg.Variables[k], s.root.VariablesMeta[k], tm.VariablesMeta[k]
		if tv == nil || tvm == nil || v == nil {
			continue
		}
		if vm == nil {
			vm = &VariableMeta{}
			s.root.VariablesMeta[k] = vm
		}
		switch {
		case tvm.F[fTargetVariable_Lookup].Pres() == Set:
			v.Lookup, vm.LookupMeta, vm.F[fVariable_Lookup] = tv.Lookup, tvm.LookupMeta, tvm.F[fTargetVariable_Lookup]
		case tvm.F[fTargetVariable_Default].Pres() == Set:
			v.Lookup, vm.LookupMeta, vm.F[fVariable_Lookup] = nil, nil, FieldMeta{}
		}
	}
	s.ver[fRoot_Variables]++
}

// stepVariableInputs checks the values the command line and the overrides file give the variables,
// before a variable takes its value (Go Root.InitializeVariables, then readVariablesFromFile of
// SetVariables). Go stops at the first assignment that fails, and so does the step. When none
// fails it marks the variables a sensitive field refers to (sensitiveVariables).
//
//spec:claims variables.*.sensitive#xform#1
//spec:claims variables.*.sensitive#check#1
//spec:claims variables#check#2
//spec:claims variables#check#3
//spec:claims variables#check#4
//spec:claims variables#check#5
//spec:claims variables#check#6
//spec:claims variables#check#7
//spec:claims variables#check#8
//spec:reads variables
//spec:before variables.*.value
func (s *state) stepVariableInputs() {
	if s.varFlagsFail() {
		return
	}
	ov := s.overrides()
	path := s.overridesPath()
	switch {
	case ov.err != nil:
		s.report(stepRule("variables#check#2"), diag.Error, fmt.Sprintf("failed to parse variables file %s: %s", path, ov.err), Pos{})
	case ov.read && !ov.isMap:
		s.report(stepRule("variables#check#3"), diag.Error, fmt.Sprintf("failed to parse variables file %s: invalid format", path), Pos{})
	}
	for _, k := range slices.Sorted(maps.Keys(ov.vars)) {
		if _, ok := s.cfg.Variables[k]; !ok {
			s.report(stepRule("variables#check#4"), diag.Warning, "key not in variables; ignored (Go set_variables.go)", Pos{}, "variables", k)
		}
	}
	if !s.failed() {
		s.sensitiveVariables()
	}
}

// varFlagsFail reports the first --var assignment that fails, as Go does, and whether one did.
func (s *state) varFlagsFail() bool {
	given := map[string]string{}
	for _, kv := range s.in.Vars {
		name, val, ok := strings.Cut(kv, "=")
		if !ok {
			s.report(stepRule("variables#check#5"), diag.Error, "unexpected flag value for variable assignment: "+kv, Pos{})
			return true
		}
		v, defined := s.cfg.Variables[name]
		switch {
		case !defined:
			s.report(stepRule("variables#check#6"), diag.Error, fmt.Sprintf("variable %s has not been defined", name), Pos{})
			return true
		case v != nil && v.Type == variable.VariableTypeComplex:
			s.report(stepRule("variables#check#7"), diag.Error, "setting variables of complex type via --var flag is not supported: "+name, Pos{})
			return true
		}
		if first, twice := given[name]; twice {
			s.report(stepRule("variables#check#8"), diag.Error, fmt.Sprintf("failed to assign %s to %s: variable has already been assigned value: %s", val, name, first), Pos{})
			return true
		}
		given[name] = val
	}
	return false
}

// overrides is the variable overrides file of the selected target, read once. read is false when
// there is no file; err is the failure of the JSON loader; vars are the entries of a file that is
// an object.
type overrides struct {
	done  bool
	read  bool
	isMap bool
	err   error
	vars  map[string]any
}

// overridesPath is the path of the overrides file, as Go's messages name it.
func (s *state) overridesPath() string {
	return filepath.Join(s.dir, ".databricks", "bundle", s.cfg.Bundle.Target, "variable-overrides.json")
}

func (s *state) overrides() *overrides {
	o := &s.ovr
	if o.done {
		return o
	}
	o.done = true
	path := s.overridesPath()
	if s.cfg.Bundle.Target == "" {
		return o
	}
	// as Go: a file that cannot be read is no file
	data, err := os.ReadFile(path)
	if err != nil {
		return o
	}
	o.read = true
	v, err := loadJSON(data, path)
	if err != nil {
		o.err = err
		return o
	}
	o.vars, o.isMap = v.(map[string]any)
	return o
}

// overridesFile is overrides_file: the entries of the overrides file of the selected target, absent
// when there is no file or it is not a JSON object (stepVariableInputs reports that).
func (s *state) overridesFile() rt.Opt[any] {
	if o := s.overrides(); o.isMap {
		return rt.Some(any(o.vars))
	}
	return rt.Opt[any]{}
}

// loadJSON parses the text of a JSON file as libs/dyn/jsonloader does, with its error texts: a
// number that is an int64 is one, any other a float64, and text after the value is an error.
// source is the name of the file, for the place of an error.
func loadJSON(data []byte, source string) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	v, err := jsonValue(dec)
	if err != nil {
		if errors.Is(err, io.EOF) {
			err = errors.New("unexpected end of JSON input")
		}
		return nil, fmt.Errorf("error decoding JSON at %s: %w", jsonPosition(data, source, dec.InputOffset()), err)
	}
	// More skips the whitespace, so the offset is at the content after the value.
	dec.More()
	at := dec.InputOffset()
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("error decoding JSON at %s: unexpected additional content", jsonPosition(data, source, at))
	}
	return v, nil
}

// jsonPosition is the place of a byte offset as file:line:column.
func jsonPosition(data []byte, source string, offset int64) string {
	before := data[:min(int(offset), len(data))]
	line := bytes.Count(before, []byte{'\n'}) + 1
	col := int(offset) - (bytes.LastIndexByte(before, '\n') + 1) + 1
	return fmt.Sprintf("%s:%d:%d", source, line, col)
}

func jsonValue(dec *json.Decoder) (any, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	switch tok := tok.(type) {
	case json.Delim:
		switch tok {
		case '{':
			out := map[string]any{}
			for dec.More() {
				kt, err := dec.Token()
				if err != nil {
					return nil, err
				}
				key, ok := kt.(string)
				if !ok {
					return nil, errors.New("expected string for object key")
				}
				v, err := jsonValue(dec)
				if err != nil {
					return nil, err
				}
				out[key] = v
			}
			_, err := dec.Token()
			return out, err
		case '[':
			var out []any
			for dec.More() {
				v, err := jsonValue(dec)
				if err != nil {
					return nil, err
				}
				out = append(out, v)
			}
			if out == nil {
				// an empty list is a list, not null
				out = []any{}
			}
			_, err := dec.Token()
			return out, err
		}
		return nil, fmt.Errorf("unexpected token: %v", tok)
	case json.Number:
		if i, err := tok.Int64(); err == nil {
			return i, nil
		}
		f, err := tok.Float64()
		if err != nil {
			return nil, fmt.Errorf("invalid number %q: %w", tok.String(), err)
		}
		return f, nil
	default:
		return tok, nil
	}
}

// lookup is lookup(..lookup) of the variable key, where the variable takes its value. A variable
// with a lookup takes no value from the overrides file or from its default (Go assignVariable
// returns before them), and it is not a variable without a value. So the result is set whenever
// there is a lookup, and null: stepLookupVariables asks the effect once every variable has its
// value, because the names of a lookup may refer to other variables.
func (s *state) lookup(key rt.Opt[string]) rt.Opt[any] {
	if v := s.cfg.Variables[key.V]; v != nil && v.Lookup != nil {
		return rt.Some[any](nil)
	}
	return rt.Opt[any]{}
}

// stepLookupVariables gives a variable the id of the object its lookup names (Go
// ResolveVariableReferencesInLookup, then ResolveLookupVariables). A variable that has a value from
// the command line or the environment keeps it. The lookup is an effect: without Inputs.Lookup the
// variable stays without a value. A lookup that fails is an error, as in Go.
//
//spec:claims variables.*.lookup#check#1
//spec:claims variables.*.lookup#check#2
//spec:claims variables.*.lookup#check#3
//spec:reads variables.*.value
//spec:writes variables.*.value
func (s *state) stepLookupVariables() {
	keys := slices.Sorted(maps.Keys(s.cfg.Variables))
	// The second pass of the launch: the lookups whose names are resolved now (effects.go). A
	// failed check is reported in the pass that awaits, so the errors keep the order of the keys.
	failed := map[string]func(){}
	for _, k := range keys {
		v := s.cfg.Variables[k]
		if v == nil || v.Lookup == nil || v.Value != nil {
			continue
		}
		if _, started := s.eff.lookups[k]; started {
			continue
		}
		n := len(s.diags)
		ok := s.resolveLookup(k, v.Lookup)
		if len(s.diags) > n {
			reported := slices.Clone(s.diags[n:])
			s.diags = s.diags[:n]
			failed[k] = func() { s.diags = append(s.diags, reported...) }
		}
		if !ok {
			continue
		}
		if n := lookupFields(v.Lookup); n != 1 {
			rule, reason := "variables.*.lookup#check#2", "exactly one lookup field must be provided"
			if n == 0 {
				rule, reason = "variables.*.lookup#check#1", "no valid lookup fields provided"
			}
			l, prev := v.Lookup, failed[k]
			failed[k] = func() {
				if prev != nil {
					prev()
				}
				s.lookupFailed(k, l, rule, reason)
			}
			continue
		}
		s.launchLookup(k)
	}
	wait := !s.configErrorBeforeEffects()
	for _, k := range keys {
		if report, ok := failed[k]; ok {
			report()
		}
		f, ok := s.eff.lookups[k]
		if !ok || !wait {
			continue
		}
		v := s.cfg.Variables[k]
		id, err := f.await()
		if err != nil {
			s.lookupFailed(k, v.Lookup, "variables.*.lookup#check#1", err.Error())
			continue
		}
		v.Value = id
		s.ver[fRoot_Variables]++
	}
}

func (s *state) lookupFailed(key string, l *variable.Lookup, rule, reason string) {
	s.report(stepRule(rule), diag.Error, fmt.Sprintf("failed to resolve %s, err: %s", l, reason), Pos{}, "variables", key, "lookup")
}

// lookupNames are the names of a lookup, one per kind.
func lookupNames(l *variable.Lookup) []*string {
	return []*string{
		&l.Alert, &l.ClusterPolicy, &l.Cluster, &l.Dashboard, &l.InstancePool, &l.Job, &l.Metastore,
		&l.NotificationDestination, &l.Pipeline, &l.Query, &l.ServicePrincipal, &l.UsagePolicy, &l.Warehouse,
	}
}

// lookupFields counts the kinds a lookup names.
func lookupFields(l *variable.Lookup) int {
	n := 0
	for _, p := range lookupNames(l) {
		if *p != "" {
			n++
		}
	}
	return n
}

// resolveLookup resolves the references in the names of a lookup (Go
// ResolveVariableReferencesInLookup). It reports a reference to a variable that has a lookup itself
// and returns false for it.
func (s *state) resolveLookup(key string, l *variable.Lookup) bool {
	for _, p := range lookupNames(l) {
		for _, r := range rt.Refs(*p) {
			segs := strings.Split(r, ".")
			if len(segs) < 2 || segs[0] != "var" && segs[0] != "variables" {
				continue
			}
			if o := s.cfg.Variables[segs[1]]; o != nil && o.Lookup != nil && lookupFields(o.Lookup) > 0 {
				s.report(stepRule("variables.*.lookup#check#3"), diag.Error, "lookup variables cannot contain references to another lookup variables", Pos{}, "variables", key, "lookup")
				return false
			}
		}
		if rt.HasRefText(*p) {
			*p = s.refResolved(*p)
		}
	}
	return true
}
