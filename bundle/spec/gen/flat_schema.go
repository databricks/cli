package main

import (
	"fmt"
	"slices"
	"strings"
)

// The flat schema is the config schema as three arrays and one string: type records, field
// records sorted by name within their struct, and the names. A walker of the events of a file reads
// it with indices only (engine/schema.go), so one table serves the check of a value, the merge of the
// files and any other pass that needs the shape of a value but not the Go struct.

// flatKind is the kind of a type record, in the order of engine.schemaKind.
var flatKind = map[Kind]string{
	KString: "skString", KBool: "skBool", KInt: "skInt", KFloat: "skFloat", KAny: "skAny",
	// a file writes a value of an SDK type with its own JSON as a string
	KText: "skString",
	KObj:  "skObj", KList: "skList", KMap: "skMap",
}

// unitPathPrefix is the path of a unit's fields relative to the config root, for merge classes.
var unitPathPrefix = map[string]string{
	"config.Root":      "",
	"config.Target":    "targets.x.",
	"config.Bundle":    "bundle.",
	"config.Workspace": "workspace.",
	"config.Sync":      "sync.",
	"config.Presets":   "presets.",
	"config.Resources": "resources.",
	"resources.Job":    "jobs.x.",
}

// fieldClass is the merge class of a list field of a unit.
func fieldClass(unitName string, f *Field) string {
	return mergeClass(unitPathPrefix[unitName] + f.JSON)
}

type flatType struct {
	kind  string
	flags []string
	n     int
	ref   int
}

type flatSchema struct {
	types  []flatType
	byKey  map[string]int
	unitOf map[string]int // unit name -> type index
	fields []string       // the field records, as Go text
	names  strings.Builder
	nameAt map[string]int
	e      *emitter
}

// nameRef is the reference of a name in the blob: offset<<8 | length.
func (s *flatSchema) nameRef(name string) (string, error) {
	if len(name) > 255 {
		return "", fmt.Errorf("name %q is longer than 255 bytes", name)
	}
	at, ok := s.nameAt[name]
	if !ok {
		at = s.names.Len()
		s.nameAt[name] = at
		s.names.WriteString(name)
	}
	return fmt.Sprintf("%d<<8 | %d", at, len(name)), nil
}

// typeOf is the index of the type record of a field's value, adding it when new. The record of a
// struct is added before its fields are, so a recursive type refers to itself by index.
func (s *flatSchema) typeOf(f *Field) (int, error) {
	switch f.Kind {
	case KString, KBool, KInt, KFloat, KAny, KText:
		return s.add(flatType{kind: flatKind[f.Kind]}), nil
	case KObj:
		return s.unit(f.Unit)
	case KList, KMap:
		elem, err := s.typeOf(f.Elem)
		if err != nil {
			return 0, err
		}
		t := flatType{kind: flatKind[f.Kind], ref: elem}
		if f.Kind == KMap && f.Elem.Kind == KObj && f.Elem.Ptr {
			t.flags = append(t.flags, "stNullEntry")
		}
		if f.Kind == KMap && f.Elem.GoType == shorthandTypeName {
			t.flags = append(t.flags, "stShorthand")
		}
		return s.add(t), nil
	}
	return 0, fmt.Errorf("kind %d has no type record", f.Kind)
}

func (s *flatSchema) add(t flatType) int {
	key := fmt.Sprint(t.kind, t.flags, t.ref)
	if i, ok := s.byKey[key]; ok {
		return i
	}
	s.types = append(s.types, t)
	s.byKey[key] = len(s.types) - 1
	return len(s.types) - 1
}

func (s *flatSchema) unit(u *Unit) (int, error) {
	if i, ok := s.unitOf[u.Name]; ok {
		return i, nil
	}
	s.types = append(s.types, flatType{kind: "skObj"})
	at := len(s.types) - 1
	s.unitOf[u.Name] = at
	// The types of the fields come first: they may add the fields of other structs, and the fields
	// of one struct are one range.
	sorted := slices.Clone(u.Fields)
	slices.SortFunc(sorted, func(a, b *Field) int { return strings.Compare(a.JSON, b.JSON) })
	typs := make([]int, len(sorted))
	for i, f := range sorted {
		t, err := s.typeOf(f)
		if err != nil {
			return 0, fmt.Errorf("%s.%s: %w", u.Name, f.JSON, err)
		}
		typs[i] = t
	}
	s.types[at].ref, s.types[at].n = len(s.fields), len(sorted)
	for i, f := range sorted {
		name, err := s.nameRef(f.JSON)
		if err != nil {
			return 0, err
		}
		class, key := "scAppend", "0"
		if f.Kind == KList {
			switch c := fieldClass(u.Name, f); {
			case c == "set":
				class = "scSet"
			case strings.HasPrefix(c, "keyed("):
				class = "scKeyed"
				if key, err = s.nameRef(strings.TrimSuffix(strings.TrimPrefix(c, "keyed("), ")")); err != nil {
					return 0, err
				}
			}
		}
		var flags []string
		if f.OmitEmpty {
			flags = append(flags, "sfOmitEmpty")
		}
		if forceSendable(f) {
			flags = append(flags, "sfForceSend")
		}
		if f.Internal {
			flags = append(flags, "sfInternal")
		}
		if f.ReadOnly {
			flags = append(flags, "sfReadOnly")
		}
		s.fields = append(s.fields, fmt.Sprintf("\t{name: %s, typ: %d, class: %s, flags: %s, key: %s}, // %s %s\n",
			name, typs[i], class, orZero(flags), key, u.Ident, f.JSON))
	}
	return at, nil
}

func orZero(flags []string) string {
	if len(flags) == 0 {
		return "0"
	}
	return strings.Join(flags, " | ")
}

// emitFlatSchema writes gen_schema.go: the flat schema of the config root.
func emitFlatSchema(e *emitter, root *Unit) (string, error) {
	s := &flatSchema{byKey: map[string]int{}, unitOf: map[string]int{}, nameAt: map[string]int{}, e: e}
	rootAt, err := s.unit(root)
	if err != nil {
		return "", err
	}
	if len(s.types) > 1<<16 {
		return "", fmt.Errorf("%d type records do not fit the 16-bit index of a field", len(s.types))
	}
	var w strings.Builder
	fmt.Fprintf(&w, "// schemaRoot is the type record of the config root.\nconst schemaRoot = %d\n\n", rootAt)
	w.WriteString("// schemaTypes are the type records: a scalar kind, a struct with the range of its fields, or a list\n// or map with the record of its elements.\n")
	w.WriteString("var schemaTypes = [...]schemaType{\n")
	for _, t := range s.types {
		fmt.Fprintf(&w, "\t{kind: %s, flags: %s, n: %d, ref: %d},\n", t.kind, orZero(t.flags), t.n, t.ref)
	}
	w.WriteString("}\n\n// schemaFields are the field records, sorted by name within the range of their struct.\n")
	w.WriteString("var schemaFields = [...]schemaField{\n")
	for _, f := range s.fields {
		w.WriteString(f)
	}
	w.WriteString("}\n\n// schemaNames holds every field name once; a record refers to it by offset and length.\n")
	w.WriteString("const schemaNames = \"\" +\n")
	names := s.names.String()
	for len(names) > 0 {
		n := min(len(names), 100)
		sep := " +"
		if n == len(names) {
			sep = ""
		}
		fmt.Fprintf(&w, "\t%q%s\n", names[:n], sep)
		names = names[n:]
	}
	return w.String(), nil
}
