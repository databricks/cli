package invariant

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
)

// A config line can carry one field-op marker in its comment, which the field_ops suite applies
// after the first deploy:
//
//	description: v1 # CHANGE_TO: v2       replaces the line's value (after "key:" or "- ")
//	storage: s3://a # RECREATE_TO: s3://b  the same, for a change that must plan a recreate
//	name: foo # ADD: comment: hi          inserts "comment: hi" after the line, at its indent
//	a: 1 # CHANGE_TO[g]: 2                markers of one group ([g]) apply together
//	b: 1 # CHANGE_TO[g]: 3
//	foo: v1 # (stale state)CHANGE_TO: v2  disabled: not applied; the text is why. One disabled
//	                                      member disables its whole group.
//
// Markers apply in the order of their lines, a group at the first line of the group, each step on
// top of the ones before it. A disabled marker names the failure that keeps it off, and the
// coverage report lists it with that reason.
type Marker struct {
	// Line is the 1-based line number in the config.
	Line int
	// Kind is CHANGE_TO, RECREATE_TO or ADD.
	Kind string
	// Group is the group id, "" for a marker of its own.
	Group string
	// Value is the new value (CHANGE_TO) or the line to insert (ADD).
	Value string
	// Disabled is why the marker is off, "" when it is on.
	Disabled string
}

var (
	markerRe = sync.OnceValue(func() *regexp.Regexp {
		return regexp.MustCompile(`\s#\s*(?:\(([^)]+)\))?(CHANGE_TO|RECREATE_TO|ADD)(?:\[([\w-]+)\])?:\s?(.*)$`)
	})
	// markerTokenRe finds what looks like a marker, to reject one markerRe can't parse.
	// It also matches a marker after other comment text (`# CAN_REMOVE CHANGE_TO: v2`), which
	// markerRe can't parse because the marker doesn't follow a "#".
	markerTokenRe = sync.OnceValue(func() *regexp.Regexp {
		return regexp.MustCompile(`#\s*(\([^)]*\))?\s*(CHANGE_TO|RECREATE_TO|ADD)\b|#.*\b(CHANGE_TO|RECREATE_TO|ADD)(\[[^\]]*\])?:`)
	})
)

// ParseMarkers returns the markers of config in line order. A line that looks like it has a
// marker but doesn't parse is an error, so a typo doesn't drop a step.
func ParseMarkers(config string) ([]Marker, error) {
	var markers []Marker
	for i, line := range strings.Split(config, "\n") {
		m := markerRe().FindStringSubmatch(line)
		if m == nil {
			if markerTokenRe().MatchString(line) {
				return nil, fmt.Errorf("line %d: malformed marker, want \" # CHANGE_TO: v\", \" # ADD: line\" or \" # (reason)CHANGE_TO: v\": %s", i+1, line)
			}
			continue
		}
		if markerTokenRe().MatchString(m[4]) {
			return nil, fmt.Errorf("line %d: two markers on one line: %s", i+1, line)
		}
		// A marker on a line with no key, such as a comment-only line or a bare "-", has no field:
		// ADD would insert at the comment's indent and CHANGE_TO has no value to change.
		if !valueRe().MatchString(strings.TrimRight(line[:markerRe().FindStringIndex(line)[0]], " ")) {
			return nil, fmt.Errorf("line %d: a marker needs a \"key:\" or \"- value\" line: %s", i+1, line)
		}
		if strings.TrimSpace(m[4]) == "" {
			return nil, fmt.Errorf("line %d: empty marker: %s", i+1, line)
		}
		markers = append(markers, Marker{Line: i + 1, Kind: m[2], Group: m[3], Value: strings.TrimRight(m[4], " "), Disabled: m[1]})
	}
	// A group's members only make sense together, so one disabled member disables the group.
	groupReason := map[string]string{}
	for _, m := range markers {
		if m.Group != "" && m.Disabled != "" && groupReason[m.Group] == "" {
			groupReason[m.Group] = fmt.Sprintf("%s (group %s)", m.Disabled, m.Group)
		}
	}
	for i := range markers {
		if markers[i].Disabled == "" {
			markers[i].Disabled = groupReason[markers[i].Group]
		}
	}
	return markers, nil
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

// valueRe matches what precedes a line's value: "key: " (a YAML key followed by a space or the
// line's end) or a list item's "- ".
var valueRe = sync.OnceValue(func() *regexp.Regexp { return regexp.MustCompile(`^(\s*(?:- )?[A-Za-z_][\w.-]*:(?:\s|$)|\s*- )`) })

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
		loc := markerRe().FindStringIndex(line)
		if loc == nil {
			return "", fmt.Errorf("line %d has no marker: %s", i+1, line)
		}
		base := strings.TrimRight(line[:loc[0]], " ")
		switch m.Kind {
		case "CHANGE_TO", "RECREATE_TO":
			prefix := valueRe().FindString(base)
			if prefix == "" {
				return "", fmt.Errorf("line %d: %s needs a \"key: value\" or \"- value\" line: %s", i+1, m.Kind, line)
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

// RecreateMarkers returns the enabled RECREATE_TO markers.
func RecreateMarkers(markers []Marker) []Marker {
	var out []Marker
	for _, m := range markers {
		if m.Kind == "RECREATE_TO" && m.Disabled == "" {
			out = append(out, m)
		}
	}
	return out
}

// WriteMarkers writes markers.tsv under dir: every marker of the configs in configDir, enabled or
// disabled with its reason. It reads the configs, not the field_ops run.
func WriteMarkers(dir, configDir string) error {
	paths, err := filepath.Glob(filepath.Join(configDir, "*.yml.tmpl"))
	if err != nil {
		return err
	}
	slices.Sort(paths)
	var rows strings.Builder
	rows.WriteString("config\tline\tmarker\tstatus\treason\n")
	for _, path := range paths {
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		config := strings.TrimSuffix(filepath.Base(path), ".yml.tmpl")
		markers, err := ParseMarkers(string(raw))
		if err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
		for _, m := range markers {
			name := m.Kind
			if m.Group != "" {
				name += "[" + m.Group + "]"
			}
			status := "enabled"
			if m.Disabled != "" {
				status = "disabled"
			}
			fmt.Fprintf(&rows, "%s\t%d\t%s: %s\t%s\t%s\n", config, m.Line, name, m.Value, status, m.Disabled)
		}
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "markers.tsv"), []byte(rows.String()), 0o644)
}
