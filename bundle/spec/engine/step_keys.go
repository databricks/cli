package engine

import (
	"cmp"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"

	"github.com/databricks/cli/bundle/spec/rt"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/structs/structpath"
)

// resourceKey is one resource of the root: its group, its key and its path.
type resourceKey struct {
	group, key string
	path       *structpath.PathNode
	// null is set for an entry written without a value.
	null bool
}

// resourceKeys lists the resources of the root, the groups in the order of config.Resources and the
// keys of a group sorted. An entry written with a null is listed too.
func (s *state) resourceKeys() []resourceKey {
	var out []resourceKey
	v := reflect.ValueOf(&s.cfg.Resources).Elem()
	t := v.Type()
	for i := range t.NumField() {
		if v.Field(i).Kind() != reflect.Map || v.Field(i).Len() == 0 {
			continue
		}
		group, _, _ := strings.Cut(t.Field(i).Tag.Get("json"), ",")
		at := len(out)
		for it := v.Field(i).MapRange(); it.Next(); {
			k := it.Key().String()
			null := it.Value().Kind() == reflect.Pointer && it.Value().IsNil()
			out = append(out, resourceKey{group: group, key: k, path: pathOf([]any{"resources", group, k}), null: null})
		}
		slices.SortFunc(out[at:], func(a, b resourceKey) int { return strings.Compare(a.key, b.key) })
	}
	return out
}

// stepResourceKeys checks the keys of the resources and of the scripts once the files are merged
// and before a target is: a key holds no reference, in the root and in every target (Go
// validate/no_variable_reference_in_resource_key.go), and a key is defined once across the resource
// types, the scripts and the files (validate/unique_resource_keys.go). Go runs the two one after
// the other, so a key with a reference hides a key that is defined twice. The resources of a
// target that is not selected are not decoded: their keys come from the check of the load.
//
//spec:phase load
//spec:claims resources.*.*#check#1
//spec:claims resources.*.*#check#2
//spec:claims targets.*.resources.*.*#check#1
//spec:claims scripts.*#check#1
func (s *state) stepResourceKeys() {
	keys := s.resourceKeys()
	n := len(s.diags)
	for _, r := range keys {
		if len(rt.RefMatches(r.key)) > 0 {
			s.report(stepRule("resources.*.*#check#1"), diag.Error, fmt.Sprintf("resource key %q must not contain variable references", r.key),
				Pos{}, "resources", r.group, r.key)
		}
	}
	for _, r := range s.targetRefKeys {
		s.report(stepRule("targets.*.resources.*.*#check#1"), diag.Error, fmt.Sprintf("resource key %q must not contain variable references", r.key),
			r.pos, "targets", r.target, "resources", r.group, r.key)
	}
	if len(s.diags) > n {
		return
	}
	type places struct {
		paths    []*structpath.PathNode
		locs     []diag.Location
		resource bool
	}
	byKey := map[string]*places{}
	add := func(key string, path *structpath.PathNode, resource bool) {
		p := byKey[key]
		if p == nil {
			p = &places{}
			byKey[key] = p
		}
		p.paths = append(p.paths, path)
		p.locs = append(p.locs, s.meta.Locate(path)...)
		p.resource = p.resource || resource
	}
	for _, r := range keys {
		add(r.key, r.path, true)
	}
	for k := range s.cfg.Scripts {
		add(k, pathOf([]any{"scripts", k}), false)
	}
	for _, k := range slices.Sorted(maps.Keys(byKey)) {
		p := byKey[k]
		if len(p.locs) <= 1 {
			continue
		}
		slices.SortFunc(p.locs, func(a, b diag.Location) int {
			return cmp.Or(cmp.Compare(a.File, b.File), cmp.Compare(a.Line, b.Line), cmp.Compare(a.Column, b.Column))
		})
		slices.SortFunc(p.paths, func(a, b *structpath.PathNode) int { return cmp.Compare(a.String(), b.String()) })
		rule := stepRule("scripts.*#check#1")
		if p.resource {
			rule = stepRule("resources.*.*#check#2")
		}
		s.diags = append(s.diags, Diagnostic{
			Diagnostic: diag.Diagnostic{Severity: diag.Error, Summary: "multiple resources or scripts have been defined with the same key: " + k, Locations: p.locs, Paths: p.paths},
			Rule:       rule,
		})
	}
}
