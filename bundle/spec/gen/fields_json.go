package main

import (
	"encoding/json"
	"slices"
	"strings"

	"github.com/databricks/cli/bundle/spec/dspec"
)

// gen_fields.json is what the Python tools of the spec (lint.py, render.py) know of the config types:
// the Go type of every path a field header names, and every field whose bundle tag marks it internal
// or read-only. They read the file; the types are Go's, so only the generator can say them.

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

var kindNames = map[Kind]string{
	KString: "string", KBool: "bool", KInt: "int", KFloat: "float", KAny: "any",
	KObj: "object", KList: "list", KMap: "map", KText: "string",
}

// headerKey is a header as the key of the file: the path part without blanks.
func headerKey(h string) string {
	return strings.Join(strings.Fields(headerPath(h)), "")
}

// emitFieldsJSON writes the facts of every field header of spec and the tagged fields of the schema.
func emitFieldsJSON(spec *dspec.File, root *Unit) string {
	var headers []headerFacts
	seen := map[string]bool{}
	for _, r := range spec.Rules {
		if r.Field == "" || seen[headerKey(r.Field)] {
			continue
		}
		seen[headerKey(r.Field)] = true
		h := headerFacts{Header: headerKey(r.Field)}
		if strings.Contains(r.Field, "**") {
			// a type wildcard over ** (resources.*.*.**) expands to no group
			h.Pattern = true
		}
		for _, p := range expandHeader(headerPath(r.Field)) {
			f, pattern := resolvePattern(root, p)
			if pattern {
				h.Pattern = true
				continue
			}
			if f != nil {
				h.Paths = append(h.Paths, pathFacts{Path: p, Type: f.GoType, Kind: kindNames[f.Kind], Enum: f.Enum})
			}
		}
		headers = append(headers, h)
	}
	slices.SortFunc(headers, func(a, b headerFacts) int { return strings.Compare(a.Header, b.Header) })
	var tagged []taggedField
	walkTagged(root, "", map[string]int{}, &tagged)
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

// patternSteps splits a header pattern into its steps: names, "*", "[*]" and "**".
func patternSteps(p string) []string {
	var out []string
	for part := range strings.SplitSeq(p, ".") {
		name, rest, _ := strings.Cut(part, "[")
		if name != "" {
			out = append(out, name)
		}
		for rest != "" {
			idx, more, _ := strings.Cut(rest, "]")
			out = append(out, "["+idx+"]")
			rest = strings.TrimPrefix(more, "[")
		}
	}
	return out
}

// resolvePattern is the field a pattern of the config names, nil when it names none (a let of the
// spec, a reference root), and pattern when it names no one type.
func resolvePattern(root *Unit, p string) (f *Field, pattern bool) {
	cur := &Field{Kind: KObj, Unit: root}
	for _, step := range patternSteps(p) {
		switch {
		case step == "**":
			return nil, true
		case step == "[*]":
			if cur.Kind != KList {
				return nil, false
			}
			cur = cur.Elem
		case step == "*" && cur.Kind == KObj:
			return nil, true
		case cur.Kind == KMap:
			cur = cur.Elem
		case cur.Kind == KObj && step != "*":
			if cur = fieldByJSON(cur.Unit, step); cur == nil {
				return nil, false
			}
		default:
			return nil, false
		}
	}
	return cur, false
}

// walkTagged adds the fields of u and below it that have a bundle tag option. A struct is walked again
// below itself once (a for_each_task holds a task), as libs/structs/structwalk does. The sections of
// the targets are merged into the root and are not walked.
func walkTagged(u *Unit, prefix string, depth map[string]int, out *[]taggedField) {
	if depth[u.Name] >= 2 {
		return
	}
	depth[u.Name]++
	defer func() { depth[u.Name]-- }()
	for _, f := range u.Fields {
		if prefix == "" && (f.JSON == "targets" || f.JSON == "environments") {
			continue
		}
		p := f.JSON
		if prefix != "" {
			p = prefix + "." + f.JSON
		}
		if f.Internal || f.ReadOnly {
			*out = append(*out, taggedField{Path: p, Internal: f.Internal, ReadOnly: f.ReadOnly})
		}
		if e, ep := element(f, p); e.Kind == KObj {
			walkTagged(e.Unit, ep, depth, out)
		}
	}
}

// element is the value a field holds below its lists and maps, and its path.
func element(f *Field, p string) (*Field, string) {
	var steps strings.Builder
	for f.Kind == KList || f.Kind == KMap {
		if f.Kind == KList {
			steps.WriteString("[*]")
		} else {
			steps.WriteString(".*")
		}
		f = f.Elem
	}
	return f, p + steps.String()
}
