package core

import (
	"fmt"
	"reflect"
	"sort"
	"strings"
)

// DumpValue renders every exported field reachable from v, one line per
// non-zero leaf, plus lines for non-nil empty containers and non-nil pointers,
// so nil and empty differ. It is the common format the equivalence test
// compares; it uses reflection and is not part of any decoder.
func DumpValue(v any) string {
	var b strings.Builder
	dumpValue(&b, "", reflect.ValueOf(v))
	return b.String()
}

func dumpValue(b *strings.Builder, path string, v reflect.Value) {
	switch v.Kind() {
	case reflect.Pointer:
		if v.IsNil() {
			return
		}
		fmt.Fprintf(b, "%s: &\n", path)
		dumpValue(b, path, v.Elem())
	case reflect.Interface:
		if v.IsNil() {
			return
		}
		fmt.Fprintf(b, "%s: %T %#v\n", path, v.Interface(), v.Interface())
	case reflect.Struct:
		t := v.Type()
		for i := range t.NumField() {
			f := t.Field(i)
			if !f.IsExported() {
				continue
			}
			dumpValue(b, path+"."+f.Name, v.Field(i))
		}
	case reflect.Slice:
		if v.IsNil() {
			return
		}
		fmt.Fprintf(b, "%s: [%d]\n", path, v.Len())
		for i := range v.Len() {
			dumpValue(b, fmt.Sprintf("%s[%d]", path, i), v.Index(i))
		}
	case reflect.Map:
		if v.IsNil() {
			return
		}
		fmt.Fprintf(b, "%s: {%d}\n", path, v.Len())
		keys := v.MapKeys()
		sort.Slice(keys, func(i, j int) bool { return keys[i].String() < keys[j].String() })
		for _, k := range keys {
			dumpValue(b, fmt.Sprintf("%s[%q]", path, k.String()), v.MapIndex(k))
		}
	default:
		if v.IsZero() {
			return
		}
		fmt.Fprintf(b, "%s: %v\n", path, v.Interface())
	}
}

// EntryPath renders the path of entry i, e.g. resources.jobs.a.tasks[0].task_key.
func (r *Result) EntryPath(i int32) string {
	var parts []string
	for i >= 0 {
		e := &r.Entries[i]
		if e.Parent < 0 {
			break
		}
		if e.Index >= 0 {
			parts = append(parts, fmt.Sprintf("[%d]", e.Index))
		} else {
			parts = append(parts, "."+e.Key)
		}
		i = e.Parent
	}
	var b strings.Builder
	for j := len(parts) - 1; j >= 0; j-- {
		b.WriteString(parts[j])
	}
	return b.String()
}

// Dump renders the side channel and diagnostics in document order.
func (r *Result) Dump() string {
	var b strings.Builder
	for i, e := range r.Entries {
		fmt.Fprintf(&b, "%s %s:%d:%d", r.EntryPath(int32(i)), r.File, e.Line, e.Col)
		for bit, name := range []string{"null", "zero", "empty", "ref"} {
			if e.Flags&(1<<bit) != 0 {
				fmt.Fprintf(&b, " %s", name)
			}
		}
		if e.Ref != "" {
			fmt.Fprintf(&b, " %q", e.Ref)
		}
		b.WriteByte('\n')
	}
	for _, d := range r.Diags {
		sev := "warning"
		if d.Sev == Error {
			sev = "error"
		}
		fmt.Fprintf(&b, "%s %s:%d:%d %s: %s\n", sev, r.File, d.Line, d.Col, r.EntryPath(d.Entry), d.Msg)
	}
	return b.String()
}
