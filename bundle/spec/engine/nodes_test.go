package engine

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The node load on the cases that are facts of the YAML nodes: a merge key, a value an included
// file or the target replaces, and the empty string, which replaces a value from an included file
// and not from a target.
func TestNodeLoad(t *testing.T) {
	dir := t.TempDir()
	write := func(name, text string) {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644))
	}
	write("databricks.yml", `bundle:
  name: nodes
  git:
    branch: main
workspace:
  host: https://acme.test
  root_path: [1, 2]
  file_path: /base/files
include:
  - inc.yml
x-common: &common
  max_concurrent_runs: 4
resources:
  jobs:
    a:
      <<: *common
      name: a
      bogus: 1
targets:
  dev:
    default: true
    bundle:
      git:
        branch: ""
    resources:
      jobs:
        a:
          name: a dev
  other:
    bogus_target_field: 1
`)
	write("inc.yml", "workspace:\n  root_path: /from/include\n  file_path: \"\"\n")

	cfg, _, diags := loadAt(t.Context(), dir, StageTarget, Inputs{}, loadByNodes)
	var got []string
	for _, d := range diags {
		got = append(got, d.Paths[0].String()+": "+d.Summary)
	}
	// every file is checked on its own: the warnings of a value that is replaced later, and of a
	// target that is not selected, are reported
	assert.ElementsMatch(t, []string{
		"workspace.root_path: expected string, found sequence",
		"resources.jobs.a: unknown field: bogus",
		"targets.other: unknown field: bogus_target_field",
	}, got)
	assert.Equal(t, "/from/include", cfg.Workspace.RootPath)
	assert.Empty(t, cfg.Workspace.FilePath)
	assert.Equal(t, "main", cfg.Bundle.Git.Branch)
	job := cfg.Resources.Jobs["a"]
	require.NotNil(t, job)
	assert.Equal(t, "a dev", job.Name)
	assert.Equal(t, 4, job.MaxConcurrentRuns)
	assert.Equal(t, "dev", cfg.Bundle.Target)
	assert.Nil(t, cfg.Targets)
}
