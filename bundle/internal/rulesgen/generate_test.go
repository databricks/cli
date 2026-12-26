package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGeneratedRulesAreUpToDate(t *testing.T) {
	dir := filepath.Join("..", "..", "config", "rules")
	want, err := generate(dir)
	require.NoError(t, err)
	got, err := os.ReadFile(filepath.Join(dir, "rules_generated.go"))
	require.NoError(t, err)
	assert.Equal(t, string(want), string(got), "run ./task generate-rules")
}

func generateFrom(t *testing.T, src string) error {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "rules.go"), []byte("package rules\n\n"+src), 0o644))
	_, err := generate(dir)
	return err
}

func TestGenerateErrors(t *testing.T) {
	tcases := []struct {
		name string
		src  string
		err  string
	}{
		{
			name: "unknown path",
			src:  "//spec:default workspace.no_such_path\nfunc f() string { return \"\" }\n",
			err:  "no field workspace.no_such_path in the configuration",
		},
		{
			name: "parameter that names no field",
			src:  "//spec:default workspace.root_path\nfunc f(noSuchField string) string { return \"\" }\n",
			err:  "parameter noSuchField names no single configuration field",
		},
		{
			name: "own field read by path",
			src:  "//spec:rewrite workspace.root_path\nfunc f(workspaceRootPath string) string { return \"\" }\n",
			err:  "reads its own field workspace.root_path; use value",
		},
		{
			name: "let with a path",
			src:  "//spec:let workspace.root_path\nfunc f() string { return \"\" }\n",
			err:  "//spec:let takes no path",
		},
		{
			name: "two args for one parameter",
			src:  "//spec:default workspace.file_path\n//spec:arg p bundle.name\n//spec:arg p bundle.target\nfunc f(p string) string { return p }\n",
			err:  "two //spec:arg for p",
		},
		{
			name: "cycle",
			src: "//spec:default workspace.file_path\nfunc f(workspaceStatePath string) string { return \"\" }\n\n" +
				"//spec:default workspace.state_path\nfunc g(workspaceFilePath string) string { return \"\" }\n",
			err: "the rules form a cycle among: default workspace.file_path, default workspace.state_path",
		},
	}
	for _, tc := range tcases {
		t.Run(tc.name, func(t *testing.T) {
			assert.ErrorContains(t, generateFrom(t, tc.src), tc.err)
		})
	}
}
