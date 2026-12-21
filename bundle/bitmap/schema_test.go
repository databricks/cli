package bitmap

import (
	"bytes"
	"os"
	"reflect"
	"testing"

	"github.com/databricks/cli/libs/dyn"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMergeAppendOnly(t *testing.T) {
	old := []string{"a", "b", "c"}
	// fresh drops "b" (removed field) and adds "d" and "e".
	fresh := []string{"a", "c", "d", "e"}

	merged, added := Merge(old, fresh, nil)

	// Removed fields stay to keep bit positions stable; new ones are appended.
	assert.Equal(t, []string{"a", "b", "c", "d", "e"}, merged)
	assert.Equal(t, []string{"d", "e"}, added)
}

func TestMergeNoChange(t *testing.T) {
	old := []string{"a", "b"}
	merged, added := Merge(old, []string{"a", "b"}, nil)
	assert.Equal(t, old, merged)
	assert.Empty(t, added)
}

func TestParseSchema(t *testing.T) {
	assert.Equal(t, []string{"variables", "bundle.name"}, parseSchema([]byte("variables\nbundle.name\n")))

	// Blank lines (leading, internal, trailing) are dropped so they can never
	// shift bit indices in the append-only schema.
	assert.Equal(t, []string{"variables", "bundle.name"}, parseSchema([]byte("\nvariables\n\nbundle.name\n\n")))
	assert.Empty(t, parseSchema([]byte("")))
	assert.Empty(t, parseSchema([]byte("\n\n")))
}

// The databricks-bundles decoder ships its own copy of the schema. A stale copy
// still decodes every bit it has, so only a byte comparison catches it.
func TestPythonSchemaMatchesEmbedded(t *testing.T) {
	python, err := os.ReadFile("../../python/databricks/bundles/_bitmap/schema.deflate")
	require.NoError(t, err)
	assert.True(t, bytes.Equal(schemaDeflate, python), "python/databricks/bundles/_bitmap/schema.deflate differs from bundle/bitmap/schema.deflate; run 'task generate-bitmap-schema'")
}

func TestCheckAppendOnly(t *testing.T) {
	assert.NoError(t, CheckAppendOnly([]string{"a", "b"}, []string{"a", "b"}, nil))
	assert.NoError(t, CheckAppendOnly([]string{"a", "b"}, []string{"a", "b", "c"}, nil))
	assert.NoError(t, CheckAppendOnly(nil, []string{"a"}, nil))
	assert.ErrorContains(t, CheckAppendOnly([]string{"a", "b"}, []string{"b", "a"}, nil), `bit 0 is "a" in the base schema but "b" now`)
	assert.ErrorContains(t, CheckAppendOnly([]string{"a", "b"}, []string{"a", "c", "b"}, nil), `bit 1 is "b"`)
	assert.ErrorContains(t, CheckAppendOnly([]string{"a", "b"}, []string{"a"}, nil), "fewer than the 2")
}

func TestDecompressSchemaRoundTrip(t *testing.T) {
	compressed, err := CompressSchema([]byte("a\nb\n"))
	require.NoError(t, err)
	schema, err := DecompressSchema(compressed)
	require.NoError(t, err)
	assert.Equal(t, []string{"a", "b"}, schema)
}

func TestMergeRenamed(t *testing.T) {
	old := []string{"a", "b_old", "c"}
	fresh := []string{"a", "b", "c", "d"}

	merged, added := Merge(old, fresh, map[string]string{"b": "b_old"})

	// The renamed field takes its predecessor's bit instead of a new one.
	assert.Equal(t, []string{"a", "b", "c", "d"}, merged)
	assert.Equal(t, []string{"d"}, added)
}

func TestCheckAppendOnlyRenamed(t *testing.T) {
	renames := map[string]string{"b": "b_old"}
	assert.NoError(t, CheckAppendOnly([]string{"a", "b_old"}, []string{"a", "b"}, renames))
	assert.ErrorContains(t, CheckAppendOnly([]string{"a", "b_old"}, []string{"a", "b"}, nil), `bit 1 is "b_old"`)
	// A rename only covers its own predecessor's bit.
	assert.ErrorContains(t, CheckAppendOnly([]string{"x", "b_old"}, []string{"b", "b_old"}, renames), `bit 0 is "x"`)
}

func TestWalkTypePathsRenamedFrom(t *testing.T) {
	type item struct {
		Image string `json:"image,omitempty" bitmap:"renamed_from=image_content"`
		On    bool   `json:"on,omitempty" bitmap:"renamed_from=enabled"`
	}
	type root struct {
		Items map[string]item `json:"items,omitempty"`
		One   item            `json:"one"`
	}

	_, renames, err := walkTypePaths(reflect.TypeFor[root](), "", nil)
	require.NoError(t, err)
	assert.Equal(t, map[string]string{
		"items.*.image":    "items.*.image_content",
		"items.*.on":       "items.*.enabled",
		"items.*.on=true":  "items.*.enabled=true",
		"items.*.on=false": "items.*.enabled=false",
		"one.image":        "one.image_content",
		"one.on":           "one.enabled",
		"one.on=true":      "one.enabled=true",
		"one.on=false":     "one.enabled=false",
	}, renames)
}

func TestWalkTypePathsBadBitmapTag(t *testing.T) {
	type root struct {
		Image string `json:"image" bitmap:"4267"`
	}
	_, _, err := walkTypePaths(reflect.TypeFor[root](), "", nil)
	assert.ErrorContains(t, err, `image: unsupported bitmap tag "4267", want renamed_from=<old json name>`)
}

// BenchmarkNewEmbeddedBuilder measures what every bundle load pays to create
// its Builder.
func BenchmarkNewEmbeddedBuilder(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		NewEmbeddedBuilder()
	}
}

// Builders share the embedded index, but each has its own bits.
func TestNewEmbeddedBuilderIsIndependent(t *testing.T) {
	marked := NewEmbeddedBuilder()
	marked.Mark(dyn.V(map[string]dyn.Value{"bundle": dyn.V(map[string]dyn.Value{"name": dyn.V("x")})}))
	got, err := NewEmbeddedBuilder().Bits(struct{}{})
	require.NoError(t, err)
	assert.Equal(t, make([]bool, len(EmbeddedSchema())), got)

	bits, err := marked.Bits(struct{}{})
	require.NoError(t, err)
	assert.Equal(t, []string{"bundle", "bundle.name"}, setPaths(EmbeddedSchema(), bits))
}
