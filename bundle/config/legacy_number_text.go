package config

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/dyn"
)

// LegacyNumberText is a number written unquoted in a YAML file whose text differs from the
// text earlier CLI versions used for it. Those versions formatted the number instead of
// keeping its source text: a string field got "2024.1" for `name: 2024.10` and an
// interpolation such as "v${var.release}" got "v2.1" for `release: 2.10`.
//
// Deployments made by those versions are identified by the formatted text: the workspace
// state path, and the names that are resource IDs. The pairs let the CLI tell a change that
// comes only from keeping the source text apart from a real one.
type LegacyNumberText struct {
	Path     dyn.Path
	Location diag.Location
	Text     string
	// Legacy holds the texts earlier versions produced for the number, other than Text:
	// strconv formatting in string fields and fmt.Sprint in interpolation, when they differ.
	Legacy []string
}

// collectLegacyNumberTexts returns the numbers in v, as loaded from YAML, whose source
// text differs from a text earlier CLI versions produced for them.
func collectLegacyNumberTexts(v dyn.Value) []LegacyNumberText {
	var out []LegacyNumberText
	_ = dyn.WalkReadOnly(v, func(p dyn.Path, v dyn.Value) error {
		text, ok := v.SourceText()
		if !ok {
			return nil
		}
		var formatted []string
		switch v.Kind() {
		case dyn.KindInt:
			formatted = []string{strconv.FormatInt(v.MustInt(), 10)}
		case dyn.KindFloat:
			formatted = []string{strconv.FormatFloat(v.MustFloat(), 'f', -1, 64), fmt.Sprint(v.MustFloat())}
		default:
			// Only numbers have a source text.
		}
		var legacy []string
		for _, f := range formatted {
			if f != text && !slices.Contains(legacy, f) {
				legacy = append(legacy, f)
			}
		}
		if len(legacy) > 0 {
			out = append(out, LegacyNumberText{Path: p, Location: v.Location(), Text: text, Legacy: legacy})
		}
		return nil
	})
	return out
}

// LegacyNumberTexts returns the unquoted numbers of all loaded files whose text differs
// from the text earlier CLI versions used for them.
func (r *Root) LegacyNumberTexts() []LegacyNumberText {
	return r.legacyNumberTexts
}

// LegacyCandidates returns the strings earlier CLI versions could have produced where this
// version produces s: s with one, or every, number of texts that it contains replaced by a
// legacy text. It returns nil when s contains none of them.
func LegacyCandidates(s string, texts []LegacyNumberText) []string {
	var relevant []LegacyNumberText
	for _, t := range texts {
		if strings.Contains(s, t.Text) {
			relevant = append(relevant, t)
		}
	}
	if len(relevant) == 0 {
		return nil
	}
	// Replace longer texts first, so "2024.10" is not split by a shorter "4.10".
	slices.SortStableFunc(relevant, func(a, b LegacyNumberText) int { return len(b.Text) - len(a.Text) })

	var out []string
	add := func(c string) {
		if c != s && !slices.Contains(out, c) {
			out = append(out, c)
		}
	}
	for _, t := range relevant {
		for _, l := range t.Legacy {
			add(strings.ReplaceAll(s, t.Text, l))
		}
	}
	// All numbers at once, with the first legacy text (string fields) or the last
	// (interpolation) of each.
	for _, pick := range []func([]string) string{func(l []string) string { return l[0] }, func(l []string) string { return l[len(l)-1] }} {
		c := s
		for _, t := range relevant {
			c = strings.ReplaceAll(c, t.Text, pick(t.Legacy))
		}
		add(c)
	}
	return out
}

// LegacyNumberCauses returns the texts that turn s into legacy, one per location.
func LegacyNumberCauses(s, legacy string, texts []LegacyNumberText) []LegacyNumberText {
	var out []LegacyNumberText
	for _, t := range texts {
		if !strings.Contains(s, t.Text) || !slices.ContainsFunc(t.Legacy, func(l string) bool { return strings.Contains(legacy, l) }) {
			continue
		}
		if slices.ContainsFunc(out, func(o LegacyNumberText) bool { return o.Location == t.Location }) {
			continue
		}
		out = append(out, t)
	}
	return out
}

// LegacyNumberHint returns the text a cause should be quoted as to keep what earlier
// versions deployed: the legacy text that occurs in legacy.
func LegacyNumberHint(t LegacyNumberText, legacy string) string {
	for _, l := range t.Legacy {
		if strings.Contains(legacy, l) {
			return strconv.Quote(l)
		}
	}
	return strconv.Quote(t.Legacy[0])
}
