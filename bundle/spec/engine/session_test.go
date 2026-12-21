package engine

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/databricks/cli/libs/diag"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// writeBundle writes the files of a bundle, by name relative to its root, and returns the root.
func writeBundle(t *testing.T, files map[string]string) string {
	dir := t.TempDir()
	for name, text := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o755))
		require.NoError(t, os.WriteFile(p, []byte(text), 0o644))
	}
	return dir
}

// The stages of a session give the tree that one call with every input gives, on every test bundle.
func TestSessionStagesMatchLoadAt(t *testing.T) {
	entries, err := os.ReadDir(filepath.Join("..", "testdata"))
	require.NoError(t, err)
	for _, e := range entries {
		dir := filepath.Join("..", "testdata", e.Name())
		if _, err := findRoot(dir); err != nil {
			continue
		}
		t.Run(e.Name(), func(t *testing.T) {
			in := Inputs{Command: "validate", Host: "https://acme.test", User: testUser}
			want, _, wantDiags := LoadAt(t.Context(), dir, StageInit, in)

			se, _ := Open(t.Context(), dir, OpenInputs{})
			se.Select(SelectInputs{})
			if !se.Failed() {
				assert.Empty(t, se.Config().Targets, "the targets are out of the tree between the stages")
			}
			se.Init(InitInputs{Command: in.Command, Host: in.Host, User: in.User})
			se.Check()

			wantJSON, err := json.Marshal(want)
			require.NoError(t, err)
			gotJSON, err := json.Marshal(se.Config())
			require.NoError(t, err)
			assert.JSONEq(t, string(wantJSON), string(gotJSON))
			assert.Equal(t, wantDiags, se.Diagnostics())
		})
	}
}

func TestSessionResult(t *testing.T) {
	dir := writeBundle(t, map[string]string{
		"databricks.yml": `
bundle:
  name: side
  compute_id: c1
include:
  - res/*.yml
  - none/*.yml
workspace:
  host: https://acme.test
targets:
  dev:
    mode: development
    default: true
    cluster_id: c2
  prod:
    compute_id: c3
    workspace:
      root_path: /Workspace/Shared/x/${bundle.name}/${bundle.target}/
`,
		"res/a.yml": "resources:\n  jobs:\n    a:\n      name: a\n",
		"res/b.yml": "resources:\n  jobs:\n    b:\n      name: b\n",
	})

	se, diags := Open(t.Context(), dir, OpenInputs{})
	require.False(t, se.Failed(), "%v", diags)
	res := se.Result()
	assert.Equal(t, []string{"res/*.yml", "none/*.yml"}, res.IncludePatterns)
	assert.Equal(t, 3, res.ConfigurationFileCount)
	assert.Equal(t, []string{"", "prod"}, res.ComputeIdWrittenIn)
	assert.Equal(t, []string{"dev"}, res.ClusterIdWrittenIn)
	assert.Nil(t, res.Target)
	assert.Len(t, se.Config().Targets, 2)

	se.Select(SelectInputs{Target: "prod"})
	require.False(t, se.Failed(), "%v", se.Diagnostics())
	res = se.Result()
	assert.Equal(t, 2, res.TargetCount)
	require.NotNil(t, res.Target)
	// the old name of the target is folded into cluster_id at load, as Go does
	assert.Equal(t, "c3", res.Target.ClusterId)
	assert.Empty(t, res.Target.ComputeId)
	assert.Equal(t, Set, res.TargetMeta.F[fTarget_ClusterId].Pres())
	assert.Nil(t, se.Config().Targets)
	// what the caller needs for its client is in the tree before Init
	assert.Equal(t, "https://acme.test", se.Config().Workspace.Host)
	assert.Empty(t, res.SyncRootPath)

	se.Init(InitInputs{Command: "validate", Host: "https://acme.test", User: testUser})
	require.False(t, se.Failed(), "%v", se.Diagnostics())
	res = se.Result()
	assert.Equal(t, dir, res.SyncRootPath)
	assert.True(t, res.RootPathIsNameTargetScoped)
	assert.Nil(t, se.Config().Targets)
	assert.Equal(t, "/Workspace/Shared/x/side/prod/", se.Config().Workspace.RootPath)
}

func TestSessionRootPathNotScoped(t *testing.T) {
	dir := writeBundle(t, map[string]string{"databricks.yml": `
bundle:
  name: side
workspace:
  root_path: /Workspace/Shared/fixed
`})
	se, _ := Open(t.Context(), dir, OpenInputs{})
	se.Select(SelectInputs{})
	se.Init(InitInputs{User: testUser})
	require.False(t, se.Failed(), "%v", se.Diagnostics())
	assert.False(t, se.Result().RootPathIsNameTargetScoped)
}

// A stage that fails leaves the session readable, and the later stages do nothing: a command that
// is not a bundle command reads the workspace of a bundle whose target does not exist.
func TestSessionFailedStage(t *testing.T) {
	dir := writeBundle(t, map[string]string{"databricks.yml": `
bundle:
  name: broken
workspace:
  host: https://acme.test
targets:
  dev:
    default: true
`})
	se, diags := Open(t.Context(), dir, OpenInputs{})
	require.False(t, se.Failed(), "%v", diags)
	diags = se.Select(SelectInputs{Target: "nope"})
	require.True(t, se.Failed())
	require.NotEmpty(t, diags)
	assert.Equal(t, "https://acme.test", se.Config().Workspace.Host)
	assert.Len(t, se.Config().Targets, 1, "a failed selection leaves the targets")
	assert.Nil(t, se.Result().Target)

	assert.Nil(t, se.Init(InitInputs{User: testUser}))
	assert.Equal(t, diags, se.Diagnostics())
}

func TestSessionUnreadableFiles(t *testing.T) {
	dir := writeBundle(t, map[string]string{
		"databricks.yml": "bundle:\n  name: half\ninclude:\n  - bad.yml\n",
		"bad.yml":        "resources: [unclosed\n",
	})
	se, diags := Open(t.Context(), dir, OpenInputs{})
	require.True(t, se.Failed())
	require.Len(t, diags, 1)
	assert.Contains(t, diags[0].Summary, "bad.yml")
	assert.Equal(t, "half", se.Config().Bundle.Name)
	assert.Nil(t, se.Select(SelectInputs{}))

	se, _ = Open(t.Context(), t.TempDir(), OpenInputs{})
	require.True(t, se.Failed())
	assert.Empty(t, se.Config().Bundle.Name)
}

func TestSessionReadsTheFlagsOfTheCommand(t *testing.T) {
	dir := writeBundle(t, map[string]string{"databricks.yml": "bundle: {name: b}\n"})
	se, _ := Open(t.Context(), dir, OpenInputs{})
	se.Select(SelectInputs{})
	se.Init(InitInputs{User: testUser, Flags: map[string]string{"cluster-id": "abc"}})
	require.False(t, se.Failed(), "%v", se.Diagnostics())
	assert.Equal(t, "abc", se.Config().Bundle.ClusterId)
}

// The root file is loaded once when an include pattern matches it, as the old loader does.
func TestIncludePatternThatMatchesTheRootFile(t *testing.T) {
	dir := writeBundle(t, map[string]string{
		"databricks.yml": "bundle: {name: b}\ninclude: ['*.yml']\nresources: {jobs: {a: {name: a}}}\n",
		"more.yml":       "resources: {jobs: {b: {name: b}}}\n",
	})
	se, diags := Open(t.Context(), dir, OpenInputs{})
	require.Empty(t, diags)
	assert.Equal(t, 2, se.Result().ConfigurationFileCount)
	assert.Equal(t, []string{"more.yml"}, se.Config().Include)
}

// A command and the telemetry recognize two diagnostics by their id.
func TestDiagnosticIDs(t *testing.T) {
	dir := writeBundle(t, map[string]string{"databricks.yml": "bundle: {name: b, name: c}\ntargets: {dev: {}}\n"})
	se, diags := Open(t.Context(), dir, OpenInputs{})
	require.Len(t, diags, 1)
	assert.Equal(t, diag.YAMLDuplicateKey, diags[0].ID)
	diags = se.Select(SelectInputs{Target: "prod"})
	require.Len(t, diags, 1)
	assert.Equal(t, "prod: no such target. Available targets: dev", diags[0].Summary)
	assert.Equal(t, diag.NoSuchTarget, diags[0].ID)
}

// The facts of the references are those of Go's resolution (resolve_variable_references.go): a null
// embedded in a longer string, not a whole reference to one, and any reference to an artifact.
func TestSessionReferenceFacts(t *testing.T) {
	dir := writeBundle(t, map[string]string{
		"databricks.yml": `
bundle:
  name: facts
variables:
  settings:
    type: complex
    default:
      owner: null
resources:
  jobs:
    my_job:
      name: my_job
targets:
  whole:
    resources:
      jobs:
        my_job:
          tags:
            owner: ${var.settings.owner}
  embedded:
    resources:
      jobs:
        my_job:
          description: "owner=${var.settings.owner}"
  artifact:
    resources:
      jobs:
        my_job:
          description: "${artifacts.whl.path}"
`,
	})
	for _, tc := range []struct {
		target string
		want   Facts
	}{
		{"whole", Facts{}},
		{"embedded", Facts{EmbeddedReferenceToNull: true}},
		{"artifact", Facts{ArtifactsReferenceUsed: true}},
	} {
		t.Run(tc.target, func(t *testing.T) {
			se, _ := Open(t.Context(), dir, OpenInputs{})
			se.Select(SelectInputs{Target: tc.target})
			se.Init(InitInputs{Command: "validate", Host: "https://acme.test", User: testUser})
			assert.Equal(t, tc.want, se.Result().Facts)
		})
	}
}
