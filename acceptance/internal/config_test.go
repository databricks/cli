package internal

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestExpandEnvMatrix(t *testing.T) {
	tests := []struct {
		name      string
		matrix    map[string][]string
		exclude   map[string][]string
		extraVars []string
		expected  [][]string
	}{
		{
			name:     "empty matrix",
			matrix:   map[string][]string{},
			expected: [][]string{{}},
		},
		{
			name: "single key with single value",
			matrix: map[string][]string{
				"KEY": {"VALUE"},
			},
			expected: [][]string{
				{"KEY=VALUE"},
			},
		},
		{
			name: "single key with multiple values",
			matrix: map[string][]string{
				"KEY": {"A", "B"},
			},
			expected: [][]string{
				{"KEY=A"},
				{"KEY=B"},
			},
		},
		{
			name: "multiple keys with single values",
			matrix: map[string][]string{
				"KEY1": {"VALUE1"},
				"KEY2": {"VALUE2"},
			},
			expected: [][]string{
				{"KEY1=VALUE1", "KEY2=VALUE2"},
			},
		},
		{
			name: "multiple keys with multiple values",
			matrix: map[string][]string{
				"KEY1": {"A", "B"},
				"KEY2": {"C", "D"},
			},
			expected: [][]string{
				{"KEY1=A", "KEY2=C"},
				{"KEY1=A", "KEY2=D"},
				{"KEY1=B", "KEY2=C"},
				{"KEY1=B", "KEY2=D"},
			},
		},
		{
			name: "keys with empty values are filtered out",
			matrix: map[string][]string{
				"KEY1": {"A", "B"},
				"KEY2": {},
				"KEY3": {"C"},
			},
			expected: [][]string{
				{"KEY1=A", "KEY3=C"},
				{"KEY1=B", "KEY3=C"},
			},
		},
		{
			name: "all keys with empty values",
			matrix: map[string][]string{
				"KEY1": {},
				"KEY2": {},
			},
			expected: [][]string{{}},
		},
		{
			name: "example from documentation",
			matrix: map[string][]string{
				"KEY":   {"A", "B"},
				"OTHER": {"VALUE"},
			},
			expected: [][]string{
				{"KEY=A", "OTHER=VALUE"},
				{"KEY=B", "OTHER=VALUE"},
			},
		},
		{
			name: "exclude single combination",
			matrix: map[string][]string{
				"KEY1": {"A", "B"},
				"KEY2": {"C", "D"},
			},
			exclude: map[string][]string{
				"rule1": {"KEY1=A", "KEY2=C"},
			},
			expected: [][]string{
				{"KEY1=A", "KEY2=D"},
				{"KEY1=B", "KEY2=C"},
				{"KEY1=B", "KEY2=D"},
			},
		},
		{
			name: "exclude multiple combinations",
			matrix: map[string][]string{
				"KEY1": {"A", "B"},
				"KEY2": {"C", "D"},
			},
			exclude: map[string][]string{
				"rule1": {"KEY1=A", "KEY2=C"},
				"rule2": {"KEY1=B", "KEY2=D"},
			},
			expected: [][]string{
				{"KEY1=A", "KEY2=D"},
				{"KEY1=B", "KEY2=C"},
			},
		},
		{
			name: "exclude with dms and readplan example",
			matrix: map[string][]string{
				"DMS":      {"", "true"},
				"READPLAN": {"0", "1"},
			},
			exclude: map[string][]string{
				"nodmsplan": {"READPLAN=1", "DMS=true"},
			},
			expected: [][]string{
				{"DMS=", "READPLAN=0"},
				{"DMS=", "READPLAN=1"},
				{"DMS=true", "READPLAN=0"},
			},
		},
		{
			name: "exclude rule with subset of keys matches",
			matrix: map[string][]string{
				"KEY1": {"A"},
				"KEY2": {"B"},
				"KEY3": {"C"},
			},
			exclude: map[string][]string{
				"rule1": {"KEY1=A", "KEY2=B"},
			},
			expected: nil,
		},
		{
			name: "exclude rule with more keys than envset does not match",
			matrix: map[string][]string{
				"KEY1": {"A"},
			},
			exclude: map[string][]string{
				"rule1": {"KEY1=A", "KEY2=B"},
			},
			expected: [][]string{
				{"KEY1=A"},
			},
		},
		{
			name: "extraVars used for exclusion matching but stripped from result",
			matrix: map[string][]string{
				"KEY": {"A", "B"},
			},
			exclude: map[string][]string{
				"rule1": {"KEY=A", "CONFIG_Cloud=true"},
			},
			extraVars: []string{"CONFIG_Cloud=true"},
			expected: [][]string{
				{"KEY=B"},
			},
		},
		{
			name: "extraVars not matching exclusion rule",
			matrix: map[string][]string{
				"KEY": {"A", "B"},
			},
			exclude: map[string][]string{
				"rule1": {"KEY=A", "CONFIG_Cloud=true"},
			},
			extraVars: nil,
			expected: [][]string{
				{"KEY=A"},
				{"KEY=B"},
			},
		},
		{
			name: "several values of one key match any of them",
			matrix: map[string][]string{
				"KEY":   {"A", "B", "C"},
				"OTHER": {"X", "Y"},
			},
			exclude: map[string][]string{
				"rule1": {"KEY=A", "KEY=B", "OTHER=X"},
			},
			expected: [][]string{
				{"KEY=A", "OTHER=Y"},
				{"KEY=B", "OTHER=Y"},
				{"KEY=C", "OTHER=X"},
				{"KEY=C", "OTHER=Y"},
			},
		},
		{
			name: "a value can be a pattern",
			matrix: map[string][]string{
				"INPUT_CONFIG": {"app.yml", "app_lifecycle.yml", "job.yml", "dir/app.yml"},
			},
			exclude: map[string][]string{
				"apps": {"INPUT_CONFIG=app*.yml"},
			},
			expected: [][]string{
				{"INPUT_CONFIG=job.yml"},
				{"INPUT_CONFIG=dir/app.yml"},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := ExpandEnvMatrix(tt.matrix, tt.exclude, tt.extraVars)
			assert.Equal(t, tt.expected, result)
		})
	}
}

func TestSubsetExpanded(t *testing.T) {
	expanded := [][]string{
		{"DMS=", "READPLAN="},
		{"DMS=true", "READPLAN="},
		{"DMS=true", "READPLAN=1"},
	}
	result := SubsetExpanded(expanded, "test/dir")
	require.Len(t, result, 1)
	assert.Contains(t, expanded, result[0])
	// Consistent for the same dir.
	assert.Equal(t, result, SubsetExpanded(expanded, "test/dir"))

	// Every variant gets picked for some dir.
	seen := make(map[string]bool)
	for i := range 100 {
		r := SubsetExpanded(expanded, fmt.Sprintf("test/dir%d", i))
		seen[strings.Join(r[0], ",")] = true
	}
	assert.Len(t, seen, len(expanded))
}

func TestLoadConfigPhaseIsNotInherited(t *testing.T) {
	tests := []struct {
		name       string
		files      map[string]string
		dir        string
		wantPhase  int
		wantConfig string
	}{
		{
			name: "missing leaf config defaults to zero",
			files: map[string]string{
				"test.toml": "Phase = 3\n",
			},
			dir:        "suite/test",
			wantPhase:  0,
			wantConfig: "test.toml",
		},
		{
			name: "leaf config without phase resets inherited value",
			files: map[string]string{
				"test.toml":            "Phase = 3\n",
				"suite/test/test.toml": "Cloud = false\n",
			},
			dir:        "suite/test",
			wantPhase:  0,
			wantConfig: "test.toml, suite/test/test.toml",
		},
		{
			name: "leaf phase wins",
			files: map[string]string{
				"test.toml":            "Phase = 3\n",
				"suite/test/test.toml": "Cloud = false\nPhase = 1\n",
			},
			dir:        "suite/test",
			wantPhase:  1,
			wantConfig: "test.toml, suite/test/test.toml",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			t.Chdir(root)

			for path, contents := range tt.files {
				absPath := filepath.Join(root, filepath.FromSlash(path))
				require.NoError(t, os.MkdirAll(filepath.Dir(absPath), 0o755))
				require.NoError(t, os.WriteFile(absPath, []byte(contents), 0o644))
			}

			config, configPath := LoadConfig(t, tt.dir)

			assert.Equal(t, tt.wantPhase, config.Phase)
			assert.Equal(t, tt.wantConfig, configPath)
		})
	}
}

func TestCheckExcludePatterns(t *testing.T) {
	assert.NoError(t, checkExcludePatterns(map[string][]string{"ok": {"INPUT_CONFIG=app*.yml", "DMS=true"}}))
	err := checkExcludePatterns(map[string][]string{"ok": {"DMS=true"}, "bad": {"INPUT_CONFIG=app[.yml"}})
	assert.ErrorContains(t, err, `EnvMatrixExclude.bad: bad pattern "INPUT_CONFIG=app[.yml"`)
}

func TestFilteredEnvMatrix(t *testing.T) {
	matrix := map[string][]string{
		"INPUT_CONFIG": {"app.yml", "app_two.yml", "job.yml", "pipeline.yml"},
		"DMS":          {"", "true"},
		"EMPTY":        {},
	}
	exclude := map[string][]string{
		"apps":     {"INPUT_CONFIG=app*.yml"},
		"jobs":     {"INPUT_CONFIG=job.yml", "INPUT_CONFIG=nothing.yml"},
		"combined": {"INPUT_CONFIG=pipeline.yml", "DMS=true"},
	}
	assert.Equal(t, map[string][]string{
		"INPUT_CONFIG": {"pipeline.yml"},
		"DMS":          {"", "true"},
		"EMPTY":        {},
	}, filteredEnvMatrix(matrix, exclude))
}

func TestExclusionRuleSubtests(t *testing.T) {
	exclude := map[string][]string{
		"jobs":       {"INPUT_CONFIG=job.yml", "INPUT_CONFIG=job_with_task.yml", "SUBTEST=jobs.*/jobs-create/after"},
		"all_grants": {"SUBTEST=*.grants/*/before"},
		"clouds":     {"CONFIG_Cloud=true"},
	}
	tests := []struct {
		envSet []string
		want   string
	}{
		// INPUT_CONFIG values and a SUBTEST pattern exclude the matching subtests of those configs.
		{
			envSet: []string{"INPUT_CONFIG=job.yml", "SUBTEST=jobs.foo/jobs-create/after"},
			want:   "jobs",
		},
		{
			envSet: []string{"INPUT_CONFIG=job_with_task.yml", "SUBTEST=jobs.bar/jobs-create/after"},
			want:   "jobs",
		},
		{
			envSet: []string{"INPUT_CONFIG=job.yml", "SUBTEST=jobs.foo/jobs-create/before"},
		},
		{
			envSet: []string{"INPUT_CONFIG=pipeline.yml", "SUBTEST=jobs.foo/jobs-create/after"},
		},
		// "*" doesn't match "/".
		{
			envSet: []string{"INPUT_CONFIG=job.yml", "SUBTEST=jobs.foo/x/jobs-create/after"},
		},
		// A SUBTEST-only rule applies in every config.
		{
			envSet: []string{"INPUT_CONFIG=schema.yml", "SUBTEST=schemas.foo.grants/unity-catalog-permissions-schema/before"},
			want:   "all_grants",
		},
		{
			envSet: []string{"INPUT_CONFIG=volume.yml", "SUBTEST=volumes.foo.grants/unity-catalog-permissions-volume/before"},
			want:   "all_grants",
		},
		// Without a SUBTEST pair, as for the variant itself, a SUBTEST rule excludes nothing.
		{
			envSet: []string{"INPUT_CONFIG=job.yml"},
		},
		{
			envSet: []string{"CONFIG_Cloud=true", "INPUT_CONFIG=job.yml", "SUBTEST=jobs.foo/jobs-create/after"},
			want:   "clouds",
		},
	}
	for _, tt := range tests {
		assert.Equal(t, tt.want, ExclusionRule(tt.envSet, exclude), "%v", tt.envSet)
	}
}

func TestSubtestRulesKeepVariants(t *testing.T) {
	matrix := map[string][]string{"INPUT_CONFIG": {"job.yml", "schema.yml"}, "DMS": {"", "true"}}
	exclude := map[string][]string{
		"jobs":       {"INPUT_CONFIG=job.yml", "SUBTEST=jobs.*/jobs-create/after"},
		"all_grants": {"SUBTEST=*"},
	}
	assert.Equal(t, ExpandEnvMatrix(matrix, nil, nil), ExpandEnvMatrix(matrix, exclude, nil))
}
