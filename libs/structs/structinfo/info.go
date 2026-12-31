// Package structinfo holds cached, per-type information about the configuration structs
// (field index paths, kinds, required fields, enums, ForceSendFields) so that walks visit
// only the fields that have something to do for them.
package structinfo

import (
	"reflect"
	"sync"

	"github.com/databricks/databricks-sdk-go/service/catalog"
)

type Kind uint8

const (
	KindOther Kind = iota
	KindBool
	KindInt
	KindFloat
	KindString
	KindInterface
	KindStruct
	KindPtr
	KindSlice
	KindMap
)

// Rules that a type can have something to do for, as a bit set.
const (
	RuleRequired uint8 = 1 << iota
	RuleEnum
	// RuleStrings is set for the types that contain strings (or dynamic values that can).
	RuleStrings
	numRules = 3
)

// Op is a field to visit by a walk, in the compact form the walk loop reads.
type Op struct {
	Key  string
	Elem *Type // the type of the field
	Idx  uint16
	FSF  int16 // index in Type.FSFs, or -1
	Kind Kind
	Enum bool // the field's type is an enum
	// NoOmitEmpty is set for a field without omitempty: its zero value is always sent.
	NoOmitEmpty bool
}

// Field is a JSON field of a struct, with embedded structs flattened.
type Field struct {
	Key    string
	GoName string
	// Index is the index path of the field for [FieldByIndex].
	Index    []int
	Kind     Kind
	Required bool // no omitempty
	// Hidden is set for internal and read-only fields: the validators skip them and what
	// is below them, other walks visit them.
	Hidden bool
	Typ    reflect.Type
	Type   *Type // the type of the field
	FSF    int   // index in Type.FSFs of the ForceSendFields governing the field, or -1
}

// Type is the cached information of a Go type.
type Type struct {
	Typ    reflect.Type
	Kind   Kind
	Size   uintptr
	Fields []Field
	// FSFs holds the index path of each ForceSendFields slice, referenced by Field.FSF.
	FSFs [][]int
	Elem *Type // pointer target, slice or map element
	Enum []string
	// Has is the set of rules (Rule* bits) with something to do at or below the type.
	Has uint8
	// Walk[r] lists the fields that need visiting for rule r: the field has something to
	// do itself, or the type below it has.
	Walk [numRules][]Op
	// Required lists the indices of the required Fields.
	Required []uint16
}

var (
	mu    sync.Mutex
	cache = map[reflect.Type]*Type{}
	all   []*Type
)

// For returns the information of typ, building it (and the types below it) on first use.
func For(typ reflect.Type) *Type {
	mu.Lock()
	defer mu.Unlock()
	if t, ok := cache[typ]; ok {
		return t
	}
	n := len(all)
	t := build(typ)
	finish(all[n:])
	return t
}

func kindOf(k reflect.Kind) Kind {
	switch k {
	case reflect.Bool:
		return KindBool
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return KindInt
	case reflect.Float32, reflect.Float64:
		return KindFloat
	case reflect.String:
		return KindString
	case reflect.Interface:
		return KindInterface
	case reflect.Struct:
		return KindStruct
	case reflect.Pointer:
		return KindPtr
	case reflect.Slice:
		return KindSlice
	case reflect.Map:
		return KindMap
	default:
		return KindOther
	}
}

func build(typ reflect.Type) *Type {
	if t, ok := cache[typ]; ok {
		return t
	}
	t := &Type{Typ: typ, Kind: kindOf(typ.Kind()), Size: typ.Size()}
	cache[typ] = t
	all = append(all, t)
	switch typ.Kind() {
	case reflect.Pointer, reflect.Slice, reflect.Map:
		t.Elem = build(typ.Elem())
	case reflect.String:
		t.Enum = enumValues(typ)
	case reflect.Struct:
		buildStruct(t)
	default:
	}
	return t
}

// openEnumType is an enum whose Values the platform extends before the SDK lists them
// (e.g. CREATE_SECRET), so it is not validated.
var openEnumType = reflect.TypeFor[catalog.Privilege]()

// enumValues returns the values of an enum type: a string type with a Values method
// returning a slice of the type.
func enumValues(typ reflect.Type) []string {
	if typ == openEnumType {
		return nil
	}
	m, ok := typ.MethodByName("Values")
	if !ok {
		m, ok = reflect.PointerTo(typ).MethodByName("Values")
	}
	if !ok || m.Type.NumIn() != 1 || m.Type.NumOut() != 1 {
		return nil
	}
	out := m.Type.Out(0)
	if out.Kind() != reflect.Slice || out.Elem() != typ {
		return nil
	}
	recv := reflect.New(typ)
	vals := recv.MethodByName("Values").Call(nil)[0]
	var res []string
	for i := range vals.Len() {
		res = append(res, vals.Index(i).String())
	}
	return res
}

func buildStruct(t *Type) {
	info := StructOf(t.Typ)
	t.FSFs = info.ForceSendGroups
	for _, fi := range info.List {
		sf := t.Typ.FieldByIndex(fi.Index)
		f := Field{
			Hidden:   fi.Hidden,
			Key:      fi.Key,
			GoName:   fi.GolangName,
			Index:    fi.Index,
			Kind:     kindOf(sf.Type.Kind()),
			Required: fi.ForceEmpty,
			Typ:      sf.Type,
			FSF:      fi.ForceSendGroup,
		}
		f.Type = build(sf.Type)
		t.Fields = append(t.Fields, f)
	}
}

// finish computes the rule sets and walk lists of the new types ts to a fixpoint (types
// can be recursive).
func finish(ts []*Type) {
	own := func(t *Type, f *Field) uint8 {
		var r uint8
		if f.Required {
			r |= RuleRequired
		}
		if f.Type.Enum != nil {
			r |= RuleEnum
		}
		return r
	}
	for changed := true; changed; {
		changed = false
		for _, t := range ts {
			has := t.Has
			switch t.Kind {
			case KindStruct:
				for i := range t.Fields {
					f := &t.Fields[i]
					if f.Hidden {
						has |= f.Type.Has & RuleStrings
						continue
					}
					has |= own(t, f) | f.Type.Has
				}
			case KindPtr, KindSlice, KindMap:
				has |= t.Elem.Has
			case KindString:
				has |= RuleStrings
				if t.Enum != nil {
					has |= RuleEnum
				}
			case KindInterface:
				has |= RuleStrings
			default:
			}
			if t.Kind == KindStruct && IsSDKNativeType(t.Typ) {
				// Represented as a string in the configuration: nothing to visit inside.
				has &^= RuleStrings
			}
			if has != t.Has {
				t.Has = has
				changed = true
			}
		}
	}
	for _, t := range ts {
		if t.Kind != KindStruct {
			continue
		}
		for i := range t.Fields {
			f := &t.Fields[i]
			if f.Required && !f.Hidden {
				t.Required = append(t.Required, uint16(i))
			}
			for r := range numRules {
				bit := uint8(1) << r
				if f.Hidden && bit != RuleStrings {
					continue
				}
				if f.Type.Has&bit != 0 {
					t.Walk[r] = append(t.Walk[r], Op{
						Key: f.Key, NoOmitEmpty: f.Required,
						Elem: f.Type, Idx: uint16(i), FSF: int16(f.FSF),
						Kind: f.Kind, Enum: f.Type.Enum != nil,
					})
				}
			}
		}
	}
}

// Forced reports whether the Go field name of f is listed in the ForceSendFields that
// governs f, in the struct value v of type t.
func (t *Type) Forced(v reflect.Value, f *Field) bool {
	if f.FSF < 0 {
		return false
	}
	fsf := FieldByIndex(v, t.FSFs[f.FSF])
	if !fsf.IsValid() {
		return false
	}
	for i := range fsf.Len() {
		if fsf.Index(i).String() == f.GoName {
			return true
		}
	}
	return false
}
