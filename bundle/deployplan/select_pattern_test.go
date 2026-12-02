package deployplan

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestMatchSelectorPattern(t *testing.T) {
	tests := []struct {
		pattern   string
		qualified string
		want      bool
	}{
		// Name only, across types.
		{"*", "jobs.a", true},
		{"a*b*c", "jobs.a1bc", true},
		{"a*b*c", "pipelines.ab2c", true},
		{"a*b*c", "jobs.abc", true},
		{"a*b*c", "jobs.a1b2c3", false},
		{"a*b*c", "jobs.xabc", false},
		{"a*b*c", "jobs.ac", false},
		{"a*", "jobs.a", true},
		{"*a", "jobs.a", true},
		{"a*a", "jobs.a", false},
		{"a*a", "jobs.aa", true},
		{"**", "jobs.x", true},
		{"a**b", "jobs.ab", true},
		{"*ab*", "jobs.xaxabx", true},
		{"jobs", "jobs.a", false},
		{"job*", "jobs.a", false},
		{"job*", "pipelines.job_etl", true},
		// Qualified.
		{"jobs.*", "jobs.a", true},
		{"jobs.*", "pipelines.a", false},
		{"jobs.*", "jobss.a", false},
		{"jobs.pre*", "jobs.prefix", true},
		{"jobs.pre*", "jobs.pre", true},
		{"jobs.pre*", "jobs.xprefix", false},
		{"jobs.*fix", "jobs.suffix", true},
		{"jobs.*fix", "jobs.suffixx", false},
		{"jobs.a*b*c", "jobs.a1b2c", true},
		{"jobs.a*b*c", "jobs.a1b2cd", false},
		{"j*.a", "jobs.a", true},
		{"*s.a", "jobs.a", true},
		{"*s.a", "job.a", false},
		{"*.*", "jobs.a", true},
		{"*", "jobs.", true},
		// "*" does not cross the "." between type and name.
		{"*.a", "jobs.a", true},
		{"j*a", "jobs.a", false},
		{"jobs.*.x", "jobs.a", false},
		// Without "*" it is an exact match.
		{"jobs.a", "jobs.a", true},
		{"a", "jobs.a", true},
		{"a", "jobs.ab", false},
	}
	for _, tt := range tests {
		assert.Equal(t, tt.want, matchSelectorPattern(tt.pattern, tt.qualified), "%q vs %q", tt.pattern, tt.qualified)
	}
}
