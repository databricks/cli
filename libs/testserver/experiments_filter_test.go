package testserver

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestExperimentNameFilter(t *testing.T) {
	for _, tc := range []struct {
		filter, name string
		ok, match    bool
	}{
		{"name = 'a'", "a", true, true},
		{"name = 'a'", "b", true, false},
		{"name LIKE '%inv1x%'", "/Users/x/test-inv1x-exp", true, true},
		{"name LIKE '%inv1x%'", "/Users/x/test-exp", true, false},
		{"name LIKE 'a=b%'", "a=bc", true, true},
		{"name LIKE 'a_c'", "abc", true, true},
		{"tags.x = 'a'", "a", false, false},
	} {
		match, ok := experimentNameFilter(tc.filter)
		assert.Equal(t, tc.ok, ok, tc.filter)
		if ok {
			assert.Equal(t, tc.match, match(tc.name), "%s on %s", tc.filter, tc.name)
		}
	}
}
