package config

import (
	"encoding/json"
	"fmt"
	"strconv"

	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/dyn"
)

// NumberText is a number written unquoted in a YAML file whose source text differs from a
// text the CLI sends for it: in a string field `name: 007` is sent as "7" and `version: 3.10`
// as "3.1"; interpolated, `0.00001` is sent as "1e-05". Recorded for telemetry, to size how
// many bundles a change to that formatting would affect.
//
// The number is identified by its location: after files and targets are merged, a value in the
// configuration is this number exactly when it has this location.
type NumberText struct {
	Location diag.Location
	Text     string
	// Value is the number the text was resolved to.
	Value any
}

// FieldText returns the text the CLI sends for the number in a string field.
func (n NumberText) FieldText() string {
	return FormatNumber(dyn.V(n.Value))
}

// InterpolatedText returns the text the CLI sends for the number interpolated into a string.
func (n NumberText) InterpolatedText() string {
	return fmt.Sprint(n.Value)
}

// JSONText returns the text the CLI sends for the number inside a map or a list it encodes as
// JSON, such as a job_run trigger value.
func (n NumberText) JSONText() string {
	out, err := json.Marshal(n.Value)
	if err != nil {
		return n.FieldText()
	}
	return string(out)
}

// collectNumberTexts returns the numbers in v, as loaded from YAML and before normalization
// turns some of them into strings, whose source text differs from a text the CLI sends for
// them.
func collectNumberTexts(v dyn.Value) []NumberText {
	var numbers []NumberText
	_ = dyn.WalkReadOnly(v, func(_ dyn.Path, v dyn.Value) error {
		text, ok := v.SourceText()
		if !ok {
			return nil
		}
		n := NumberText{Location: v.Location(), Text: text, Value: v.AsAny()}
		if n.FieldText() != text || n.InterpolatedText() != text {
			numbers = append(numbers, n)
		}
		return nil
	})
	return numbers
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

// NumberTexts returns the numbers of all loaded files whose source text differs from a text the
// CLI sends for them (see NumberText).
func (r *Root) NumberTexts() []NumberText {
	return r.numberTexts
}
