// Package engine loads a bundle with the typed pipeline of bundle/spec: decode the YAML files into
// the config structs, merge them, select the target and run the generated rules.
//
// Meta representation. Every struct type that the generator decodes gets a companion XxxMeta
// struct. Its F array holds one FieldMeta per field, indexed by the field's number (a constant
// generated per type), so a lookup is an index, not a map access. A field whose type is a struct
// has a child meta pointer, a slice of structs a slice of child metas parallel to the Go slice,
// and a map of structs a map of child meta pointers; they are nil or empty when absent, so an
// unset object costs nothing. A FieldMeta is 20 bytes: a file index, line and column, a presence
// (absent, set or explicit null), where the input of the field is, and an index into Meta.Refs for a
// pending ${...} reference or into the table of the kept input.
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

// Input is where the input of a field is: the value the files gave it (spec: F@userconfig). The
// input never changes once the target is merged, so it is kept apart from the value the rules work
// on. Most fields are never written by a rule: their input is the working value, and costs nothing.
type Input uint8

const (
	// inWorking: no rule has written the field. Its input is the working value, when that has a
	// location; Ref, when not 0, is its text as written.
	inWorking Input = iota
	// inText: a rule has written the field. The input is the string Meta.Refs[Ref].
	inText
	// inValue: a rule has written the field. The input is Meta.Kept[Ref].
	inValue
	// inList: a rule has written the list. The input is Meta.KeptLists[Ref].
	inList
)

// FieldMeta is the meta of one field.
type FieldMeta struct {
	Pos  Pos
	Pres Presence
	In   Input
	// Ref indexes Meta.Refs: the as-written text of a value that holds a ${...} reference. 0 is none.
	// With In it indexes the table of the kept input.
	Ref int32
}

// wrote marks the field as written by a rule: the working value is set and has no location, as a
// value Go's mutators write has none. The input stays where keep put it.
func (fm *FieldMeta) wrote() {
	fm.Pos = Pos{}
	fm.Pres = Set
	if fm.In == inWorking {
		fm.Ref = 0
	}
}

// hasInput reports whether the files gave the field a value.
func (fm *FieldMeta) hasInput() bool {
	return fm.In != inWorking || fm.Pres == Set && fm.Pos.Line != 0
}

// keptList is the input of a list of strings: the list and the metas of its elements.
type keptList struct {
	v []string
	m []FieldMeta
}

// Meta is the meta of a whole load: the file table, the pending reference table and the root meta.
type Meta struct {
	Files []string
	Refs  []string
	// Kept and KeptLists are the inputs of the fields a rule has written (FieldMeta.In). A string
	// input is in Refs: the string is shared with the value it was, not copied.
	Kept      []any
	KeptLists []keptList
	Root      *RootMeta
	// RefSeen is set when a file wrote a string that may hold a reference. A load without one skips
	// reference resolution.
	RefSeen bool
}

// Loc returns the file, line and column of p.
func (m *Meta) Loc(p Pos) (file string, line, col int) {
	if p.File <= 0 || int(p.File) >= len(m.Files) {
		return "", 0, 0
	}
	return m.Files[p.File], int(p.Line), int(p.Col)
}

// keepText keeps the input of a string field before a rule writes it: old is the value a file gave.
func (m *Meta) keepText(fm *FieldMeta, old string) {
	if fm.In != inWorking || fm.Pres != Set || fm.Pos.Line == 0 {
		return
	}
	if fm.Ref == 0 {
		fm.Ref = int32(len(m.Refs))
		m.Refs = append(m.Refs, old)
	}
	fm.In = inText
}

// keepValue is keepText for a field that is not a string. The caller tests keeps first, so that
// a write to a field without an input does not box the value.
func (m *Meta) keepValue(fm *FieldMeta, old any) {
	fm.Ref = int32(len(m.Kept))
	m.Kept = append(m.Kept, old)
	fm.In = inValue
}

// keeps reports whether a write to the field has an input to keep.
func (fm *FieldMeta) keeps() bool {
	return fm.In == inWorking && fm.Pres == Set && fm.Pos.Line != 0
}

// keepList is keepText for a list of strings. The list and the metas are not copied: a rule that
// writes a list writes a new one.
func (m *Meta) keepList(fm *FieldMeta, old []string, metas []FieldMeta) {
	if !fm.keeps() {
		return
	}
	fm.Ref = int32(len(m.KeptLists))
	m.KeptLists = append(m.KeptLists, keptList{v: old, m: metas})
	fm.In = inList
}

// inputText is the input of a string field that a rule has written.
func (m *Meta) inputText(fm *FieldMeta) string { return m.Refs[fm.Ref] }

// inputAny is the input of a field of any kind that a rule has written.
func (m *Meta) inputAny(fm *FieldMeta) any {
	if fm.In == inText {
		return m.Refs[fm.Ref]
	}
	return m.Kept[fm.Ref]
}
