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

func (*recordNumberTextTelemetry) Apply(_ context.Context, b *bundle.Bundle) diag.Diagnostics {
	byLocation := map[diag.Location]config.NumberText{}
	for _, n := range b.Config.NumberTexts() {
		byLocation[n.Location] = n
	}
	if len(byLocation) == 0 {
		return nil
	}
	// Merge the lists keyed by name, such as tasks by task_key, as a later mutator does: a
	// target's task replaces the fields of the root's task with the same key.
	root, err := MergeKeyedLists(b.Config.Value())
	if err != nil {
		return diag.FromErr(err)
	}

	r := &numberTextRecorder{byLocation: byLocation, root: root, telemetry: &b.Telemetry, groups: map[numberTextGroup]bool{}}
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
	var out []numberAt
	_, _ = dyn.Walk(base, func(sub dyn.Path, v dyn.Value) (dyn.Value, error) {
		if n, ok := r.recorded(v); ok {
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
	r.groups[classifyNumberTextPath(path, isMapKey(path))] = true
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
			if isStringDestination(dest) && at.n.FieldText() != at.n.Text {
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

	// A job_run trigger value is stored as the text of its numbers, whatever its type.
	trigger := isJobRunTrigger(path)
	s, isString := v.AsString()
	if !trigger && (!isString || !isStringDestination(path)) {
		if isString {
			r.recordWholeReference(path, s)
		}
		return v, nil
	}

	// The number written in the field: sent as formatted for a string field.
	if n, ok := r.recorded(v); ok {
		if n.FieldText() != n.Text {
			r.record(path, []config.NumberText{n})
		}
		return v, nil
	}
	if !isString {
		return v, nil
	}

	// A reference in the field: a whole reference is sent as formatted for a string field,
	// one inside a longer string as interpolated.
	ref, ok := dynvar.NewRef(v)
	if !ok {
		return v, nil
	}
	pure := dynvar.IsPureVariableReference(s)
	var used []config.NumberText
	for _, reference := range ref.References() {
		for _, at := range r.numbersOf(reference) {
			if (pure && at.n.FieldText() != at.n.Text) || (!pure && at.n.InterpolatedText() != at.n.Text) {
				used = append(used, at.n)
			}
		}
	}
	if len(used) > 0 {
		r.telemetry.YAMLNumberViaReference = true
		r.record(path, used)
	}
	return v, nil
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

// isStringDestination reports whether the configuration declares a string at path. The type
// decides, not the value: a whole reference in a number field is a string until resolved, and
// the fields below a whole reference in a struct have no value yet.
func isStringDestination(path dyn.Path) bool {
	t, err := structaccess.TypeAt(reflect.TypeFor[config.Root](), numberTextStructPath(path))
	return err == nil && t.Kind() == reflect.String
}

// isMapKey reports whether the last component of path is a key of a map, which the user
// names, rather than a field the configuration declares.
func isMapKey(path dyn.Path) bool {
	t, err := structaccess.TypeAt(reflect.TypeFor[config.Root](), numberTextStructPath(path[:len(path)-1]))
	return err == nil && t.Kind() == reflect.Map
}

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
