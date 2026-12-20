package yamlutil

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v4"
)

type inner struct {
	Name  string `json:"name,omitempty"`
	Count int    `json:"count,omitempty"`

	ForceSendFields []string `json:"-"`
}

type embedded struct {
	Shadowed string `json:"name,omitempty"`
	Extra    string `json:"extra,omitempty"`
}

type outer struct {
	embedded

	Name     string            `json:"name,omitempty"`
	Enabled  bool              `json:"enabled,omitempty"`
	Ratio    float64           `json:"ratio,omitempty"`
	Ptr      *inner            `json:"ptr,omitempty"`
	Value    inner             `json:"value,omitempty"`
	List     []inner           `json:"list,omitempty"`
	Tags     map[string]string `json:"tags,omitempty"`
	Any      any               `json:"any,omitempty"`
	Ignored  string            `json:"-"`
	Untagged string

	ForceSendFields []string `json:"-"`
}

func encode(t *testing.T, s Saver, n *yaml.Node) string {
	var buf bytes.Buffer
	require.NoError(t, s.Encode(&buf, n))
	return buf.String()
}

func TestFromTypedSkipsZeroFields(t *testing.T) {
	n, err := FromTyped(outer{Name: "x", Ignored: "i", Untagged: "u"})
	require.NoError(t, err)
	assert.Equal(t, "name: x\n", encode(t, Saver{}, n))

	n, err = FromTyped(outer{})
	require.NoError(t, err)
	assert.Nil(t, n)

	// A non-nil pointer is set, even to an empty struct.
	n, err = FromTyped(&outer{})
	require.NoError(t, err)
	assert.Equal(t, "{}\n", encode(t, Saver{}, n))
}

func TestFromTypedForceSendFields(t *testing.T) {
	n, err := FromTyped(outer{
		Ptr:             &inner{ForceSendFields: []string{"Count"}},
		ForceSendFields: []string{"Enabled", "Name", "Ptr"},
	})
	require.NoError(t, err)
	assert.Equal(t, "name: \"\"\nenabled: false\nptr:\n  count: 0\n", encode(t, Saver{}, n))
}

func TestFromTypedContainers(t *testing.T) {
	n, err := FromTyped(outer{
		embedded: embedded{Shadowed: "hidden", Extra: "e"},
		Ptr:      &inner{},
		Value:    inner{Name: "v"},
		List:     []inner{{}, {Count: 1}},
		Tags:     map[string]string{"b": "", "a": "1"},
		Any:      map[string]any{"k": []any{1, 1.5, nil, true}},
		Ratio:    2,
	})
	require.NoError(t, err)
	assert.Equal(t, `ratio: 2
ptr: {}
value:
  name: v
list:
  - {}
  - count: 1
tags:
  a: "1"
  b: ""
any:
  k:
    - 1
    - 1.5
    - null
    - true
extra: e
`, encode(t, Saver{}, n))

	n, err = FromTyped(outer{List: []inner{}, Tags: map[string]string{}})
	require.NoError(t, err)
	assert.Equal(t, "list: []\ntags: {}\n", encode(t, Saver{}, n))
}

func TestFromTypedUnsupportedType(t *testing.T) {
	_, err := FromTyped(map[string]any{"k": uint(1)})
	assert.EqualError(t, err, "unsupported type: uint")
}

func TestFromStructOrder(t *testing.T) {
	dst := Mapping()
	Set(dst, "list", Sequence(String("by hand")))
	Set(dst, "zz", String("by hand, not a field"))

	n, err := FromStruct(outer{
		Name:    "x",
		Enabled: true,
		Ratio:   1,
		List:    []inner{{Name: "from struct"}},
		Value:   inner{Name: "v", Count: 2},
		Tags:    map[string]string{"b": "2", "a": "1"},
	}, []string{"tags", "list", "name"}, []string{"ratio"}, dst)
	require.NoError(t, err)
	assert.Same(t, dst, n)
	assert.Equal(t, `tags:
  a: "1"
  b: "2"
list:
  - by hand
name: x
zz: by hand, not a field
enabled: true
value:
  count: 2
  name: v
`, encode(t, Saver{}, n))
}

func TestFromStructEmpty(t *testing.T) {
	_, err := FromStruct(outer{}, nil, nil, Mapping())
	assert.EqualError(t, err, "expected map, got nil")
}

func TestSaverStyles(t *testing.T) {
	tags := Mapping()
	Set(tags, "key", String("value"))
	Set(tags, "n", Int(1))
	root := Mapping()
	Set(root, "tags", tags)
	Set(root, "plain", String("value"))
	Set(root, "items", Sequence(String("true"), String("12"), String("0x1f"), String("1e3"), String(""), String("text"), Bool(true), Int(12), Float(1.5), Null()))

	out := encode(t, Saver{Styles: map[string]yaml.Style{"tags": yaml.DoubleQuotedStyle}}, root)
	assert.Equal(t, `tags:
  "key": "value"
  "n": "1"
plain: value
items:
  - "true"
  - "12"
  - "0x1f"
  - "1e3"
  - ""
  - text
  - true
  - 12
  - 1.5
  - null
`, out)

	// The tree itself still decodes to the values it was built from.
	var got map[string]any
	require.NoError(t, root.Decode(&got))
	assert.Equal(t, map[string]any{"key": "value", "n": 1}, got["tags"])
}

func TestSetGet(t *testing.T) {
	m := Mapping()
	Set(m, "a", String("1"))
	Set(m, "b", nil)
	Set(m, "c", String("3"))
	Set(m, "a", String("replaced"))
	assert.Equal(t, "replaced", Get(m, "a").Value)
	assert.Nil(t, Get(m, "b"))
	assert.Equal(t, "a: replaced\nc: \"3\"\n", encode(t, Saver{}, m))
}

func TestSaverSave(t *testing.T) {
	dir := t.TempDir()
	filename := filepath.Join(dir, "nested", "out.yml")
	root := Mapping()
	Set(root, "a", String("b"))

	require.NoError(t, Saver{}.Save(root, filename, false))
	data, err := os.ReadFile(filename)
	require.NoError(t, err)
	assert.Equal(t, "a: b\n", string(data))

	err = Saver{}.Save(root, filename, false)
	assert.EqualError(t, err, filename+" already exists. Use --force to overwrite")
	require.NoError(t, Saver{}.Save(root, filename, true))

	err = Saver{}.Save(root, dir, true)
	assert.EqualError(t, err, dir+" is a directory")
}
