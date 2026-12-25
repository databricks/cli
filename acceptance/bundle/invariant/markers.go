package invariant

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// A config line can carry one field-op marker in its comment, which the field_ops suite applies
// after the first deploy:
//
//	description: v1 # CHANGE_TO: v2       replaces the line's value (after "key:" or "- ")
//	name: foo # ADD: comment: hi          inserts "comment: hi" after the line, at its indent
//	tags: # CHANGE_TO[team]: {}           markers of one group ([team]) apply together
//	foo: v1 # (stale state)CHANGE_TO: v2  disabled: not applied; the text is why
//
// Markers apply in the order of their lines, a group at the first line of the group, each step on
// top of the ones before it. A disabled marker names the failure that keeps it off, and the
// coverage report lists it with that reason.
type Marker struct {
	// Line is the 1-based line number in the config.
	Line int
	// Kind is CHANGE_TO or ADD.
	Kind string
	// Group is the group id, "" for a marker of its own.
	Group string
	// Value is the new value (CHANGE_TO) or the line to insert (ADD).
	Value string
	// Disabled is why the marker is off, "" when it is on.
	Disabled string
}

var markerRe = regexp.MustCompile(`\s#\s*(?:\(([^)]*)\))?(CHANGE_TO|ADD)(?:\[([\w-]+)\])?:\s?(.*)$`)

// ParseMarkers returns the markers of config in line order.
func ParseMarkers(config string) []Marker {
	var markers []Marker
	for i, line := range strings.Split(config, "\n") {
		m := markerRe.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		markers = append(markers, Marker{Line: i + 1, Kind: m[2], Group: m[3], Value: strings.TrimRight(m[4], " "), Disabled: m[1]})
	}
	return markers
}

// MarkerSteps groups the enabled markers into the steps the suite applies, in order.
func MarkerSteps(markers []Marker) [][]Marker {
	var steps [][]Marker
	groupStep := map[string]int{}
	for _, m := range markers {
		if m.Disabled != "" {
			continue
		}
		if m.Group != "" {
			if i, ok := groupStep[m.Group]; ok {
				steps[i] = append(steps[i], m)
				continue
			}
			groupStep[m.Group] = len(steps)
		}
		steps = append(steps, []Marker{m})
	}
	return steps
}

var valueRe = regexp.MustCompile(`^(\s*(?:- )?[^\s#:'"][^#:]*:\s?|\s*- )`)

// ApplyMarkers returns config with markers applied. Each marker's comment is dropped from its line.
func ApplyMarkers(config string, markers []Marker) (string, error) {
	lines := strings.Split(config, "\n")
	byLine := map[int]Marker{}
	for _, m := range markers {
		byLine[m.Line] = m
	}
	var out []string
	for i, line := range lines {
		m, ok := byLine[i+1]
		if !ok {
			out = append(out, line)
			continue
		}
		loc := markerRe.FindStringIndex(line)
		if loc == nil {
			return "", fmt.Errorf("line %d has no marker: %s", i+1, line)
		}
		base := strings.TrimRight(line[:loc[0]], " ")
		switch m.Kind {
		case "CHANGE_TO":
			prefix := valueRe.FindString(base)
			if prefix == "" {
				return "", fmt.Errorf("line %d: CHANGE_TO needs a \"key: value\" or \"- value\" line: %s", i+1, line)
			}
			out = append(out, strings.TrimRight(prefix, " ")+" "+m.Value)
		case "ADD":
			indent := base[:len(base)-len(strings.TrimLeft(base, " "))]
			if strings.HasPrefix(strings.TrimLeft(base, " "), "- ") && !strings.HasPrefix(m.Value, "- ") {
				// A key added to a list item lines up with the item's first key.
				indent += "  "
			}
			out = append(out, base, indent+m.Value)
		}
	}
	return strings.Join(out, "\n"), nil
}

// WriteMarkers writes markers.tsv under dir: every marker of the configs in configDir, applied or
// disabled with its reason.
func WriteMarkers(dir, configDir string) error {
	paths, err := filepath.Glob(filepath.Join(configDir, "*.yml.tmpl"))
	if err != nil {
		return err
	}
	slices.Sort(paths)
	var rows strings.Builder
	rows.WriteString("config\tline\tmarker\tstatus\treason\n")
	enabled, disabled := 0, 0
	for _, path := range paths {
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		config := strings.TrimSuffix(filepath.Base(path), ".yml.tmpl")
		for _, m := range ParseMarkers(string(raw)) {
			name := m.Kind
			if m.Group != "" {
				name += "[" + m.Group + "]"
			}
			status := "applied"
			if m.Disabled != "" {
				status = "disabled"
				disabled++
			} else {
				enabled++
			}
			fmt.Fprintf(&rows, "%s\t%d\t%s: %s\t%s\t%s\n", config, m.Line, name, m.Value, status, m.Disabled)
		}
	}
	fmt.Fprintf(&rows, "# %d applied, %d disabled\n", enabled, disabled)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "markers.tsv"), []byte(rows.String()), 0o644)
}
