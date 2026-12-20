// Package engine loads a bundle with the typed pipeline of bundle/spec: decode the YAML files into
// the config structs, merge them, select the target and run the generated rules.
//
// Meta representation. Every struct type that the generator decodes gets a companion XxxMeta
// struct. Its F array holds one FieldMeta per field, indexed by the field's number (a constant
// generated per type), so a lookup is an index, not a map access. A field whose type is a struct
// has a child meta pointer, a slice of structs a slice of child metas parallel to the Go slice,
// and a map of structs a map of child meta pointers; they are nil or empty when absent, so an
// unset object costs nothing. A FieldMeta is 20 bytes: a file index, line and column, a presence
// (absent, set or explicit null) and an index into Meta.Refs for a pending ${...} reference.
// One meta per decoded value is the price of location-aware diagnostics: a bundle with 2,000 jobs
// and 10 tasks each allocates the task metas in one slice per job, not one per task.
package engine

// Presence is whether a field was written.
type Presence uint8

const (
	// Absent is a field the user did not write (K2: a null is absent too, see Null).
	Absent Presence = iota
	// Set is a field written with a value, or with a reference that is pending.
	Set
	// Null is a key written with an explicit null: its value is absent, but its location counts.
	Null
)

// Pos is where a value was written. File indexes Meta.Files.
type Pos struct {
	File int32
	Line int32
	Col  int32
}

// FieldMeta is the meta of one field.
type FieldMeta struct {
	Pos  Pos
	Pres Presence
	// Ref indexes Meta.Refs: the as-written text of a value that holds a ${...} reference. 0 is none.
	Ref int32
}

// Meta is the meta of a whole load: the file table, the pending reference table and the root meta.
type Meta struct {
	Files []string
	Refs  []string
	Root  *RootMeta
	// RefSeen is set when a file wrote a string that may hold a reference. A load without one skips
	// reference resolution.
	RefSeen bool
	// more are the other places of a value that was written more than once, by the place it is
	// reported at (FieldMeta.Pos): a merge of two files, or of a target, saw a second definition.
	// It is nil for a bundle whose values are each written once, which is the common case, so one
	// position per field is all the merge maintains.
	more map[Pos][]Pos
}

// also records that the value reported at primary was written at other too, with the places other
// had of its own after it. A value without a place (a default, a value a rule set) has none to add.
func (m *Meta) also(primary, other Pos) {
	if primary.Line == 0 || other.Line == 0 || primary == other {
		return
	}
	if m.more == nil {
		m.more = map[Pos][]Pos{}
	}
	m.more[primary] = append(append(m.more[primary], other), m.more[other]...)
}

// Loc returns the file, line and column of p.
func (m *Meta) Loc(p Pos) (file string, line, col int) {
	if p.File <= 0 || int(p.File) >= len(m.Files) {
		return "", 0, 0
	}
	return m.Files[p.File], int(p.Line), int(p.Col)
}

// replaced gives a scalar field the meta of the later file that wrote it: the later value wins and
// is where the field is reported, the earlier places come after it.
func (m *Meta) replaced(dm *FieldMeta, sm FieldMeta) {
	if dm.Pres != Absent {
		m.also(sm.Pos, dm.Pos)
	}
	*dm = sm
}

// kept gives an object, a list or a map its meta when a later file wrote it too: it stays where it
// was first written with a value, and the later place is added. A null before it is a place of it.
func (m *Meta) kept(dm *FieldMeta, sm FieldMeta) {
	if dm.Pres == Set {
		m.also(dm.Pos, sm.Pos)
		return
	}
	m.also(sm.Pos, dm.Pos)
	*dm = sm
}

// null is kept for a field a later file wrote with a null: the value stays, and the null is one
// more place of it, or its only one when nothing was written before.
func (m *Meta) null(dm *FieldMeta, sm FieldMeta) {
	if dm.Pres == Absent {
		*dm = sm
		return
	}
	m.also(dm.Pos, sm.Pos)
}
