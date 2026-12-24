package engine

import (
	"reflect"
	"testing"

	"github.com/databricks/cli/libs/structs/structtag"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The decoder's tables are built from the Go types at run time, the meta structs and the flat schema
// by the generator: both must see the same fields. For every struct type reachable from the root, the
// table has the fields of the flat schema, with the same kinds, and one FieldMeta per field.
func TestReflTablesMatchSchema(t *testing.T) {
	seen := map[reflect.Type]bool{}
	var walk func(path string, rt *reflType, st *schemaType)
	walk = func(path string, rt *reflType, st *schemaType) {
		want := schemaKind(rt.kind)
		if rt.kind == rText {
			want = skString
		}
		require.Equal(t, want, st.kind, path)
		switch rt.kind {
		case rList, rMap:
			walk(path+"[]", rt.elem, &schemaTypes[st.ref])
		case rObj:
			if seen[rt.typ] {
				return
			}
			seen[rt.typ] = true
			info := rt.info()
			require.Len(t, info.fields, int(st.n), path)
			require.Equal(t, len(info.fields), rt.metaTyp.Field(1).Type.Len(), path)
			for i := range info.fields {
				f := &info.fields[i]
				sf := st.field(f.name)
				require.NotNil(t, sf, path+"."+f.name)
				tag := structtag.BundleTag(rt.typ.FieldByIndex(f.index).Tag.Get("bundle"))
				assert.Equal(t, tag.Internal(), sf.flags&sfInternal != 0, "internal: %s.%s", path, f.name)
				assert.Equal(t, tag.ReadOnly(), sf.flags&sfReadOnly != 0, "readonly: %s.%s", path, f.name)
				walk(path+"."+f.name, f.t, &schemaTypes[sf.typ])
			}
		default:
			// a scalar
		}
	}
	walk("", reflTypes().root, &schemaTypes[schemaRoot])
	assert.Greater(t, len(seen), 500)
}
