package config

import (
	"reflect"
	"slices"

	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/cli/libs/structs/structvar"
	"go.yaml.in/yaml/v4"
)

// FileResource is a resource that a configuration file defines or configures.
type FileResource struct {
	// Group is the resource type (e.g. "jobs") and Name the resource key.
	Group, Name string
	Path        *structpath.PathNode
	Locations   []diag.Location
}

// Resources returns the resources the file defines under resources and under the
// resources of its targets, as decoding the file on its own lists them: those of known
// types whose value is a map, null or a reference.
func (f *ParsedFile) Resources() []FileResource {
	top := effectiveMapping(f.node)
	out := f.resourcesIn(mappingValue(top, "resources"), nil)
	targets := effectiveMapping(mappingValue(top, "targets"))
	if targets == nil {
		return out
	}
	for i := 0; i+1 < len(targets.Content); i += 2 {
		target := effectiveMapping(targets.Content[i+1])
		if target == nil {
			continue
		}
		prefix := structpath.NewPath(nil, "targets", targets.Content[i].Value)
		out = append(out, f.resourcesIn(mappingValue(target, "resources"), prefix)...)
	}
	return out
}

func (f *ParsedFile) resourcesIn(node *yaml.Node, prefix *structpath.PathNode) []FileResource {
	groups := effectiveMapping(node)
	if groups == nil {
		return nil
	}
	fields := structvar.GetStructInfo(reflect.TypeFor[Resources]()).Fields
	var out []FileResource
	for i := 0; i+1 < len(groups.Content); i += 2 {
		group := groups.Content[i].Value
		if _, ok := fields[group]; !ok {
			continue
		}
		entries := effectiveMapping(groups.Content[i+1])
		if entries == nil {
			continue
		}
		for j := 0; j+1 < len(entries.Content); j += 2 {
			value := dealias(entries.Content[j+1])
			if !decodesToResource(value) {
				continue
			}
			name := entries.Content[j].Value
			out = append(out, FileResource{
				Group:     group,
				Name:      name,
				Path:      structpath.NewPath(prefix, "resources", group, name),
				Locations: []diag.Location{{File: f.path, Line: value.Line, Column: value.Column}},
			})
		}
	}
	return out
}

// decodesToResource reports whether the value decodes into a resource: a map, a null, or
// a reference to a whole resource.
func decodesToResource(n *yaml.Node) bool {
	switch {
	case n.Kind == yaml.MappingNode:
		return true
	case n.Kind != yaml.ScalarNode:
		return false
	case n.ShortTag() == "!!null":
		return true
	default:
		return n.ShortTag() == "!!str" && structvar.IsPureVariableReference(n.Value)
	}
}

// IncludeLocations returns the locations of the file's include section if it includes
// any file, as decoding the file on its own finds it.
func (f *ParsedFile) IncludeLocations() []diag.Location {
	include := dealias(mappingValue(effectiveMapping(f.node), "include"))
	if include == nil || include.Kind != yaml.SequenceNode {
		return nil
	}
	if !slices.ContainsFunc(include.Content, decodesToString) {
		return nil
	}
	return []diag.Location{{File: f.path, Line: include.Line, Column: include.Column}}
}

// decodesToString reports whether the value decodes into a string: a scalar that is not null.
func decodesToString(n *yaml.Node) bool {
	n = dealias(n)
	return n.Kind == yaml.ScalarNode && n.ShortTag() != "!!null"
}
