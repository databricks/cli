package resourcemutator

import (
	"context"
	"reflect"
	"slices"
	"strings"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/direct/dresources"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/dyn/dynvar"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/structs/structaccess"
	"github.com/databricks/cli/libs/structs/structpath"
)

type recordNumberTextTelemetry struct{}

// RecordNumberTextTelemetry records in b.Telemetry where the selected target uses an
// unquoted number in a string field whose text differs from how the CLI formats it
// (config.NumberText), grouped by what keeping its text would change for a deployed
// bundle, and how the number is written. Nothing it records changes the configuration.
//
// A number reaches a field written in it, or through a reference in it: to a variable
// (var.x, var.x[1], variables.x.default), the bundle name or another resource's field; a whole
// reference to a map or list reaches the fields below it. It runs before references outside
// resources are resolved, so all are still there. A value in the merged configuration is a
// recorded number when it has its location. Not followed: a reference whose value is itself
// a reference, such as a variable defaulting to ${var.y}, and resources added by Python.
func RecordNumberTextTelemetry() bundle.Mutator {
	return &recordNumberTextTelemetry{}
}

func (*recordNumberTextTelemetry) Name() string {
	return "RecordNumberTextTelemetry"
}

// numberTextGroup is what keeping a number's text would change in a deployed bundle.
type numberTextGroup int

const (
	// The bundle's workspace root or state path: the bundle would move.
	numberTextDeploymentPath numberTextGroup = iota
	// A field that is a resource's ID (provided_id_fields): the resource would be recreated.
	numberTextResourceID
	// Another field whose change recreates the resource (recreate_on_changes).
	numberTextRecreateField
	// A field whose change renames the resource in place (updatable_id_fields).
	numberTextRenameField
	// A job_run trigger value: the run would fire again.
	numberTextJobRunTrigger
	// A field that names another object by its ID, such as policy_id: today's formatting breaks it.
	numberTextExternalID
	// Any other string field: its value would update.
	numberTextOtherString
)

// numberTextAliases maps, per resource type, a top-level configuration field to the state
// field the lifecycle rules name, where PrepareState renames it.
// TestNumberTextRuleFieldsExistInConfig checks that every other rule field is a
// configuration field.
var numberTextAliases = map[string]map[string]string{
	"secret_scopes": {
		"name":              "scope",
		"backend_type":      "scope_backend_type",
		"keyvault_metadata": "backend_azure_keyvault",
	},
}

func (*recordNumberTextTelemetry) Apply(ctx context.Context, b *bundle.Bundle) diag.Diagnostics {
	byLocation := map[diag.Location]config.NumberText{}
	for _, n := range b.Config.NumberTexts() {
		byLocation[n.Location] = n
	}
	if len(byLocation) == 0 {
		return nil
	}
	// Merge the lists keyed by name, such as tasks by task_key, as a later mutator does: a
	// target's task replaces the fields of the root's task with the same key.
	// When the merge fails, the mutator that merges them later reports it; telemetry is skipped
	// rather than failing the command or counting the base items too.
	root, err := MergeKeyedLists(b.Config.Value())
	if err != nil {
		log.Debugf(ctx, "unquoted number telemetry not recorded: %s", err)
		return nil
	}

	r := &numberTextRecorder{byLocation: byLocation, root: root, telemetry: &b.Telemetry, groups: map[numberTextGroup]bool{}, types: map[string]reflect.Type{}}
	_, _ = dyn.Walk(root, r.visit)

	b.Telemetry.YAMLNumberInDeploymentPath = r.groups[numberTextDeploymentPath]
	b.Telemetry.YAMLNumberInResourceID = r.groups[numberTextResourceID]
	b.Telemetry.YAMLNumberInRecreateField = r.groups[numberTextRecreateField]
	b.Telemetry.YAMLNumberInRenameField = r.groups[numberTextRenameField]
	b.Telemetry.YAMLNumberInJobRunTrigger = r.groups[numberTextJobRunTrigger]
	b.Telemetry.YAMLNumberInExternalID = r.groups[numberTextExternalID]
	b.Telemetry.YAMLNumberInOtherString = r.groups[numberTextOtherString]
	return nil
}

// numberTextRecorder walks the merged configuration and records where the recorded numbers land.
type numberTextRecorder struct {
	byLocation map[diag.Location]config.NumberText
	root       dyn.Value
	telemetry  *bundle.Telemetry
	groups     map[numberTextGroup]bool
	// types caches the declared type of each path visited (see typeAt).
	types map[string]reflect.Type
}

// recorded returns the number v is, if it is one of the recorded numbers: it has its location.
// A value a target, a file or --var set instead has another location, or none.
func (r *numberTextRecorder) recorded(v dyn.Value) (config.NumberText, bool) {
	n, ok := r.byLocation[v.Location()]
	return n, ok
}

// numbersOf returns the recorded numbers in the value a reference selects, each with its path
// inside that value: var.x and var.versions[1] select in the variable's value (set from its
// default, a target, the overrides file or --var), other references such as
// variables.x.default, bundle.name or resources.jobs.j.name select in the configuration.
func (r *numberTextRecorder) numbersOf(reference string) []numberAt {
	path := reference
	if rest, ok := strings.CutPrefix(reference, "var."); ok {
		name, sub := splitVariableReference(rest)
		path = "variables." + name + ".value" + sub
	}
	p, err := dyn.NewPathFromString(path)
	if err != nil {
		return nil
	}
	base, err := dyn.GetByPath(r.root, p)
	if err != nil {
		return nil
	}
	// A reference to a field outside the variables resolves to the value the field is deployed
	// with: a number field gives the number, not its text, so it is not counted.
	variable := p[0].Key() == "variables"
	var out []numberAt
	_, _ = dyn.Walk(base, func(sub dyn.Path, v dyn.Value) (dyn.Value, error) {
		n, ok := r.recorded(v)
		if !ok {
			return v, nil
		}
		if kind := r.fieldKind(append(slices.Clone(p), sub...)); variable || kind == reflect.String || kind == reflect.Interface {
			out = append(out, numberAt{n: n, path: slices.Clone(sub)})
		}
		return v, nil
	})
	return out
}

// record notes that the numbers ns land in the field at path.
func (r *numberTextRecorder) record(path dyn.Path, ns []config.NumberText) {
	if len(ns) == 0 {
		return
	}
	r.groups[classifyNumberTextPath(path, r.isMapKey(path))] = true
	for _, n := range ns {
		switch {
		case hasLeadingZero(n.Text):
			r.telemetry.YAMLNumberLeadingZero = true
		case hasTrailingZero(n.Text):
			r.telemetry.YAMLNumberTrailingZero = true
		default:
			r.telemetry.YAMLNumberOtherSpelling = true
		}
	}
}

// recordWholeReference records the numbers a whole reference in a map, list or struct field
// selects, in the string fields below it.
func (r *numberTextRecorder) recordWholeReference(path dyn.Path, s string) {
	if !dynvar.IsPureVariableReference(s) {
		return
	}
	ref, ok := dynvar.NewRef(dyn.V(s))
	if !ok {
		return
	}
	for _, reference := range ref.References() {
		for _, at := range r.numbersOf(reference) {
			dest := append(slices.Clone(path), at.path...)
			if r.fieldKind(dest) == reflect.String && at.n.FieldText() != at.n.Text {
				r.telemetry.YAMLNumberViaReference = true
				r.record(dest, []config.NumberText{at.n})
			}
		}
	}
}

func (r *numberTextRecorder) visit(path dyn.Path, v dyn.Value) (dyn.Value, error) {
	if len(path) == 1 && slices.Contains([]string{"targets", "environments", "variables"}, path[0].Key()) {
		// Merged into the configuration already, or read through references.
		return v, dyn.ErrSkip
	}

	s, isString := v.AsString()
	trigger := isJobRunTrigger(path)
	kind := r.fieldKind(path)

	switch {
	case trigger:
		// Stored as text whatever its type: a scalar with strconv, a map or a list as JSON.
		if n, ok := r.recorded(v); ok {
			if len(path) > jobRunTriggerValueLen {
				r.countIf(path, n, n.JSONText())
			} else {
				r.countIf(path, n, n.FieldText())
			}
			return v, nil
		}
		if isString {
			r.recordReferences(path, s, len(path) > jobRunTriggerValueLen)
		}
	case kind == reflect.String:
		if n, ok := r.recorded(v); ok {
			// The number written in the field: sent as formatted for a string field.
			r.countIf(path, n, n.FieldText())
			return v, nil
		}
		if isString {
			r.recordReferences(path, s, false)
		}
	case kind == reflect.Interface:
		// A number in an any field stays a number; only an interpolation into a string formats it.
		if isString && !dynvar.IsPureVariableReference(s) {
			r.recordReferences(path, s, false)
		}
	case isString:
		// A whole reference in a map, list or struct field puts the numbers it selects into the
		// string fields below it.
		r.recordWholeReference(path, s)
	}
	return v, nil
}

// countIf records the number n in the field at path if sent is not its text.
func (r *numberTextRecorder) countIf(path dyn.Path, n config.NumberText, sent string) {
	if sent != n.Text {
		r.record(path, []config.NumberText{n})
	}
}

// recordReferences records the numbers the references in the string s select, in the field at
// path. A whole reference is sent as formatted for a string field, or as JSON for a part of a
// map or list in a trigger; one inside a longer string is sent as interpolated.
func (r *numberTextRecorder) recordReferences(path dyn.Path, s string, inJSON bool) {
	ref, ok := dynvar.NewRef(dyn.V(s))
	if !ok {
		return
	}
	pure := dynvar.IsPureVariableReference(s)
	var used []config.NumberText
	for _, reference := range ref.References() {
		for _, at := range r.numbersOf(reference) {
			sent := at.n.InterpolatedText()
			if pure {
				sent = at.n.FieldText()
				if inJSON || len(at.path) > 0 {
					sent = at.n.JSONText()
				}
			}
			if sent != at.n.Text {
				used = append(used, at.n)
			}
		}
	}
	if len(used) > 0 {
		r.telemetry.YAMLNumberViaReference = true
		r.record(path, used)
	}
}

// splitVariableReference splits "versions[1].x" into the variable name "versions" and the
// path into its value "[1].x".
func splitVariableReference(ref string) (string, string) {
	if i := strings.IndexAny(ref, ".["); i >= 0 {
		return ref[:i], ref[i:]
	}
	return ref, ""
}

// hasLeadingZero reports a leading zero before another digit: 007, -01.
func hasLeadingZero(text string) bool {
	text = strings.TrimLeft(text, "+-")
	return len(text) >= 2 && text[0] == '0' && text[1] >= '0' && text[1] <= '9'
}

// hasTrailingZero reports a trailing zero after the decimal point, without an exponent: 3.10, 1.0.
func hasTrailingZero(text string) bool {
	return strings.Contains(text, ".") && !strings.ContainsAny(text, "eE") && strings.HasSuffix(text, "0")
}

// numberAt is a recorded number at a path inside the value a reference selects.
type numberAt struct {
	n    config.NumberText
	path dyn.Path
}

// typeAt returns the type the configuration declares at path, or nil when it declares none.
// Each node's type is derived from its parent's with one step and cached, so the walk resolves
// every path once instead of every prefix of it.
func (r *numberTextRecorder) typeAt(path dyn.Path) reflect.Type {
	if len(path) == 0 {
		return reflect.TypeFor[config.Root]()
	}
	key := path.String()
	if t, ok := r.types[key]; ok {
		return t
	}
	var t reflect.Type
	if parent := r.typeAt(path[:len(path)-1]); parent != nil {
		if parent.Kind() == reflect.Interface {
			// Anything below an any field is any.
			t = parent
		} else if step, err := structaccess.TypeAt(parent, numberTextStructPath(path[len(path)-1:])); err == nil {
			t = step
		}
	}
	r.types[key] = t
	return t
}

// fieldKind returns the kind of the field the configuration declares at path, reflect.Interface
// for any path inside an any field, or reflect.Invalid. The type decides, not the value: a whole
// reference in a number field is a string until resolved, and the fields below a whole
// reference in a struct have no value yet.
func (r *numberTextRecorder) fieldKind(path dyn.Path) reflect.Kind {
	if t := r.typeAt(path); t != nil {
		return t.Kind()
	}
	return reflect.Invalid
}

// isMapKey reports whether the last component of path is a key of a map, which the user
// names, rather than a field the configuration declares.
func (r *numberTextRecorder) isMapKey(path dyn.Path) bool {
	return r.fieldKind(path[:len(path)-1]) == reflect.Map
}

// jobRunTriggerValueLen is the length of a trigger value's path:
// resources.job_runs.<key>.lifecycle.triggers[<i>].on_value_change.
const jobRunTriggerValueLen = 7

func isJobRunTrigger(path dyn.Path) bool {
	return len(path) >= 5 && path[0].Key() == "resources" && path[1].Key() == "job_runs" &&
		path[3].Key() == "lifecycle" && path[4].Key() == "triggers"
}

// classifyNumberTextPath returns what keeping a number's text in the field at path would
// change for a deployed bundle.
func classifyNumberTextPath(path dyn.Path, mapKey bool) numberTextGroup {
	switch path[0].Key() {
	case "bundle":
		if len(path) >= 2 && path[1].Key() == "name" {
			return numberTextDeploymentPath
		}
	case "workspace":
		// The paths a deployment lives at; other workspace settings, such as the profile, are not.
		if len(path) == 2 && slices.Contains([]string{"root_path", "state_path", "file_path", "artifact_path", "resource_path"}, path[1].Key()) {
			return numberTextDeploymentPath
		}
	case "presets":
		// The prefix goes into resource names, some of which are IDs.
		if len(path) >= 2 && path[1].Key() == "name_prefix" {
			return numberTextResourceID
		}
	case "resources":
		if len(path) >= 4 {
			return classifyResourceField(path[1].Key(), path[3:], mapKey)
		}
	}
	return numberTextOtherString
}

func classifyResourceField(resourceType string, field dyn.Path, mapKey bool) numberTextGroup {
	if resourceType == "job_runs" && len(field) >= 2 && field[0].Key() == "lifecycle" && field[1].Key() == "triggers" {
		return numberTextJobRunTrigger
	}
	if alias, ok := numberTextAliases[resourceType][field[0].Key()]; ok {
		field = dyn.NewPath(dyn.Key(alias)).Append(field[1:]...)
	}
	path := numberTextStructPath(field)

	for _, cfg := range []*dresources.ResourceLifecycleConfig{dresources.GetResourceConfig(resourceType), dresources.GetGeneratedResourceConfig(resourceType)} {
		if matchesNumberTextRule(path, cfg.ProvidedIDRules()) {
			return numberTextResourceID
		}
	}
	for _, cfg := range []*dresources.ResourceLifecycleConfig{dresources.GetResourceConfig(resourceType), dresources.GetGeneratedResourceConfig(resourceType)} {
		if matchesNumberTextRule(path, cfg.RecreateOnChanges) {
			return numberTextRecreateField
		}
		if matchesNumberTextRule(path, cfg.UpdatableIDFields) {
			return numberTextRenameField
		}
	}
	// A declared field such as policy_id; a map key the user names, such as a tag, is not one.
	if last := field[len(field)-1].Key(); !mapKey && strings.HasSuffix(last, "_id") {
		return numberTextExternalID
	}
	return numberTextOtherString
}

func matchesNumberTextRule(path *structpath.PathNode, rules []dresources.FieldRule) bool {
	for _, r := range rules {
		// A rule without a field covers the whole resource.
		if r.Field == nil || path.HasPatternPrefix(r.Field) {
			return true
		}
	}
	return false
}

func numberTextStructPath(p dyn.Path) *structpath.PathNode {
	var node *structpath.PathNode
	for _, c := range p {
		if key := c.Key(); key != "" {
			node = structpath.NewStringKey(node, key)
		} else {
			node = structpath.NewIndex(node, c.Index())
		}
	}
	return node
}
