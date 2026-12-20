package streammerge

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"

	"github.com/databricks/cli/bundle/spec/yamlevent"

	"github.com/databricks/cli/libs/diag"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// mergeFiles tokenizes the files (f0.yml is the root, then f1.yml, ...; a file whose text starts with
// "{" is named .json) and merges them.
func mergeFiles(t *testing.T, opts Options, files ...string) *Merged {
	t.Helper()
	schema, _ := specSchema(t)
	var streams []*yamlevent.Stream
	for i, f := range files {
		name := "f" + strconv.Itoa(i) + ".yml"
		if strings.HasPrefix(f, "{") {
			name = "f" + strconv.Itoa(i) + ".json"
		}
		s, _, err := yamlevent.Tokenize(name, []byte(f))
		require.NoError(t, err)
		streams = append(streams, s)
	}
	return Merge(streams, schema, opts)
}

// asJSON renders a merged stream as JSON with the keys in stream order, so a test sees the order.
func asJSON(m *Merged) string {
	var sb strings.Builder
	if len(m.Events) > 0 {
		writeJSON(&sb, m, 0)
	}
	return sb.String()
}

func writeJSON(sb *strings.Builder, m *Merged, i int) int {
	e := &m.Events[i]
	switch e.Kind {
	case yamlevent.KindMapStart, yamlevent.KindSeqStart:
		open, closing := "{", "}"
		if e.Kind == yamlevent.KindSeqStart {
			open, closing = "[", "]"
		}
		sb.WriteString(open)
		j := i + 1
		for n := 0; j < int(e.End); n++ {
			if n > 0 {
				sb.WriteString(",")
			}
			if e.Kind == yamlevent.KindMapStart {
				b, _ := json.Marshal(m.Text(j))
				sb.Write(b)
				sb.WriteString(":")
				j++
			}
			j = writeJSON(sb, m, j)
		}
		sb.WriteString(closing)
		return int(e.End) + 1
	default:
		b, _ := json.Marshal(yamlevent.Value(m.Tag(i), m.Text(i)))
		sb.Write(b)
		return i + 1
	}
}

func TestMergeKeyOrder(t *testing.T) {
	m := mergeFiles(t, Options{}, "b: 1\na: 1\n", "c: 1\na: 2\nd: 1\n")
	assert.JSONEq(t, `{"b":1,"a":2,"c":1,"d":1}`, asJSON(m))
	// first-seen order: the root's keys, then the new keys of each later file
	assert.Equal(t, `{"b":1,"a":2,"c":1,"d":1}`, asJSON(m))
}

func TestMergeNullAndEmpty(t *testing.T) {
	cases := []struct {
		name  string
		files []string
		want  string
	}{
		{"later null keeps the map", []string{"a:\n  x: 1\n", "a:\n"}, `{"a":{"x":1}}`},
		{"later null keeps the scalar", []string{"a: 1\n", "a: null\n"}, `{"a":1}`},
		{"earlier null is replaced", []string{"a:\n", "a: [1]\n"}, `{"a":[1]}`},
		{"null alone stays", []string{"a: ~\n", "b: 1\n"}, `{"a":null,"b":1}`},
		{"null only in a later file", []string{"b: 1\n", "a:\n"}, `{"b":1,"a":null}`},
		{"empty map merges as no keys", []string{"a:\n  x: 1\n", "a: {}\n"}, `{"a":{"x":1}}`},
		{"empty list appends nothing", []string{"l: [1]\n", "l: []\n"}, `{"l":[1]}`},
		{"empty string wins", []string{"a: x\n", "a: \"\"\n"}, `{"a":""}`},
		{"scalar types: last wins", []string{"a: \"1\"\n", "a: 1\n"}, `{"a":1}`},
		{"empty file", []string{"a: 1\n", "# nothing\n"}, `{"a":1}`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			assert.Equal(t, c.want, asJSON(mergeFiles(t, Options{}, c.files...)))
		})
	}
}

func TestMergeKindConflict(t *testing.T) {
	m := mergeFiles(t, Options{}, "a:\n  x: 1\nb: 1\n", "a: 1\n")
	assert.Equal(t, `{"b":1}`, asJSON(m))
	require.Len(t, m.Diags, 1)
	assert.Equal(t, diag.Error, m.Diags[0].Severity)
	assert.Equal(t, "cannot merge map with int", m.Diags[0].Summary)
	assert.Equal(t, "a", m.Diags[0].Path)
	assert.Equal(t, yamlevent.Loc{File: "f1.yml", Line: 1, Col: 4}, m.Diags[0].Loc)
}

func TestMergeListClasses(t *testing.T) {
	root := `
resources:
  jobs:
    j:
      tasks:
        - task_key: a
          x: 1
      permissions:
        - level: CAN_VIEW
          user_name: u
  pipelines:
    p:
      clusters:
        - label: Default
          num_workers: 1
sync:
  paths: [a, b]
`
	inc := `
resources:
  jobs:
    j:
      tasks:
        - task_key: a
          y: 2
        - task_key: b
      permissions:
        - user_name: u
          level: CAN_VIEW
        - level: CAN_MANAGE
          group_name: g
  pipelines:
    p:
      clusters:
        - num_workers: 2
sync:
  paths: [b, c, c]
`
	// load and target merge: keyed lists append; set lists drop the elements already there
	m := mergeFiles(t, Options{}, root, inc)
	assert.JSONEq(t, `{
		"resources": {
			"jobs": {"j": {
				"tasks": [{"task_key": "a", "x": 1}, {"task_key": "a", "y": 2}, {"task_key": "b"}],
				"permissions": [{"level": "CAN_VIEW", "user_name": "u"}, {"level": "CAN_MANAGE", "group_name": "g"}]
			}},
			"pipelines": {"p": {"clusters": [{"label": "Default", "num_workers": 1}, {"num_workers": 2}]}}
		},
		"sync": {"paths": ["a", "b", "c"]}
	}`, asJSON(m))

	// with the fold, the elements of one key merge into the first; a cluster label is compared in
	// lower case and a cluster without one is the default
	m = mergeFiles(t, Options{FoldKeyed: true}, root, inc)
	assert.JSONEq(t, `{
		"resources": {
			"jobs": {"j": {
				"tasks": [{"task_key": "a", "x": 1, "y": 2}, {"task_key": "b"}],
				"permissions": [{"level": "CAN_VIEW", "user_name": "u"}, {"level": "CAN_MANAGE", "group_name": "g"}]
			}},
			"pipelines": {"p": {"clusters": [{"label": "Default", "num_workers": 2}]}}
		},
		"sync": {"paths": ["a", "b", "c"]}
	}`, asJSON(m))
}

func TestMergeSetKeepsFirstListAsWritten(t *testing.T) {
	// the set class drops later elements equal to one already there; the first list is not deduplicated
	m := mergeFiles(t, Options{}, "permissions: [{level: A}, {level: A}]\n", "permissions: [{level: A}, {level: B}]\n")
	assert.Equal(t, `{"permissions":[{"level":"A"},{"level":"A"},{"level":"B"}]}`, asJSON(m))
}

func TestAnchorsAndMergeKeys(t *testing.T) {
	src := `
defs:
  base: &base
    p: 1
    q: 2
  extra: &extra
    q: 4
    r: 5
  name: &n hello
x:
  <<: *base
  q: 3
y:
  <<: [*base, *extra]
  s: *n
z: *base
`
	m := mergeFiles(t, Options{}, src)
	got := asJSON(m)
	assert.Contains(t, got, `"x":{"p":1,"q":3}`)
	// the later map of a merge key wins; the keys keep their first place
	assert.Contains(t, got, `"y":{"p":1,"q":4,"r":5,"s":"hello"}`)
	assert.Contains(t, got, `"z":{"p":1,"q":2}`)
	// an alias takes the position of the anchored value (go-yaml puts it at the anchor)
	for i := range m.Events {
		if m.Events[i].Kind == yamlevent.KindKey && m.Text(i) == "z" {
			assert.Equal(t, yamlevent.Loc{File: "f0.yml", Line: 3, Col: 9}, m.Locs(i + 1)[0])
		}
	}
}

func TestMergeKeyAcrossFiles(t *testing.T) {
	// a merge key's maps are part of the map that names them, so they merge with the other files
	m := mergeFiles(t, Options{}, "d: &d {a: 1}\nx:\n  <<: *d\n  b: 2\n", "x:\n  a: 3\n")
	assert.Equal(t, `{"d":{"a":1},"x":{"a":3,"b":2}}`, asJSON(m))
}

func TestAliasCycleIsAnError(t *testing.T) {
	_, _, err := yamlevent.Tokenize("f.yml", []byte("a: &x\n  - *x\n"))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed to load f.yml")
}

func TestDuplicateKeys(t *testing.T) {
	s, diags, err := yamlevent.Tokenize("f.yml", []byte("a: 1\nb:\n  c: 1\n  c: 2\na: 3\n"))
	require.NoError(t, err)
	require.Len(t, diags, 2)
	assert.Equal(t, `duplicate key "c" (first defined at line 3, column 3); the last value is used`, diags[0].Summary)
	assert.Equal(t, "b.c", diags[0].Path)
	assert.Equal(t, yamlevent.Loc{File: "f.yml", Line: 4, Col: 3}, diags[0].Loc)
	assert.Equal(t, "a", diags[1].Path)
	schema, _ := specSchema(t)
	// last value wins, first place kept
	assert.Equal(t, `{"a":3,"b":{"c":2}}`, asJSON(Merge([]*yamlevent.Stream{s}, schema, Options{})))
}

func TestDuplicateMergeKeyIsAnError(t *testing.T) {
	_, _, err := yamlevent.Tokenize("f.yml", []byte("a: &a {x: 1}\nb:\n  <<: *a\n  <<: *a\n"))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "duplicate YAML merge key")
}

func TestJSONInput(t *testing.T) {
	m := mergeFiles(t, Options{}, "resources:\n  jobs:\n    a: {name: A}\n", `{"resources": {"jobs": {"b": {"name": "B", "max_concurrent_runs": 2, "tags": {"t": true}}}}}`)
	assert.Equal(t, `{"resources":{"jobs":{"a":{"name":"A"},"b":{"name":"B","max_concurrent_runs":2,"tags":{"t":true}}}}}`, asJSON(m))
	assert.False(t, m.Streams[1].Fallback)
}

func TestLocationsOfMergedValues(t *testing.T) {
	m := mergeFiles(t, Options{}, "a:\n  x: 1\n", "a:\n  x: 2\n  y: 3\n")
	var keyA, scalarX int
	for i := range m.Events {
		if m.Events[i].Kind == yamlevent.KindKey && m.Text(i) == "a" {
			keyA = i
		}
		if m.Events[i].Kind == yamlevent.KindKey && m.Text(i) == "x" {
			scalarX = i + 1
		}
	}
	// a key keeps its first definition and accumulates the later ones
	assert.Equal(t, []yamlevent.Loc{{File: "f0.yml", Line: 1, Col: 1}, {File: "f1.yml", Line: 1, Col: 1}}, m.Locs(keyA))
	// the map value too
	assert.Equal(t, []yamlevent.Loc{{File: "f0.yml", Line: 2, Col: 3}, {File: "f1.yml", Line: 2, Col: 3}}, m.Locs(keyA+1))
	// a scalar keeps the value that won first
	assert.Equal(t, []yamlevent.Loc{{File: "f1.yml", Line: 2, Col: 6}, {File: "f0.yml", Line: 2, Col: 6}}, m.Locs(scalarX))
}

const targetBase = `
bundle:
  name: b
  git:
    branch: main
workspace:
  host: https://a.test
run_as:
  user_name: u
variables:
  v:
    default: 1
  w:
    lookup:
      cluster: c
  z:
    default: zero
resources:
  jobs:
    j:
      name: J
      tasks:
        - task_key: a
targets:
  dev:
    mode: development
    cluster_id: c1
    git:
      commit: abc
    workspace:
      root_path: /r
    run_as:
      service_principal_name: sp
    include: [ignored.yml]
    variables:
      v: 2
      w:
        default: 3
      z:
        lookup:
          cluster: c2
    resources:
      jobs:
        j:
          tasks:
            - task_key: a
              x: 1
  prod:
    default: true
`

func TestTargetOverlay(t *testing.T) {
	m := mergeFiles(t, Options{SelectTarget: true, Target: "dev"}, targetBase)
	assert.JSONEq(t, `{
		"bundle": {"name": "b", "git": {"branch": "main", "commit": "abc"}, "target": "dev", "environment": "dev",
			"mode": "development", "cluster_id": "c1"},
		"workspace": {"host": "https://a.test", "root_path": "/r"},
		"run_as": {"service_principal_name": "sp"},
		"variables": {"v": {"default": 2}, "w": {"default": 3}, "z": {"lookup": {"cluster": "c2"}}},
		"resources": {"jobs": {"j": {"name": "J", "tasks": [{"task_key": "a"}, {"task_key": "a", "x": 1}]}}}
	}`, asJSON(m))
	assert.Empty(t, m.Diags)
}

func TestTargetDefaultAndMissing(t *testing.T) {
	// the target marked default is implied
	m := mergeFiles(t, Options{SelectTarget: true}, targetBase)
	assert.Contains(t, asJSON(m), `"target":"prod"`)
	// a target without a bundle section still gets one, with its name
	m = mergeFiles(t, Options{SelectTarget: true, Target: "t"}, "targets:\n  t:\n")
	assert.Equal(t, `{"bundle":{"target":"t","environment":"t"}}`, asJSON(m))
	// a bundle without targets has the default target
	m = mergeFiles(t, Options{SelectTarget: true, Target: "default"}, "a: 1\n")
	assert.Equal(t, `{"a":1,"bundle":{"target":"default","environment":"default"}}`, asJSON(m))
	m = mergeFiles(t, Options{SelectTarget: true, Target: "x"}, targetBase)
	require.Len(t, m.Diags, 1)
	assert.Equal(t, "x: no such target. Available targets: dev, prod", m.Diags[0].Summary)
}

func TestTargetMergedFromSeveralFiles(t *testing.T) {
	// targets.dev of every file is part of the target, and the overlay merges them all
	m := mergeFiles(t, Options{SelectTarget: true, Target: "dev"},
		"workspace:\n  host: h\ntargets:\n  dev:\n    workspace:\n      root_path: /a\n",
		"targets:\n  dev:\n    workspace:\n      root_path: /b\n      profile: p\n")
	assert.Equal(t, `{"workspace":{"host":"h","root_path":"/b","profile":"p"},"bundle":{"target":"dev","environment":"dev"}}`, asJSON(m))
}

func TestTargetVariables(t *testing.T) {
	base := "variables:\n  a:\n    default: x\n  b:\n    type: complex\n    default: {k: 1}\n"
	cases := []struct {
		name, target, want string
	}{
		{"scalar is the default", "a: y", `"a":{"default":"y"}`},
		{"list is the default", "a: [1, 2]", `"a":{"default":[1,2]}`},
		{"a map that is not a definition is the default", "b: {k: 2}", `"b":{"type":"complex","default":{"k":2}}`},
		{"a full definition", "a: {default: z, description: d}", `"a":{"default":"z"}`},
		{"null changes nothing", "a:", `"a":{"default":"x"}`},
		{"lookup drops the default", "a: {lookup: {cluster: c}}", `"a":{"lookup":{"cluster":"c"}}`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m := mergeFiles(t, Options{SelectTarget: true, Target: "t"}, base+"targets:\n  t:\n    variables:\n      "+c.target+"\n")
			assert.Contains(t, asJSON(m), c.want)
		})
	}
	// at the load stage the short forms are rewritten in place, before the files merge
	m := mergeFiles(t, Options{}, "targets:\n  t:\n    variables:\n      a: 1\n", "targets:\n  t:\n    variables:\n      a: {default: 2}\n")
	assert.Equal(t, `{"targets":{"t":{"variables":{"a":{"default":2}}}}}`, asJSON(m))

	m = mergeFiles(t, Options{SelectTarget: true, Target: "t"}, base+"targets:\n  t:\n    variables:\n      nope: 1\n")
	require.Len(t, m.Diags, 1)
	assert.Equal(t, "failed to perform target override for target=t: variable nope is not defined but is assigned a value", m.Diags[0].Summary)
}

func TestEnvironmentsIsTargets(t *testing.T) {
	m := mergeFiles(t, Options{SelectTarget: true, Target: "e"}, "environments:\n  e:\n    workspace:\n      host: h\n")
	assert.Equal(t, `{"workspace":{"host":"h"},"bundle":{"target":"e","environment":"e"}}`, asJSON(m))
}
