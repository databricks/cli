package engine

import (
	"reflect"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestFieldMetaHoldsAPlaceInItsBits(t *testing.T) {
	assert.Equal(t, uintptr(8), reflect.TypeFor[FieldMeta]().Size())
	m := &Meta{}
	pos := Pos{File: 4095, Line: 1<<23 - 1, Col: 1<<22 - 1}
	fm := placed(m, pos, Null)
	assert.Equal(t, pos, fm.Pos(m))
	assert.Equal(t, Null, fm.Pres())
	assert.Equal(t, inWorking, fm.In())
	assert.Zero(t, fm.Ref(m))
	assert.False(t, fm.hasRef())
	fm.setIn(inList)
	fm.setPres(Set)
	assert.Equal(t, pos, fm.Pos(m))
	assert.Equal(t, inList, fm.In())
	assert.Equal(t, Set, fm.Pres())
	assert.Empty(t, m.side, "nothing went to the side table")

	assert.Equal(t, Pos{}, FieldMeta{}.Pos(nil))
	assert.Equal(t, Absent, FieldMeta{}.Pres())
	assert.Equal(t, Set, metaSet.Pres())
}

func TestFieldMetaKeepsWhatDoesNotFitInTheSideTable(t *testing.T) {
	m := &Meta{}
	for _, pos := range []Pos{
		{File: 4096, Line: 1, Col: 1},
		{File: 1, Line: 1 << 23, Col: 1},
		{File: 1, Line: 1, Col: 1 << 23},
		{File: 1 << 30, Line: 1 << 30, Col: 1 << 30},
	} {
		fm := placed(m, pos, Set)
		assert.Equal(t, pos, fm.Pos(m))
		assert.Equal(t, Set, fm.Pres())
		assert.False(t, fm.hasRef())
	}
	assert.Len(t, m.side, 4)

	// a reference goes to the side table with the place, and comes back out of it
	pos := Pos{File: 2, Line: 3, Col: 4}
	fm := placed(m, pos, Set)
	fm.setRef(m, 7)
	assert.True(t, fm.hasRef())
	assert.Equal(t, int32(7), fm.Ref(m))
	assert.Equal(t, pos, fm.Pos(m))
	assert.Equal(t, Set, fm.Pres())

	// a copy does not follow a later write of the field it was copied from
	copied := fm
	fm.setRef(m, 9)
	fm.setPos(m, Pos{File: 1, Line: 1, Col: 1})
	assert.Equal(t, int32(7), copied.Ref(m))
	assert.Equal(t, pos, copied.Pos(m))
	assert.Equal(t, int32(9), fm.Ref(m))

	fm.setIn(inText)
	fm.wrote(m)
	assert.Equal(t, int32(9), fm.Ref(m), "a kept input stays when a rule writes the field")
	assert.Equal(t, Pos{}, fm.Pos(m))
	assert.Equal(t, Pos{File: 1, Line: 1, Col: 1}, fm.At(m), "the field is still reported where it was written")
	copied.wrote(m)
	assert.Zero(t, copied.Ref(m), "a pending reference goes when a rule writes the field")
	assert.Equal(t, Pos{}, copied.Pos(m))
	assert.Equal(t, pos, copied.At(m))
	assert.Equal(t, Set, copied.Pres())
	assert.Equal(t, inWorking, copied.In())
}

// A field with a kept input is in the side table. A rule may write it any number of times: the
// table gets one entry for the place the first write clears, and no more.
func TestSideTableIsBoundedByTheFields(t *testing.T) {
	m := &Meta{Refs: []string{""}}
	fields := make([]FieldMeta, 50)
	for i := range fields {
		fields[i] = placed(m, Pos{File: 1, Line: int32(i + 1), Col: 1}, Set)
		m.keepText(&fields[i], "as written")
	}
	for range 1000 {
		for i := range fields {
			fields[i].wrote(m)
			m.keepText(&fields[i], "ignored: the input is kept once")
			fields[i].place(m, Pos{}, Set)
		}
	}
	assert.LessOrEqual(t, len(m.side), 3*len(fields))
	assert.Len(t, m.Refs, 1+len(fields))
	for i := range fields {
		assert.Equal(t, "as written", m.inputText(&fields[i]))
		assert.Equal(t, Pos{}, fields[i].Pos(m))
	}
}
