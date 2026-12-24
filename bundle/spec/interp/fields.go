package interp

import (
	"encoding/json"
	"reflect"
	"regexp"
	"slices"
	"strings"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/spec/dspec"
	"github.com/databricks/cli/libs/structs/structinfo"
	"github.com/databricks/cli/libs/structs/structtag"
	sdkduration "github.com/databricks/databricks-sdk-go/common/types/duration"
	sdkfieldmask "github.com/databricks/databricks-sdk-go/common/types/fieldmask"
	sdktime "github.com/databricks/databricks-sdk-go/common/types/time"
)

// gen_fields.json is what the Python tools of the spec (lint.py, render.py) know of the config types:
// the Go type of every path a field header names, and every field whose bundle tag marks it internal
// or read-only. The types are Go's, so FieldsJSON reads them by reflection and the tools read the file.

// headerFacts is one field header of the spec: its paths, or a pattern that names no one type (a **,
// or a * over the fields of a struct). The key is the header with its type cut and its blanks removed,
// as both sides of the file can write it.
type headerFacts struct {
	Header  string      `json:"header"`
	Pattern bool        `json:"pattern,omitempty"`
	Paths   []pathFacts `json:"paths,omitempty"`
}

// pathFacts is one path of a header that is a field of the config: its Go type, its kind in the words
// of LANG.md, and the values of a string type that lists them.
type pathFacts struct {
	Path string   `json:"path"`
	Type string   `json:"type"`
	Kind string   `json:"kind"`
	Enum []string `json:"enum,omitempty"`
}

// taggedField is a field with a bundle tag option, by its pattern path from the root.
type taggedField struct {
	Path     string `json:"path"`
	Internal bool   `json:"internal,omitempty"`
	ReadOnly bool   `json:"readonly,omitempty"`
}

// textTypes are the SDK types that are one string in JSON and in a file: a duration, a time, a
// field mask.
var textTypes = []reflect.Type{
	reflect.TypeFor[sdkduration.Duration](),
	reflect.TypeFor[sdktime.Time](),
	reflect.TypeFor[sdkfieldmask.FieldMask](),
}

// headerCutRE ends the path of a field header: the type after " : ", or a note after two spaces.
var headerCutRE = regexp.MustCompile(`\s+:\s|\s{2,}`)

// headerKey is a header as the key of the file: the path part without blanks.
func headerKey(h string) string {
	if loc := headerCutRE.FindStringIndex(h); loc != nil {
		h = h[:loc[0]]
	}
	return strings.Join(strings.Fields(h), "")
}

// FieldsJSON is the content of gen_fields.json for the spec src.
func FieldsJSON(src string) string {
	spec := dspec.Parse(src)
	resourceTypes := map[string]bool{}
	for _, k := range structKeys(reflect.TypeFor[config.Resources]()) {
		resourceTypes[k] = true
	}
	var headers []headerFacts
	seen := map[string]bool{}
	for _, r := range spec.Rules {
		if r.Field == "" || seen[headerKey(r.Field)] {
			continue
		}
		seen[headerKey(r.Field)] = true
		// a ** names no one type, also under a type wildcard, which expands it to no resource type
		h := headerFacts{Header: headerKey(r.Field), Pattern: strings.Contains(r.Field, "**")}
		for _, p := range expandTypeWildcard(expandHeader(r.Field, resourceTypes)) {
			if strings.Contains(p, "**") || wildcardOverStruct(p) {
				h.Pattern = true
				continue
			}
			if t, ok := schemaReflectType(patternPath(p)); ok {
				h.Paths = append(h.Paths, pathFacts{Path: p, Type: goTypeName(t), Kind: langKind(t), Enum: enumOf(t)})
			}
		}
		headers = append(headers, h)
	}
	slices.SortFunc(headers, func(a, b headerFacts) int { return strings.Compare(a.Header, b.Header) })
	var tagged []taggedField
	walkTagged(schemaRoot, "", map[reflect.Type]int{}, &tagged)
	slices.SortFunc(tagged, func(a, b taggedField) int { return strings.Compare(a.Path, b.Path) })

	var sb strings.Builder
	sb.WriteString("{\n\"headers\": [\n")
	for i, h := range headers {
		writeLine(&sb, h, i == len(headers)-1)
	}
	sb.WriteString("],\n\"tagged\": [\n")
	for i, t := range tagged {
		writeLine(&sb, t, i == len(tagged)-1)
	}
	sb.WriteString("]\n}\n")
	return sb.String()
}

// expandTypeWildcard expands a type wildcard (resources.*.*.f) into one pattern per resource type
// whose resources have the field f, so each names one Go type.
func expandTypeWildcard(pats []string) []string {
	var out []string
	for _, p := range pats {
		after, ok := strings.CutPrefix(p, "resources.*.*.")
		if !ok {
			out = append(out, p)
			continue
		}
		groups := structKeys(reflect.TypeFor[config.Resources]())
		slices.Sort(groups)
		for _, g := range groups {
			q := "resources." + g + ".*." + after
			if _, ok := schemaReflectType(patternPath(q)); ok {
				out = append(out, q)
			}
		}
	}
	return out
}

// patternPath is a header pattern as a path: a * is a map key and [*] a list index, which is all the
// type of the path depends on.
func patternPath(p string) path {
	var out path
	for _, t := range compilePattern(p) {
		switch t.kind {
		case tokAnyIdx:
			out = append(out, seg{IsIdx: true})
		case tokAnyKey:
			out = append(out, seg{Key: "*"})
		default:
			out = append(out, seg{Key: t.name})
		}
	}
	return out
}

// wildcardOverStruct is whether a * of the pattern p stands for the fields of a struct, so the
// pattern names no one type.
func wildcardOverStruct(p string) bool {
	pp := patternPath(p)
	for i, s := range pp {
		if s.Key != "*" || s.IsIdx {
			continue
		}
		t, ok := schemaReflectType(pp[:i])
		if ok && deref(t).Kind() == reflect.Struct {
			return true
		}
	}
	return false
}

// goTypeName is the Go type expression of t, with any for an interface.
func goTypeName(t reflect.Type) string {
	switch t.Kind() {
	case reflect.Pointer:
		return "*" + goTypeName(t.Elem())
	case reflect.Slice:
		return "[]" + goTypeName(t.Elem())
	case reflect.Map:
		return "map[" + goTypeName(t.Key()) + "]" + goTypeName(t.Elem())
	case reflect.Interface:
		return "any"
	default:
		return t.String()
	}
}

// langKind is the kind of t in the words of LANG.md.
func langKind(t reflect.Type) string {
	t = deref(t)
	if slices.Contains(textTypes, t) {
		return "string"
	}
	if t.Kind() == reflect.Interface {
		return "any"
	}
	return typeName(t)
}

// enumOf is the values of a string type that lists them (structinfo: a Values method).
func enumOf(t reflect.Type) []string {
	t = deref(t)
	if t.Kind() != reflect.String {
		return nil
	}
	return structinfo.For(t).Enum
}

// walkTagged adds the fields of t and below it that have a bundle tag option. A struct is walked again
// below itself once (a for_each_task holds a task), as libs/structs/structwalk does. The sections of
// the targets are merged into the root and are not walked.
func walkTagged(t reflect.Type, prefix string, depth map[reflect.Type]int, out *[]taggedField) {
	if depth[t] >= 2 {
		return
	}
	depth[t]++
	defer func() { depth[t]-- }()
	for _, f := range promoted(t) {
		name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		if name == "" || name == "-" || !f.IsExported() {
			continue
		}
		if prefix == "" && (name == "targets" || name == "environments") {
			continue
		}
		p := name
		if prefix != "" {
			p = prefix + "." + name
		}
		bt := structtag.BundleTag(f.Tag.Get("bundle"))
		if bt.Internal() || bt.ReadOnly() {
			*out = append(*out, taggedField{Path: p, Internal: bt.Internal(), ReadOnly: bt.ReadOnly()})
		}
		e := deref(f.Type)
		for e.Kind() == reflect.Slice || e.Kind() == reflect.Map {
			if e.Kind() == reflect.Slice {
				p += "[*]"
			} else {
				p += ".*"
			}
			e = deref(e.Elem())
		}
		if e.Kind() == reflect.Struct && !slices.Contains(textTypes, e) {
			walkTagged(e, p, depth, out)
		}
	}
}

// writeLine writes one entry of a list of the file on a line of its own, so that a change of the
// types shows as the lines it changes.
func writeLine(sb *strings.Builder, v any, last bool) {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	sb.Write(b)
	if !last {
		sb.WriteString(",")
	}
	sb.WriteString("\n")
}
