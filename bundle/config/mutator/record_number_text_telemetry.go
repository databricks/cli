package mutator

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
	"github.com/databricks/cli/libs/structs/structaccess"
	"github.com/databricks/cli/libs/structs/structpath"
)

type recordNumberTextTelemetry struct{}

// RecordNumberTextTelemetry records in b.Telemetry where the selected target uses an
// unquoted number in a string field whose text differs from how the CLI formats it
// (config.NumberText), grouped by what keeping its text would change for a deployed
// bundle, and how the number is written. Nothing it records changes the configuration.
//
// A number reaches a field either written in it, or through a ${var.x} or ${bundle.name}
// reference in it. A reference through another variable's value is not followed.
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
	numbers, refs := b.Config.NumberTexts()
	target := b.Config.Bundle.Target

	// selected returns path without the targets.<name> prefix (or the legacy
	// environments.<name>), or false for another target.
	selected := func(path dyn.Path) (dyn.Path, bool) {
		if len(path) >= 2 && (path[0].Key() == "targets" || path[0].Key() == "environments") {
			if path[1].Key() != target {
				return nil, false
			}
			return path[2:], true
		}
		return path, true
	}

	groups := map[numberTextGroup]bool{}
	record := func(n config.NumberText) {
		switch {
		case hasLeadingZero(n.Text):
			b.Telemetry.YAMLNumberLeadingZero = true
		case hasTrailingZero(n.Text):
			b.Telemetry.YAMLNumberTrailingZero = true
		default:
			b.Telemetry.YAMLNumberOtherSpelling = true
		}
	}

	variables := map[string][]config.NumberText{}
	bundleName := false
	for _, n := range numbers {
		path, ok := selected(n.Path)
		if !ok || len(path) == 0 {
			continue
		}
		if path[0].Key() == "variables" && len(path) >= 2 {
			// A value passed with --var or the environment is a string and replaces the default.
			if b.Config.Value().Get("variables").Get(path[1].Key()).Get("value").Kind() == dyn.KindString {
				continue
			}
			variables[path[1].Key()] = append(variables[path[1].Key()], n)
			continue
		}
		if !isStringDestination(b, path) || !stillHasNumber(b, path, n) {
			continue
		}
		if path.String() == "bundle.name" {
			bundleName = true
		}
		groups[classifyNumberTextPath(path, isMapKey(b, path))] = true
		record(n)
	}

	for _, r := range refs {
		path, ok := selected(r.Path)
		if !ok || len(path) == 0 || path[0].Key() == "variables" || !isStringDestination(b, path) {
			continue
		}
		// Resources are resolved later, so the reference is still there unless an override replaced it.
		if path[0].Key() == "resources" && !strings.Contains(stringAt(b, path), "${") {
			continue
		}
		used := false
		for _, name := range r.Names {
			if name == "bundle.name" {
				used = used || bundleName
				continue
			}
			if ns, ok := variables[name]; ok {
				used = true
				b.Telemetry.YAMLNumberViaVariable = true
				for _, n := range ns {
					record(n)
				}
			}
		}
		if used {
			groups[classifyNumberTextPath(path, isMapKey(b, path))] = true
		}
	}

	b.Telemetry.YAMLNumberInDeploymentPath = groups[numberTextDeploymentPath]
	b.Telemetry.YAMLNumberInResourceID = groups[numberTextResourceID]
	b.Telemetry.YAMLNumberInRecreateField = groups[numberTextRecreateField]
	b.Telemetry.YAMLNumberInRenameField = groups[numberTextRenameField]
	b.Telemetry.YAMLNumberInJobRunTrigger = groups[numberTextJobRunTrigger]
	b.Telemetry.YAMLNumberInExternalID = groups[numberTextExternalID]
	b.Telemetry.YAMLNumberInOtherString = groups[numberTextOtherString]
	return nil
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

// isStringDestination reports whether the number at path is used as a string: the field is a
// string, or it is a job_run trigger, whose value is stored as text.
func isStringDestination(b *bundle.Bundle, path dyn.Path) bool {
	if isJobRunTrigger(path) {
		return true
	}
	v, err := structaccess.Get(&b.Config, numberTextStructPath(path))
	if err != nil {
		return false
	}
	_, ok := v.(string)
	return ok
}

// stillHasNumber reports whether the configuration still has the number n at path: a target
// override or a merged file can replace it.
func stillHasNumber(b *bundle.Bundle, path dyn.Path, n config.NumberText) bool {
	v, err := dyn.GetByPath(b.Config.Value(), path)
	if err != nil {
		return false
	}
	if s, ok := v.AsString(); ok {
		return s == config.FormatNumber(dyn.V(n.Value))
	}
	return v.AsAny() == n.Value
}

// stringAt returns the string at path, or "" when there is none.
func stringAt(b *bundle.Bundle, path dyn.Path) string {
	v, err := dyn.GetByPath(b.Config.Value(), path)
	if err != nil {
		return ""
	}
	s, _ := v.AsString()
	return s
}

// isMapKey reports whether the last component of path is a key of a map, which the user
// names, rather than a field the configuration declares.
func isMapKey(b *bundle.Bundle, path dyn.Path) bool {
	parent, err := structaccess.Get(&b.Config, numberTextStructPath(path[:len(path)-1]))
	if err != nil || parent == nil {
		return false
	}
	return reflect.ValueOf(parent).Kind() == reflect.Map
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
