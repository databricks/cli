// Package configdiff reports how a change affects the materialized configs of the acceptance
// tests: the settings that decide where and how each test runs (see
// internal.GenerateMaterializedConfig). Each side is dumped by its own checkout's code, so a
// change to how configs are read or materialized shows up in the report as well.
package configdiff

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/databricks/cli/acceptance/internal"
	"github.com/databricks/cli/acceptance/internal/selection"
	"github.com/hexops/gotextdiff"
	"github.com/hexops/gotextdiff/myers"
	"github.com/hexops/gotextdiff/span"
)

// Configs maps a test dir, relative to the acceptance dir with forward slashes, to its
// materialized config.
type Configs map[string]string

// failNow unwinds a config load that reported a fatal problem.
type failNow struct{}

// collector is the ConfigT that Dump loads configs with, collecting the problems they report.
type collector struct {
	errors []string
}

func (c *collector) Errorf(format string, args ...any) {
	c.errors = append(c.errors, fmt.Sprintf(format, args...))
}

func (c *collector) FailNow() {
	panic(failNow{})
}

func (c *collector) Fatalf(format string, args ...any) {
	c.Errorf(format, args...)
	c.FailNow()
}

// Dump returns the materialized config of every test dir. Like the test runner, it reads the
// configs relative to the working directory, which must be the acceptance dir.
func Dump() (Configs, error) {
	dirs, err := selection.FindTestDirs(".")
	if err != nil {
		return nil, err
	}

	configs := make(Configs, len(dirs))
	var problems []string
	for _, dir := range dirs {
		config, errs := load(dir)
		if len(errs) > 0 {
			problems = append(problems, errs...)
			continue
		}
		configs[dir] = internal.GenerateMaterializedConfig(&config)
	}
	if len(problems) > 0 {
		return nil, fmt.Errorf("cannot load test configs:\n%s", strings.Join(problems, "\n"))
	}
	return configs, nil
}

func load(dir string) (config internal.TestConfig, errs []string) {
	c := &collector{}
	defer func() {
		if r := recover(); r != nil {
			if _, ok := r.(failNow); !ok {
				panic(r)
			}
		}
		errs = c.errors
	}()
	config, _ = internal.LoadConfig(c, dir)
	return config, nil
}

// parse splits a materialized config into its settings, from each key to the full text that
// sets it. A line that starts with a space or a closing bracket continues the setting above it:
// a long array takes one line per element.
func parse(config string) map[string]string {
	entries := map[string]string{}
	key := ""
	for line := range strings.Lines(config) {
		if key != "" && (strings.HasPrefix(line, " ") || strings.HasPrefix(line, "]")) {
			entries[key] += line
			continue
		}
		key, _, _ = strings.Cut(line, " = ")
		entries[key] = line
	}
	return entries
}

// Kinds of change a group stands for.
const (
	kindAddedTest   = "added test"
	kindRemovedTest = "removed test"
	kindSetting     = "setting"
)

// group is one change, together with the tests that have it.
type group struct {
	kind string
	// For kindSetting: the key, and its text before and after (empty when absent).
	key, before, after string
	// For kindAddedTest and kindRemovedTest: the config of the tests.
	config string
	dirs   []string
}

func (g *group) id() string {
	return strings.Join([]string{g.kind, g.key, g.before, g.after, g.config}, "\x00")
}

// change is how the config of one test dir changed.
type change struct {
	dir           string
	before, after string
	added         bool
	removed       bool
}

func changes(base, head Configs) []change {
	var result []change
	for _, dir := range slices.Sorted(maps.Keys(head)) {
		before, ok := base[dir]
		if !ok {
			result = append(result, change{dir: dir, after: head[dir], added: true})
		} else if before != head[dir] {
			result = append(result, change{dir: dir, before: before, after: head[dir]})
		}
	}
	for _, dir := range slices.Sorted(maps.Keys(base)) {
		if _, ok := head[dir]; !ok {
			result = append(result, change{dir: dir, before: base[dir], removed: true})
		}
	}
	slices.SortFunc(result, func(a, b change) int { return strings.Compare(a.dir, b.dir) })
	return result
}

// groupSet collects groups in the order they first appear.
type groupSet struct {
	byID   map[string]*group
	groups []*group
}

func (s *groupSet) add(g group, dir string) {
	existing, ok := s.byID[g.id()]
	if !ok {
		existing = &g
		s.byID[g.id()] = existing
		s.groups = append(s.groups, existing)
	}
	existing.dirs = append(existing.dirs, dir)
}

// groups splits changes into one group per distinct change, the most common first. A modified
// test has one change per setting that differs, so it can be in several groups.
func groups(changes []change) []*group {
	set := groupSet{byID: map[string]*group{}}
	for _, c := range changes {
		switch {
		case c.added:
			set.add(group{kind: kindAddedTest, config: c.after}, c.dir)
		case c.removed:
			set.add(group{kind: kindRemovedTest, config: c.before}, c.dir)
		default:
			before, after := parse(c.before), parse(c.after)
			keys := maps.Clone(before)
			maps.Copy(keys, after)
			for _, k := range slices.Sorted(maps.Keys(keys)) {
				if before[k] != after[k] {
					set.add(group{kind: kindSetting, key: k, before: before[k], after: after[k]}, c.dir)
				}
			}
		}
	}

	slices.SortStableFunc(set.groups, func(a, b *group) int {
		return cmp.Or(
			cmp.Compare(len(b.dirs), len(a.dirs)),
			cmp.Compare(kindOrder(a.kind), kindOrder(b.kind)),
			strings.Compare(a.key, b.key),
		)
	})
	return set.groups
}

func kindOrder(kind string) int {
	return slices.Index([]string{kindSetting, kindAddedTest, kindRemovedTest}, kind)
}

// diff returns the lines of a unified diff between before and after, without the file headers
// and hunk markers: the inputs are a few lines each, so the markers would only add noise.
func diff(before, after string) string {
	edits := myers.ComputeEdits(span.URIFromPath("config"), before, after)
	unified := fmt.Sprint(gotextdiff.ToUnified("before", "after", before, edits))
	var out strings.Builder
	for line := range strings.Lines(unified) {
		if strings.HasPrefix(line, "--- ") || strings.HasPrefix(line, "+++ ") || strings.HasPrefix(line, "@@") {
			continue
		}
		out.WriteString(line)
	}
	return out.String()
}

// prefixLines prefixes every line of text with prefix.
func prefixLines(prefix, text string) string {
	var out strings.Builder
	for line := range strings.Lines(text) {
		out.WriteString(prefix + line)
	}
	return out.String()
}
