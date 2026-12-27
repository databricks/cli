package main

import (
	"os"
	"path/filepath"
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

// A rule of an earlier stage cannot read what a later one writes: before the variables are
// resolved, a default sees no rewrite that runs after.
func TestReadingAValueALaterStageWrites(t *testing.T) {
	err := generateFrom(t, `//spec:rewrite presets.tags
func f(value map[string]string) map[string]string { return value }

//spec:default workspace.file_path
//spec:arg tags presets.tags
func g(tags map[string]string) string { return tags["x"] }
`)
	assert.ErrorContains(t, err, "g: runs AsWritten, but g reads presets.tags, which f writes later, Resolved")
}

// stageOf returns the generated function each rule's comment is in.
func stageOf(src string) map[string]string {
	out := map[string]string{}
	fn := ""
	for l := range strings.SplitSeq(src, "\n") {
		if name, ok := strings.CutPrefix(l, "func "); ok {
			fn, _, _ = strings.Cut(name, "(")
		}
		if _, rule, ok := strings.Cut(l, ": "); ok && strings.HasPrefix(l, "\t// ") {
			out[rule] = fn
		}
	}
	return out
}

// The generator puts each rule in a stage from its kind, what it writes and what it reads.
func TestStageOfARule(t *testing.T) {
	dir := t.TempDir()
	writeRules(t, dir, "rules.go", `//spec:default workspace.file_path
func aDefault() string { return "" }

//spec:rewrite presets.tags
func aRewrite(value map[string]string) map[string]string { return value }

//spec:rewrite workspace.state_path
func aRewriteOfAReferenceableField(value string) string { return value }

//spec:check bundle.name
//spec:arg raw value@raw
func aCheckOfTheWrittenText(raw string) diag.Diagnostics { return diag.Errorf("%s", raw) }

//spec:check bundle.name
func aCheckOfTheResolvedValue(value string) diag.Diagnostics { return diag.Warningf("%s", value) }

//spec:rewrite resources.jobs.*.description
func aFixupOfAResource(value string) string { return value + "." }

//spec:rewrite resources.jobs.*.name
//spec:arg prefix presets.name_prefix
func aPresetOfAResource(value, prefix string) string { return prefix + value }

//spec:check resources.jobs.*.name
func aCheckOfAResource(value string) diag.Diagnostics { return diag.Errorf("%s", value) }
`)
	src, err := generate(dir)
	require.NoError(t, err)
	assert.Equal(t, map[string]string{
		"aDefault":                      "AsWritten",
		"aRewrite":                      "Resolved",
		"aRewriteOfAReferenceableField": "AsWritten",
		"aCheckOfTheWrittenText":        "AsWritten",
		"aCheckOfTheResolvedValue":      "Resolved",
		"aFixupOfAResource":             "NormalizeResources",
		"aPresetOfAResource":            "InitializeResources",
		"aCheckOfAResource":             "Final",
	}, stageOf(string(src)))
}

// An entry runs what computes its targets and the rules that write what those read, from every
// stage, and nothing else.
func TestEntryRunsWhatItsTargetsNeed(t *testing.T) {
	dir := t.TempDir()
	writeRules(t, dir, "rules.go", `//spec:entry Paths workspace.state_path

//spec:default workspace.root_path
func root() string { return "" }

//spec:default workspace.state_path
func state(workspaceRootPath string) string { return workspaceRootPath }

//spec:default workspace.file_path
func files(workspaceRootPath string) string { return workspaceRootPath + "/files" }
`)
	src, err := generate(dir)
	require.NoError(t, err)
	_, paths, _ := strings.Cut(string(src), "func Paths(")
	assert.Contains(t, paths, "// default workspace.root_path: root")
	assert.Contains(t, paths, "// default workspace.state_path: state")
	assert.NotContains(t, paths, "files")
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
			src:  "//spec:default workspace.root_path\nfunc f(noSuchField string) string { return noSuchField }\n",
			err:  "parameter noSuchField names no single configuration field",
		},
		{
			name: "own field read by path",
			src:  "//spec:rewrite workspace.root_path\nfunc f(workspaceRootPath string) string { return workspaceRootPath }\n",
			err:  "reads its own field workspace.root_path; use value",
		},
		{
			name: "an unused parameter",
			src:  "//spec:rewrite bundle.name\nfunc f(value string, valuePresent bool) string { return value }\n",
			err:  "f: parameter valuePresent is not used",
		},
		{
			name: "a comment and an arg for one parameter",
			src:  "//spec:check bundle.name\n//spec:arg p bundle.target\nfunc f(\n\tp string, // bundle.target\n) diag.Diagnostics {\n\treturn diag.Errorf(p)\n}\n",
			err:  "p has both a //spec:arg and a comment",
		},
		{
			name: "a let directive",
			src:  "//spec:let\nfunc f() string { return \"\" }\n",
			err:  "//spec:let is inferred",
		},
		{
			name: "an effect with a path",
			src:  "//spec:effect workspace.root_path\nfunc f() (string, error) { return \"\", nil }\n",
			err:  "//spec:effect takes sync only",
		},
		{
			name: "a function and a field of one name",
			src: "func presets() string { return \"\" }\n\n" +
				"//spec:default workspace.file_path\nfunc f(presets string) string { return presets }\n",
			err: "a parameter presets names both this function and presets: rename the function",
		},
		{
			name: "two args for one parameter",
			src:  "//spec:default workspace.file_path\n//spec:arg p bundle.name\n//spec:arg p bundle.target\nfunc f(p string) string { return p }\n",
			err:  "two //spec:arg for p",
		},
		{
			name: "another map entry",
			src:  "//spec:check resources.jobs.*\n//spec:arg n resources.pipelines.*.name\nfunc f(n string) diag.Diagnostics { return diag.Errorf(n) }\n",
			err:  "n reads resources.pipelines.*.name of another element: not supported yet",
		},
		{
			name: "raw below a map",
			src: "//spec:check artifacts.*.path\n//spec:arg raw value@raw\nfunc f(raw string) diag.Diagnostics { return diag.Errorf(raw) }\n\n" +
				"//spec:default artifacts.*.path\nfunc g() string { return \".\" }\n",
			err: "@raw of artifacts.*.path: not supported below a map or a list for a field a rule writes",
		},
		{
			name: "two rules that do the same",
			src: "//spec:rewrite resources.jobs.*.name\nfunc f(value string) string { return \"x\" + value }\n\n" +
				"//spec:rewrite resources.pipelines.*.name\nfunc g(value string) string { return \"x\" + value }\n",
			err: "g: does the same as f: give one rule both paths",
		},
		{
			name: "a directive outside a doc comment",
			src:  "//spec:arg p bundle.name\n\nvar x = 1\n",
			err:  "//spec:arg is not in the doc comment of a function",
		},
		{
			name: "directives without a kind",
			src:  "//spec:disable destroy\nfunc f() string { return \"\" }\n",
			err:  "//spec: directives without a kind directive, and no rule names it as a parameter",
		},
		{
			name: "an unknown directive",
			src:  "//spec:chek bundle.name\nfunc f(value string) diag.Diagnostics { return diag.Errorf(value) }\n",
			err:  "unknown directive //spec:chek",
		},
		{
			name: "cycle",
			src: "//spec:default workspace.file_path\nfunc f(workspaceStatePath string) string { return workspaceStatePath }\n\n" +
				"//spec:default workspace.state_path\nfunc g(workspaceFilePath string) string { return workspaceFilePath }\n",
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
	writeRules(t, dir, "dashboards.go", `//spec:arg filePath resources.dashboards.*.file_path
func readFile(filePath string) (string, error) { return filePath, nil }

//spec:default resources.dashboards.*.serialized_dashboard
func f(readFile string) any { return readFile }
`)
	src, err := generate(dir)
	require.NoError(t, err)
	assert.Contains(t, string(src), `		if e0.DashboardConfig.SerializedDashboard == nil {
			effReadFile := effect1(&effs, false, readFile, val(e0.FilePath))
			effReadFile.start()`)
}

// Initialize calls the stages around the steps that make them stages: the resolution of the
// variables and the Python code.
func TestInitializeCallsTheStagesInOrder(t *testing.T) {
	src, err := os.ReadFile(filepath.Join("..", "..", "phases", "initialize.go"))
	require.NoError(t, err)
	var positions []int
	for _, step := range []string{
		`RulesStep("rules.AsWritten"`,
		"mutator.SetVariables()",
		"mutator.ResolveVariableReferencesWithoutResources()",
		`RulesStep("rules.Resolved"`,
		"resourcemutator.ProcessStaticResources()",
		"pythonmutator.PythonMutatorPhaseApplyMutators",
		`RulesStep("rules.Final"`,
	} {
		i := strings.Index(string(src), step)
		require.GreaterOrEqual(t, i, 0, step)
		positions = append(positions, i)
	}
	assert.True(t, slices.IsSorted(positions), "the steps of initialize.go are out of order: %v", positions)
}

// A default waits for its effect inside its guard: a current user that is set is not read, and
// the effect starts early only when it is not set.
func TestEffectOfADefaultStartsOnlyWhenTheFieldIsNotSet(t *testing.T) {
	dir := t.TempDir()
	writeRules(t, dir, "user.go", `func readUser(ctx context.Context) (*config.User, error) { return nil, ctx.Err() }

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

// A function a rule names is a let if it returns no error: it is computed once, before the rule.
// A //spec:arg for the parameter reads the field, not the function.
func TestFunctionNamedByAParameterIsALet(t *testing.T) {
	dir := t.TempDir()
	writeRules(t, dir, "paths.go", `func prefix(bundleName string) string { return bundleName }

func target() string { return "" }

//spec:default workspace.file_path
//spec:arg target bundle.target
func f(prefix, target string) string { return prefix + target }
`)
	src, err := generate(dir)
	require.NoError(t, err)
	assert.Contains(t, string(src), "prefix(")
	assert.NotContains(t, string(src), "target()")
}

// A rewrite that returns its value runs on an unset field too, and a <x>Present parameter without
// an x is whether its path is set.
func TestRewriteRunsUnsetAndPresentAlone(t *testing.T) {
	src, err := generateSource(t, "//spec:rewrite bundle.name\n//spec:arg targetPresent bundle.target\n"+
		"func f(value string, targetPresent bool) string { if targetPresent { return value }; return \"x\" }\n")
	require.NoError(t, err)
	assert.Contains(t, src, "r.Bundle.Name = f(r.Bundle.Name, r.Bundle.Target != \"\")")
	assert.NotContains(t, src, "if r.Bundle.Name != \"\"")
}

// A parameter on a line of its own reads what the comment there names, as a //spec:arg would;
// the rule's own path is its value.
func TestParameterCommentBindsIt(t *testing.T) {
	src, err := generateSource(t, "//spec:check bundle.name\nfunc f(\n\tname string, // bundle.name\n\ttarget string, // bundle.target: the selected target\n) diag.Diagnostics {\n\treturn diag.Errorf(name + target)\n}\n")
	require.NoError(t, err)
	assert.Contains(t, src, "f(r.Bundle.Name, r.Bundle.Target)")
}

// @raw of a field that is not a string, read into a string, is the reference written there.
func TestRawOfABoolFieldIsItsReference(t *testing.T) {
	dir := t.TempDir()
	writeRules(t, dir, "auth.go", `//spec:check workspace.azure_use_msi
//spec:arg raw value@raw
func f(raw string) diag.Diagnostics { return diag.Errorf("%s", raw) }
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

// Below a map, @raw of a field no rule writes is read in place: before the variables are resolved
// it is still as written.
func TestRawBelowAMapIsReadInPlace(t *testing.T) {
	dir := t.TempDir()
	writeRules(t, dir, "scripts.go", `//spec:check scripts.*.content
//spec:arg raw value@raw
func f(raw string) diag.Diagnostics { return diag.Errorf("%s", raw) }
`)
	src, err := generate(dir)
	require.NoError(t, err)
	assert.Contains(t, string(src), `if d := f(e0.Content); len(d) > 0 {`)
}

// A rewrite without a value edits its field in place: the generator passes the pointer a field
// holds, or the address of a field that is not a pointer.
func TestRewriteInPlace(t *testing.T) {
	dir := t.TempDir()
	writeRules(t, dir, "rules.go", `//spec:rewrite resources.jobs.*.tasks[*].new_cluster
func f(value *compute.ClusterSpec) { value.NodeTypeId = "" }

//spec:rewrite resources.alerts.*.schedule
func g(value *sql.CronSchedule) { value.TimezoneId = "" }
`)
	src, err := generate(dir)
	require.NoError(t, err)
	assert.Contains(t, string(src), "f(e1.NewCluster)")
	assert.Contains(t, string(src), "g(&e0.AlertV2.Schedule)")
}

// A rewrite in place may take a struct that the field's type embeds: one rule for the cluster spec
// of a task and of a cluster.
func TestRewriteInPlaceOfAnEmbeddedStruct(t *testing.T) {
	dir := t.TempDir()
	writeRules(t, dir, "rules.go", `//spec:rewrite resources.{jobs.*.tasks[*].new_cluster, clusters.*}
func f(value *compute.ClusterSpec) { value.NodeTypeId = "" }
`)
	src, err := generate(dir)
	require.NoError(t, err)
	assert.Contains(t, string(src), "f(e1.NewCluster)")
	assert.Contains(t, string(src), "f(&r.Resources.Clusters[k0].ClusterSpec)")
}

// A //spec:reject line is a check without a function: each of its fields is an error when set.
func TestRejectTable(t *testing.T) {
	dir := t.TempDir()
	writeRules(t, dir, "rules.go", "//spec:reject resources.{dashboards.*.etag, job_runs.*.idempotency_token}\n")
	src, err := generate(dir)
	require.NoError(t, err)
	assert.Contains(t, string(src), `if e0.DashboardConfig.Etag != "" {
			diags = diags.Extend(placeAt(r, structpath.NewPath(nil, "resources", "dashboards", k0, "etag"), diag.Diagnostics{{Severity: diag.Error, Summary: "etag must not be set in bundle configuration: the CLI sets it", Detail: ""}}))`)
	assert.Contains(t, string(src), `"idempotency_token must not be set in bundle configuration: the CLI sets it"`)
}

// //spec:arg <param> env.NAME reads an environment variable through the run's context.
func TestEnvArg(t *testing.T) {
	src, err := generateSource(t, "//spec:default workspace.file_path\n//spec:arg dir env.MY_DIR\nfunc f(dir string) string { return dir }\n")
	require.NoError(t, err)
	assert.Contains(t, src, `r.Workspace.FilePath = f(env.Get(ctx, "MY_DIR"))`)
}

func generateSource(t *testing.T, src string) (string, error) {
	dir := t.TempDir()
	writeRules(t, dir, "rules.go", src)
	out, err := generate(dir)
	return string(out), err
}
