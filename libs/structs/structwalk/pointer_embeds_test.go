package structwalk_test

import (
	"reflect"
	"testing"

	"github.com/databricks/cli/libs/structs/structwalk"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// PointerEmbedInner is exported because WalkType skips unexported fields, so PointerEmbeds misses
// an embedded *unexported struct, though encoding/json promotes its fields on Marshal (and
// Unmarshal into it fails).
type PointerEmbedInner struct {
	Name string `json:"name"`
}

type PointerEmbedOuter struct {
	*PointerEmbedInner
	Nested struct {
		*PointerEmbedInner
	} `json:"nested"`
	// A json name makes it a nested object, not a flattened embed.
	*PointerEmbedNamed `json:"named"`
	// Embedded by value: always reachable.
	PointerEmbedByValue
	// Neither encoding/json nor structaccess look into it.
	Skipped struct{ *PointerEmbedInner } `json:"-"`
}

type PointerEmbedNamed struct {
	Value string `json:"value"`
}

type PointerEmbedByValue struct {
	Other string `json:"other"`
}

func TestPointerEmbedsFindsFlattenedEmbedsOnly(t *testing.T) {
	found, err := structwalk.PointerEmbeds(reflect.TypeFor[PointerEmbedOuter]())
	require.NoError(t, err)
	assert.Equal(t, []string{
		"(root) embeds *structwalk_test.PointerEmbedInner by pointer",
		"nested embeds *structwalk_test.PointerEmbedInner by pointer",
	}, found)
}
