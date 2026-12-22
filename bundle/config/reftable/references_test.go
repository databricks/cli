package reftable_test

import (
	"testing"

	"github.com/databricks/cli/bundle/config/reftable"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/cli/libs/structs/structvar"
	"github.com/stretchr/testify/assert"
)

// value pairs a configuration tree with the source line of each path in it.
type value struct {
	tree  map[string]any
	lines map[*structpath.PathNode]int
}

func (v value) view() structvar.View {
	var locs *structvar.Locations
	for p, line := range v.lines {
		locs = locs.With(p, (*structvar.Locations)(nil).WithLocations([]diag.Location{{File: "file.yml", Line: line, Column: 1}}))
	}
	tree := any(v.tree)
	sv := &structvar.StructVar{Value: &tree, Locations: locs}
	return sv.View()
}

func key(k string) *structpath.PathNode { return structpath.NewStringKey(nil, k) }

func TestBuild(t *testing.T) {
	before := value{
		tree: map[string]any{
			"plain":   "plain",
			"partial": "${var.a}-${var.a}-${variables.b.value}",
			"complex": "${var.c.field}",
			"mixed":   "${resources.jobs.foo.id} ${resources.jobs.foo.name} ${bundle.target}",
			"escaped": "$${var.a}",
			"secret":  "literal ${var.a}",
			// Without a location the resolved value cannot be matched to this string.
			"no_location": "${var.a}",
		},
		lines: map[*structpath.PathNode]int{
			key("plain"):   1,
			key("partial"): 2,
			key("complex"): 3,
			key("mixed"):   4,
			key("escaped"): 5,
			key("secret"):  6,
		},
	}
	snapshot := reftable.NewSnapshot(before.view())

	// The resolved values keep their locations but not their paths or types.
	moved := key("moved")
	after := value{
		tree: map[string]any{
			"plain":       "plain",
			"moved":       []any{"1-1-2", map[string]any{"inner": "value"}},
			"mixed":       "123 foo dev",
			"escaped":     "$${var.a}",
			"secret":      "literal 1",
			"no_location": "1",
		},
		lines: map[*structpath.PathNode]int{
			key("plain"):                  1,
			structpath.NewIndex(moved, 0): 2,
			structpath.NewIndex(moved, 1): 3,
			structpath.NewStringKey(structpath.NewIndex(moved, 1), "inner"): 30,
			key("mixed"):   4,
			key("escaped"): 5,
			key("secret"):  6,
		},
	}
	sensitive := func(p *structpath.PathNode) bool {
		return p.KeyString() == "secret"
	}

	assert.Equal(t, reftable.References{
		Version: 1,
		Expressions: map[string]string{
			"moved[0]": "${var.a}-${var.a}-${variables.b.value}",
			"moved[1]": "${var.c.field}",
			"mixed":    "${resources.jobs.foo.id} ${resources.jobs.foo.name} ${bundle.target}",
		},
		Variables: map[string][]string{
			"a": {"moved[0]", "secret"},
			"b": {"moved[0]"},
			"c": {"moved[1]"},
		},
		Resources: map[string][]string{
			"resources.jobs.foo": {"mixed"},
		},
		Other: map[string][]string{
			"bundle.target": {"mixed"},
		},
	}, reftable.Build(after.view(), snapshot, sensitive))
}
