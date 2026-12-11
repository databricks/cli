package dynref_test

import (
	"testing"

	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/dyn/dynref"
	"github.com/stretchr/testify/assert"
)

func at(v any, line int) dyn.Value {
	return dyn.NewValue(v, []diag.Location{{File: "file.yml", Line: line, Column: 1}})
}

func TestBuild(t *testing.T) {
	before := dyn.V(map[string]dyn.Value{
		"plain":   at("plain", 1),
		"partial": at("${var.a}-${var.a}-${variables.b.value}", 2),
		"complex": at("${var.c.field}", 3),
		"mixed":   at("${resources.jobs.foo.id} ${resources.jobs.foo.name} ${bundle.target}", 4),
		"escaped": at("$${var.a}", 5),
		"secret":  at("literal ${var.a}", 6),
		// Without a location the resolved value cannot be matched to this string.
		"no_location": dyn.V("${var.a}"),
	})
	snapshot := dynref.NewSnapshot(before)

	// The resolved values keep their locations but not their paths or types.
	after := dyn.V(map[string]dyn.Value{
		"plain": at("plain", 1),
		"moved": dyn.V([]dyn.Value{
			at("1-1-2", 2),
			at(map[string]dyn.Value{"inner": at("value", 30)}, 3),
		}),
		"mixed":       at("123 foo dev", 4),
		"escaped":     at("$${var.a}", 5),
		"secret":      at("literal 1", 6),
		"no_location": dyn.V("1"),
	})
	sensitive := func(p dyn.Path) bool {
		return p.String() == "secret"
	}

	assert.Equal(t, dynref.References{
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
	}, dynref.Build(after, snapshot, sensitive))
}
