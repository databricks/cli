package config

import (
	"fmt"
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
// CLI formats them, and the strings in v that reference a variable or the bundle name.
func collectNumberTexts(v dyn.Value) ([]NumberText, []NumberReference) {
	var numbers []NumberText
	var refs []NumberReference
	_ = dyn.WalkReadOnly(v, func(p dyn.Path, v dyn.Value) error {
		if text, ok := v.SourceText(); ok {
			if formatNumber(v) != text {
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
				names = append(names, strings.SplitN(strings.TrimPrefix(r, "var."), ".", 2)[0])
			case strings.HasPrefix(r, "variables."):
				names = append(names, strings.SplitN(strings.TrimPrefix(r, "variables."), ".", 2)[0])
			}
		}
		if len(names) > 0 {
			refs = append(refs, NumberReference{Path: p, Names: names})
		}
		return nil
	})
	return numbers, refs
}

// formatNumber returns the text the CLI uses for the number v in a string field.
func formatNumber(v dyn.Value) string {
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
