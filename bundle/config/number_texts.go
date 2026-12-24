package config

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/dyn/dynvar"
)

// NumberText is a number written unquoted in a YAML file whose source text differs from the
// text the CLI sends when the number is used as a string: `name: 007` is sent as "7",
// `version: 3.10` as "3.1", `id: 0012345678901234` as "12345678901234". Recorded for
// telemetry, to size how many bundles a change to that formatting would affect.
type NumberText struct {
	// Path is where the number is written in its file: under targets.<name> for a target
	// override, and with the target variable shorthand already rewritten to .default.
	Path dyn.Path
	Text string
	// Value is the number the text was resolved to.
	Value any
}

// NumberReference is a string in a YAML file that references a variable or the bundle name,
// which can bring a NumberText into it.
type NumberReference struct {
	Path dyn.Path
	// Names are the variables referenced (by name), and "bundle.name" for ${bundle.name}.
	Names []string
}

// collectNumberTexts returns the numbers in v, as loaded from YAML and before
// normalization turns some of them into strings, whose source text differs from how the
// CLI formats them (in a string field, or interpolated into one), and the strings in v that
// reference a variable or the bundle name.
func collectNumberTexts(v dyn.Value) ([]NumberText, []NumberReference) {
	var numbers []NumberText
	var refs []NumberReference
	_ = dyn.WalkReadOnly(v, func(p dyn.Path, v dyn.Value) error {
		// The walk reuses the path's storage for siblings, so keep a copy.
		p = slices.Clone(p)
		if text, ok := v.SourceText(); ok {
			if FormatNumber(v) != text || fmt.Sprint(v.AsAny()) != text {
				numbers = append(numbers, NumberText{Path: p, Text: text, Value: v.AsAny()})
			}
			return nil
		}
		ref, ok := dynvar.NewRef(v)
		if !ok {
			return nil
		}
		var names []string
		for _, r := range ref.References() {
			switch {
			case r == "bundle.name":
				names = append(names, r)
			case strings.HasPrefix(r, "var."):
				names = append(names, variableName(strings.TrimPrefix(r, "var.")))
			case strings.HasPrefix(r, "variables."):
				names = append(names, variableName(strings.TrimPrefix(r, "variables.")))
			}
		}
		if len(names) > 0 {
			refs = append(refs, NumberReference{Path: p, Names: names})
		}
		return nil
	})
	return numbers, refs
}

// variableName returns the variable a reference selects from: "cfg" for "cfg.label" and
// "versions" for "versions[0]".
func variableName(ref string) string {
	if i := strings.IndexAny(ref, ".["); i >= 0 {
		return ref[:i]
	}
	return ref
}

// FormatNumber returns the text the CLI uses for the number v in a string field.
func FormatNumber(v dyn.Value) string {
	switch v.Kind() {
	case dyn.KindInt:
		return strconv.FormatInt(v.MustInt(), 10)
	case dyn.KindFloat:
		return strconv.FormatFloat(v.MustFloat(), 'f', -1, 64)
	default:
		return fmt.Sprint(v.AsAny())
	}
}

// NumberTexts returns the numbers of all loaded files whose source text differs from how
// the CLI formats them (see NumberText), and the strings that reference a variable or the
// bundle name.
func (r *Root) NumberTexts() ([]NumberText, []NumberReference) {
	return r.numberTexts, r.numberReferences
}
