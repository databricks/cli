package structvar_test

import (
	"strings"
	"testing"

	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/cli/libs/structs/structvar"
	sdkduration "github.com/databricks/databricks-sdk-go/common/types/duration"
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

type apiVariable struct {
	Default any `json:"default,omitempty"`
}

func TestMergeWrittenNullInAnyFieldKeepsTheValueAndAddsItsLocation(t *testing.T) {
	var c apiVariable
	sv, _, err := structvar.DecodeYAML("a.yml", strings.NewReader("default:\n  key: first\n"), &c)
	require.NoError(t, err)
	var other apiVariable
	src, _, err := structvar.DecodeYAML("b.yml", strings.NewReader("default: null\n"), &other)
	require.NoError(t, err)

	require.NoError(t, sv.Merge(nil, src.View().WrittenAll()))
	assert.Equal(t, map[string]any{"key": "first"}, c.Default)
	var files []string
	for _, loc := range sv.Locations.Exact(structpath.MustParsePath("default")) {
		files = append(files, loc.File)
	}
	assert.Equal(t, []string{"a.yml", "b.yml"}, files)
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

type apiParameter struct {
	Default string `json:"default"`
	Name    string `json:"name"`
}

type apiParameters struct {
	Parameters []apiParameter `json:"parameters,omitempty"`
}

func TestMergeElementsByKeySetsAnEmptyKeyOfAFieldWithoutOmitempty(t *testing.T) {
	var c apiParameters
	sv, _, err := structvar.DecodeYAML("f.yml", strings.NewReader("parameters:\n  - default: first\n  - default: second\n"), &c)
	require.NoError(t, err)
	err = sv.MergeElementsByKey(structpath.MustParsePath("parameters"), "name", func(v structvar.View) string {
		s, _ := v.AsString()
		return s
	}, false)
	require.NoError(t, err)
	require.Len(t, c.Parameters, 1)
	assert.Equal(t, map[string]any{"default": "second", "name": ""}, sv.View().Written().Lookup(structpath.MustParsePath("parameters[0]")).AsAny())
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

func TestSetReferenceAtAPointerToTextIsKeptInTheValue(t *testing.T) {
	type config struct {
		Name *string `json:"name,omitempty"`
		Any  any     `json:"any,omitempty"`
	}
	sv := &structvar.StructVar{Value: &config{}}
	require.NoError(t, sv.SetReference(structpath.MustParsePath("name"), "${var.name}"))
	require.NoError(t, sv.SetReference(structpath.MustParsePath("any"), "${var.any}"))
	assert.Empty(t, sv.Refs)

	name, _ := sv.View().Lookup(structpath.MustParsePath("name")).AsString()
	assert.Equal(t, "${var.name}", name)

	// A view does not look up Refs below a pointer to text, so a reference recorded there
	// would be lost by every merge.
	dst := &structvar.StructVar{Value: &config{}}
	require.NoError(t, dst.Merge(nil, sv.View()))
	got := dst.Value.(*config)
	require.NotNil(t, got.Name)
	assert.Equal(t, "${var.name}", *got.Name)
	assert.Equal(t, "${var.any}", got.Any)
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

func planOverrideUndoingDeletes(t *testing.T, sv, right *structvar.StructVar) []string {
	t.Helper()
	var deleted []string
	plan, err := structvar.PlanOverride(sv.View(), right.View(), structvar.OverrideVisitor{
		VisitDelete: func(p *structpath.PathNode, _ structvar.View) error {
			deleted = append(deleted, p.String())
			return structvar.ErrOverrideUndoDelete
		},
		VisitInsert: func(*structpath.PathNode, structvar.View) error { return nil },
		VisitUpdate: func(*structpath.PathNode, structvar.View, structvar.View) error { return nil },
	})
	require.NoError(t, err)
	require.NoError(t, sv.Override(plan))
	return deleted
}

func TestOverrideUndoDeleteKeepsMapKeys(t *testing.T) {
	c, sv := decodeAPI(t, "tags:\n  a: x\n  b: y\n")
	_, right := decodeAPI(t, "tags:\n  b: z\n  c: w\n")
	deleted := planOverrideUndoingDeletes(t, sv, right)
	assert.Equal(t, []string{"tags.a"}, deleted)
	assert.Equal(t, map[string]string{"a": "x", "b": "z", "c": "w"}, c.Tags)
	assert.Equal(t, 2, sv.Locations.Exact(structpath.MustParsePath("tags.a"))[0].Line)
}

func TestOverrideUndoDeleteKeepsStructFields(t *testing.T) {
	c, sv := decodeAPI(t, "name: x\ncount: 3\nqueue:\n  enabled: true\n")
	_, right := decodeAPI(t, "name: y\n")
	deleted := planOverrideUndoingDeletes(t, sv, right)
	assert.ElementsMatch(t, []string{"count", "queue"}, deleted)
	assert.Equal(t, "y", c.Name)
	assert.Equal(t, int64(3), c.Count)
	require.NotNil(t, c.Queue)
	assert.True(t, c.Queue.Enabled)
}

func TestOverrideUndoDeleteKeepsSequenceElements(t *testing.T) {
	c, sv := decodeAPI(t, "tasks:\n  - task_key: a\n  - task_key: b\n  - task_key: c\n")
	_, right := decodeAPI(t, "tasks:\n  - task_key: z\n")
	deleted := planOverrideUndoingDeletes(t, sv, right)
	assert.Equal(t, []string{"tasks[1]", "tasks[2]"}, deleted)
	var keys []string
	for _, task := range c.Tasks {
		keys = append(keys, task.Key)
	}
	assert.Equal(t, []string{"z", "b", "c"}, keys)
	assert.Equal(t, 3, sv.Locations.Exact(structpath.MustParsePath("tasks[1].task_key"))[0].Line)
}

func TestOverrideUndoDeleteOfAWholeSequence(t *testing.T) {
	c, sv := decodeAPI(t, "tasks:\n  - task_key: a\nname: x\n")
	_, right := decodeAPI(t, "name: x\n")
	deleted := planOverrideUndoingDeletes(t, sv, right)
	assert.Equal(t, []string{"tasks"}, deleted)
	require.Len(t, c.Tasks, 1)
	assert.Equal(t, "a", c.Tasks[0].Key)
}

func TestMergeNullStructKeepsReference(t *testing.T) {
	_, sv := decodeAPI(t, "git: ${var.git}\n")
	_, src := decodeAPI(t, "git:\n")
	require.NoError(t, sv.Merge(nil, src.View()))
	assert.Equal(t, "${var.git}", sv.Refs["git"])
}

type apiTimed struct {
	Name    string                `json:"name,omitempty"`
	Timeout *sdkduration.Duration `json:"timeout,omitempty"`
	Queues  map[string]*apiQueue  `json:"queues,omitempty"`
}

func TestLookupWithDefaultsSkipsSDKNativeFieldsAndKeepsNull(t *testing.T) {
	var c struct {
		Timed apiTimed `json:"timed"`
	}
	sv, diags, err := structvar.DecodeYAML("f.yml", strings.NewReader("timed:\n  name: x\n  queues:\n    a:\n"), &c)
	require.NoError(t, err)
	require.Empty(t, diags)

	got, err := sv.View().LookupWithDefaults(structpath.MustParsePath("timed"))
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"name": "x", "queues": map[string]any{"a": nil}}, got.AsAny())

	_, err = sv.View().LookupWithDefaults(structpath.MustParsePath("timed.timeout"))
	assert.Error(t, err)
}

func TestFailedMergeChangesNothing(t *testing.T) {
	c, sv := decodeAPI(t, "name: a\ncount: 1\n")
	src := structvar.NewView(&map[string]any{"name": "x", "zbogus": 1}, nil, nil)
	assert.ErrorContains(t, sv.Merge(nil, src), "zbogus")
	assert.Equal(t, "a", c.Name)

	src = structvar.NewView(&map[string]any{"name": "x", "count": "many"}, nil, nil)
	assert.Error(t, sv.Merge(nil, src))
	assert.Equal(t, "a", c.Name)
	assert.Equal(t, int64(1), c.Count)
}

func TestMergeRejectsASequenceElementOfTheWrongType(t *testing.T) {
	var c struct {
		Ints []int64 `json:"ints"`
	}
	sv, _, err := structvar.DecodeYAML("f.yml", strings.NewReader("ints: [1]\n"), &c)
	require.NoError(t, err)
	src := structvar.NewView(&[]any{"bad"}, nil, nil)
	assert.ErrorContains(t, sv.Merge(structpath.MustParsePath("ints"), src), "ints[0]")
	assert.Equal(t, []int64{1}, c.Ints)
}

func TestReferenceAtABracketPathIsFoundByTheView(t *testing.T) {
	var c struct {
		Items map[string]apiTask `json:"items"`
	}
	sv, _, err := structvar.DecodeYAML("f.yml", strings.NewReader("items:\n  x:\n    task_key: a\n"), &c)
	require.NoError(t, err)
	require.NoError(t, sv.SetReference(structpath.MustParsePath("items['x'].timeout_seconds"), "${var.t}"))
	got, ok := sv.View().Lookup(structpath.MustParsePath("items.x.timeout_seconds")).AsString()
	assert.True(t, ok)
	assert.Equal(t, "${var.t}", got)

	require.NoError(t, sv.Set(structpath.MustParsePath("items['x'].timeout_seconds"), 5))
	assert.Empty(t, sv.Refs)
}

func TestWritesRejectKeyValueSelectors(t *testing.T) {
	c, sv := decodeAPI(t, "tasks:\n  - task_key: a\n  - task_key: b\n")
	p := structpath.MustParsePath("tasks[task_key='a']")
	assert.ErrorContains(t, sv.Delete(p), "key-value selector")
	assert.ErrorContains(t, sv.Set(structpath.NewStringKey(p, "description"), "x"), "key-value selector")
	assert.ErrorContains(t, sv.SetReference(p, "${var.x}"), "key-value selector")
	_, err := sv.Assign(p, structvar.View{})
	assert.ErrorContains(t, err, "key-value selector")
	assert.ErrorContains(t, sv.Merge(p, sv.View().Lookup(structpath.MustParsePath("tasks[1]"))), "key-value selector")
	assert.Len(t, c.Tasks, 2)
	assert.False(t, sv.View().Lookup(p).IsValid())
	assert.Empty(t, sv.Locations.Exact(p))
}

func TestSetNilRemovesTheForceSendField(t *testing.T) {
	c, sv := decodeAPI(t, "count: 0\n")
	require.Contains(t, c.ForceSendFields, "Count")
	require.NoError(t, sv.Set(structpath.MustParsePath("count"), nil))
	assert.NotContains(t, c.ForceSendFields, "Count")
	assert.False(t, sv.View().Get("count").IsValid())
}

func TestDeleteBelowAnInterfaceValue(t *testing.T) {
	var c struct {
		Default any `json:"default"`
	}
	sv, _, err := structvar.DecodeYAML("f.yml", strings.NewReader("default:\n  a: 1\n  b: [1, 2]\n"), &c)
	require.NoError(t, err)
	require.NoError(t, sv.Delete(structpath.MustParsePath("default.a")))
	require.NoError(t, sv.Delete(structpath.MustParsePath("default.b[0]")))
	assert.Equal(t, map[string]any{"b": []any{2}}, c.Default)
}

func TestViewFindsReferencesAtEveryDepth(t *testing.T) {
	_, sv := decodeAPI(t, "tasks:\n  - task_key: a\n  - task_key: b\n    timeout_seconds: ${var.t}\nqueue:\n  enabled: ${var.q}\ncount: ${var.c}\n")
	v := sv.View()
	for path, want := range map[string]string{
		"tasks[1].timeout_seconds": "${var.t}",
		"queue.enabled":            "${var.q}",
		"count":                    "${var.c}",
	} {
		got, ok := v.Lookup(structpath.MustParsePath(path)).AsString()
		assert.True(t, ok, path)
		assert.Equal(t, want, got, path)
	}
	assert.False(t, v.Lookup(structpath.MustParsePath("tasks[0].timeout_seconds")).IsValid())
}

func TestViewFindsAReferenceUnderAKeyStartingWithAStar(t *testing.T) {
	var c struct {
		Items map[string]apiTask `json:"items"`
	}
	sv, _, err := structvar.DecodeYAML("f.yml", strings.NewReader("items:\n  '*job':\n    timeout_seconds: ${var.t}\n"), &c)
	require.NoError(t, err)
	require.Equal(t, map[string]string{"items.*job.timeout_seconds": "${var.t}"}, sv.Refs)
	got, ok := sv.View().Get("items").Get("*job").Get("timeout_seconds").AsString()
	assert.True(t, ok)
	assert.Equal(t, "${var.t}", got)
}

func TestViewIgnoresAReferenceKeyWithASelector(t *testing.T) {
	_, sv := decodeAPI(t, "name: x\n")
	sv.Refs = map[string]string{"tasks[task_key='a'].timeout_seconds": "${var.t}"}
	assert.Equal(t, map[string]any{"name": "x"}, sv.View().Written().AsAny())
}

func TestParseRefKeyReadsEveryKeyStringWrites(t *testing.T) {
	for _, key := range []string{"*job", "*", "a*b", "daily job", "it's", "a.b", "a[0]", "[x", "''"} {
		p := structpath.NewPath(nil, "resources", "jobs", key, "tasks", 3, "timeout_seconds")
		got, ok := structvar.ParseRefKey(p.String())
		require.True(t, ok, p.String())
		assert.Equal(t, key, got.KeyAt(2), p.String())
		assert.Equal(t, p.String(), got.String())
	}
	for _, s := range []string{"tasks[task_key='a']", "a[*]", "a..b", "a['x", "a[-1]", ".a"} {
		_, ok := structvar.ParseRefKey(s)
		assert.False(t, ok, s)
	}
}

func TestMergePresenceFollowsTheSourceView(t *testing.T) {
	// branch is a zero of an omitempty field without ForceSendFields: a Written view
	// (like a target override on main) does not merge it, a WrittenAll view (like an
	// included file on main) does.
	c, sv := decodeAPI(t, "git:\n  branch: main\n")
	_, src := decodeAPI(t, "git:\n  branch: \"\"\n")
	require.NoError(t, sv.Merge(nil, src.View()))
	assert.Equal(t, "main", c.Git.Branch)
	require.NoError(t, sv.Merge(nil, src.View().WrittenAll()))
	assert.Empty(t, c.Git.Branch)
}

func TestDecodeWarnsAtTheIndexAsWritten(t *testing.T) {
	var c struct {
		OnFailure []string `json:"on_failure"`
	}
	sv, diags, err := structvar.DecodeYAML("f.yml", strings.NewReader("on_failure: [a, null, {x: 1}, b]\n"), &c)
	require.NoError(t, err)
	var paths []string
	for _, d := range diags {
		paths = append(paths, d.Paths[0].String())
	}
	assert.Equal(t, []string{"on_failure[1]", "on_failure[2]"}, paths)
	assert.Equal(t, []string{"a", "b"}, c.OnFailure)
	assert.Equal(t, "f.yml:1:31", sv.View().Lookup(structpath.MustParsePath("on_failure[1]")).Location().String())
}

func TestMergeReferenceIntoAStructWrittenAsNull(t *testing.T) {
	c, sv := decodeAPI(t, "git:\n")
	_, src := decodeAPI(t, "git: ${var.git}\n")
	require.NoError(t, structvar.CheckMerge(sv.View(), src.View()))
	require.NoError(t, sv.Merge(nil, src.View()))
	assert.Equal(t, apiGit{}, c.Git)
	assert.Equal(t, map[string]string{"git": "${var.git}"}, sv.Refs)
}

func TestFailedMergeBelowAMissingEntryAddsNothing(t *testing.T) {
	var c struct {
		Items map[string]apiTask `json:"items"`
		Tasks []apiTask          `json:"tasks"`
	}
	sv, _, err := structvar.DecodeYAML("f.yml", strings.NewReader("{}\n"), &c)
	require.NoError(t, err)
	src := structvar.NewView(&map[string]any{"x": 1}, nil, nil)

	assert.ErrorContains(t, sv.Merge(structpath.MustParsePath("items.x.bogus"), src), `no field "bogus"`)
	assert.Nil(t, c.Items)

	assert.ErrorContains(t, sv.Merge(structpath.MustParsePath("tasks[0].bogus"), src), `no field "bogus"`)
	assert.Empty(t, c.Tasks)
}

func TestMergedSequenceLocationsSkipAnElementSetByCode(t *testing.T) {
	type lib struct {
		Whl string `json:"whl,omitempty"`
	}
	type task struct {
		Key       string `json:"task_key,omitempty"`
		Libraries []lib  `json:"libraries,omitempty"`
	}
	var c struct {
		Tasks []task `json:"tasks"`
	}
	sv, _, err := structvar.DecodeYAML("f.yml", strings.NewReader("tasks:\n  - task_key: a\n    libraries: [{whl: p}]\n  - task_key: a\n    libraries: [{whl: q}]\n"), &c)
	require.NoError(t, err)
	qLocation := sv.View().Lookup(structpath.MustParsePath("tasks[1].libraries[0]")).Location()

	// Code appends a library to the first task, then the two tasks are merged.
	require.NoError(t, sv.Set(structpath.MustParsePath("tasks[0].libraries[1]"), lib{Whl: "code"}))
	c.Tasks[0].Libraries = append(c.Tasks[0].Libraries, c.Tasks[1].Libraries...)
	c.Tasks = c.Tasks[:1]
	sv.UpdateSequence(structpath.MustParsePath("tasks"), [][]int{{0, 1}})

	libs := sv.View().Lookup(structpath.MustParsePath("tasks[0].libraries"))
	var locations []string
	for _, l := range libs.Sequence() {
		locations = append(locations, l.Location().String())
	}
	assert.Equal(t, []string{"f.yml:3:17", ":0:0", qLocation.String()}, locations)
}

func TestSetRejectsANumberTheFieldCannotHold(t *testing.T) {
	var c struct {
		Count int32 `json:"count,omitempty"`
	}
	sv, _, err := structvar.DecodeYAML("f.yml", strings.NewReader("count: 5\n"), &c)
	require.NoError(t, err)
	assert.ErrorContains(t, sv.Set(structpath.MustParsePath("count"), 1.9), "value 1.9 is not an integer")
	assert.ErrorContains(t, sv.Set(structpath.MustParsePath("count"), int64(1)<<40), "overflows int32")
	assert.Equal(t, int32(5), c.Count)
	require.NoError(t, sv.Set(structpath.MustParsePath("count"), 7.0))
	assert.Equal(t, int32(7), c.Count)
}

func TestDeleteLeavesACopyOfTheSequenceUnchanged(t *testing.T) {
	var c struct {
		Nums []int `json:"nums"`
	}
	sv, _, err := structvar.DecodeYAML("f.yml", strings.NewReader("nums: [1, 2, 3]\n"), &c)
	require.NoError(t, err)
	saved := c
	require.NoError(t, sv.Delete(structpath.MustParsePath("nums[0]")))
	assert.Equal(t, []int{2, 3}, c.Nums)
	assert.Equal(t, []int{1, 2, 3}, saved.Nums)
}

func TestWritesLeaveTheRefsMapTheStructVarWasCreatedWith(t *testing.T) {
	var c apiConfig
	refs := map[string]string{"count": "${var.c}", "queue.enabled": "${var.q}"}
	sv := &structvar.StructVar{Value: &c, Refs: refs}
	require.NoError(t, sv.Set(structpath.MustParsePath("count"), 3))
	require.NoError(t, sv.SetReference(structpath.MustParsePath("tasks[0].timeout_seconds"), "${var.t}"))
	require.NoError(t, sv.Set(structpath.MustParsePath("queue"), nil))
	assert.Equal(t, map[string]string{"count": "${var.c}", "queue.enabled": "${var.q}"}, refs)
	assert.Equal(t, map[string]string{"tasks[0].timeout_seconds": "${var.t}"}, sv.Refs)
}

func TestLocationsWithTheSameLeafKeepsTheTree(t *testing.T) {
	_, sv := decodeAPI(t, "count: 1\ntags:\n  a: b\n")
	count := structpath.MustParsePath("count")
	assert.Same(t, sv.Locations, sv.Locations.With(count, sv.Locations.Sub(count)))
	tags := structpath.MustParsePath("tags")
	assert.NotSame(t, sv.Locations, sv.Locations.With(tags, sv.Locations.Sub(count)))
}

func TestResolveWithNilHook(t *testing.T) {
	values := map[string]any{"null": nil, "alias": "${null}", "str": "s", "int": int64(1), "bool": true}
	lookup := func(p *structpath.PathNode) (structvar.View, error) {
		v, ok := values[p.String()]
		if !ok {
			return structvar.View{}, &structvar.ReferenceError{Reference: p.String()}
		}
		return structvar.NewView(&v, nil, nil), nil
	}
	for _, tc := range []struct {
		name   string
		ref    string
		called bool
	}{
		{name: "embedded null", ref: "x=${null}", called: true},
		{name: "embedded null through a reference", ref: "x=${alias}", called: true},
		{name: "whole-value null", ref: "${null}", called: false},
		{name: "embedded string", ref: "x=${str}", called: false},
		{name: "embedded integer", ref: "x=${int}", called: false},
		{name: "embedded bool", ref: "x=${bool}", called: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			called := false
			_, err := structvar.ResolveWithNilHook(map[string]structvar.Template{"out": {Value: tc.ref}}, lookup, func() { called = true })
			require.NoError(t, err)
			assert.Equal(t, tc.called, called)
		})
	}
}

func TestKeyLocationsPointAtTheKey(t *testing.T) {
	_, sv := decodeAPI(t, "git:\n  branch:   main\n")
	branch := sv.View().Get("git").Get("branch")
	require.Len(t, branch.KeyLocations(), 1)
	assert.Equal(t, 2, branch.KeyLocations()[0].Line)
	assert.Equal(t, 3, branch.KeyLocations()[0].Column)
	assert.Equal(t, 13, branch.Location().Column)
}

func TestMergeTakesTheKeyLocationOfTheLaterKey(t *testing.T) {
	var c apiConfig
	sv, _, err := structvar.DecodeYAML("a.yml", strings.NewReader("git:\n  branch: main\n"), &c)
	require.NoError(t, err)
	var other apiConfig
	src, _, err := structvar.DecodeYAML("b.yml", strings.NewReader("git:\n  branch: dev\n  origin_url: x\n"), &other)
	require.NoError(t, err)

	require.NoError(t, sv.Merge(nil, src.View().WrittenAll()))
	for _, key := range []string{"branch", "origin_url"} {
		locs := sv.View().Get("git").Get(key).KeyLocations()
		require.Len(t, locs, 1, key)
		assert.Equal(t, "b.yml", locs[0].File, key)
	}
}
