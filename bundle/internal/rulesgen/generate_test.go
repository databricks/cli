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
) (
	out map[string]string, // presets.tags
) {
	return tags
}

func defaultFilePath(
	tags map[string]string, // presets.tags
) (
	filePath string, // workspace.file_path
) {
	return tags["x"]
}
`)
	assert.ErrorContains(t, err, "defaultFilePath: runs RawInput, but defaultFilePath reads presets.tags, which rewriteTags writes later, ResolvedInput")
}

// stageOf returns the generated function each rule's comment is in.
func stageOf(src string) map[string]string {
	out := map[string]string{}
	fn := ""
	for l := range strings.SplitSeq(src, "\n") {
		if name, ok := strings.CutPrefix(l, "func "); ok {
			fn, _, _ = strings.Cut(name, "(")
		}
		if _, rule, ok := strings.Cut(l, ": "); ok && strings.HasPrefix(l, "\t") && strings.HasPrefix(strings.TrimLeft(l, "\t"), "// ") {
			out[rule] = fn
		}
	}
	return out
}

// writer is a default, a rewrite or a set named fn that writes path; params are its parameter
// lines, and its result is named out.
func writer(fn, path, typ, body string, params ...string) string {
	var p strings.Builder
	for _, l := range params {
		p.WriteString("\t" + l + "\n")
	}
	return "func " + fn + "(\n" + p.String() + ") (\n\tout " + typ + ", // " + path + "\n) {\n\t" + body + "\n}\n\n"
}

// check is a check named fn of the parameter lines params.
func check(fn, body string, params ...string) string {
	var p strings.Builder
	for _, l := range params {
		p.WriteString("\t" + l + "\n")
	}
	return "func " + fn + "(\n" + p.String() + ") diag.Diagnostics {\n\t" + body + "\n}\n\n"
}

// The generator puts each rule in a stage from its kind, what it writes and what it reads.
func TestStageOfARule(t *testing.T) {
	dir := t.TempDir()
	writeRules(t, dir, "r.go",
		writer("defaultFilePath", "workspace.file_path", "string", `return ""`)+
			writer("rewriteTags", "presets.tags", "map[string]string", "return tags", "tags map[string]string, // presets.tags")+
			writer("rewriteStatePath", "workspace.state_path", "string", "return statePath", "statePath string, // workspace.state_path")+
			check("checkWritten", `return diag.Errorf("%s", raw)`, "raw string, // bundle.name@raw")+
			check("checkResolved", `return diag.Warningf("%s", name)`, "name string, // bundle.name")+
			writer("rewriteDescription", "resources.jobs.*.description", "string", `return description + "."`, "description string, // resources.jobs.*.description")+
			writer("rewriteJobName", "resources.jobs.*.name", "string", "return prefix + name", "name string, // resources.jobs.*.name", "prefix string, // presets.name_prefix")+
			check("checkJobName", `return diag.Errorf("%s", name)`, "name string, // resources.jobs.*.name"))
	src, err := generate(dir)
	require.NoError(t, err)
	assert.Equal(t, map[string]string{
		"defaultFilePath":    "RawInput",
		"rewriteTags":        "ResolvedInput",
		"rewriteStatePath":   "RawInput",
		"checkWritten":       "RawInput",
		"checkResolved":      "Final",
		"rewriteDescription": "NormalizeResources",
		"rewriteJobName":     "InitializeResources",
		"checkJobName":       "Final",
	}, stageOf(string(src)))
}

// An entry runs what computes its targets and the rules that write what those read, from every
// stage, and nothing else.
func TestEntryRunsWhatItsTargetsNeed(t *testing.T) {
	dir := t.TempDir()
	writeRules(t, dir, "r.go", "//spec:entry Paths workspace.state_path\n\n"+
		writer("defaultRootPath", "workspace.root_path", "string", `return ""`)+
		writer("defaultStatePath", "workspace.state_path", "string", "return root", "root string, // workspace.root_path")+
		writer("defaultFilePath", "workspace.file_path", "string", `return root + "/files"`, "root string, // workspace.root_path"))
	src, err := generate(dir)
	require.NoError(t, err)
	_, paths, _ := strings.Cut(string(src), "func Paths(")
	assert.Contains(t, paths, "// default workspace.root_path: defaultRootPath")
	assert.Contains(t, paths, "// default workspace.state_path: defaultStatePath")
	assert.NotContains(t, paths, "defaultFilePath")
}

func TestGenerateErrors(t *testing.T) {
	tcases := []struct {
		name string
		src  string
		err  string
	}{
		{
			name: "unknown path",
			src:  writer("defaultX", "workspace.no_such_path", "string", `return ""`),
			err:  "no field workspace.no_such_path in the configuration",
		},
		{
			name: "a parameter without a comment",
			src:  writer("defaultX", "workspace.root_path", "string", "return noSuchField", "noSuchField string,"),
			err:  "parameter noSuchField names nothing: add a comment after it with what it reads",
		},
		{
			name: "a result without the field",
			src:  "func defaultX(\n\tname string, // bundle.name\n) string {\n\treturn name\n}\n",
			err:  "a default names the field it writes in a comment after its result, on a line of its own",
		},
		{
			name: "a default that reads its field",
			src:  writer("defaultX", "workspace.root_path", "string", "return root", "root string, // workspace.root_path"),
			err:  "a default runs on an unset field: it does not read it",
		},
		{
			name: "a second bool result not named present",
			src:  "func setX(\n\tname string, // bundle.name\n) (\n\tout string, // bundle.name\n\tok bool,\n) {\n\treturn name, true\n}\n",
			err:  "the second result, a bool, says whether the field is set: name it present",
		},
		{
			name: "a rewrite in place without a field",
			src:  "func rewriteX(\n\tctx context.Context,\n) {\n\t_ = ctx\n}\n",
			err:  "a rewrite in place names its field in the comment of its first parameter",
		},
		{
			name: "an unused parameter",
			src:  writer("rewriteX", "bundle.name", "string", "return name", "name string, // bundle.name", "target string, // bundle.target"),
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
			name: "an output on a path",
			src:  "//spec:output Telemetry.ResourceKeyHasStar resources.*.*\nfunc f(\n\tkey string,\n) bool {\n\treturn key != \"\"\n}\n",
			err:  "//spec:output takes the field of bundle.Bundle it sets, and nothing else",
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
			src:  writer("rewriteX", "bundle.name", "string", "return name + target", "name string, // bundle.name", "target string, // presence(bundle.target)"),
			err:  "target is a presence: it is a bool",
		},
		{
			name: "a rewrite that asks for its own presence",
			src:  writer("rewriteX", "bundle.name", "string", `if hasName { return name }; return "x"`, "name string, // bundle.name", "hasName bool,"),
			err:  "a rewrite runs on a present field only: name it set... to run it always",
		},
		{
			name: "a function and a field of one name",
			src:  "func presets() string { return \"\" }\n\n" + writer("defaultX", "workspace.file_path", "string", "return presets", "presets string,"),
			err:  "a parameter presets names both this function and presets: rename the function",
		},
		{
			name: "another map entry",
			src:  check("checkX", "return diag.Errorf(n)", "_ bool, // presence(resources.jobs.*)", "n string, // resources.pipelines.*.name"),
			err:  "n reads resources.pipelines.*.name of another element: not supported yet",
		},
		{
			name: "raw below a map",
			src: check("checkX", "return diag.Errorf(raw)", "raw string, // artifacts.*.path@raw") +
				writer("defaultY", "artifacts.*.path", "string", `return "."`),
			err: "@raw of artifacts.*.path: not supported below a map or a list for a field a rule writes",
		},
		{
			name: "two rules that do the same",
			src: writer("rewriteX", "resources.jobs.*.name", "string", `return "x" + name`, "name string, // resources.jobs.*.name") +
				writer("rewriteY", "resources.pipelines.*.name", "string", `return "x" + name`, "name string, // resources.pipelines.*.name"),
			err: "rewriteY: does the same as rewriteX: give one rule both paths",
		},
		{
			name: "a directive outside a doc comment",
			src:  "//spec:locations exact\n\nvar x = 1\n",
			err:  "//spec:locations is not in the doc comment of a function",
		},
		{
			name: "directives without a kind",
			src:  "//spec:locations exact\nfunc f() string { return \"\" }\n",
			err:  "//spec: directives without a kind directive, and no rule names it as a parameter",
		},
		{
			name: "two checks of a field in a stage",
			src: check("checkA", `return diag.Errorf("a %s", name)`, "name string, // bundle.name") +
				check("checkB", `return diag.Errorf("%s", name)`, "name string, // bundle.name"),
			err: "checkB: checks bundle.name, as checkA does, in Final: merge them into one check",
		},
		{
			name: "a separate check",
			src:  "//spec:separate it checks something else\n" + check("checkA", `return diag.Errorf("a %s", name)`, "name string, // bundle.name"),
			err:  "//spec:separate is removed: merge the checks of a field in a stage into one",
		},
		{
			name: "a rule disabled for commands",
			src:  "//spec:disable destroy\nfunc checkX(x string, // bundle.name\n) diag.Diagnostics { return nil }\n",
			err:  "//spec:disable is replaced by a parameter commandVerb string // b.CommandVerb",
		},
		{
			name: "an unknown directive",
			src:  "//spec:chek bundle.name\nfunc f() string { return \"\" }\n",
			err:  "unknown directive //spec:chek",
		},
		{
			name: "an updated field taken by value",
			src:  writer("setX", "resources.dashboards.*.display_name", "string", "_ = loaded\n\treturn name", "name string, // resources.dashboards.*.display_name", "loaded map[string]string, // updates b.ResourceFilesLoaded"),
			err:  "parameter loaded updates b.ResourceFilesLoaded: it takes a pointer to the field",
		},
		{
			name: "an updated field that is not a field of the bundle",
			src:  writer("setX", "resources.dashboards.*.display_name", "string", "_ = loaded\n\treturn name", "name string, // resources.dashboards.*.display_name", "loaded *int, // updates b.NoSuchField"),
			err:  "parameter loaded: updates takes b.<Field>, a field of bundle.Bundle",
		},
		{
			name: "an updated field in an effect",
			src:  "func readX(\n\tloaded *map[string]string, // updates b.ResourceFilesLoaded\n) (string, error) {\n\t_ = loaded\n\treturn \"\", nil\n}\n\n" + writer("defaultX", "workspace.file_path", "string", "return readX", "readX string,"),
			err:  "parameter loaded updates a bundle field: only a rule does",
		},
		{
			name: "cycle",
			src: writer("defaultX", "workspace.file_path", "string", "return state", "state string, // workspace.state_path") +
				writer("defaultY", "workspace.state_path", "string", "return file", "file string, // workspace.file_path"),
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

`+writer("defaultSerialized", "resources.dashboards.*.serialized_dashboard", "any", "return readFile", "readFile string,"))
	src, err := generate(dir)
	require.NoError(t, err)
	assert.Contains(t, string(src), `			if e0.DashboardConfig.SerializedDashboard == nil {
				effReadFile := effect1(&effs, false, readFile, val(e0.FilePath))
				argReadFile, err := effReadFile.get()`)
}

// Initialize calls the stages around the steps that make them stages: the resolution of the
// variables and the Python code.
func TestInitializeCallsTheStagesInOrder(t *testing.T) {
	src, err := os.ReadFile(filepath.Join("..", "..", "phases", "initialize.go"))
	require.NoError(t, err)
	var positions []int
	for _, step := range []string{
		`RulesStep("rules.RawInput"`,
		"mutator.SetVariables()",
		"mutator.ResolveVariableReferencesWithoutResources()",
		`RulesStep("rules.ResolvedInput"`,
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
	writeRules(t, dir, "user.go", "func readUser(ctx context.Context) (*config.User, error) { return nil, ctx.Err() }\n\n"+
		writer("defaultUser", "workspace.current_user", "*config.User", "return readUser", "readUser *config.User,"))
	src, err := generate(dir)
	require.NoError(t, err)
	assert.Contains(t, string(src), `	effReadUser := effect1(&effs, false, readUser, val(ctx))
	if r.Workspace.CurrentUser == nil {
		effReadUser.start()
	}`)
	assert.Contains(t, string(src), `	if r.Workspace.CurrentUser == nil {
		argReadUser, err := effReadUser.get()`)
}

// A default on a resource starts in InitializeResources, even when it reads nothing outside the
// resource: it runs once the resource is added, after the presets, so it never runs in
// NormalizeResources.
func TestDefaultOnAResourceStartsInInitialize(t *testing.T) {
	dir := t.TempDir()
	writeRules(t, dir, "r.go",
		writer("defaultVolumeType", "resources.volumes.*.volume_type", "string", `return "MANAGED"`)+
			writer("rewriteVolumeComment", "resources.volumes.*.comment", "string", "return comment", "comment string, // resources.volumes.*.comment"))
	src, err := generate(dir)
	require.NoError(t, err)
	assert.Equal(t, map[string]string{
		"defaultVolumeType":    "InitializeResources",
		"rewriteVolumeComment": "NormalizeResources",
	}, stageOf(string(src)))
}

// A rewrite of a resource field that has a default runs before the default, in NormalizeResources,
// as on every normalization: it sees the field as the configuration or Python writes it.
func TestRewriteOfAResourceFieldRunsBeforeItsDefault(t *testing.T) {
	dir := t.TempDir()
	writeRules(t, dir, "r.go",
		writer("defaultVolumeComment", "resources.volumes.*.comment", "string", `return "x"`)+
			writer("rewriteVolumeComment", "resources.volumes.*.comment", "string", "return comment", "comment string, // resources.volumes.*.comment"))
	src, err := generate(dir)
	require.NoError(t, err)
	assert.Equal(t, map[string]string{
		"defaultVolumeComment": "InitializeResources",
		"rewriteVolumeComment": "NormalizeResources",
	}, stageOf(string(src)))
}

// A loop of checks runs over the entries in any order: the stage sorts its diagnostics. A loop with
// a rule that may end the stage in the middle of the loop runs in the order of the keys.
func TestLoopOrderOnlyWhereTheStageMayEndInIt(t *testing.T) {
	dir := t.TempDir()
	writeRules(t, dir, "r.go",
		check("checkJobName", `return diag.Errorf("%s", name)`, "name string, // resources.jobs.*.name")+
			"func rewritePipelineName(\n\tname string, // resources.pipelines.*.name\n) (\n\tout string, // resources.pipelines.*.name\n\tdiags diag.Diagnostics,\n) {\n\treturn name, nil\n}\n\n")
	src, err := generate(dir)
	require.NoError(t, err)
	assert.Contains(t, string(src), "for k0 := range r.Resources.Jobs {")
	assert.Contains(t, string(src), "for _, k0 := range slices.Sorted(maps.Keys(r.Resources.Pipelines)) {")
	assert.Contains(t, string(src), "defer func() { sortDiagnostics(diags) }()")
}

// A function a rule names is a let if it returns no error: it is computed once, before the rule.
// A comment on the parameter reads the field, not the function.
func TestFunctionNamedByAParameterIsALet(t *testing.T) {
	dir := t.TempDir()
	writeRules(t, dir, "paths.go", "func prefix(\n\tname string, // bundle.name\n) string {\n\treturn name\n}\n\nfunc target() string { return \"\" }\n\n"+
		writer("defaultFilePath", "workspace.file_path", "string", "return prefix + target", "prefix string,", "target string, // bundle.target"))
	src, err := generate(dir)
	require.NoError(t, err)
	assert.Contains(t, string(src), "prefix(")
	assert.NotContains(t, string(src), "target()")
}

// A rewrite and a check run on a present field, one that is not the zero value; a set always runs.
// A rewrite need not read the value it replaces.
func TestRuleRunsOnAPresentField(t *testing.T) {
	src, err := generateSource(t, writer("rewriteName", "bundle.name", "string", `return name + "x"`, "name string, // bundle.name")+
		writer("setCluster", "bundle.cluster_id", "string", `return target + "x"`, "target string, // bundle.target")+
		writer("rewriteFilePath", "workspace.file_path", "string", "return root", "root string, // workspace.root_path")+
		check("checkTarget", "return diag.Errorf(target)", "target string, // bundle.target"))
	require.NoError(t, err)
	assert.Contains(t, src, `if r.Bundle.Name != "" {
		r.Bundle.Name = rewriteName(r.Bundle.Name)`)
	assert.Contains(t, src, "\n\tr.Bundle.ClusterId = setCluster(r.Bundle.Target)")
	assert.Contains(t, src, `if r.Workspace.FilePath != "" {
		r.Workspace.FilePath = rewriteFilePath(r.Workspace.RootPath)`)
	assert.Contains(t, src, `if r.Bundle.Target != "" {
		if d := checkTarget(r.Bundle.Target); len(d) > 0 {`)
}

// hasX bool, without a comment, is the presence of what x reads.
func TestHasParameterIsPresence(t *testing.T) {
	src, err := generateSource(t, writer("setName", "bundle.name", "string", "if hasName && hasTarget { return name }; return target",
		"name string, // bundle.name", "hasName bool,", "target string, // bundle.target", "hasTarget bool,"))
	require.NoError(t, err)
	assert.Contains(t, src, "\n\tr.Bundle.Name = setName(r.Bundle.Name, r.Bundle.Name != \"\", r.Bundle.Target, r.Bundle.Target != \"\")")
}

// A *T field read into a T is its value, false for nil; a T result for a *T field is stored as a
// pointer, and (T, false) leaves it unset.
func TestPointerFieldsAreValues(t *testing.T) {
	src, err := generateSource(t, "func setLock(\n\tenabled bool, // bundle.deployment.lock.enabled\n\thasEnabled bool,\n\tskip bool, // experimental.skip_name_prefix_for_schema\n) (\n\tlockEnabled bool, // bundle.deployment.lock.enabled\n\tpresent bool,\n) {\n\treturn enabled || skip, hasEnabled\n}\n")
	require.NoError(t, err)
	assert.Contains(t, src, "setLock(deref(r.Bundle.Deployment.Lock.Enabled), ")
	assert.Contains(t, src, "deref(argSkip))")
	assert.Contains(t, src, "r.Bundle.Deployment.Lock.Enabled = new(v)")
}

// written is whether a file or Python wrote a field, from its locations; a set zero is recorded in
// the struct's ForceSendFields, so that the rule needs neither.
func TestWrittenAndSetZero(t *testing.T) {
	src, err := generateSource(t, "func setWorkers(\n\tn int, // resources.jobs.*.job_clusters[*].new_cluster.num_workers\n\twritten bool, // written\n) (\n\tout int, // resources.jobs.*.job_clusters[*].new_cluster.num_workers\n\tpresent bool,\n) {\n\treturn n, written\n}\n")
	require.NoError(t, err)
	assert.Contains(t, src, `isWritten(r, structpath.NewPath(nil, "resources", "jobs", k0, "job_clusters", k1, "new_cluster", "num_workers"))`)
	assert.Contains(t, src, `forceSend(&e1.NewCluster.ForceSendFields, "NumWorkers", true)`)
}

// A parameter reads what the comment after it names; text after the path explains it.
func TestParameterCommentBindsIt(t *testing.T) {
	src, err := generateSource(t, check("checkName", "return diag.Errorf(name + target)", "name string, // bundle.name", "target string, // bundle.target: the selected target"))
	require.NoError(t, err)
	assert.Contains(t, src, "checkName(r.Bundle.Name, r.Bundle.Target)")
}

// A check whose first parameter names no path runs once, its diagnostics as they are.
func TestCheckWithoutAField(t *testing.T) {
	src, err := generateSource(t, check("checkEnv", "return diag.Errorf(v + name)", "v string, // env.MY_VAR", "name string, // bundle.name"))
	require.NoError(t, err)
	assert.Contains(t, src, `diags = diags.Extend(located(r, checkEnv(env.Get(ctx, "MY_VAR"), r.Bundle.Name)))`)
}

// A check whose first parameter is a whole map reads the maps as arguments: it runs once, whatever the
// maps hold, rather than only when the first map is set.
func TestCheckOfWholeMaps(t *testing.T) {
	src, err := generateSource(t, check("checkWholeMaps", `return diag.Errorf("%d %d", len(jobs), len(clusters))`,
		"jobs map[string]*resources.Job, // resources.jobs",
		"clusters map[string]*resources.Cluster, // resources.clusters"))
	require.NoError(t, err)
	assert.Contains(t, src, `diags = diags.Extend(located(r, checkWholeMaps(r.Resources.Jobs, r.Resources.Clusters)))`)
	assert.NotContains(t, src, "r.Resources.Jobs != nil")
}

// @raw of a field that is not a string, read into a string, is the reference written there.
func TestRawOfABoolFieldIsItsReference(t *testing.T) {
	src, err := generateSource(t, check("checkMsi", `return diag.Errorf("%s", raw)`, "raw string, // workspace.azure_use_msi@raw"))
	require.NoError(t, err)
	assert.Contains(t, src, `rawWorkspaceAzureUseMsiRef := r.ReferenceAt(structpath.NewPath(nil, "workspace", "azure_use_msi"))`)
}

// A rule on a map entry reads and writes the entry in the map, not the loop's copy of it.
func TestRuleOnAMapEntryWritesTheMap(t *testing.T) {
	src, err := generateSource(t, writer("rewriteCluster", "resources.clusters.*", "*resources.Cluster", "return cluster", "cluster *resources.Cluster, // resources.clusters.*"))
	require.NoError(t, err)
	assert.Contains(t, src, `r.Resources.Clusters[k0] = rewriteCluster(e0)`)
}

// Below a map, @raw of a field no rule writes is read in place: before the variables are resolved
// it is still as written.
func TestRawBelowAMapIsReadInPlace(t *testing.T) {
	src, err := generateSource(t, check("checkContent", `return diag.Errorf("%s", raw)`, "raw string, // scripts.*.content@raw"))
	require.NoError(t, err)
	assert.Contains(t, src, `if d := checkContent(e0.Content); len(d) > 0 {`)
}

// A rewrite without a result edits its field in place: the generator passes the pointer a field
// holds, or the address of a field that is not a pointer.
func TestRewriteInPlace(t *testing.T) {
	src, err := generateSource(t, "func rewriteCluster(\n\tcluster *compute.ClusterSpec, // resources.jobs.*.tasks[*].new_cluster\n) {\n\tcluster.NodeTypeId = \"\"\n}\n\n"+
		"func rewriteSchedule(\n\tschedule *sql.CronSchedule, // resources.alerts.*.schedule\n) {\n\tschedule.TimezoneId = \"\"\n}\n")
	require.NoError(t, err)
	assert.Contains(t, src, "rewriteCluster(e1.NewCluster)")
	assert.Contains(t, src, "rewriteSchedule(&e0.AlertV2.Schedule)")
}

// A rewrite in place may take a struct that the field's type embeds: one rule for the cluster spec
// of a task and of a cluster.
func TestRewriteInPlaceOfAnEmbeddedStruct(t *testing.T) {
	src, err := generateSource(t, "func rewriteCluster(\n\tcluster *compute.ClusterSpec, // resources.{jobs.*.tasks[*].new_cluster, clusters.*}\n) {\n\tcluster.NodeTypeId = \"\"\n}\n")
	require.NoError(t, err)
	assert.Contains(t, src, "rewriteCluster(e1.NewCluster)")
	assert.Contains(t, src, "rewriteCluster(&e0.ClusterSpec)")
}

// A //spec:reject line is a check without a function: each of its fields is an error when set.
func TestRejectTable(t *testing.T) {
	src, err := generateSource(t, "//spec:reject resources.{dashboards.*.etag, job_runs.*.idempotency_token}\n")
	require.NoError(t, err)
	assert.Contains(t, src, `if e0.DashboardConfig.Etag != "" {
				diags = diags.Extend(placeAt(r, structpath.NewPath(nil, "resources", "dashboards", k0, "etag"), diag.Diagnostics{{Severity: diag.Error, Summary: "etag must not be set in bundle configuration: the CLI sets it"}}))`)
	assert.Contains(t, src, `"idempotency_token must not be set in bundle configuration: the CLI sets it"`)
}

// A //spec:merge line merges a list by the key of its elements, before the rules on the elements.
func TestMergeTable(t *testing.T) {
	src, err := generateSource(t, "//spec:merge resources.jobs.*.tasks task_key sorted\n\n"+
		"func rewriteCluster(\n\tcluster *compute.ClusterSpec, // resources.jobs.*.tasks[*].new_cluster\n) {\n\tcluster.NodeTypeId = \"\"\n}\n")
	require.NoError(t, err)
	merge := strings.Index(src, `mergeByKey(r, structpath.NewPath(nil, "resources", "jobs", k0, "tasks"), e0.JobSettings.Tasks, func(e jobs.Task) string { return e.TaskKey }, "task_key", keyTaskKey, true)`)
	require.GreaterOrEqual(t, merge, 0)
	assert.Greater(t, strings.Index(src, "rewriteCluster(e1.NewCluster)"), merge)
}

// A comment env.NAME reads an environment variable through the run's context.
func TestEnvArg(t *testing.T) {
	src, err := generateSource(t, writer("defaultFilePath", "workspace.file_path", "string", "return dir", "dir string, // env.MY_DIR"))
	require.NoError(t, err)
	assert.Contains(t, src, `r.Workspace.FilePath = defaultFilePath(env.Get(ctx, "MY_DIR"))`)
}

// An effect that reads the fields of one entry is the entry's own: a rule that uses it stays in the
// stage of the resources, where a resource is normalized, as a rule that reads only the resource.
func TestPerEntryEffectIsTheResourcesOwn(t *testing.T) {
	dir := t.TempDir()
	writeRules(t, dir, "r.go", "func readFile(\n\tfilePath string, // resources.dashboards.*.file_path\n) (string, error) {\n\treturn filePath, nil\n}\n\n"+
		writer("setSerialized", "resources.dashboards.*.serialized_dashboard", "any", "_ = readFile\n\treturn value", "value any, // resources.dashboards.*.serialized_dashboard", "readFile func() (string, error),"))
	src, err := generate(dir)
	require.NoError(t, err)
	assert.Equal(t, "NormalizeResources", stageOf(string(src))["setSerialized"])
}

// A rule that updates a bundle field is called with a pointer to it, and a rule that reads the
// field runs after it. Two rules that update the field are not ordered among themselves.
func TestUpdatedBundleFieldIsOrdered(t *testing.T) {
	src, err := generateSource(t, writer("setLoaded", "resources.dashboards.*.display_name", "string", "(*loaded)[name] = name\n\treturn name", "name string, // resources.dashboards.*.display_name", "loaded *map[string]string, // updates b.ResourceFilesLoaded")+
		writer("setSeen", "resources.dashboards.*.file_path", "string", "return name + seen[name]", "name string, // resources.dashboards.*.file_path", "seen map[string]string, // b.ResourceFilesLoaded")+
		writer("setOther", "resources.genie_spaces.*.title", "string", "(*loaded)[name] = \"x\"\n\treturn name", "name string, // resources.genie_spaces.*.title", "loaded *map[string]string, // updates b.ResourceFilesLoaded"))
	require.NoError(t, err)
	assert.Contains(t, src, "e0.DashboardConfig.DisplayName = setLoaded(e0.DashboardConfig.DisplayName, &b.ResourceFilesLoaded)")
	assert.Contains(t, src, "e0.FilePath = setSeen(e0.FilePath, b.ResourceFilesLoaded)")
	assert.Less(t, strings.Index(src, "setLoaded("), strings.Index(src, "setSeen("))
	assert.Contains(t, src, "e0.GenieSpaceConfig.Title = setOther(e0.GenieSpaceConfig.Title, &b.ResourceFilesLoaded)")
}

func generateSource(t *testing.T, src string) (string, error) {
	dir := t.TempDir()
	writeRules(t, dir, "r.go", src)
	out, err := generate(dir)
	return string(out), err
}

// A check of every resource and a check of one resource type check different fields.
func TestCheckOfEveryResourceAndOfOneType(t *testing.T) {
	err := generateFrom(t, check("checkKey", `return diag.Errorf("%s", key)`, "_ bool, // presence(resources.*.*)", "key string,")+
		check("checkJob", `return diag.Errorf("job %s", key)`, "_ bool, // presence(resources.jobs.*)", "key string,"))
	require.NoError(t, err)
}
