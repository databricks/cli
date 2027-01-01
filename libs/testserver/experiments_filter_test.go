package testserver

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestExperimentNameFilter(t *testing.T) {
	for _, tc := range []struct {
		filter string
		name   string
		// ok is whether the filter parses, match whether it accepts name.
		ok    bool
		match bool
	}{
		{filter: "name = 'a'", name: "a", ok: true, match: true},
		{filter: "name = 'a'", name: "b", ok: true, match: false},
		{filter: "name LIKE '%inv1x%'", name: "/Users/x/test-inv1x-exp", ok: true, match: true},
		{filter: "name LIKE '%inv1x%'", name: "/Users/x/test-exp", ok: true, match: false},
		{filter: "name LIKE 'a=b%'", name: "a=bc", ok: true, match: true},
		{filter: "name LIKE 'a_c'", name: "abc", ok: true, match: true},
		{filter: "tags.x = 'a'", name: "a", ok: false},
	} {
		match, ok := experimentNameFilter(tc.filter)
		assert.Equal(t, tc.ok, ok, tc.filter)
		if ok {
			assert.Equal(t, tc.match, match(tc.name), "%s on %s", tc.filter, tc.name)
		}
	}
}

func TestExperimentNameFilterAcrossLines(t *testing.T) {
	match, ok := experimentNameFilter("name = 'a\nb'")
	assert.True(t, ok)
	assert.True(t, match("a\nb"))
	match, ok = experimentNameFilter("name LIKE '%inv1x%'")
	assert.True(t, ok)
	assert.True(t, match("line one\ntest-inv1x\nline three"))
	match, ok = experimentNameFilter("name LIKE 'a_b'")
	assert.True(t, ok)
	assert.True(t, match("a\nb"))
}
