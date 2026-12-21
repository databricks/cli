package engine

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"

	"github.com/databricks/cli/bundle/internal/validation/generated"
	"github.com/databricks/cli/bundle/spec/rt"
	"github.com/databricks/cli/libs/diag"
)

// The schema-wide checks of Go's validate.Required and validate.Enum (required.go, enum.go): they
// walk the config the command gets, which is the JSON the encoder writes, in its order, and look
// each path up in the tables Go generates from the SDK's annotations.

// schemaPatterns is a trie of the patterns of a table: a key, "*" for any key, "[*]" for any index.
type schemaPatterns struct {
	children map[string]*schemaPatterns
	pattern  string
}

func (t *schemaPatterns) insert(pattern string) {
	node := t
	for _, seg := range splitPattern(pattern) {
		if node.children == nil {
			node.children = map[string]*schemaPatterns{}
		}
		next := node.children[seg]
		if next == nil {
			next = &schemaPatterns{}
			node.children[seg] = next
		}
		node = next
	}
	node.pattern = pattern
}

// splitPattern splits "a.*.b[*].c" into a, *, b, [*], c.
func splitPattern(p string) []string {
	var out []string
	for part := range strings.SplitSeq(p, ".") {
		name, rest, _ := strings.Cut(part, "[")
		out = append(out, name)
		for rest != "" {
			out = append(out, "[*]")
			_, rest, _ = strings.Cut(rest, "[")
		}
	}
	return out
}

// child is the node of the next step: a key, its wildcard, or an index.
func (t *schemaPatterns) child(p pathPart) *schemaPatterns {
	if t == nil {
		return nil
	}
	if p.isIndex {
		return t.children["[*]"]
	}
	if c := t.children[p.key]; c != nil {
		return c
	}
	return t.children["*"]
}

// requiredPatterns and enumPatterns are the tries of Go's tables.
var (
	requiredPatterns = sync.OnceValue(func() *schemaPatterns { return patternTrie(generated.RequiredFields) })
	enumPatterns     = sync.OnceValue(func() *schemaPatterns { return patternTrie(generated.EnumFields) })
)

func patternTrie(table map[string][]string) *schemaPatterns {
	t := &schemaPatterns{}
	for _, k := range slices.Sorted(maps.Keys(table)) {
		t.insert(k)
	}
	return t
}

// stepSchemaChecks warns about a required field that is not set (Go required.go: a map of a type
// with required fields, unless it is one reference or a null that is not a map entry or a list
// element) and about a string of an enum field that is not one of its values and holds no
// reference (Go enum.go). Go runs them on the config of the command, after every other step. The
// same walk finds the library entries that set no library type (Go validate/library_type.go), which
// Go checks after the two, on the same config.
//
//spec:phase final
//spec:claims **#check#1
//spec:claims **#check#2
//spec:claims {jobs.*.tasks[*]†.libraries[*], clusters.*.libraries[*], cluster_policies.*.libraries[*]}#check#1
//spec:claims {jobs.*.tasks[*]†.libraries[*], clusters.*.libraries[*], cluster_policies.*.libraries[*]}#check#2
func (s *state) stepSchemaChecks() {
	encoded, err := AppendJSON(nil, s.cfg, s.meta, false)
	if err != nil {
		return
	}
	dec := json.NewDecoder(bytes.NewReader(encoded))
	dec.UseNumber()
	var v any
	if dec.Decode(&v) != nil {
		return
	}
	// The order of the keys of an object is the order the encoder wrote them: decode it again to
	// keep it, as Go's walk follows the order of its tree.
	w := schemaWalk{s: s, order: keyOrder(encoded)}
	w.value(nil, v, requiredPatterns(), enumPatterns(), libraryPatterns())
	// Go sorts each list, since its walk of a map has no order (required.go sortDiagnostics, enum.go)
	sortSchemaDiags(w.required, true)
	sortSchemaDiags(w.enums, false)
	sortSchemaDiags(w.libraries, true)
	s.diags = append(s.diags, w.required...)
	s.diags = append(s.diags, w.enums...)
	s.diags = append(s.diags, w.libraries...)
}

// libraryTypeFields are the fields of a library entry that say what it is (library_type.go).
var libraryTypeFields = []string{"whl", "jar", "pypi", "maven", "cran", "requirements", "egg"}

// libraryPatterns is the trie of the library entries Go checks (libraries.LibraryListPatterns).
var libraryPatterns = sync.OnceValue(func() *schemaPatterns {
	t := &schemaPatterns{}
	for _, p := range []string{
		"resources.jobs.*.tasks[*].libraries[*]",
		"resources.jobs.*.tasks[*].for_each_task.task.libraries[*]",
		"resources.clusters.*.libraries[*]",
		"resources.cluster_policies.*.libraries[*]",
	} {
		t.insert(p)
	}
	return t
})

// sortSchemaDiags orders the diagnostics as Go does: by summary, then by the text of the
// locations, and for the required fields then by the text of the paths.
func sortSchemaDiags(ds Diagnostics, byPath bool) {
	slices.SortStableFunc(ds, func(a, b Diagnostic) int {
		if n := cmp.Compare(a.Summary, b.Summary); n != 0 {
			return n
		}
		if n := cmp.Compare(fmt.Sprintf("%v", a.Locations), fmt.Sprintf("%v", b.Locations)); n != 0 || !byPath {
			return n
		}
		return cmp.Compare(fmt.Sprintf("%v", a.Paths), fmt.Sprintf("%v", b.Paths))
	})
}

// schemaWalk is one walk of the config for both checks. Go runs Required over the whole tree, then
// Enum.
type schemaWalk struct {
	s                          *state
	order                      map[string][]string
	required, enums, libraries Diagnostics
}

func (w *schemaWalk) value(path []pathPart, v any, req, enum, lib *schemaPatterns) {
	key := structPaths(path)
	text := ""
	if len(path) > 0 {
		text = key[0].String()
	}
	if req != nil && req.pattern != "" {
		w.checkRequired(path, text, v, req.pattern)
	}
	if enum != nil && enum.pattern != "" {
		w.checkEnum(path, v, enum.pattern)
	}
	if lib != nil && lib.pattern != "" {
		w.checkLibrary(path, text, v)
	}
	switch x := v.(type) {
	case map[string]any:
		for _, k := range w.order[text] {
			p := append(slices.Clone(path), pathPart{key: k})
			part := pathPart{key: k}
			w.value(p, x[k], req.child(part), enum.child(part), lib.child(part))
		}
	case []any:
		for i, e := range x {
			p := append(slices.Clone(path), pathPart{index: i, isIndex: true})
			part := pathPart{isIndex: true}
			w.value(p, e, req.child(part), enum.child(part), lib.child(part))
		}
	}
}

// checkLibrary reports a library entry that sets none of the library types: an error, a warning for
// the commands that send no libraries. An entry that is still one reference is checked where the
// entry it names is defined.
func (w *schemaWalk) checkLibrary(path []pathPart, text string, v any) {
	if str, ok := v.(string); ok && rt.IsPure(str) {
		return
	}
	m, _ := v.(map[string]any)
	for _, f := range libraryTypeFields {
		if x, ok := m[f]; ok && x != nil && x != "" {
			return
		}
	}
	rule, sev := "{jobs.*.tasks[*]†.libraries[*], clusters.*.libraries[*], cluster_policies.*.libraries[*]}#check#1", diag.Error
	if slices.Contains([]string{"destroy", "summary", "unbind"}, w.s.in.Command) {
		rule, sev = "{jobs.*.tasks[*]†.libraries[*], clusters.*.libraries[*], cluster_policies.*.libraries[*]}#check#2", diag.Warning
	}
	w.libraries = append(w.libraries, Diagnostic{
		Severity:  sev,
		Summary:   "library type is required",
		Detail:    "Set one of whl, jar, pypi, maven, cran or requirements",
		Locations: w.s.meta.LocateString(text),
		Paths:     structPaths(path),
		Rule:      stepRule(rule),
	})
}

func (w *schemaWalk) checkRequired(path []pathPart, text string, v any, pattern string) {
	if str, ok := v.(string); ok && rt.IsPure(str) {
		return
	}
	if v == nil && len(path) > 0 && !path[len(path)-1].isIndex && !strings.HasSuffix(pattern, "*") {
		return
	}
	m, _ := v.(map[string]any)
	for _, field := range generated.RequiredFields[pattern] {
		if f, ok := m[field]; ok && f != nil {
			continue
		}
		w.required = append(w.required, Diagnostic{
			Severity:  diag.Warning,
			Summary:   fmt.Sprintf("required field %q is not set", field),
			Locations: w.s.meta.LocateString(text),
			Paths:     structPaths(path),
			Rule:      stepRule("**#check#1"),
		})
	}
}

func (w *schemaWalk) checkEnum(path []pathPart, v any, pattern string) {
	str, ok := v.(string)
	if !ok || rt.HasRefText(str) {
		return
	}
	values := generated.EnumFields[pattern]
	if slices.Contains(values, str) {
		return
	}
	text := structPaths(path)[0].String()
	w.enums = append(w.enums, Diagnostic{
		Severity:  diag.Warning,
		Summary:   fmt.Sprintf("invalid value %q for enum field. Valid values are %v", str, values),
		Locations: w.s.meta.LocateString(text),
		Paths:     structPaths(path),
		Rule:      stepRule("**#check#2"),
	})
}

// keyOrder lists the keys of each object of the JSON text in their order, by the path of the
// object as structpath writes it ("" for the root).
func keyOrder(encoded []byte) map[string][]string {
	out := map[string][]string{}
	dec := json.NewDecoder(bytes.NewReader(encoded))
	dec.UseNumber()
	var walk func(path []pathPart)
	walk = func(path []pathPart) {
		tok, err := dec.Token()
		if err != nil {
			return
		}
		d, ok := tok.(json.Delim)
		if !ok {
			return
		}
		text := ""
		if len(path) > 0 {
			text = structPaths(path)[0].String()
		}
		switch d {
		case '{':
			for dec.More() {
				kt, err := dec.Token()
				if err != nil {
					return
				}
				k, _ := kt.(string)
				out[text] = append(out[text], k)
				walk(append(slices.Clone(path), pathPart{key: k}))
			}
			_, _ = dec.Token()
		case '[':
			for i := 0; dec.More(); i++ {
				walk(append(slices.Clone(path), pathPart{index: i, isIndex: true}))
			}
			_, _ = dec.Token()
		}
	}
	walk(nil)
	return out
}
