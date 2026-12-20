// Package table decodes with a compact generated schema: fixed-size type and
// field records in two arrays, field names in one string, fields sorted per
// struct for binary search. One small interpreter walks nodes against it.
// Three variants differ only in how they write:
//
//   - DecodeUnsafe: unsafe.Offsetof offsets from the table, typed generated
//     helpers for allocation and map inserts (no reflect).
//   - DecodeSetters: generated typed accessors; pointers travel as `any`
//     (no unsafe, no reflect).
//   - DecodeReflect: reflect for every write; the table replaces struct-info
//     discovery and field lookup.
package table

const (
	kString  = 1
	kBool    = 2
	kInt     = 3
	kInt64   = 4
	kFloat64 = 5
	kAny     = 6
	kStruct  = 7
	kPtr     = 8
	kSlice   = 9
	kMap     = 10
	kNative  = 11
)

const flagNamedKey = 1

type tdesc struct {
	kind  uint8
	flags uint8
	elem  uint16
	first uint32
	n     uint16
	size  uint32
}

type fdesc struct {
	name      uint32
	goName    uint32
	off       uint32
	fsfOff    uint32
	typ       uint16
	idx       uint16
	nameLen   uint8
	goNameLen uint8
	idxLen    uint8
	fsfLast   uint8 // index of ForceSendFields in the declaring struct
	fsf       bool
}

func (f *fdesc) nameStr() string   { return names[f.name : f.name+uint32(f.nameLen)] }
func (f *fdesc) goNameStr() string { return names[f.goName : f.goName+uint32(f.goNameLen)] }

// lookup binary-searches the struct's sorted field records. It returns the
// field index relative to t.first, or -1.
func lookup(t *tdesc, key string) int {
	lo, hi := 0, int(t.n)
	base := int(t.first)
	for lo < hi {
		mid := int(uint(lo+hi) >> 1)
		f := &fields[base+mid]
		name := names[f.name : f.name+uint32(f.nameLen)]
		if name < key {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	if lo < int(t.n) {
		f := &fields[base+lo]
		if names[f.name:f.name+uint32(f.nameLen)] == key {
			return lo
		}
	}
	return -1
}
