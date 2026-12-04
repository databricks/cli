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
		{
			pattern:   "*",
			qualified: "jobs.a",
			want:      true,
		},
		{
			pattern:   "a*b*c",
			qualified: "jobs.a1bc",
			want:      true,
		},
		{
			pattern:   "a*b*c",
			qualified: "pipelines.ab2c",
			want:      true,
		},
		{
			pattern:   "a*b*c",
			qualified: "jobs.abc",
			want:      true,
		},
		{
			pattern:   "a*b*c",
			qualified: "jobs.a1b2c3",
		},
		{
			pattern:   "a*b*c",
			qualified: "jobs.xabc",
		},
		{
			pattern:   "a*b*c",
			qualified: "jobs.ac",
		},
		{
			pattern:   "a*",
			qualified: "jobs.a",
			want:      true,
		},
		{
			pattern:   "*a",
			qualified: "jobs.a",
			want:      true,
		},
		{
			pattern:   "a*a",
			qualified: "jobs.a",
		},
		{
			pattern:   "a*a",
			qualified: "jobs.aa",
			want:      true,
		},
		{
			pattern:   "**",
			qualified: "jobs.x",
			want:      true,
		},
		{
			pattern:   "a**b",
			qualified: "jobs.ab",
			want:      true,
		},
		{
			pattern:   "*ab*",
			qualified: "jobs.xaxabx",
			want:      true,
		},
		{
			pattern:   "jobs",
			qualified: "jobs.a",
		},
		{
			pattern:   "job*",
			qualified: "jobs.a",
		},
		{
			pattern:   "job*",
			qualified: "pipelines.job_etl",
			want:      true,
		},
		// Qualified.
		{
			pattern:   "jobs.*",
			qualified: "jobs.a",
			want:      true,
		},
		{
			pattern:   "jobs.*",
			qualified: "pipelines.a",
		},
		{
			pattern:   "jobs.*",
			qualified: "jobss.a",
		},
		{
			pattern:   "jobs.pre*",
			qualified: "jobs.prefix",
			want:      true,
		},
		{
			pattern:   "jobs.pre*",
			qualified: "jobs.pre",
			want:      true,
		},
		{
			pattern:   "jobs.pre*",
			qualified: "jobs.xprefix",
		},
		{
			pattern:   "jobs.*fix",
			qualified: "jobs.suffix",
			want:      true,
		},
		{
			pattern:   "jobs.*fix",
			qualified: "jobs.suffixx",
		},
		{
			pattern:   "jobs.a*b*c",
			qualified: "jobs.a1b2c",
			want:      true,
		},
		{
			pattern:   "jobs.a*b*c",
			qualified: "jobs.a1b2cd",
		},
		{
			pattern:   "j*.a",
			qualified: "jobs.a",
			want:      true,
		},
		{
			pattern:   "*s.a",
			qualified: "jobs.a",
			want:      true,
		},
		{
			pattern:   "*s.a",
			qualified: "job.a",
		},
		{
			pattern:   "*.*",
			qualified: "jobs.a",
			want:      true,
		},
		{
			pattern:   "*",
			qualified: "jobs.",
			want:      true,
		},
		// "*" does not cross the "." between type and name.
		{
			pattern:   "*.a",
			qualified: "jobs.a",
			want:      true,
		},
		{
			pattern:   "j*a",
			qualified: "jobs.a",
		},
		{
			pattern:   "jobs.*.x",
			qualified: "jobs.a",
		},
		// A literal "*" in a key is matched like any other character.
		{
			pattern:   "*",
			qualified: "jobs.*",
			want:      true,
		},
		{
			pattern:   "my*job",
			qualified: "jobs.my*job",
			want:      true,
		},
		{
			pattern:   "a*",
			qualified: "jobs.*a",
		},
		// Without "*" it is an exact match.
		{
			pattern:   "jobs.a",
			qualified: "jobs.a",
			want:      true,
		},
		{
			pattern:   "a",
			qualified: "jobs.a",
			want:      true,
		},
		{
			pattern:   "a",
			qualified: "jobs.ab",
		},
	}
	for _, tt := range tests {
		assert.Equal(t, tt.want, matchSelectorPattern(tt.pattern, tt.qualified), "%q vs %q", tt.pattern, tt.qualified)
	}
}
