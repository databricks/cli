package structvar_test

import (
	"strings"
	"testing"

	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/cli/libs/structs/structvar"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type apiQueue struct {
	Enabled bool `json:"enabled"`
}

type apiTask struct {
	Key             string   `json:"task_key,omitempty"`
	Description     string   `json:"description,omitempty"`
	Timeout         int      `json:"timeout_seconds,omitempty"`
	ForceSendFields []string `json:"-"`
}

type apiGit struct {
	Branch string `json:"branch,omitempty"`
	Origin string `json:"origin_url,omitempty"`
}

type apiConfig struct {
	Name            string            `json:"name,omitempty"`
	Queue           *apiQueue         `json:"queue,omitempty"`
	Tasks           []apiTask         `json:"tasks,omitempty"`
	Tags            map[string]string `json:"tags,omitempty"`
	Count           int64             `json:"count,omitempty"`
	Git             apiGit            `json:"git"`
	ForceSendFields []string          `json:"-"`
}

func decodeAPI(t *testing.T, yml string) (*apiConfig, *structvar.StructVar) {
	t.Helper()
	var c apiConfig
	sv, diags, err := structvar.DecodeYAML("f.yml", strings.NewReader(yml), &c)
	require.NoError(t, err)
	require.Empty(t, diags)
	return &c, sv
}

func TestWrittenPresenceIsTheSameForGetAndMapItems(t *testing.T) {
	_, sv := decodeAPI(t, "queue:\n  enabled: false\n")
	queue := sv.View().Written().Get("queue")

	var keys []string
	for k := range queue.MapItems() {
		keys = append(keys, k)
	}
	assert.Equal(t, []string{"enabled"}, keys)
	enabled, ok := queue.Get("enabled").AsBool()
	assert.True(t, ok)
	assert.False(t, enabled)
	assert.True(t, queue.Lookup(structpath.MustParsePath("enabled")).IsValid())

	// Without Written, a zero without omitempty is not present.
	assert.False(t, sv.View().Get("queue").Get("enabled").IsValid())
}

func TestMergeWrittenZeroReplacesTheValue(t *testing.T) {
	c, sv := decodeAPI(t, "queue:\n  enabled: true\ncount: 5\n")
	_, src := decodeAPI(t, "queue:\n  enabled: false\ncount: 0\n")
	require.NoError(t, sv.Merge(nil, src.View()))
	assert.False(t, c.Queue.Enabled)
	assert.Zero(t, c.Count)
	assert.Contains(t, c.ForceSendFields, "Count")
}

func TestMergeNothingKeepsLocations(t *testing.T) {
	_, sv := decodeAPI(t, "git:\n  branch: main\n")
	require.NoError(t, sv.Merge(structpath.MustParsePath("git"), structvar.View{}))
	assert.NotEmpty(t, sv.Locations.Exact(structpath.MustParsePath("git")))
}

func TestPlanOverrideOfAnUnchangedConfigVisitsNothing(t *testing.T) {
	yml := "name: x\nqueue:\n  enabled: false\ntasks:\n  - task_key: a\n"
	_, left := decodeAPI(t, yml)
	_, right := decodeAPI(t, yml)
	var visited []string
	record := func(op string) func(*structpath.PathNode) {
		return func(p *structpath.PathNode) { visited = append(visited, op+" "+p.String()) }
	}
	_, err := structvar.PlanOverride(left.View().Written(), right.View().Written(), structvar.OverrideVisitor{
		VisitDelete: func(p *structpath.PathNode, _ structvar.View) error { record("delete")(p); return nil },
		VisitInsert: func(p *structpath.PathNode, _ structvar.View) error { record("insert")(p); return nil },
		VisitUpdate: func(p *structpath.PathNode, _, _ structvar.View) error { record("update")(p); return nil },
	})
	require.NoError(t, err)
	assert.Empty(t, visited)
}

func TestPlanOverrideAppliesChanges(t *testing.T) {
	c, sv := decodeAPI(t, "name: x\ntags:\n  a: b\n")
	_, right := decodeAPI(t, "name: y\ncount: 3\n")
	var updated, inserted, deleted []string
	plan, err := structvar.PlanOverride(sv.View(), right.View(), structvar.OverrideVisitor{
		VisitDelete: func(p *structpath.PathNode, _ structvar.View) error {
			deleted = append(deleted, p.String())
			return nil
		},
		VisitInsert: func(p *structpath.PathNode, _ structvar.View) error {
			inserted = append(inserted, p.String())
			return nil
		},
		VisitUpdate: func(p *structpath.PathNode, _, _ structvar.View) error {
			updated = append(updated, p.String())
			return nil
		},
	})
	require.NoError(t, err)
	assert.Equal(t, []string{"name"}, updated)
	assert.Equal(t, []string{"count"}, inserted)
	assert.Equal(t, []string{"tags"}, deleted)
	require.NoError(t, sv.Override(plan))
	assert.Equal(t, "y", c.Name)
	assert.Equal(t, int64(3), c.Count)
	assert.Nil(t, c.Tags)
}

func TestResolve(t *testing.T) {
	values := map[string]any{"x": int64(5), "y": "world", "ref": "${x}"}
	lookup := func(p *structpath.PathNode) (structvar.View, error) {
		k := p.String()
		if k == "skip" {
			return structvar.View{}, structvar.ErrSkipResolution
		}
		v, ok := values[k]
		if !ok {
			return structvar.View{}, &structvar.ReferenceError{Reference: k}
		}
		return structvar.NewView(&v, nil, nil), nil
	}
	out, err := structvar.Resolve(map[string]structvar.Template{
		"pure":   {Value: "${x}"},
		"interp": {Value: "hello ${y}, ${x}"},
		"nested": {Value: "${ref}"},
		"kept":   {Value: "${skip}"},
	}, lookup)
	require.NoError(t, err)
	assert.Equal(t, int64(5), out["pure"].AsAny())
	assert.Equal(t, "hello world, 5", out["interp"].AsAny())
	assert.Equal(t, int64(5), out["nested"].AsAny())
	assert.NotContains(t, out, "kept")

	values["a"], values["b"] = "${b}", "${a}"
	_, err = structvar.Resolve(map[string]structvar.Template{"t": {Value: "${a}"}}, lookup)
	assert.ErrorContains(t, err, "cycle detected")

	_, err = structvar.Resolve(map[string]structvar.Template{"t": {Value: "${missing}"}}, lookup)
	assert.ErrorContains(t, err, "reference does not exist: ${missing}")
}

func TestLookupWithDefaultsFillsAStructAndKeepsLocations(t *testing.T) {
	_, sv := decodeAPI(t, "git:\n  branch: main\n")
	got, err := sv.View().LookupWithDefaults(structpath.MustParsePath("git"))
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"branch": "main", "origin_url": ""}, got.AsAny())
	assert.NotEmpty(t, got.Get("branch").Locations())

	origin, err := sv.View().LookupWithDefaults(structpath.MustParsePath("git.origin_url"))
	require.NoError(t, err)
	assert.Equal(t, any(""), origin.AsAny())

	_, err = sv.View().LookupWithDefaults(structpath.MustParsePath("git.nope"))
	assert.Error(t, err)
}

func TestMergeElementsByKey(t *testing.T) {
	c, sv := decodeAPI(t, "tasks:\n  - task_key: a\n    description: x\n  - task_key: b\n  - task_key: a\n    timeout_seconds: 5\n")
	err := sv.MergeElementsByKey(structpath.MustParsePath("tasks"), "task_key", func(v structvar.View) string {
		s, _ := v.AsString()
		return s
	}, false)
	require.NoError(t, err)
	require.Len(t, c.Tasks, 2)
	assert.Equal(t, apiTask{Key: "a", Description: "x", Timeout: 5}, apiTask{Key: c.Tasks[0].Key, Description: c.Tasks[0].Description, Timeout: c.Tasks[0].Timeout})
	assert.Equal(t, "b", c.Tasks[1].Key)
}

func TestDeleteBelowAMissingValueCreatesNothing(t *testing.T) {
	c, sv := decodeAPI(t, "name: x\n")
	require.NoError(t, sv.Delete(structpath.MustParsePath("queue.enabled")))
	assert.Nil(t, c.Queue)
	require.NoError(t, sv.Delete(structpath.MustParsePath("tags.a")))
	assert.Nil(t, c.Tags)
}

func TestDeleteShrinksTheLocationsOfASequence(t *testing.T) {
	c, sv := decodeAPI(t, "tasks:\n  - task_key: a\n  - task_key: b\n  - task_key: c\n")
	require.NoError(t, sv.Delete(structpath.MustParsePath("tasks[0]")))
	require.Len(t, c.Tasks, 2)
	n := 0
	for range sv.Locations.Sub(structpath.MustParsePath("tasks")).Elems() {
		n++
	}
	assert.Equal(t, 2, n)
	assert.Equal(t, 3, sv.Locations.Exact(structpath.MustParsePath("tasks[0].task_key"))[0].Line)
}

func TestUpdateSequence(t *testing.T) {
	c, sv := decodeAPI(t, "tasks:\n  - task_key: a\n  - task_key: b\n")
	c.Tasks[0], c.Tasks[1] = c.Tasks[1], c.Tasks[0]
	sv.UpdateSequence(structpath.MustParsePath("tasks"), [][]int{{1}, {0}})
	assert.Equal(t, 3, sv.Locations.Exact(structpath.MustParsePath("tasks[0].task_key"))[0].Line)
}

func TestSetReferenceAndWalk(t *testing.T) {
	_, sv := decodeAPI(t, "name: x\n")
	require.NoError(t, sv.SetReference(structpath.MustParsePath("count"), "${var.n}"))
	found := map[string]any{}
	require.NoError(t, structvar.Walk(sv.View(), func(p *structpath.PathNode, v structvar.View) error {
		if p != nil && v.Kind() != structvar.KindMap {
			found[p.String()] = v.AsAny()
		}
		return nil
	}))
	assert.Equal(t, map[string]any{"name": "x", "count": "${var.n}"}, found)
}

func TestParseJSONKeepsLargeInts(t *testing.T) {
	node, err := structvar.ParseJSON("f.json", []byte(`{"count": 9007199254740993}`))
	require.NoError(t, err)
	var c apiConfig
	_, diags, err := structvar.DecodeYAMLNode("f.json", node, &c, nil)
	require.NoError(t, err)
	require.Empty(t, diags)
	assert.Equal(t, int64(9007199254740993), c.Count)
}

func TestValidateYAMLNodeReportsMergeErrors(t *testing.T) {
	node, err := structvar.ParseYAML(strings.NewReader("a:\n  <<: 1\n"))
	require.NoError(t, err)
	assert.ErrorContains(t, structvar.ValidateYAMLNode("f.yml", node), "map merge requires map or sequence of maps as the value")
}

func TestReplaceKey(t *testing.T) {
	assert.Equal(t, "var.baz.bar", structvar.ReplaceKey("var.foo.bar", "foo", "baz"))
	assert.Equal(t, "fallback", structvar.ReplaceKey("var.foo", "nope", "fallback"))
}

func TestWrittenAllMergesAZeroThatForceSendFieldsCannotRecord(t *testing.T) {
	c, sv := decodeAPI(t, "git:\n  branch: main\n  origin_url: o\n")
	_, src := decodeAPI(t, "git:\n  branch: \"\"\n")

	// Written: an omitempty zero in a struct without ForceSendFields is not there.
	require.NoError(t, sv.Merge(nil, src.View().Written()))
	assert.Equal(t, "main", c.Git.Branch)

	// WrittenAll: it replaces the value, as merging the written files did.
	require.NoError(t, sv.Merge(nil, src.View().WrittenAll()))
	assert.Empty(t, c.Git.Branch)
	assert.Equal(t, "o", c.Git.Origin)
}
