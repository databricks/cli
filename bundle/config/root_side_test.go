package config_test

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const sideYAML = `
bundle:
  name: side

artifacts:
  wheels:
    files:
      - source: first/*.whl
      - source: second.whl
        patched: second-patched.whl

resources:
  jobs:
    a:
      name: job ${resources.schemas.s.name}
      max_concurrent_runs: ${resources.jobs.b.max_concurrent_runs}
      tags:
        plain: value
        "with.dot": ${resources.jobs.b.name}
        "it's.here": ${resources.jobs.b.id}
      tasks:
        - task_key: one
        - task_key: two
          notebook_task:
            notebook_path: ${resources.jobs.b.name}
      permissions:
        - level: CAN_VIEW
          group_name: ${resources.jobs.b.name}
    b:
      name: escaped $${resources.jobs.a.name}
      lifecycle:
        prevent_destroy: ${resources.jobs.a.name}
  schemas:
    s:
      name: s
      catalog_name: main
      grants:
        - principal: someone
          privileges: [USE_SCHEMA]
`

func loadSide(t *testing.T) *config.Root {
	root, diags := config.LoadFromBytes("side.yml", []byte(sideYAML))
	require.NoError(t, diags.Error())
	return root
}

func TestReferenceAt(t *testing.T) {
	root := loadSide(t)

	// A reference in a field that is not a string is not in the typed configuration.
	assert.Zero(t, root.Resources.Jobs["a"].MaxConcurrentRuns)
	text, ok := root.ReferenceAt(structpath.MustParsePath("resources.jobs.a.max_concurrent_runs"))
	assert.True(t, ok)
	assert.Equal(t, "${resources.jobs.b.max_concurrent_runs}", text)

	assert.False(t, root.Resources.Jobs["b"].Lifecycle.PreventDestroy)
	_, ok = root.ReferenceAt(structpath.MustParsePath("resources.jobs.b.lifecycle.prevent_destroy"))
	assert.True(t, ok)

	for _, path := range []string{
		"resources.jobs.a.tags.plain",
		// An escaped reference is a literal.
		"resources.jobs.b.name",
		"resources.jobs.a.tasks",
		"resources.jobs.missing.name",
	} {
		_, ok = root.ReferenceAt(structpath.MustParsePath(path))
		assert.False(t, ok, path)
	}
}

func TestResourceNodes(t *testing.T) {
	nodes := loadSide(t).ResourceNodes()
	slices.Sort(nodes)
	assert.Equal(t, []string{
		"resources.jobs.a",
		"resources.jobs.a.permissions",
		"resources.jobs.b",
		"resources.schemas.s",
		"resources.schemas.s.grants",
	}, nodes)
}

func TestResourceNodeOf(t *testing.T) {
	for path, want := range map[string]string{
		"resources.jobs.a":                              "resources.jobs.a",
		"resources.jobs.a.tasks[0].task_key":            "resources.jobs.a",
		"resources.jobs.a.permissions":                  "resources.jobs.a.permissions",
		"resources.jobs.a.permissions[0].level":         "resources.jobs.a.permissions",
		"resources.schemas.s.grants[0].privileges[0]":   "resources.schemas.s.grants",
		"resources.jobs":                                "",
		"var.foo":                                       "",
		"bundle.name":                                   "",
		"workspace.file_path":                           "",
		"resources.pipelines.p.configuration.some.key":  "resources.pipelines.p",
		"resources.pipelines.00_p.clusters[1].label[2]": "resources.pipelines.00_p",
	} {
		node, err := config.ResourceNodeOf(path)
		require.NoError(t, err, path)
		assert.Equal(t, want, node, path)
	}

	_, err := config.ResourceNodeOf("resources.jobs.a.tasks[x]")
	assert.Error(t, err)
}

func TestResourceKeyParts(t *testing.T) {
	group, name, ok, err := config.ResourceKeyParts("resources.jobs.a")
	require.NoError(t, err)
	assert.True(t, ok)
	assert.Equal(t, "jobs", group)
	assert.Equal(t, "a", name)

	for _, key := range []string{"resources.jobs.a.permissions", "resources.jobs", "bundle.name.x", "resources.jobs[0]", ""} {
		_, _, ok, err = config.ResourceKeyParts(key)
		require.NoError(t, err, key)
		assert.False(t, ok, key)
	}

	_, _, _, err = config.ResourceKeyParts("resources.jobs.a[")
	assert.EqualError(t, err, `failed to parse "resources.jobs.a["`)
}

func TestWalkNodeReferences(t *testing.T) {
	root := loadSide(t)

	walk := func(node string) map[string]string {
		out := map[string]string{}
		require.NoError(t, root.WalkNodeReferences(node, func(field *structpath.PathNode, text string) {
			out[field.String()] = text
		}))
		return out
	}

	// The field is a structpath: a key with a dot stays one key. The permissions are a
	// node of their own.
	assert.Equal(t, map[string]string{
		"name":                                 "job ${resources.schemas.s.name}",
		"max_concurrent_runs":                  "${resources.jobs.b.max_concurrent_runs}",
		"tags['with.dot']":                     "${resources.jobs.b.name}",
		"tags['it''s.here']":                   "${resources.jobs.b.id}",
		"tasks[1].notebook_task.notebook_path": "${resources.jobs.b.name}",
	}, walk("resources.jobs.a"))

	assert.Equal(t, map[string]string{
		"[0].group_name": "${resources.jobs.b.name}",
	}, walk("resources.jobs.a.permissions"))

	assert.Equal(t, map[string]string{
		"lifecycle.prevent_destroy": "${resources.jobs.a.name}",
	}, walk("resources.jobs.b"))

	assert.Empty(t, walk("resources.schemas.s"))
	assert.Error(t, root.WalkNodeReferences("resources.jobs.missing", func(*structpath.PathNode, string) {}))
}

func TestResolveResourceReferencesAt(t *testing.T) {
	root := loadSide(t)

	state := map[string]string{
		"resources.schemas.s.name":                `"deployed"`,
		"resources.jobs.b.max_concurrent_runs":    `7`,
		"resources.jobs.b.id":                     `"123"`,
		"resources.jobs.b.lifecycle.not_in_state": `null`,
	}
	var asked []string
	err := root.ResolveResourceReferencesAt(structpath.MustParsePath("resources.jobs.a"), func(reference *structpath.PathNode) (json.RawMessage, bool) {
		asked = append(asked, reference.String())
		raw, ok := state[reference.String()]
		return json.RawMessage(raw), ok
	})
	require.NoError(t, err)

	a := root.Resources.Jobs["a"]
	assert.Equal(t, "job deployed", a.Name)
	assert.Equal(t, 7, a.MaxConcurrentRuns)
	assert.Equal(t, "123", a.Tags["it's.here"])
	// Not in the state: the value of the configuration, where the escaped reference
	// is a literal still.
	assert.Equal(t, "escaped $${resources.jobs.a.name}", a.Tags["with.dot"])
	assert.Contains(t, asked, "resources.jobs.b.name")

	// Only the target is resolved.
	_, ok := root.ReferenceAt(structpath.MustParsePath("resources.jobs.b.lifecycle.prevent_destroy"))
	assert.True(t, ok)
}

func TestMoveListElements(t *testing.T) {
	root := loadSide(t)
	files := structpath.MustParsePath("artifacts.wheels.files")
	source := func(i int) *structpath.PathNode { return structpath.NewPath(files, i, "source") }

	first := root.GetLocationOf(source(0))
	second := root.GetLocationOf(source(1))
	require.NotZero(t, first.Line)
	require.NotZero(t, second.Line)
	require.NotEqual(t, first, second)

	artifact := root.Artifacts["wheels"]
	artifact.Files = []config.ArtifactFile{
		artifact.Files[1],
		{Source: "first/a.whl"},
		{Source: "first/b.whl"},
		{Source: "new.whl"},
	}
	require.NoError(t, root.MoveListElements(files, []int{1, 0, 0, -1}))

	// The values are those of the typed configuration, the locations moved with the
	// elements they were made from.
	got := root.Artifacts["wheels"].Files
	require.Len(t, got, 4)
	assert.Equal(t, config.ArtifactFile{Source: "second.whl", Patched: "second-patched.whl"}, got[0])
	assert.Equal(t, "first/a.whl", got[1].Source)
	assert.Equal(t, "first/b.whl", got[2].Source)
	assert.Equal(t, "new.whl", got[3].Source)

	assert.Equal(t, second, root.GetLocationOf(source(0)))
	assert.Equal(t, first, root.GetLocationOf(source(1)))
	assert.Equal(t, first, root.GetLocationOf(source(2)))
	assert.Zero(t, root.GetLocationOf(source(3)))

	// A list the configuration does not have is not an error.
	require.NoError(t, root.MoveListElements(structpath.MustParsePath("artifacts.other.files"), []int{0}))
}

func TestSetLocations(t *testing.T) {
	root := loadSide(t)
	files := structpath.MustParsePath("artifacts.wheels.files")
	first := root.GetLocationsOf(structpath.NewPath(files, 0, "source"))
	require.Len(t, first, 1)

	// A value that is new in the typed configuration.
	artifact := root.Artifacts["wheels"]
	artifact.Files = append(artifact.Files, config.ArtifactFile{Source: "first/a.whl"})
	added := structpath.NewPath(files, 2, "source")
	require.NoError(t, root.SetLocations(added, first))

	assert.Equal(t, first, root.GetLocationsOf(added))
	assert.Zero(t, root.GetLocationOf(structpath.NewPath(files, 2)))
	assert.Equal(t, "first/a.whl", root.Artifacts["wheels"].Files[2].Source)

	assert.Error(t, root.SetLocations(structpath.NewPath(files, 5, "source"), first))
}

func TestSetLocationsBatch(t *testing.T) {
	root := loadSide(t)
	files := structpath.MustParsePath("artifacts.wheels.files")
	first := root.GetLocationsOf(structpath.NewPath(files, 0, "source"))
	second := root.GetLocationsOf(structpath.NewPath(files, 1))

	artifact := root.Artifacts["wheels"]
	artifact.Files = append(artifact.Files, config.ArtifactFile{Source: "first/a.whl"})
	require.NoError(t, root.SetLocationsBatch([]config.LocatedPath{
		{Path: structpath.NewPath(files, 2), Locations: second},
		{Path: structpath.NewPath(files, 2, "source"), Locations: first},
	}))

	assert.Equal(t, second, root.GetLocationsOf(structpath.NewPath(files, 2)))
	assert.Equal(t, first, root.GetLocationsOf(structpath.NewPath(files, 2, "source")))
	assert.NoError(t, root.SetLocationsBatch(nil))
}

func TestWalkStrings(t *testing.T) {
	root := loadSide(t)
	got := map[string]string{}
	root.WalkStrings(structpath.MustParsePath("resources.jobs"), func(field *structpath.PathNode, text string) {
		got[field.String()] = text
	})
	assert.Equal(t, "one", got["resources.jobs.a.tasks[0].task_key"])
	// The text of a reference in a field that is not a string, and a key with a dot.
	assert.Equal(t, "${resources.jobs.b.max_concurrent_runs}", got["resources.jobs.a.max_concurrent_runs"])
	assert.Equal(t, "${resources.jobs.b.name}", got["resources.jobs.a.tags['with.dot']"])
	assert.Equal(t, "escaped $${resources.jobs.a.name}", got["resources.jobs.b.name"])
	assert.NotContains(t, got, "resources.schemas.s.name")

	root.WalkStrings(structpath.MustParsePath("resources.missing"), func(*structpath.PathNode, string) {
		t.Error("nothing to visit")
	})
}

func TestCheckpointRestore(t *testing.T) {
	root := loadSide(t)
	checkpoint := root.Checkpoint()
	files := structpath.MustParsePath("artifacts.wheels.files")
	location := root.GetLocationOf(structpath.NewPath(files, 1))

	root.Artifacts["wheels"].Files = []config.ArtifactFile{{Source: "other.whl"}}
	require.NoError(t, root.MoveListElements(files, []int{-1}))
	root.Resources.Jobs["a"].Name = "changed"
	require.Zero(t, root.GetLocationOf(structpath.NewPath(files, 0)))

	require.NoError(t, root.Restore(checkpoint))
	assert.Equal(t, "job ${resources.schemas.s.name}", root.Resources.Jobs["a"].Name)
	assert.Equal(t, "second.whl", root.Artifacts["wheels"].Files[1].Source)
	assert.Equal(t, location, root.GetLocationOf(structpath.NewPath(files, 1)))
}

func TestPopulateLocationsAndReferences(t *testing.T) {
	root := loadSide(t)
	snapshot := root.SnapshotReferences()

	require.NoError(t, root.PopulateLocations(""))
	assert.Equal(t, []string{"side.yml"}, root.Locations.Files)
	assert.Contains(t, root.Locations.Locations, "resources.jobs.a")
	assert.Contains(t, root.Locations.Locations, "resources.jobs.a.tasks[1]")

	root.PopulateReferences(snapshot, func(path *structpath.PathNode) bool {
		return path.String() == "resources.jobs.a.name"
	})
	expressions := root.References.Expressions
	assert.Equal(t, "${resources.jobs.b.max_concurrent_runs}", expressions["resources.jobs.a.max_concurrent_runs"])
	// The expression of a sensitive field is left out, what it references is not.
	assert.NotContains(t, expressions, "resources.jobs.a.name")
	assert.Contains(t, root.References.Resources["resources.schemas.s"], "resources.jobs.a.name")
}

func TestMarkWritten(t *testing.T) {
	root, diags := config.LoadFromBytes("empty.yml", []byte("bundle:\n  name: x\n"))
	require.NoError(t, diags.Error())

	output := func() string {
		tree, err := root.OutputTree(root)
		require.NoError(t, err)
		out, err := json.Marshal(tree)
		require.NoError(t, err)
		return string(out)
	}
	assert.JSONEq(t, `{"bundle": {"name": "x"}}`, output())

	require.NoError(t, root.MarkWritten(structpath.NewPath(nil, "resources")))
	assert.JSONEq(t, `{"bundle": {"name": "x"}, "resources": {}}`, output())

	// A block that has content is left as it is.
	require.NoError(t, root.MarkWritten(structpath.NewPath(nil, "bundle")))
	assert.JSONEq(t, `{"bundle": {"name": "x"}, "resources": {}}`, output())
}

func TestWithReferencesRewritten(t *testing.T) {
	root := loadSide(t)
	rewritten, err := root.WithReferencesRewritten(func(path string) (string, bool) {
		if after, ok := strings.CutPrefix(path, "resources.jobs.b."); ok {
			return "${resources.jobs.c." + after + "}", true
		}
		return "", false
	})
	require.NoError(t, err)

	a := rewritten.Resources.Jobs["a"]
	assert.Equal(t, "job ${resources.schemas.s.name}", a.Name)
	assert.Equal(t, "${resources.jobs.c.name}", a.Tags["with.dot"])
	assert.Equal(t, "${resources.jobs.c.name}", a.Tasks[1].NotebookTask.NotebookPath)
	// An escaped reference is not one.
	assert.Equal(t, "escaped $${resources.jobs.a.name}", rewritten.Resources.Jobs["b"].Name)
	// A reference in a field that is not a string.
	text, ok := rewritten.ReferenceAt(structpath.MustParsePath("resources.jobs.a.max_concurrent_runs"))
	assert.True(t, ok)
	assert.Equal(t, "${resources.jobs.c.max_concurrent_runs}", text)

	// The configuration it was made from is unchanged.
	assert.Equal(t, "${resources.jobs.b.name}", root.Resources.Jobs["a"].Tags["with.dot"])
	text, _ = root.ReferenceAt(structpath.MustParsePath("resources.jobs.a.max_concurrent_runs"))
	assert.Equal(t, "${resources.jobs.b.max_concurrent_runs}", text)
}

// A list written without items is set, which the typed configuration does not tell.
func TestIsSet(t *testing.T) {
	root, diags := config.LoadFromBytes("set.yml", []byte("resources:\n  schemas:\n    a:\n      name: a\n      grants: []\n"))
	require.NoError(t, diags.Error())
	assert.True(t, root.IsSet(structpath.MustParsePath("resources.schemas.a.grants")))
	assert.True(t, root.IsSet(structpath.MustParsePath("resources.schemas.a")))
	assert.False(t, root.IsSet(structpath.MustParsePath("resources.schemas.b")))
	assert.False(t, root.IsSet(structpath.MustParsePath("resources.schemas.a.comment")))
}
