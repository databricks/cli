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
	writeRules(t, dir, "r.go", src)
	_, err := generate(dir)
	return err
}

// A rule of an earlier stage cannot read what a later one writes: before the variables are
// resolved, a default sees no rewrite that runs after.
func TestReadingAValueALaterStageWrites(t *testing.T) {
	err := generateFrom(t, `func rewriteTags(
	tags map[string]string, // presets.tags
) map[string]string {
	return tags
}

func defaultFilePath(
	_ string, // workspace.file_path
	tags map[string]string, // presets.tags
) string {
	return tags["x"]
}
`)
	assert.ErrorContains(t, err, "defaultFilePath: runs AsWritten, but defaultFilePath reads presets.tags, which rewriteTags writes later, Resolved")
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
	writeRules(t, dir, "r.go", `func defaultFilePath(
	_ string, // workspace.file_path
) string {
	return ""
}

func rewriteTags(
	tags map[string]string, // presets.tags
) map[string]string {
	return tags
}

func rewriteStatePath(
	statePath string, // workspace.state_path
) string {
	return statePath
}

func checkWritten(
	raw string, // bundle.name@raw
) diag.Diagnostics {
	return diag.Errorf("%s", raw)
}

func checkResolved(
	name string, // bundle.name
) diag.Diagnostics {
	return diag.Warningf("%s", name)
}

func rewriteDescription(
	description string, // resources.jobs.*.description
) string {
	return description + "."
}

func rewriteJobName(
	name string, // resources.jobs.*.name
	prefix string, // presets.name_prefix
) string {
	return prefix + name
}

func checkJobName(
	name string, // resources.jobs.*.name
) diag.Diagnostics {
	return diag.Errorf("%s", name)
}
`)
	src, err := generate(dir)
	require.NoError(t, err)
	assert.Equal(t, map[string]string{
		"defaultFilePath":    "AsWritten",
		"rewriteTags":        "Resolved",
		"rewriteStatePath":   "AsWritten",
		"checkWritten":       "AsWritten",
		"checkResolved":      "Resolved",
		"rewriteDescription": "NormalizeResources",
		"rewriteJobName":     "InitializeResources",
		"checkJobName":       "Final",
	}, stageOf(string(src)))
}

// An entry runs what computes its targets and the rules that write what those read, from every
// stage, and nothing else.
func TestEntryRunsWhatItsTargetsNeed(t *testing.T) {
	dir := t.TempDir()
	writeRules(t, dir, "r.go", `//spec:entry Paths workspace.state_path

func defaultRootPath(
	_ string, // workspace.root_path
) string {
	return ""
}

func defaultStatePath(
	_ string, // workspace.state_path
	root string, // workspace.root_path
) string {
	return root
}

func defaultFilePath(
	_ string, // workspace.file_path
	root string, // workspace.root_path
) string {
	return root + "/files"
}
`)
	src, err := generate(dir)
	require.NoError(t, err)
	_, paths, _ := strings.Cut(string(src), "func Paths(")
	assert.Contains(t, paths, "// default workspace.root_path: defaultRootPath")
	assert.Contains(t, paths, "// default workspace.state_path: defaultStatePath")
	assert.NotContains(t, paths, "defaultFilePath")
}

// ruleSrc is a one-parameter rule of kind fn on path, for the error cases.
func ruleSrc(fn, param, path, result, body string) string {
	return "func " + fn + "(\n\t" + param + ", // " + path + "\n) " + result + " {\n\t" + body + "\n}\n"
}

func TestGenerateErrors(t *testing.T) {
	tcases := []struct {
		name string
		src  string
		err  string
	}{
		{
			name: "unknown path",
			src:  ruleSrc("defaultX", "_ string", "workspace.no_such_path", "string", `return ""`),
			err:  "no field workspace.no_such_path in the configuration",
		},
		{
			name: "a parameter without a comment",
			src:  "func defaultX(\n\t_ string, // workspace.root_path\n\tnoSuchField string,\n) string {\n\treturn noSuchField\n}\n",
			err:  "parameter noSuchField names nothing: add a comment after it with what it reads",
		},
		{
			name: "a default whose field is not _",
			src:  ruleSrc("defaultX", "root string", "workspace.root_path", "string", "return root"),
			err:  "a default runs on an unset field: name its first parameter _",
		},
		{
			name: "a rewrite without a field",
			src:  "func rewriteX(\n\tctx context.Context,\n) string {\n\treturn ctx.Value(1).(string)\n}\n",
			err:  "a rewrite names its field in the comment of its first parameter",
		},
		{
			name: "an unused parameter",
			src:  "func rewriteX(\n\tname string, // bundle.name\n\ttarget string, // bundle.target\n) string {\n\treturn name\n}\n",
			err:  "rewriteX: parameter target is not used",
		},
		{
			name: "a kind directive",
			src:  "//spec:check bundle.name\nfunc f() diag.Diagnostics { return nil }\n",
			err:  "//spec:check is inferred",
		},
		{
			name: "an arg directive",
			src:  "//spec:arg p bundle.name\nfunc rewriteX(p string) string { return p }\n",
			err:  "//spec:arg is replaced by a comment after the parameter",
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
			name: "a presence that is not a bool",
			src:  "func rewriteX(\n\tname string, // bundle.name\n\ttarget string, // presence(bundle.target)\n) string {\n\treturn name + target\n}\n",
			err:  "target is a presence: it is a bool",
		},
		{
			name: "a presence of a field edited in place",
			src:  "func rewriteX(\n\tcluster *compute.ClusterSpec, // resources.clusters.*\n\t_ bool, // presence\n) {\n\tcluster.NodeTypeId = \"\"\n}\n",
			err:  "a rewrite in place runs on a set field only",
		},
		{
			name: "a function and a field of one name",
			src:  "func presets() string { return \"\" }\n\n" + "func defaultX(\n\t_ string, // workspace.file_path\n\tpresets string,\n) string {\n\treturn presets\n}\n",
			err:  "a parameter presets names both this function and presets: rename the function",
		},
		{
			name: "another map entry",
			src:  "func checkX(\n\t_ bool, // presence(resources.jobs.*)\n\tn string, // resources.pipelines.*.name\n) diag.Diagnostics {\n\treturn diag.Errorf(n)\n}\n",
			err:  "n reads resources.pipelines.*.name of another element: not supported yet",
		},
		{
			name: "raw below a map",
			src: ruleSrc("checkX", "raw string", "artifacts.*.path@raw", "diag.Diagnostics", "return diag.Errorf(raw)") + "\n" +
				ruleSrc("defaultY", "_ string", "artifacts.*.path", "string", `return "."`),
			err: "@raw of artifacts.*.path: not supported below a map or a list for a field a rule writes",
		},
		{
			name: "two rules that do the same",
			src: ruleSrc("rewriteX", "name string", "resources.jobs.*.name", "string", `return "x" + name`) + "\n" +
				ruleSrc("rewriteY", "name string", "resources.pipelines.*.name", "string", `return "x" + name`),
			err: "rewriteY: does the same as rewriteX: give one rule both paths",
		},
		{
			name: "a directive outside a doc comment",
			src:  "//spec:disable destroy\n\nvar x = 1\n",
			err:  "//spec:disable is not in the doc comment of a function",
		},
		{
			name: "directives without a kind",
			src:  "//spec:disable destroy\nfunc f() string { return \"\" }\n",
			err:  "//spec: directives without a kind directive, and no rule names it as a parameter",
		},
		{
			name: "an unknown directive",
			src:  "//spec:chek bundle.name\nfunc f() string { return \"\" }\n",
			err:  "unknown directive //spec:chek",
		},
		{
			name: "cycle",
			src: "func defaultX(\n\t_ string, // workspace.file_path\n\tstate string, // workspace.state_path\n) string {\n\treturn state\n}\n\n" +
				"func defaultY(\n\t_ string, // workspace.state_path\n\tfile string, // workspace.file_path\n) string {\n\treturn file\n}\n",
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
	writeRules(t, dir, "dashboards.go", `func readFile(
	filePath string, // resources.dashboards.*.file_path
) (string, error) {
	return filePath, nil
}

func defaultSerialized(
	_ any, // resources.dashboards.*.serialized_dashboard
	readFile string,
) any {
	return readFile
}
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

func defaultUser(
	_ *config.User, // workspace.current_user
	readUser *config.User,
) *config.User {
	return readUser
}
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
// A comment on the parameter reads the field, not the function.
func TestFunctionNamedByAParameterIsALet(t *testing.T) {
	dir := t.TempDir()
	writeRules(t, dir, "paths.go", `func prefix(
	name string, // bundle.name
) string {
	return name
}

func target() string { return "" }

func defaultFilePath(
	_ string, // workspace.file_path
	prefix string,
	target string, // bundle.target
) string {
	return prefix + target
}
`)
	src, err := generate(dir)
	require.NoError(t, err)
	assert.Contains(t, string(src), "prefix(")
	assert.NotContains(t, string(src), "target()")
}

// A rewrite and a check run on a present field, one that is not the zero value. With presence, the
// rule runs when the field is unset too.
func TestRuleRunsOnAPresentField(t *testing.T) {
	src, err := generateSource(t, ruleSrc("rewriteName", "name string", "bundle.name", "string", `return name + "x"`)+"\n"+
		"func rewriteCluster(\n\tid string, // bundle.cluster_id\n\t_ bool, // presence\n) string {\n\treturn id + \"x\"\n}\n\n"+
		ruleSrc("checkTarget", "target string", "bundle.target", "diag.Diagnostics", "return diag.Errorf(target)"))
	require.NoError(t, err)
	assert.Contains(t, src, `if r.Bundle.Name != "" {
		r.Bundle.Name = rewriteName(r.Bundle.Name)`)
	assert.Contains(t, src, "\n\tr.Bundle.ClusterId = rewriteCluster(r.Bundle.ClusterId, r.Bundle.ClusterId != \"\")")
	assert.Contains(t, src, `if r.Bundle.Target != "" {
		if d := checkTarget(r.Bundle.Target); len(d) > 0 {`)
}

// hasX bool, without a comment, is the presence of what x reads: on the rule's own field it also
// runs the rule when the field is unset.
func TestHasParameterIsPresence(t *testing.T) {
	src, err := generateSource(t, "func rewriteName(\n\tname string, // bundle.name\n\thasName bool,\n\ttarget string, // bundle.target\n\thasTarget bool,\n) string {\n\tif hasName && hasTarget {\n\t\treturn name\n\t}\n\treturn target\n}\n")
	require.NoError(t, err)
	assert.Contains(t, src, "\n\tr.Bundle.Name = rewriteName(r.Bundle.Name, r.Bundle.Name != \"\", r.Bundle.Target, r.Bundle.Target != \"\")")
}

// A *T field read into a T is its value, false for nil; a T result for a *T field is stored as a
// pointer, and (T, false) leaves it unset.
func TestPointerFieldsAreValues(t *testing.T) {
	src, err := generateSource(t, "func rewriteLock(\n\tenabled bool, // bundle.deployment.lock.enabled\n\thas bool, // presence\n\tskip bool, // experimental.skip_name_prefix_for_schema\n) (bool, bool) {\n\treturn enabled || skip, has\n}\n")
	require.NoError(t, err)
	assert.Contains(t, src, "rewriteLock(deref(r.Bundle.Deployment.Lock.Enabled), ")
	assert.Contains(t, src, "deref(argSkip))")
	assert.Contains(t, src, "r.Bundle.Deployment.Lock.Enabled = new(v)")
}

// A parameter reads what the comment after it names; text after the path explains it.
func TestParameterCommentBindsIt(t *testing.T) {
	src, err := generateSource(t, "func checkName(\n\tname string, // bundle.name\n\ttarget string, // bundle.target: the selected target\n) diag.Diagnostics {\n\treturn diag.Errorf(name + target)\n}\n")
	require.NoError(t, err)
	assert.Contains(t, src, "checkName(r.Bundle.Name, r.Bundle.Target)")
}

// A check whose first parameter names no path runs once, its diagnostics as they are.
func TestCheckWithoutAField(t *testing.T) {
	src, err := generateSource(t, "func checkEnv(\n\tv string, // env.MY_VAR\n\tname string, // bundle.name\n) diag.Diagnostics {\n\treturn diag.Errorf(v + name)\n}\n")
	require.NoError(t, err)
	assert.Contains(t, src, `diags = diags.Extend(checkEnv(env.Get(ctx, "MY_VAR"), r.Bundle.Name))`)
}

// @raw of a field that is not a string, read into a string, is the reference written there.
func TestRawOfABoolFieldIsItsReference(t *testing.T) {
	src, err := generateSource(t, ruleSrc("checkMsi", "raw string", "workspace.azure_use_msi@raw", "diag.Diagnostics", `return diag.Errorf("%s", raw)`))
	require.NoError(t, err)
	assert.Contains(t, src, `rawWorkspaceAzureUseMsiRef := r.ReferenceAt(structpath.NewPath(nil, "workspace", "azure_use_msi"))`)
}

// A rule on a map entry reads and writes the entry in the map, not the loop's copy of it.
func TestRuleOnAMapEntryWritesTheMap(t *testing.T) {
	src, err := generateSource(t, ruleSrc("rewriteCluster", "cluster *resources.Cluster", "resources.clusters.*", "*resources.Cluster", "return cluster"))
	require.NoError(t, err)
	assert.Contains(t, src, `r.Resources.Clusters[k0] = rewriteCluster(r.Resources.Clusters[k0])`)
}

// Below a map, @raw of a field no rule writes is read in place: before the variables are resolved
// it is still as written.
func TestRawBelowAMapIsReadInPlace(t *testing.T) {
	src, err := generateSource(t, ruleSrc("checkContent", "raw string", "scripts.*.content@raw", "diag.Diagnostics", `return diag.Errorf("%s", raw)`))
	require.NoError(t, err)
	assert.Contains(t, src, `if d := checkContent(e0.Content); len(d) > 0 {`)
}

// A rewrite without a result edits its field in place: the generator passes the pointer a field
// holds, or the address of a field that is not a pointer.
func TestRewriteInPlace(t *testing.T) {
	src, err := generateSource(t, ruleSrc("rewriteCluster", "cluster *compute.ClusterSpec", "resources.jobs.*.tasks[*].new_cluster", "", `cluster.NodeTypeId = ""`)+"\n"+
		ruleSrc("rewriteSchedule", "schedule *sql.CronSchedule", "resources.alerts.*.schedule", "", `schedule.TimezoneId = ""`))
	require.NoError(t, err)
	assert.Contains(t, src, "rewriteCluster(e1.NewCluster)")
	assert.Contains(t, src, "rewriteSchedule(&e0.AlertV2.Schedule)")
}

// A rewrite in place may take a struct that the field's type embeds: one rule for the cluster spec
// of a task and of a cluster.
func TestRewriteInPlaceOfAnEmbeddedStruct(t *testing.T) {
	src, err := generateSource(t, ruleSrc("rewriteCluster", "cluster *compute.ClusterSpec", "resources.{jobs.*.tasks[*].new_cluster, clusters.*}", "", `cluster.NodeTypeId = ""`))
	require.NoError(t, err)
	assert.Contains(t, src, "rewriteCluster(e1.NewCluster)")
	assert.Contains(t, src, "rewriteCluster(&r.Resources.Clusters[k0].ClusterSpec)")
}

// A //spec:reject line is a check without a function: each of its fields is an error when set.
func TestRejectTable(t *testing.T) {
	src, err := generateSource(t, "//spec:reject resources.{dashboards.*.etag, job_runs.*.idempotency_token}\n")
	require.NoError(t, err)
	assert.Contains(t, src, `if e0.DashboardConfig.Etag != "" {
			diags = diags.Extend(placeAt(r, structpath.NewPath(nil, "resources", "dashboards", k0, "etag"), diag.Diagnostics{{Severity: diag.Error, Summary: "etag must not be set in bundle configuration: the CLI sets it", Detail: ""}}))`)
	assert.Contains(t, src, `"idempotency_token must not be set in bundle configuration: the CLI sets it"`)
}

// A comment env.NAME reads an environment variable through the run's context.
func TestEnvArg(t *testing.T) {
	src, err := generateSource(t, "func defaultFilePath(\n\t_ string, // workspace.file_path\n\tdir string, // env.MY_DIR\n) string {\n\treturn dir\n}\n")
	require.NoError(t, err)
	assert.Contains(t, src, `r.Workspace.FilePath = defaultFilePath("", env.Get(ctx, "MY_DIR"))`)
}

func generateSource(t *testing.T, src string) (string, error) {
	dir := t.TempDir()
	writeRules(t, dir, "r.go", src)
	out, err := generate(dir)
	return string(out), err
}
