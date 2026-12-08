package mutator

import (
	"context"
	"fmt"
	"reflect"
	"strings"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/direct/dresources"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/dyn/dynvar"
	"github.com/databricks/cli/libs/structs/structaccess"
	"github.com/databricks/cli/libs/structs/structpath"
)

type validateJobRunTriggers struct{}

// ValidateJobRunTriggers rejects invalid lifecycle.triggers on job_runs.
func ValidateJobRunTriggers() bundle.Mutator {
	return &validateJobRunTriggers{}
}

func (*validateJobRunTriggers) Name() string {
	return "ValidateJobRunTriggers"
}

func (*validateJobRunTriggers) Apply(_ context.Context, b *bundle.Bundle) diag.Diagnostics {
	var diags diag.Diagnostics
	fieldTypes := resourceFieldTypes{}
	for name, jr := range b.Config.Resources.JobRuns {
		if jr == nil || jr.Lifecycle == nil {
			continue
		}
		for i, t := range jr.Lifecycle.Triggers {
			path := fmt.Sprintf("resources.job_runs.%s.lifecycle.triggers[%d]", name, i)
			armed := t.ArmedCount()
			if armed == 0 {
				diags = diags.Append(diag.Diagnostic{
					Severity:  diag.Error,
					Summary:   "lifecycle.triggers entry must set on_bundle_deploy, on_file_change, or on_value_change",
					Locations: b.Config.GetLocations(path),
				})
				continue
			}
			if armed > 1 {
				diags = diags.Append(diag.Diagnostic{
					Severity:  diag.Error,
					Summary:   "lifecycle.triggers entry must set only one of on_bundle_deploy, on_file_change, or on_value_change",
					Locations: b.Config.GetLocations(path),
				})
				continue
			}
			if t.OnBundleDeploy != nil && !*t.OnBundleDeploy {
				diags = diags.Append(diag.Diagnostic{
					Severity:  diag.Error,
					Summary:   "lifecycle.triggers.on_bundle_deploy must be true when set",
					Locations: b.Config.GetLocations(path + ".on_bundle_deploy"),
				})
			}
			if expr, ok := t.OnValueChange.(string); ok {
				for _, summary := range fieldTypes.composite(expr) {
					diags = diags.Append(diag.Diagnostic{
						Severity:  diag.Error,
						Summary:   summary,
						Locations: b.Config.GetLocations(path + ".on_value_change"),
					})
				}
			}
			if t.OnFileChange != nil {
				if strings.TrimSpace(*t.OnFileChange) == "" {
					diags = diags.Append(diag.Diagnostic{
						Severity:  diag.Error,
						Summary:   "lifecycle.triggers.on_file_change must be non-empty when set",
						Locations: b.Config.GetLocations(path + ".on_file_change"),
					})
					continue
				}
				// Report bad patterns at validate time; hashing only runs on deploy.
				_, patternDiags := validateFileTriggerPattern(b, path+".on_file_change", *t.OnFileChange)
				diags = diags.Extend(patternDiags)
			}
		}
	}
	return diags
}

// resourceFieldTypes looks up the types of fields that ${resources.*} references
// point to, through the direct engine's resource types.
type resourceFieldTypes map[string]*dresources.Adapter

// composite reports each ${resources.*} reference in expr that names a whole
// resource, or a field that is a map, a list or an object. A config value like that
// is stored as JSON, but a resource field only resolves at deploy time, where it
// cannot become a string; reject it here rather than fail planning for the whole
// bundle. A reference whose field type is unknown is left to the planner.
func (f resourceFieldTypes) composite(expr string) []string {
	ref, ok := dynvar.NewRef(dyn.V(expr))
	if !ok {
		return nil
	}
	var summaries []string
	for _, reference := range ref.References() {
		path, err := structpath.ParsePath(reference)
		if err != nil || path.Len() < 3 || path.Prefix(1).String() != "resources" {
			continue
		}
		typ, ok := f.fieldType(path.Prefix(2).SkipPrefix(1).String(), path.SkipPrefix(3))
		if !ok {
			continue
		}
		var what string
		switch typ.Kind() {
		case reflect.Map:
			what = "a map"
		case reflect.Slice, reflect.Array:
			what = "a list"
		case reflect.Struct:
			what = "an object"
		default:
			continue
		}
		summaries = append(summaries, fmt.Sprintf("lifecycle.triggers.on_value_change cannot watch ${%s}: it is %s; watch one of its fields instead", reference, what))
	}
	return summaries
}

func (f resourceFieldTypes) fieldType(group string, field *structpath.PathNode) (reflect.Type, bool) {
	adapter, ok := f[group]
	if !ok {
		if typedNil, supported := dresources.SupportedResources[group]; supported {
			adapter, _ = dresources.NewAdapter(typedNil, group, nil)
		}
		f[group] = adapter
	}
	if adapter == nil {
		return nil, false
	}
	for _, typ := range []reflect.Type{adapter.StateType(), adapter.RemoteType()} {
		if typ == nil {
			continue
		}
		if fieldType, err := structaccess.TypeAt(typ, field); err == nil {
			return fieldType, true
		}
	}
	return nil, false
}
