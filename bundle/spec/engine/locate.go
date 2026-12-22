package engine

import (
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/structs/structpath"
)

// Locate returns the places the value at path was written, the one it is reported at first: what
// config.Root.GetLocationsOf gives for the old pipeline's tree. path is a path of a diagnostic:
// field names, map keys and list indices from the root. The result is nil for a path no file wrote
// (a default, a value a rule set where there was none) and for a path that leads nowhere. A value a
// rule wrote where a file wrote one has the place of the file's.
//
// One place is the rule: the meta of a field has one position. A value that several files wrote, or
// a file and a target, has the others in a table the merge fills only then, in the order the old
// merge of dynamic values gives them (libs/dyn/merge): a scalar is reported where it was written
// last, with the earlier places after it; an object, a list or a map where it was written first,
// with the later places after it.
//
// The meta has no position for what is inside a value of type any, or inside a list or a map of
// values that are not strings or objects: a path into one gives the place of the field that holds
// it.
func (m *Meta) Locate(path *structpath.PathNode) []diag.Location {
	nodes := path.AsSlice()
	parts := make([]pathPart, len(nodes))
	for i, n := range nodes {
		if idx, ok := n.Index(); ok {
			parts[i] = pathPart{index: idx, isIndex: true}
		} else if key, ok := n.StringKey(); ok {
			parts[i] = pathPart{key: key}
		} else {
			return nil
		}
	}
	fm, ok := m.Root.locate(parts)
	if !ok || fm.At(m).Line == 0 {
		if pos, ok := m.nulls[path.String()]; ok {
			return []diag.Location{m.location(pos)}
		}
		return nil
	}
	others := m.more[fm.At(m)]
	out := make([]diag.Location, 0, 1+len(others))
	out = append(out, m.location(fm.At(m)))
	for _, p := range others {
		out = append(out, m.location(p))
	}
	return out
}

// LocateString is Locate for a path in its text form: "resources.jobs.a.tasks[0].task_key", with a
// key that is not a plain name in brackets and quotes, as structpath writes it.
func (m *Meta) LocateString(path string) []diag.Location {
	node, err := structpath.ParsePath(path)
	if err != nil {
		return nil
	}
	return m.Locate(node)
}

func (m *Meta) location(p Pos) diag.Location {
	file, line, col := m.Loc(p)
	return diag.Location{File: file, Line: line, Column: col}
}

// metaLocator is a meta struct: every generated one finds the meta of a path below it.
type metaLocator[T any] interface {
	*T
	locate(p []pathPart) (FieldMeta, bool)
}

// locateElem is the lookup of p[1:] in a list of objects whose field has the meta fm.
func locateElem[T any, P metaLocator[T]](fm FieldMeta, metas []T, p []pathPart) (FieldMeta, bool) {
	if len(p) == 1 {
		return fm, true
	}
	if !p[1].isIndex || p[1].index < 0 || p[1].index >= len(metas) {
		return FieldMeta{}, false
	}
	return P(&metas[p[1].index]).locate(p[2:])
}

// locateEntry is the lookup of p[1:] in a map of objects whose field has the meta fm.
func locateEntry[K ~string, T any, P metaLocator[T]](fm FieldMeta, metas map[K]*T, p []pathPart) (FieldMeta, bool) {
	if len(p) == 1 {
		return fm, true
	}
	if p[1].isIndex {
		return FieldMeta{}, false
	}
	return P(metas[K(p[1].key)]).locate(p[2:])
}

// locateScalarElem is the lookup of p[1:] in a list of strings that keeps the meta of its elements.
func locateScalarElem(fm FieldMeta, metas []FieldMeta, p []pathPart) (FieldMeta, bool) {
	switch {
	case len(p) == 1:
		return fm, true
	case len(p) == 2 && p[1].isIndex && p[1].index >= 0 && p[1].index < len(metas):
		return metas[p[1].index], true
	}
	return FieldMeta{}, false
}

// locateScalarEntry is the lookup of p[1:] in a map of scalars. An entry of type any holds what is
// below it, so a longer path is the entry's.
func locateScalarEntry[K ~string](fm FieldMeta, metas map[K]FieldMeta, p []pathPart) (FieldMeta, bool) {
	if len(p) == 1 {
		return fm, true
	}
	if p[1].isIndex {
		return FieldMeta{}, false
	}
	em, ok := metas[K(p[1].key)]
	return em, ok
}
