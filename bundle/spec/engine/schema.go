package engine

// The flat schema (gen_schema.go) is the shape of the config tree as arrays of fixed-size records:
// the check of a file and the merge of the files (stream_check.go, stream_merge.go) follow indices,
// with no reflection, no map and nothing built at start.

// schemaKind is the kind of a type record.
type schemaKind uint8

const (
	skString schemaKind = iota
	skBool
	skInt
	skFloat
	skAny
	skObj
	skList
	skMap
)

// Flags of a type record.
const (
	// stNullEntry is a map of pointers to structs: an entry written as null is kept as a nil entry.
	stNullEntry uint8 = 1 << iota
	// stShorthand is the map of the target variables: an entry is read through the shorthand rule.
	stShorthand
)

// schemaType is one type: a scalar kind; a struct, whose n fields start at ref in schemaFields;
// or a list or a map, whose elements have the type at ref in schemaTypes.
type schemaType struct {
	kind  schemaKind
	flags uint8
	n     uint16
	ref   uint32
}

// Merge classes of a list field (spec §4).
const (
	scAppend uint8 = iota
	scSet
	scKeyed
)

// Flags of a field record.
const (
	sfOmitEmpty uint8 = 1 << iota
	// sfForceSend is an omitempty scalar of a struct with ForceSendFields: a written zero is kept.
	sfForceSend
	// sfInternal and sfReadOnly are the options of the field's bundle tag: a field the CLI sets
	// itself (spec: schema(p).internal), and one the configuration does not set (schema(p).readonly).
	sfInternal
	sfReadOnly
)

// schemaField is one field of a struct. name and key are offset<<8 | length into schemaNames; key
// is the key field of the elements of a keyed list.
type schemaField struct {
	name  uint32
	typ   uint16
	class uint8
	flags uint8
	key   uint32
}

// schemaName is the name a record refers to.
func schemaName(ref uint32) string {
	return schemaNames[ref>>8 : ref>>8+ref&0xff]
}

// field finds the field of a struct type by its key, or nil: a binary search of the type's range.
func (t *schemaType) field(key string) *schemaField {
	lo, hi := int(t.ref), int(t.ref)+int(t.n)
	for lo < hi {
		mid := int(uint(lo+hi) >> 1)
		if schemaName(schemaFields[mid].name) < key {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	if lo < int(t.ref)+int(t.n) && schemaName(schemaFields[lo].name) == key {
		return &schemaFields[lo]
	}
	return nil
}
