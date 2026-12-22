package main

import (
	"errors"
	"fmt"
	"slices"
	"strings"
)

// The checked path IR. The rule compiler builds a ppath for every path a rule names. Before any Go
// is emitted, the path is lowered into steps, each with the Go type and the meta shape at that
// point, and validated. The accessor code is generated from the validated steps only: the invariants
// that the hand-written helpers used to hold by convention (a key slot after a map, a meta for every
// object on a write, a nil check before every pointer dereference) are checked here.

// stepKind is the kind of one step of a path.
type stepKind int

const (
	// stepField selects a struct field of the unit the previous step reached. Its field may be an
	// object, a map, a list, or a scalar leaf.
	stepField stepKind = iota
	// stepMapKey selects the entry of the map the previous step selected, by a key expression.
	stepMapKey
	// stepListIndex selects an element of the list the previous step selected. The index is an int
	// slot of the accessor, so a node over the list runs once per element.
	stepListIndex
	// stepWildcard is every key of the map the previous step selected. Only the keys accessor uses
	// it, and it must be the last step.
	stepWildcard
)

// obligation is a check or an action the generated code performs at a step. The walker emits one
// statement per obligation, in the order listed by obligations.
type obligation int

const (
	// obNilCfg: a pointer field's value must be non-nil before it is dereferenced.
	obNilCfg obligation = iota
	// obAllocMeta: a write creates the meta of an object step when it is missing.
	obAllocMeta
	// obNilMeta: a read stops when the meta of an object or map step is missing.
	obNilMeta
	// obKeyOK: a key step stops when its key expression is not set.
	obKeyOK
	// obNilEntry: a key step stops when the config or meta of the map entry is missing.
	obNilEntry
	// obIdxOK: an element step stops when its index is past the end of the list.
	obIdxOK
)

// irStep is one step of a lowered path.
type irStep struct {
	kind  stepKind
	field *Field // stepField: the field; stepListIndex: the list; stepWildcard: the map
	owner *Unit  // stepField: the unit that holds field
	key   string // stepMapKey: Go expression of type rt.Opt[string]; stepListIndex: the int slot
}

// irPath is a lowered path, from the root unit of the config.
type irPath struct {
	root  *Unit
	steps []irStep
	// leaf is the scalar field the path ends at, or nil when it ends at an object or a map.
	leaf *Field
	// anchored is the number of leading steps that an anchor of the node covers (anchorOf): the walk
	// starts at the anchor's entry, after them.
	anchored int
}

// lower turns a path of the rule compiler into the IR, and validates it. A path that breaks an
// invariant is a generator bug, so it panics with the path's shape. keys lowers the path of a keys
// accessor: its last step is the map's wildcard, which the path does not name itself.
func (c *compiler) lower(p *ppath, keys bool) *irPath {
	ir := &irPath{root: c.schema.Units["config.Root"], leaf: p.leaf}
	if a := anchorOf(p); a != nil {
		ir.anchored = len(a.segs)
	}
	for _, s := range p.segs {
		switch {
		case s.isKey:
			ir.steps = append(ir.steps, irStep{kind: stepMapKey, key: s.key})
		case s.isIdx:
			list := ir.steps[len(ir.steps)-1]
			ir.steps = append(ir.steps, irStep{kind: stepListIndex, field: list.field, owner: list.owner, key: s.key})
		default:
			ir.steps = append(ir.steps, irStep{kind: stepField, field: s.field, owner: s.owner})
		}
	}
	if keys {
		var m *Field
		if n := len(ir.steps); n > 0 && ir.steps[n-1].kind == stepField {
			m = ir.steps[n-1].field
		}
		ir.steps = append(ir.steps, irStep{kind: stepWildcard, field: m})
	}
	if err := ir.validate(); err != nil {
		panic(fmt.Sprintf("path %s: %v", p.shape(), err))
	}
	return ir
}

// shape is the static part of a lowered path: JSON names, with "*" for each key or wildcard and
// "[*]" for each element.
func (ir *irPath) shape() string {
	var parts []string
	for _, s := range ir.steps {
		switch s.kind {
		case stepField:
			parts = append(parts, s.field.JSON)
		case stepListIndex:
			parts = append(parts, "[*]")
		default:
			parts = append(parts, "*")
		}
	}
	return strings.Join(parts, ".")
}

// keyArgs are the Go slot expressions of the path, in order: each map key and each element index.
func (ir *irPath) keyArgs() []string {
	var out []string
	for _, s := range ir.steps {
		if s.kind == stepMapKey || s.kind == stepListIndex {
			out = append(out, s.key)
		}
	}
	return out
}

// validate checks the invariants the walker relies on. It returns the first violation.
func (ir *irPath) validate() error {
	if len(ir.steps) == 0 {
		return errors.New("empty path")
	}
	first := ir.steps[0]
	if first.kind != stepField || first.owner != ir.root {
		return errors.New("a path starts with a field of the root unit")
	}
	for i, st := range ir.steps {
		last := i == len(ir.steps)-1
		if i > 0 && ir.steps[i-1].kind == stepField && ir.steps[i-1].field.Kind == KList && st.kind != stepListIndex {
			return errors.New("a list field must be followed by an element step or end the path")
		}
		switch st.kind {
		case stepListIndex:
			if i == 0 || ir.steps[i-1].kind != stepField || ir.steps[i-1].field.Kind != KList {
				return errors.New("an element step must follow a list field")
			}
			if el := ir.steps[i-1].field.Elem; el.Kind != KObj && el.Kind != KString {
				return errors.New("an element step is lowered for lists of strings and objects only")
			} else if el.Kind == KString && !last {
				return errors.New("an element of a list of strings is the last step")
			}
		case stepWildcard:
			if !last {
				return errors.New("a wildcard must be the last step")
			}
			if i == 0 || ir.steps[i-1].kind != stepField || ir.steps[i-1].field.Kind != KMap {
				return errors.New("a wildcard must follow a map field")
			}
		case stepMapKey:
			if i == 0 || ir.steps[i-1].kind != stepField || ir.steps[i-1].field.Kind != KMap {
				return errors.New("a key step must follow a map field")
			}
			if ir.steps[i-1].field.Elem.Kind != KObj {
				return errors.New("a key step on a map of scalars is not lowered")
			}
		case stepField:
			if st.owner == nil || st.field == nil {
				return errors.New("a field step has no field")
			}
			if i > 0 && ir.steps[i-1].kind == stepField && ir.steps[i-1].field.Kind == KObj {
				if st.owner != ir.steps[i-1].field.Unit {
					return fmt.Errorf("field %s is not in %s", st.field.JSON, ir.steps[i-1].field.Unit.Name)
				}
			}
			if i > 0 && ir.steps[i-1].kind == stepListIndex && st.owner != ir.steps[i-1].field.Elem.Unit {
				return fmt.Errorf("field %s is not in the list's element", st.field.JSON)
			}
			if i > 0 && ir.steps[i-1].kind == stepMapKey && st.owner != ir.steps[i-2].field.Elem.Unit {
				return fmt.Errorf("field %s is not in the map's element", st.field.JSON)
			}
			if i > 0 && ir.steps[i-1].kind == stepField && ir.steps[i-1].field.Kind == KMap {
				return errors.New("a map field must be followed by a key or a wildcard")
			}
			if isScalar(st.field) && !last {
				return fmt.Errorf("scalar field %s is not the last step", st.field.JSON)
			}
		}
	}
	// A map is read through a key or a wildcard, so a path never ends at a map field.
	if last := ir.steps[len(ir.steps)-1]; last.kind == stepField && last.field.Kind == KMap {
		return errors.New("a map must end at a key or a wildcard")
	}
	return nil
}

// isScalar reports whether a field is a scalar leaf.
func isScalar(f *Field) bool {
	switch f.Kind {
	case KString, KBool, KInt, KFloat, KAny, KText:
		return true
	default:
		// other kinds need no action here
	}
	return false
}

// hasObligation reports whether a step has obligation o for a read or a write (create).
func (st irStep) hasObligation(create bool, o obligation) bool {
	return slices.Contains(st.obligations(create), o)
}

// obligations are the checks and allocations of one step, for a read or a write (create).
func (st irStep) obligations(create bool) []obligation {
	switch st.kind {
	case stepMapKey:
		return []obligation{obKeyOK, obNilEntry}
	case stepListIndex:
		return []obligation{obIdxOK}
	case stepField:
		switch st.field.Kind {
		case KObj:
			var out []obligation
			if st.field.Ptr {
				out = append(out, obNilCfg)
			}
			if create {
				return append(out, obAllocMeta)
			}
			return append(out, obNilMeta)
		case KMap:
			if create {
				return nil
			}
			return []obligation{obNilMeta}
		default:
			// other kinds need no action here
		}
	default:
		// other kinds need no action here
	}
	return nil
}
