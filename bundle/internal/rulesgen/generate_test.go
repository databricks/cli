package main

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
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
	// A Windows checkout may have CRLF line endings.
	assert.Equal(t, string(want), strings.ReplaceAll(string(got), "\r\n", "\n"), "run ./task generate-rules")
}

func writeRules(t *testing.T, dir, name, src string) {
	require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte("package rules\n\n"+src), 0o644))
}

func generateFrom(t *testing.T, src string) error {
	dir := t.TempDir()
	writeRules(t, dir, "rules.go", src)
	_, err := generate(dir)
	return err
}

func TestReadingAFieldOfAnotherGroup(t *testing.T) {
	dir := t.TempDir()
	writeRules(t, dir, "a.go", "//spec:default workspace.file_path\nfunc f() string { return \"\" }\n")
	writeRules(t, dir, "b.go", "//spec:check bundle.name\nfunc g(workspaceFilePath string) diag.Diagnostics { return nil }\n")
	_, err := generate(dir)
	assert.ErrorContains(t, err, "reads workspace.file_path, which the rules of a.go write; name both groups in //spec:sequence")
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
			name: "another map entry",
			src:  "//spec:check resources.jobs.*\n//spec:arg n resources.pipelines.*.name\nfunc f(n string) diag.Diagnostics { return nil }\n",
			err:  "n reads resources.pipelines.*.name of another element: not supported yet",
		},
		{
			name: "raw below a map",
			src:  "//spec:check resources.jobs.*.name\n//spec:arg raw value@raw\nfunc f(raw string) diag.Diagnostics { return nil }\n",
			err:  "@raw of resources.jobs.*.name: not supported below a map or a list yet",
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

// An effect that reads a field of a map entry is created for each entry, inside the guard of the
// rule that needs it: a dashboard whose serialized_dashboard is written reads no file.
func TestPerEntryEffectIsCreatedInsideTheGuard(t *testing.T) {
	dir := t.TempDir()
	writeRules(t, dir, "dashboards.go", `//spec:effect
//spec:arg filePath resources.dashboards.*.file_path
func readFile(filePath string) (string, error) { return "", nil }

//spec:default resources.dashboards.*.serialized_dashboard
func f(readFile string) any { return readFile }
`)
	src, err := generate(dir)
	require.NoError(t, err)
	assert.Contains(t, string(src), `		if e0.DashboardConfig.SerializedDashboard == nil {
			effReadFile := effect1(&effs, false, readFile, val(e0.FilePath))
			effReadFile.start()`)
}

// The //spec:sequence of the rules is the order initialize calls the groups in: the generator
// checks reads across groups by it.
func TestSequenceIsTheOrderOfInitialize(t *testing.T) {
	_, _, seq, err := parseRules(filepath.Join("..", "..", "config", "rules"))
	require.NoError(t, err)
	src, err := os.ReadFile(filepath.Join("..", "..", "phases", "initialize.go"))
	require.NoError(t, err)
	var called []string
	for _, m := range regexp.MustCompile(`RulesStep\("rules\.(\w+)"`).FindAllStringSubmatch(string(src), -1) {
		called = append(called, m[1])
	}
	// The sequence also holds the groups ProcessStaticResources calls; those initialize calls
	// itself come in the same order.
	var inSeq []string
	for _, name := range seq {
		if slices.Contains(called, name) {
			inSeq = append(inSeq, name)
		}
	}
	assert.Equal(t, called, inSeq)
}

// A default waits for its effect inside its guard: a current user that is set is not read, and
// the effect starts early only when it is not set.
func TestEffectOfADefaultStartsOnlyWhenTheFieldIsNotSet(t *testing.T) {
	dir := t.TempDir()
	writeRules(t, dir, "user.go", `//spec:effect
func readUser(ctx context.Context) (*config.User, error) { return nil, nil }

//spec:default workspace.current_user
func f(readUser *config.User) *config.User { return readUser }
`)
	src, err := generate(dir)
	require.NoError(t, err)
	assert.Contains(t, string(src), `	effReadUser := effect1(&effs, false, readUser, val(ctx))
	if r.Workspace.CurrentUser == nil {
		effReadUser.start()
	}`)
	assert.Contains(t, string(src), `	if r.Workspace.CurrentUser == nil {
		effReadUser.start()
		argReadUser, err := effReadUser.get()`)
}

// @raw of a field that is not a string, read into a string, is the reference written there.
func TestRawOfABoolFieldIsItsReference(t *testing.T) {
	dir := t.TempDir()
	writeRules(t, dir, "auth.go", `//spec:check workspace.azure_use_msi
//spec:arg raw value@raw
func f(raw string) diag.Diagnostics { return nil }
`)
	src, err := generate(dir)
	require.NoError(t, err)
	assert.Contains(t, string(src), `rawWorkspaceAzureUseMsiRef := r.ReferenceAt(structpath.NewPath(nil, "workspace", "azure_use_msi"))`)
}

// A rule on a map entry reads and writes the entry in the map, not the loop's copy of it.
func TestRuleOnAMapEntryWritesTheMap(t *testing.T) {
	dir := t.TempDir()
	writeRules(t, dir, "clusters.go", `//spec:rewrite resources.clusters.*
func f(value *resources.Cluster) *resources.Cluster { return value }
`)
	src, err := generate(dir)
	require.NoError(t, err)
	assert.Contains(t, string(src), `r.Resources.Clusters[k0] = f(r.Resources.Clusters[k0])`)
}
