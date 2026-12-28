package rules

import (
	"fmt"
	"reflect"
	"strings"

	"github.com/databricks/cli/bundle/config/mutator"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/bundle/direct/dresources"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/structs/structaccess"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/cli/libs/structs/structvar"
)

// A lifecycle trigger of a job run sets exactly one of on_bundle_deploy, on_file_change and
// on_value_change; on_bundle_deploy is true, on_file_change a pattern of synced files, and
// on_value_change watches values, not whole objects or lists.
func checkJobRunTrigger(
	trigger resources.JobRunTrigger, // resources.job_runs.*.lifecycle.triggers[*]
	path *structpath.PathNode,
	bundleRoot string, // b.BundleRootPath
	syncRoot string, // b.SyncRootPath
) diag.Diagnostics {
	at := func(summary, key string) diag.Diagnostics {
		d := failure(summary, "")
		if key != "" {
			d[0].Paths = []*structpath.PathNode{structpath.NewStringKey(path, key)}
		}
		return d
	}
	switch trigger.ArmedCount() {
	case 0:
		return at("lifecycle.triggers entry must set on_bundle_deploy, on_file_change, or on_value_change", "")
	case 1:
	default:
		return at("lifecycle.triggers entry must set only one of on_bundle_deploy, on_file_change, or on_value_change", "")
	}
	var diags diag.Diagnostics
	if trigger.OnBundleDeploy != nil && !*trigger.OnBundleDeploy {
		diags = diags.Extend(at("lifecycle.triggers.on_bundle_deploy must be true when set", "on_bundle_deploy"))
	}
	if expr, ok := trigger.OnValueChange.(string); ok {
		for _, summary := range compositeReferences(expr) {
			diags = diags.Extend(at(summary, "on_value_change"))
		}
	}
	if trigger.OnFileChange != nil {
		if strings.TrimSpace(*trigger.OnFileChange) == "" {
			return diags.Extend(at("lifecycle.triggers.on_file_change must be non-empty when set", "on_file_change"))
		}
		if _, summary := mutator.FileTriggerPattern(bundleRoot, syncRoot, *trigger.OnFileChange); summary != "" {
			diags = diags.Extend(at(summary, "on_file_change"))
		}
	}
	return diags
}

// compositeReferences are the summaries of the references in expr to a whole object or list of a
// resource: a value change of one cannot be watched.
func compositeReferences(expr string) []string {
	return resourceFieldTypes{}.composite(expr)
}

type resourceFieldTypes map[string]*dresources.Adapter

// composite reports each ${resources.*} reference in expr that names a whole
// resource, or a field that is a map, a list or an object. A config value like that
// is stored as JSON, but a resource field only resolves at deploy time, where it
// cannot become a string; reject it here rather than fail planning for the whole
// bundle. A reference whose field type is unknown is left to the planner.
func (f resourceFieldTypes) composite(expr string) []string {
	ref, ok := structvar.NewRef(expr)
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
