package config

import (
	"fmt"

	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/dyn"
)

// LegacyNumberText is a value in the configuration that holds an unquoted number as
// written, with the text earlier CLI versions produced for it instead: they formatted
// the number, so `name: 2024.10` was "2024.1".
type LegacyNumberText struct {
	Path     dyn.Path
	Location diag.Location
	Text     string
	Legacy   string
}

// LegacyNumberTexts returns the values under prefix whose text differs from the text
// earlier CLI versions produced: strings made from an unquoted number, and numbers
// with their source text in fields of any type, such as variable values, which those
// versions interpolated with fmt.Sprint.
func (r *Root) LegacyNumberTexts(prefix dyn.Path) ([]LegacyNumberText, error) {
	start, err := dyn.GetByPath(r.Value(), prefix)
	if err != nil {
		// Nothing is configured under prefix.
		return nil, nil
	}

	var out []LegacyNumberText
	err = dyn.WalkReadOnly(start, func(p dyn.Path, v dyn.Value) error {
		if legacy, ok := v.LegacyText(); ok {
			out = append(out, LegacyNumberText{Path: prefix.Append(p...), Location: v.Location(), Text: v.MustString(), Legacy: legacy})
		} else if text, ok := v.SourceText(); ok {
			if legacy := fmt.Sprint(v.AsAny()); legacy != text {
				out = append(out, LegacyNumberText{Path: prefix.Append(p...), Location: v.Location(), Text: text, Legacy: legacy})
			}
		}
		return nil
	})
	return out, err
}

// WithLegacyNumberText returns a copy of the configuration in which every string made
// from an unquoted number holds the text earlier CLI versions produced for it, which is
// the configuration those versions deployed. It reports false, and returns nil, when no
// string differs.
func (r *Root) WithLegacyNumberText() (*Root, bool, error) {
	changed := false
	nv, err := dyn.Walk(r.Value(), func(_ dyn.Path, v dyn.Value) (dyn.Value, error) {
		if legacy, ok := v.LegacyText(); ok {
			changed = true
			return dyn.NewValue(legacy, v.Locations()), nil
		}
		return v, nil
	})
	if err != nil || !changed {
		return nil, false, err
	}

	out := &Root{}
	if err := out.updateWithDynamicValue(nv); err != nil {
		return nil, false, err
	}
	return out, true, nil
}
