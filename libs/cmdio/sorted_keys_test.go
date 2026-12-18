package cmdio

import (
	"bytes"
	"testing"

	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/databricks-sdk-go/listing"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// protoOrdered writes its JSON keys in another order than sorted, as an sdk-go message
// does.
type protoOrdered struct {
	Name string
}

func (v protoOrdered) MarshalJSON() ([]byte, error) {
	return []byte(
		`{"name":"` + v.Name + `","id":18000000000000000123,"spec":{"z":1.50,"a":"<b>"}}`,
	), nil
}

const sortedJSON = `{
  "id": 18000000000000000123,
  "name": "a",
  "spec": {
    "a": "\u003cb\u003e",
    "z": 1.50
  }
}`

const protoOrderedJSON = `{
  "name": "a",
  "id": 18000000000000000123,
  "spec": {
    "z": 1.50,
    "a": "\u003cb\u003e"
  }
}`

func TestRenderWithSortedKeys(t *testing.T) {
	var out bytes.Buffer
	c := NewTestIOWith(nil, &out, &out, TestOptions{})
	c.outputFormat = flags.OutputJSON
	ctx := InContext(t.Context(), c)
	require.NoError(t, Render(WithSortedKeys(ctx), protoOrdered{Name: "a"}))
	assert.Equal(t, sortedJSON+"\n", out.String())

	out.Reset()
	require.NoError(t, Render(ctx, protoOrdered{Name: "a"}))
	assert.Equal(t, protoOrderedJSON+"\n", out.String())
}

func TestRenderIteratorWithSortedKeys(t *testing.T) {
	var out bytes.Buffer
	c := NewTestIOWith(nil, &out, &out, TestOptions{})
	c.outputFormat = flags.OutputJSON
	ctx := InContext(t.Context(), c)
	items := listing.SliceIterator[protoOrdered]{{Name: "a"}}
	require.NoError(t, RenderIterator[protoOrdered](WithSortedKeys(ctx), &items))
	want := "[\n  " + string(
		bytes.ReplaceAll([]byte(sortedJSON), []byte("\n"), []byte("\n  ")),
	) + "\n]\n"
	assert.Equal(t, want, out.String())
}

func TestRenderWithSortedKeysKeepsTemplates(t *testing.T) {
	var out bytes.Buffer
	c := NewTestIOWith(nil, &out, &out, TestOptions{})
	c.template = "{{.Name}}"
	ctx := InContext(t.Context(), c)
	require.NoError(t, Render(WithSortedKeys(ctx), protoOrdered{Name: "a"}))
	assert.Equal(t, "a", out.String())
}
