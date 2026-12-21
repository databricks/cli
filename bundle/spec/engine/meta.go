// Package engine loads a bundle with the typed pipeline of bundle/spec: check the YAML files, merge
// them as events, decode the merged events into the config structs, select the target and run the
// generated rules.
//
// Meta representation. Every struct type that the generator decodes gets a companion XxxMeta
// struct. Its F array holds one FieldMeta per field, indexed by the field's number (a constant
// generated per type), so a lookup is an index, not a map access. A field whose type is a struct
// has a child meta pointer, a slice of structs a slice of child metas parallel to the Go slice,
// and a map of structs a map of child meta pointers; they are nil or empty when absent, so an
// unset object costs nothing. A FieldMeta is 8 bytes: a file index, line and column, a presence
// (absent, set or explicit null) and where the input of the field is. The index into Meta.Refs of a
// pending ${...} reference, or into the table of the kept input, is in a side table of the Meta.
// One meta per decoded value is the price of location-aware diagnostics: a bundle with 2,000 jobs
// and 10 tasks each allocates the task metas in one slice per job, not one per task.
package engine

import "reflect"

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

// FieldMeta is the meta of one field: 8 bytes without a pointer, so the metas of a bundle are cheap
// to allocate and the collector does not scan them. It is read and written through its methods, which
// take the Meta of the load where they read or write the place or the reference.
//
// The bits hold the presence, where the input is, and the place: file, line and column. A field with
// a reference or a kept input, and a place that does not fit (a file past 4,095, a line or a column
// past 8,388,607), are rare: such a field holds an index into Meta.side instead of the place. An
// entry of that table is never changed, a write adds a new one, so a copy of a FieldMeta stays
// independent of the field it was copied from.
type FieldMeta struct { //nolint:recvcheck // value receivers for the readers (a meta in a map is not addressable), pointer for the setters
	bits uint64
}

const (
	metaPresMask = 1<<2 - 1
	metaInShift  = 2
	metaInMask   = 1<<2 - 1
	// metaSide: the bits from metaSideShift up are an index into Meta.side.
	metaSide = 1 << 4
	// metaRef: the side entry has a reference (Ref is not 0).
	metaRef       = 1 << 5
	metaLow       = 1<<6 - 1
	metaFileShift = 6
	metaFileBits  = 12
	metaLineShift = metaFileShift + metaFileBits
	metaLineBits  = 23
	metaColShift  = metaLineShift + metaLineBits
	metaColBits   = 22
	metaSideShift = 32
	// metaWrote: a rule wrote the value. The place is still that of the value a file wrote there,
	// which is where the value is reported (At), but the value is not the file's any more (Pos).
	metaWrote = 1 << 63
)

// sideMeta is what a FieldMeta does not hold itself.
type sideMeta struct {
	pos Pos
	ref int32
}

// metaSet is the meta of a field that is set and has no place: a value a rule or a step wrote.
var metaSet = FieldMeta{bits: uint64(Set)}

// placed is the meta of a field written at pos.
func placed(m *Meta, pos Pos, pres Presence) FieldMeta {
	return FieldMeta{bits: uint64(pres) | m.packed(pos, 0)}
}

// packed is the bits of a place and a reference: the place itself, or an index into the side table.
func (m *Meta) packed(pos Pos, ref int32) uint64 {
	if ref == 0 && uint32(pos.File) < 1<<metaFileBits && uint32(pos.Line) < 1<<metaLineBits && uint32(pos.Col) < 1<<metaColBits {
		return uint64(pos.File)<<metaFileShift | uint64(pos.Line)<<metaLineShift | uint64(pos.Col)<<metaColShift
	}
	bits := uint64(len(m.side))<<metaSideShift | metaSide
	if ref != 0 {
		bits |= metaRef
	}
	m.side = append(m.side, sideMeta{pos: pos, ref: ref})
	return bits
}

// Pres is whether the field was written.
func (fm FieldMeta) Pres() Presence { return Presence(fm.bits & metaPresMask) }

// In is where the input of the field is.
func (fm FieldMeta) In() Input { return Input(fm.bits >> metaInShift & metaInMask) }

// Pos is where a file wrote the value of the field; its Line is 0 when no file did: the field is
// absent, or a rule wrote its value.
func (fm FieldMeta) Pos(m *Meta) Pos {
	if fm.bits&metaWrote != 0 {
		return Pos{}
	}
	return fm.At(m)
}

// At is where the value of the field is reported: where a file wrote the field, also once a rule has
// written another value there. The old pipeline keeps the location of a path through the writes of
// its mutators (libs/dyn/convert FromTyped, libs/dyn/dynvar Resolve), and a value at a path no file
// wrote has none.
func (fm FieldMeta) At(m *Meta) Pos {
	if fm.bits&metaSide != 0 {
		return m.side[fm.bits&^metaWrote>>metaSideShift].pos
	}
	return Pos{
		File: int32(fm.bits >> metaFileShift & (1<<metaFileBits - 1)),
		Line: int32(fm.bits >> metaLineShift & (1<<metaLineBits - 1)),
		Col:  int32(fm.bits >> metaColShift & (1<<metaColBits - 1)),
	}
}

// Ref indexes Meta.Refs: the as-written text of a value that holds a ${...} reference. With In it
// indexes the table of the kept input. 0 is none.
func (fm FieldMeta) Ref(m *Meta) int32 {
	if fm.bits&metaRef == 0 {
		return 0
	}
	return m.side[fm.bits&^metaWrote>>metaSideShift].ref
}

// hasRef is whether Ref is not 0.
func (fm FieldMeta) hasRef() bool { return fm.bits&metaRef != 0 }

func (fm *FieldMeta) setPres(p Presence) { fm.bits = fm.bits&^metaPresMask | uint64(p) }

func (fm *FieldMeta) setIn(in Input) {
	fm.bits = fm.bits&^(metaInMask<<metaInShift) | uint64(in)<<metaInShift
}

// setPos and setRef leave a field that already has the place or the reference as it is: a rule that
// writes a field with a kept input many times adds one entry to the side table, not one per write, so
// the table is bounded by the fields of the tree (three entries for a field at most: its reference
// as decoded, its kept input, and the place a rule write clears).
func (fm *FieldMeta) setPos(m *Meta, pos Pos) {
	if fm.Pos(m) == pos {
		return
	}
	fm.bits = fm.bits&(metaPresMask|metaInMask<<metaInShift) | m.packed(pos, fm.Ref(m))
}

func (fm *FieldMeta) setRef(m *Meta, ref int32) {
	if fm.Ref(m) == ref {
		return
	}
	fm.bits = fm.bits&(metaPresMask|metaInMask<<metaInShift|metaWrote) | m.packed(fm.At(m), ref)
}

// place records that the field was written at pos.
func (fm *FieldMeta) place(m *Meta, pos Pos, pres Presence) {
	fm.setPos(m, pos)
	fm.setPres(pres)
}

// wrote marks the field as written by a rule: the working value is set and is no file's (Pos). It is
// reported where the field was written, if it was (At). The input stays where keep put it.
func (fm *FieldMeta) wrote(m *Meta) {
	at := fm.At(m)
	if fm.In() == inWorking {
		*fm = metaSet
		if at.Line != 0 {
			fm.bits |= m.packed(at, 0) | metaWrote
		}
		return
	}
	fm.setPres(Set)
	if at.Line != 0 {
		fm.bits |= metaWrote
	} else {
		fm.setPos(m, Pos{})
	}
}

// hasInput reports whether the files gave the field a value.
func (fm FieldMeta) hasInput(m *Meta) bool {
	return fm.In() != inWorking || fm.Pres() == Set && fm.Pos(m).Line != 0
}

// dropped is the meta of a field whose object a rule removed: the working value is absent, and the
// field still has the input a file gave it, which F@userconfig reads.
func (fm FieldMeta) dropped(m *Meta) FieldMeta {
	var out FieldMeta
	if fm.hasInput(m) {
		out.setIn(inValue)
	}
	return out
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
	// side holds the place and the reference of the fields that do not hold them themselves
	// (FieldMeta).
	side []sideMeta
	// RefSeen is set when a file wrote a string that may hold a reference. A load without one skips
	// reference resolution.
	RefSeen bool
	// more are the other places of a value that was written more than once, by the place it is
	// reported at (FieldMeta.Pos): a merge of two files, or of a target, saw a second definition.
	// It is nil for a bundle whose values are each written once, which is the common case, so one
	// position per field is all the merge maintains.
	more map[Pos][]Pos
	// nulls are the places of the map entries written with a null, by their path as text: such an
	// entry has no meta of its own.
	nulls map[string]Pos
	// anyPlaces are the places of the entries of the maps and the elements of the lists inside the
	// values of type any of the variables, by the identity of the map or the list
	// (reflect.Value.Pointer): a value a reference copies into a resource keeps the places of
	// what it holds, as in Go. A map or a list that a rule or a round makes anew has none.
	anyPlaces map[uintptr]any
	// internal are the internal fields the files wrote, which the decoder skipped, in the order it
	// met them (internal_fields.go).
	internal []internalHit
}

// nullAt records the place of the map entry at path, which a file wrote with a null.
func (m *Meta) nullAt(path string, pos Pos) {
	if m.nulls == nil {
		m.nulls = map[string]Pos{}
	}
	m.nulls[path] = pos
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

// written is the number of places where the files wrote the field: 0 for a field no file wrote. A
// key written as null is written (spec: defs).
func (m *Meta) written(fm FieldMeta) int64 {
	pos := fm.Pos(m)
	if fm.Pres() == Absent || pos.Line == 0 {
		return 0
	}
	return int64(1 + len(m.more[pos]))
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
	if !fm.keeps(m) {
		return
	}
	if fm.Ref(m) == 0 {
		fm.setRef(m, int32(len(m.Refs)))
		m.Refs = append(m.Refs, old)
	}
	fm.setIn(inText)
}

// keepValue is keepText for a field that is not a string. The caller tests keeps first, so that
// a write to a field without an input does not box the value.
func (m *Meta) keepValue(fm *FieldMeta, old any) {
	fm.setRef(m, int32(len(m.Kept)))
	m.Kept = append(m.Kept, old)
	fm.setIn(inValue)
}

// keeps reports whether a write to the field has an input to keep.
func (fm FieldMeta) keeps(m *Meta) bool {
	return fm.In() == inWorking && fm.Pres() == Set && fm.Pos(m).Line != 0
}

// keepList is keepText for a list of strings. The list and the metas are not copied: a rule that
// writes a list writes a new one.
func (m *Meta) keepList(fm *FieldMeta, old []string, metas []FieldMeta) {
	if !fm.keeps(m) {
		return
	}
	fm.setRef(m, int32(len(m.KeptLists)))
	m.KeptLists = append(m.KeptLists, keptList{v: old, m: metas})
	fm.setIn(inList)
}

// inputText is the input of a string field that a rule has written.
func (m *Meta) inputText(fm *FieldMeta) string { return m.Refs[fm.Ref(m)] }

// inputAny is the input of a field of any kind that a rule has written.
func (m *Meta) inputAny(fm *FieldMeta) any {
	if fm.In() == inText {
		return m.Refs[fm.Ref(m)]
	}
	return m.Kept[fm.Ref(m)]
}

// replaced gives a scalar field the meta of the later file that wrote it: the later value wins and
// is where the field is reported, the earlier places come after it.
func (m *Meta) replaced(dm *FieldMeta, sm FieldMeta) {
	if dm.Pres() != Absent {
		m.also(sm.Pos(m), dm.Pos(m))
	}
	*dm = sm
}

// kept gives an object, a list or a map its meta when a later file wrote it too: it stays where it
// was first written with a value, and the later place is added. A null before it is a place of it.
func (m *Meta) kept(dm *FieldMeta, sm FieldMeta) {
	if dm.Pres() == Set {
		m.also(dm.Pos(m), sm.Pos(m))
		return
	}
	m.also(sm.Pos(m), dm.Pos(m))
	*dm = sm
}

// null is kept for a field a later file wrote with a null: the value stays, and the null is one
// more place of it, or its only one when nothing was written before.
func (m *Meta) null(dm *FieldMeta, sm FieldMeta) {
	if dm.Pres() == Absent {
		*dm = sm
		return
	}
	m.also(dm.Pos(m), sm.Pos(m))
}

// anyPlace is where the key and the value of an entry of a map of type any were written.
type anyPlace struct {
	key, val Pos
}

// placeAny records the places of what the map or the list v holds: a map[string]anyPlace for a map,
// a []Pos for a list.
func (m *Meta) placeAny(v, places any) {
	if m.anyPlaces == nil {
		m.anyPlaces = map[uintptr]any{}
	}
	m.anyPlaces[reflect.ValueOf(v).Pointer()] = places
}

// anyPlacesOf are the places placeAny recorded for v, or nil.
func (m *Meta) anyPlacesOf(v any) any {
	if m.anyPlaces == nil {
		return nil
	}
	return m.anyPlaces[reflect.ValueOf(v).Pointer()]
}
