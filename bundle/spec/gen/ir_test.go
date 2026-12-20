package main

import (
	"reflect"
	"testing"

	"github.com/databricks/cli/bundle/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// irTest holds the schema and the compiler the IR tests lower paths with.
type irTest struct {
	c    *compiler
	root *Unit
}

func newIRTest(t *testing.T) irTest {
	t.Helper()
	s, err := NewSchema(reflect.TypeFor[config.Root]())
	require.NoError(t, err)
	e := &emitter{s: s, ident: idents(s.Sorted())}
	return irTest{c: &compiler{schema: s, emit: e, getters: map[string]string{}, usedNames: map[string]bool{}}, root: s.Units["config.Root"]}
}

// field returns the field named json of unit u.
func (x irTest) field(t *testing.T, u *Unit, json string) *Field {
	t.Helper()
	f := fieldByJSON(u, json)
	require.NotNil(t, f, "%s has no field %s", u.Name, json)
	return f
}

// path builds a ppath from field names and "*" key slots. Each name is looked up in the unit the
// previous field reaches (the element unit for a key).
func (x irTest) path(t *testing.T, names ...string) *ppath {
	t.Helper()
	p := &ppath{}
	u := x.root
	keys := 0
	for _, n := range names {
		if n == "*" {
			keys++
			p.segs = append(p.segs, pseg{isKey: true, key: "rt.Some(k" + string(rune('0'+keys-1)) + ")"})
			continue
		}
		f := x.field(t, u, n)
		p.segs = append(p.segs, pseg{field: f, owner: u})
		p.leaf = leafOf(f)
		u = f.Unit
		if f.Kind == KMap {
			u = f.Elem.Unit
		}
	}
	return p
}

func TestIRLowersScalarPath(t *testing.T) {
	x := newIRTest(t)
	ir := x.c.lower(x.path(t, "bundle", "mode"), false)
	assert.Equal(t, "bundle.mode", ir.shape())
	require.Len(t, ir.steps, 2)
	assert.Equal(t, stepField, ir.steps[0].kind)
	assert.Equal(t, "mode", ir.steps[1].field.JSON)
	assert.NotNil(t, ir.leaf)
	// the object step needs its meta on a read, and creates it on a write
	assert.Equal(t, []obligation{obNilMeta}, ir.steps[0].obligations(false))
	assert.Equal(t, []obligation{obAllocMeta}, ir.steps[0].obligations(true))
}

func TestIRLowersPointerObject(t *testing.T) {
	x := newIRTest(t)
	ir := x.c.lower(x.path(t, "resources", "jobs", "*", "queue"), false)
	assert.Equal(t, "resources.jobs.*.queue", ir.shape())
	assert.Nil(t, ir.leaf, "an object path has no leaf")
	// a pointer field is dereferenced only after the nil check, on a read and on a write
	q := ir.steps[3]
	assert.True(t, q.field.Ptr)
	assert.Equal(t, []obligation{obNilCfg, obNilMeta}, q.obligations(false))
	assert.Equal(t, []obligation{obNilCfg, obAllocMeta}, q.obligations(true))
}

func TestIRLowersMapEntryPath(t *testing.T) {
	x := newIRTest(t)
	ir := x.c.lower(x.path(t, "resources", "jobs", "*", "name"), false)
	assert.Equal(t, "resources.jobs.*.name", ir.shape())
	assert.Equal(t, []string{"rt.Some(k0)"}, ir.keyArgs())
	require.Len(t, ir.steps, 4)
	jobs := ir.steps[1]
	assert.Equal(t, KMap, jobs.field.Kind)
	// a map is checked on a read, and not on a write: its entries are created by the write itself
	assert.Equal(t, []obligation{obNilMeta}, jobs.obligations(false))
	assert.Nil(t, jobs.obligations(true))
	key := ir.steps[2]
	assert.Equal(t, stepMapKey, key.kind)
	assert.Equal(t, []obligation{obKeyOK, obNilEntry}, key.obligations(false))
	assert.Equal(t, []obligation{obKeyOK, obNilEntry}, key.obligations(true))
}

func TestIRLowersKeysPathWithWildcard(t *testing.T) {
	x := newIRTest(t)
	ir := x.c.lower(x.path(t, "resources", "jobs"), true)
	assert.Equal(t, "resources.jobs.*", ir.shape())
	last := ir.steps[len(ir.steps)-1]
	assert.Equal(t, stepWildcard, last.kind)
	assert.Equal(t, "jobs", last.field.JSON, "the wildcard names the map it ranges over")
	assert.Empty(t, ir.keyArgs(), "a wildcard is not a key argument")
}

func TestIRValidateRejects(t *testing.T) {
	x := newIRTest(t)
	bundle := x.field(t, x.root, "bundle")
	mode := x.field(t, x.c.schema.Units["config.Bundle"], "mode")
	resources := x.field(t, x.root, "resources")
	jobs := x.field(t, x.c.schema.Units["config.Resources"], "jobs")
	jobName := x.field(t, x.c.schema.Units["resources.Job"], "name")
	bundleObj := steps(
		irStep{kind: stepField, field: bundle, owner: x.root},
	)
	cases := []struct {
		name  string
		steps []irStep
		want  string
	}{
		{"empty", nil, "empty path"},
		{"not from the root", []irStep{{kind: stepField, field: mode, owner: x.c.schema.Units["config.Bundle"]}}, "root unit"},
		{"scalar in the middle", steps(
			irStep{kind: stepField, field: bundle, owner: x.root},
			irStep{kind: stepField, field: mode, owner: x.c.schema.Units["config.Bundle"]},
			irStep{kind: stepField, field: mode, owner: x.c.schema.Units["config.Bundle"]},
		), "not the last step"},
		{"field in the wrong unit", steps(
			irStep{kind: stepField, field: bundle, owner: x.root},
			irStep{kind: stepField, field: jobName, owner: x.c.schema.Units["resources.Job"]},
		), "is not in"},
		{"key without a map", append(bundleObj, irStep{kind: stepMapKey, key: "rt.Some(k0)"}), "must follow a map field"},
		{"field after a map", steps(
			irStep{kind: stepField, field: resources, owner: x.root},
			irStep{kind: stepField, field: jobs, owner: x.c.schema.Units["config.Resources"]},
			irStep{kind: stepField, field: jobName, owner: x.c.schema.Units["config.Resources"]},
		), "must be followed by a key"},
		{"map at the end", steps(
			irStep{kind: stepField, field: resources, owner: x.root},
			irStep{kind: stepField, field: jobs, owner: x.c.schema.Units["config.Resources"]},
		), "must end at a key or a wildcard"},
		{"element without a list", append(bundleObj, irStep{kind: stepListIndex, field: bundle, owner: x.root, key: "i0"}), "must follow a list field"},
		{"element of a list of strings is not the last step", steps(
			irStep{kind: stepField, field: x.field(t, x.root, "include"), owner: x.root},
			irStep{kind: stepListIndex, field: x.field(t, x.root, "include"), owner: x.root, key: "i0"},
			irStep{kind: stepField, field: mode, owner: x.c.schema.Units["config.Bundle"]},
		), "is the last step"},
		{"wildcard not last", steps(
			irStep{kind: stepField, field: resources, owner: x.root},
			irStep{kind: stepField, field: jobs, owner: x.c.schema.Units["config.Resources"]},
			irStep{kind: stepWildcard, field: jobs},
			irStep{kind: stepMapKey, key: "rt.Some(k0)"},
		), "wildcard must be the last"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ir := &irPath{root: x.root, steps: tc.steps}
			err := ir.validate()
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.want)
		})
	}
}

func TestIRValidateAcceptsLoweredShapes(t *testing.T) {
	x := newIRTest(t)
	for _, names := range [][]string{
		{"bundle"},
		{"bundle", "mode"},
		{"resources", "jobs", "*", "queue"},
		{"resources", "jobs", "*"},
		{"resources", "jobs", "*", "tasks"},
	} {
		p := x.path(t, names...)
		assert.NoError(t, x.c.lower(p, false).validate(), "%v", names)
	}
}

func steps(s ...irStep) []irStep { return s }

// elementPath is a node pattern with element slots, lowered and validated.
func (x irTest) elementPath(t *testing.T, pattern string) (*irPath, []string) {
	t.Helper()
	p, slots, err := x.c.nodePath(pattern)
	require.NoError(t, err, pattern)
	return x.c.lower(p, false), slots
}

func TestIRLowersElementPaths(t *testing.T) {
	x := newIRTest(t)
	ir, slots := x.elementPath(t, "resources.jobs.*.tasks[*].libraries[*].whl")
	assert.Equal(t, "resources.jobs.*.tasks.[*].libraries.[*].whl", ir.shape())
	assert.Equal(t, []string{"k0", "i0", "i1"}, slots, "map key, then element slots, in path order")
	assert.Equal(t, []string{"k0", "i0", "i1"}, ir.keyArgs())
	// an element step needs its index in range on every access
	var elems int
	for _, st := range ir.steps {
		if st.kind == stepListIndex {
			elems++
			assert.Equal(t, []obligation{obIdxOK}, st.obligations(false))
			assert.Equal(t, []obligation{obIdxOK}, st.obligations(true))
		}
	}
	assert.Equal(t, 2, elems)
	assert.NotNil(t, ir.leaf, "the whl of a library is a scalar")
}

func TestIRLowersElementOfListOfStrings(t *testing.T) {
	x := newIRTest(t)
	ir, slots := x.elementPath(t, "resources.jobs.*.environments[*].spec.dependencies[*]")
	assert.Equal(t, []string{"k0", "i0", "i1"}, slots)
	last := ir.steps[len(ir.steps)-1]
	assert.Equal(t, stepListIndex, last.kind)
	assert.Equal(t, KString, last.field.Elem.Kind, "the element is the leaf")
	assert.NotNil(t, ir.leaf)
}

func TestIRLowersTaskForEachLocation(t *testing.T) {
	x := newIRTest(t)
	// the for_each_task.task location of a task is an object under the task element
	ir, _ := x.elementPath(t, "resources.jobs.*.tasks[*].for_each_task.task.notebook_task.notebook_path")
	assert.Equal(t, "resources.jobs.*.tasks.[*].for_each_task.task.notebook_task.notebook_path", ir.shape())
}

func TestNodePathRejectsFieldAfterListOfStrings(t *testing.T) {
	x := newIRTest(t)
	_, _, err := x.c.nodePath("resources.jobs.*.environments[*].spec.dependencies[*].x")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "list of strings")
}

func TestAnchorsOfANodePath(t *testing.T) {
	x := newIRTest(t)
	p, _, err := x.c.nodePath("resources.jobs.*.environments[*].spec.dependencies[*]")
	require.NoError(t, err)
	as := x.c.anchorsOf(p)
	// the job and the environment are structs; an element of a list of strings has none to pass
	require.Len(t, as, 2)
	assert.Equal(t, "ck0 *resources.Job", as[0].c+" "+as[0].cType)
	assert.Equal(t, "ci0", as[1].c)

	curAnchors = as
	defer func() { curAnchors = nil }()
	// a path under the element starts at it and keeps only the slots below
	assert.Equal(t, []string{"ci0", "mi0", "i1"}, p.keyArgs())
	assert.Equal(t, 5, x.c.lower(p, false).anchored)
	// a field of the job starts at the job
	name, _, err := x.c.nodePath("resources.jobs.*.name")
	require.NoError(t, err)
	assert.Equal(t, []string{"ck0", "mk0"}, name.keyArgs())
	// another map, or the same map under another key, is walked from the root
	other, _, err := x.c.nodePath("resources.pipelines.*.name")
	require.NoError(t, err)
	assert.Equal(t, []string{"k0"}, other.keyArgs())
	otherKey := &ppath{segs: append([]pseg{}, name.segs...), leaf: name.leaf}
	otherKey.segs[2].key = "rt.Some(kv)"
	assert.Equal(t, []string{"rt.Some(kv)"}, otherKey.keyArgs())
	assert.NotEqual(t, x.c.methodName("get", name), x.c.methodName("get", otherKey))
}

func TestExpandHeaderNamesAPatternOnce(t *testing.T) {
	resourceGroups = map[string]bool{"jobs": true}
	defer func() { resourceGroups = map[string]bool{} }()
	got := expandHeader("{jobs.*.a, jobs.*.{b,c}.d} : Str")
	assert.Equal(t, []string{"resources.jobs.*.a", "resources.jobs.*.b.d", "resources.jobs.*.c.d"}, got)
}
