package typefp

import (
	"encoding/json"
	"encoding/json/jsontext"
	"fmt"
	"math/big"
	"net/netip"
	"reflect"
	"strings"
	"testing"
	"time"
	"unsafe"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func describe(t *testing.T, typ reflect.Type) string {
	var b strings.Builder
	require.NoError(t, (&walker{out: &b, seen: map[visitKey]int{}}).walk(typ), typ)
	return b.String()
}

func hashOf(t *testing.T, typ reflect.Type) string {
	r := Of(typ)
	require.NoError(t, r.Err, typ)
	return r.Hash
}

func typeOf[T any]() reflect.Type { return reflect.TypeFor[T]() }

type (
	fpA struct {
		X int `json:"x"`
	}
	fpB struct {
		X int `json:"x"`
	}
	fpRenamedTag struct {
		X int `json:"y"`
	}
	fpRenamed struct {
		Y int `json:"x"`
	}
	fpOmitEmpty struct {
		X int `json:"x,omitempty"`
	}
	fpQuoted struct {
		X int `json:"x,string"`
	}
	fpPtrField struct {
		X *int `json:"x"`
	}
	fpAdded struct {
		X int `json:"x"`
		Y int `json:"y"`
	}
	fpIgnored struct {
		X int      `json:"x"`
		Y int      `json:"-"`
		y int      //nolint:unused // unexported fields are not serialized
		C chan int `json:"-"`
	}
	fpOrderAB struct {
		A int
		B string
	}
	fpOrderBA struct {
		B string
		A int
	}
	fpInner  struct{ A, B int }
	fpInner2 struct{ A, B string }
	fpOuter  struct {
		fpInner
		C int
	}
	fpOuter2 struct {
		fpInner2
		C int
	}
	fpOuterPtr struct {
		*fpInner
		C int
	}
	fpNamedInner struct {
		Inner fpInner
		C     int
	}
	fpMyInt              int //nolint:unused // only embedded below
	fpEmbedUnexportedInt struct {
		fpMyInt //nolint:unused // embedded unexported non-structs are not serialized
		C       int
	}
	fpPlainC         struct{ C int }
	fpNode           struct{ Next *fpNode }
	fpNode2          struct{ Next *fpNode2 }
	fpHolder         struct{ N fpNode }
	fpTree           struct{ Children []fpTree }
	fpMutualA        struct{ B *fpMutualB }
	fpMutualB        struct{ A *fpMutualA }
	fpMapCycle       struct{ M map[string]fpMapCycle }
	fpGeneric[T any] struct{ V T }

	fpCustom          struct{ A int }
	fpCustomOther     struct{ A int }
	fpUnmarshalerPtr  struct{ A int }
	fpMarshalerTo     struct{ A int }
	fpUnmarshalerFrom struct{ A int }
	fpTextUnmarshaler struct{ A int }
	fpAppender        struct{ A int }
	fpLevel           int
	fpCustomChan      struct {
		C chan int
		X int
	}
	fpEmbedsTime struct {
		time.Time
		X int
	}
	fpIface interface{ M() }
)

func (fpCustom) MarshalJSON() ([]byte, error)                        { return []byte(`1`), nil }
func (fpCustomOther) MarshalJSON() ([]byte, error)                   { return []byte(`1`), nil }
func (*fpUnmarshalerPtr) UnmarshalJSON([]byte) error                 { return nil }
func (fpMarshalerTo) MarshalJSONTo(enc *jsontext.Encoder) error      { return enc.WriteToken(jsontext.Null) }
func (*fpUnmarshalerFrom) UnmarshalJSONFrom(*jsontext.Decoder) error { return nil }
func (*fpTextUnmarshaler) UnmarshalText([]byte) error                { return nil }
func (fpAppender) AppendText(b []byte) ([]byte, error)               { return b, nil }
func (fpLevel) MarshalText() ([]byte, error)                         { return []byte("level"), nil }
func (fpCustomChan) MarshalJSON() ([]byte, error)                    { return []byte(`{}`), nil }

func TestDescriptors(t *testing.T) {
	for _, typ := range []reflect.Type{
		typeOf[bool](), typeOf[string](), typeOf[float32](), typeOf[float64](), typeOf[int](), typeOf[int8](),
		typeOf[int16](), typeOf[int32](), typeOf[int64](), typeOf[uint](), typeOf[uint8](), typeOf[uint16](),
		typeOf[uint32](), typeOf[uint64](), typeOf[uintptr](),
	} {
		assert.Equal(t, typ.Kind().String(), describe(t, typ))
	}
	pkg := typeOf[fpA]().PkgPath() + "."
	for typ, want := range map[reflect.Type]string{
		typeOf[**int]():                "ptr(ptr(int))",
		typeOf[[]byte]():               "slice(uint8)",
		typeOf[[2][3]string]():         "array[2](array[3](string))",
		typeOf[map[int64][]bool]():     "map[int64](slice(bool))",
		typeOf[struct{}]():             "struct{}",
		typeOf[fpOmitEmpty]():          `struct{"X" "x,omitempty":int;}`,
		typeOf[fpIgnored]():            `struct{"X" "x":int;}`,
		typeOf[fpOuter]():              `struct{"fpInner" "" embedded:struct{"A" "":int;"B" "":int;};"C" "":int;}`,
		typeOf[fpOuterPtr]():           `struct{"fpInner" "" embedded:ptr(struct{"A" "":int;"B" "":int;});"C" "":int;}`,
		typeOf[fpEmbedUnexportedInt](): `struct{"C" "":int;}`,
		// Cycles and shared composite subgraphs use pre-order first-visit ref:N IDs.
		typeOf[fpNode]():     `struct{"Next" "":ptr(ref:0);}`,
		typeOf[*fpNode]():    `ptr(struct{"Next" "":ref:0;})`,
		typeOf[fpHolder]():   `struct{"N" "":struct{"Next" "":ptr(ref:1);};}`,
		typeOf[fpTree]():     `struct{"Children" "":slice(ref:0);}`,
		typeOf[fpMutualA]():  `struct{"B" "":ptr(struct{"A" "":ptr(ref:0);});}`,
		typeOf[fpMapCycle](): `struct{"M" "":map[string](ref:0);}`,
		typeOf[struct {
			Dash int `json:"-,"` //nolint:staticcheck // intentionally testing json:"-," (field literally named "-")
		}](): `struct{"Dash" "-,":int;}`,
		// Custom marshalers hash their qualified name and, leniently, their fields.
		typeOf[fpCustom]():           "custom:" + pkg + `fpCustom(struct{"A" "":int;})`,
		typeOf[*fpCustom]():          "ptr(custom:" + pkg + `fpCustom(struct{"A" "":int;}))`,
		typeOf[fpUnmarshalerPtr]():   "custom:" + pkg + `fpUnmarshalerPtr(struct{"A" "":int;})`,
		typeOf[fpMarshalerTo]():      "custom:" + pkg + `fpMarshalerTo(struct{"A" "":int;})`,
		typeOf[fpUnmarshalerFrom]():  "custom:" + pkg + `fpUnmarshalerFrom(struct{"A" "":int;})`,
		typeOf[fpTextUnmarshaler]():  "custom:" + pkg + `fpTextUnmarshaler(struct{"A" "":int;})`,
		typeOf[fpAppender]():         "custom:" + pkg + `fpAppender(struct{"A" "":int;})`,
		typeOf[fpCustomChan]():       "custom:" + pkg + `fpCustomChan(struct{"C" "":unsupported:chan;"X" "":int;})`,
		typeOf[fpEmbedsTime]():       "custom:" + pkg + `fpEmbedsTime(struct{"Time" "" embedded:custom:time.Time(struct{});"X" "":int;})`,
		typeOf[map[fpLevel]int]():    "map[custom:" + pkg + "fpLevel(int)](int)",
		typeOf[map[fpAppender]int](): "map[custom:" + pkg + `fpAppender(struct{"A" "":int;})](int)`,
		typeOf[map[netip.Addr]int](): "map[custom:net/netip.Addr(struct{})](int)",
		typeOf[time.Time]():          "custom:time.Time(struct{})",
		typeOf[netip.Addr]():         "custom:net/netip.Addr(struct{})",
		typeOf[*big.Int]():           "ptr(custom:math/big.Int(struct{}))",
		typeOf[jsontext.Value]():     "custom:encoding/json/jsontext.Value(slice(uint8))",
	} {
		assert.Equal(t, want, describe(t, typ), typ)
		assert.False(t, Of(typ).Opaque, typ)
	}
	assert.True(t, strings.HasPrefix(describe(t, typeOf[json.RawMessage]()), "custom:encoding/json"))
}

func TestInterfacesAreOpaque(t *testing.T) {
	for typ, want := range map[reflect.Type]string{
		typeOf[any]():               "iface:any",
		typeOf[error]():             "iface:error",
		typeOf[fmt.Stringer]():      "iface:fmt.Stringer",
		typeOf[fpIface]():           "iface:" + typeOf[fpIface]().PkgPath() + ".fpIface",
		typeOf[interface{ M() }]():  "iface:interface { M() }",
		typeOf[fpGeneric[any]]():    `struct{"V" "":iface:any;}`,
		typeOf[map[string][]*any](): "map[string](slice(ptr(iface:any)))",
	} {
		r := Of(typ)
		assert.Len(t, r.Hash, 64, typ)
		assert.True(t, r.Opaque, typ)
		assert.Equal(t, want, describe(t, typ))
	}
}

func TestDistinguishesStructure(t *testing.T) {
	for _, group := range [][]reflect.Type{
		{typeOf[int](), typeOf[*int](), typeOf[[]int](), typeOf[[1]int](), typeOf[map[string]int]()},
		{typeOf[[]byte](), typeOf[[4]byte](), typeOf[string]()},
		{
			typeOf[fpA](), typeOf[fpRenamedTag](), typeOf[fpRenamed](), typeOf[fpAdded](), typeOf[fpOmitEmpty](),
			typeOf[fpQuoted](), typeOf[fpPtrField](), typeOf[struct{}](),
		},
		{typeOf[fpOrderAB](), typeOf[fpOrderBA]()},
		{typeOf[fpOuter](), typeOf[fpOuter2](), typeOf[fpNamedInner]()},
		{typeOf[fpGeneric[int]](), typeOf[fpGeneric[string]]()},
		{typeOf[fpHolder](), typeOf[fpNode]()},
		{typeOf[fpCustom](), typeOf[fpCustomOther](), typeOf[fpMarshalerTo](), typeOf[fpAppender](), typeOf[fpInner]()},
	} {
		seen := map[string]reflect.Type{}
		for _, typ := range group {
			h := hashOf(t, typ)
			assert.NotContains(t, seen, h, "%s shares a fingerprint with %s", typ, seen[h])
			seen[h] = typ
		}
	}
}

func TestIgnoresWhatJSONIgnores(t *testing.T) {
	for _, pair := range [][2]reflect.Type{
		{typeOf[fpA](), typeOf[fpB]()},
		{typeOf[fpNode](), typeOf[fpNode2]()},
		{typeOf[fpA](), typeOf[fpIgnored]()},
		{typeOf[fpEmbedUnexportedInt](), typeOf[fpPlainC]()},
	} {
		assert.Equal(t, hashOf(t, pair[0]), hashOf(t, pair[1]), "%s vs %s", pair[0], pair[1])
	}
}

func TestUnsupported(t *testing.T) {
	for _, typ := range []reflect.Type{
		typeOf[chan int](),
		typeOf[func()](),
		typeOf[complex128](),
		typeOf[unsafe.Pointer](),
		typeOf[struct{ C chan int }](),
		typeOf[[]chan int](),
		typeOf[*func()](),
		typeOf[[2]complex64](),
		typeOf[map[bool]int](),
		typeOf[map[float64]int](),
		typeOf[map[fpA]int](),
		typeOf[map[string]complex128](),
		// Lenient mode from a custom-marshaler sibling must not leak to later fields.
		typeOf[struct {
			When time.Time
			Bad  chan int
		}](),
	} {
		r := Of(typ)
		require.ErrorIs(t, r.Err, ErrUnsupportedType, typ)
		assert.Empty(t, r.Hash, typ)
	}
}

func TestDiamondGraphIsLinear(t *testing.T) {
	// A 20-level binary diamond has 2^20 paths; first-visit ref:N keeps the walk
	// linear in the number of distinct types.
	type (
		d20 struct{ X int }
		d19 struct{ A, B d20 }
		d18 struct{ A, B d19 }
		d17 struct{ A, B d18 }
		d16 struct{ A, B d17 }
		d15 struct{ A, B d16 }
		d14 struct{ A, B d15 }
		d13 struct{ A, B d14 }
		d12 struct{ A, B d13 }
		d11 struct{ A, B d12 }
		d10 struct{ A, B d11 }
		d09 struct{ A, B d10 }
		d08 struct{ A, B d09 }
		d07 struct{ A, B d08 }
		d06 struct{ A, B d07 }
		d05 struct{ A, B d06 }
		d04 struct{ A, B d05 }
		d03 struct{ A, B d04 }
		d02 struct{ A, B d03 }
		d01 struct{ A, B d02 }
		d00 struct{ A, B d01 }
	)
	start := time.Now()
	r := Of(typeOf[d00]())
	require.NoError(t, r.Err)
	assert.Len(t, r.Hash, 64)
	assert.Less(t, time.Since(start), time.Second)
}

func TestMemoized(t *testing.T) {
	typ := typeOf[fpGeneric[fpNode]]()
	cache.Delete(typ)
	h := hashOf(t, typ)
	cached, ok := cache.Load(typ)
	require.True(t, ok)
	assert.Equal(t, h, cached.(Result).Hash)
	assert.Equal(t, h, hashOf(t, typ))
}
