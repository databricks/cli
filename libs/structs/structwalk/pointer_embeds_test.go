package structwalk_test

import (
	"reflect"
	"testing"

	"github.com/databricks/cli/libs/structs/structwalk"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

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
	// WalkType skips unexported fields, but encoding/json promotes this one's fields on Marshal
	// and structaccess descends it.
	*pointerEmbedUnexported
	// Embedded by value but unexported, so WalkType skips it; encoding/json and structaccess
	// still descend it and reach the pointer embeds inside.
	pointerEmbedHolder
	// The same holder below the root is walked again there.
	Spec struct {
		pointerEmbedHolder
	} `json:"spec"`
}

type pointerEmbedHolder struct {
	*PointerEmbedNamed
	Deeper struct {
		*PointerEmbedByValue
	} `json:"deeper"`
	// Points back at the outer type: the walk must still end, reporting the outer embeds again
	// under this path.
	Back *PointerEmbedOuter `json:"back"`
}

type pointerEmbedUnexported struct {
	Hidden string `json:"hidden"`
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
		"(root) embeds *structwalk_test.PointerEmbedNamed by pointer",
		"(root) embeds *structwalk_test.pointerEmbedUnexported by pointer",
		"back embeds *structwalk_test.PointerEmbedInner by pointer",
		"back embeds *structwalk_test.pointerEmbedUnexported by pointer",
		"back.nested embeds *structwalk_test.PointerEmbedInner by pointer",
		"deeper embeds *structwalk_test.PointerEmbedByValue by pointer",
		"nested embeds *structwalk_test.PointerEmbedInner by pointer",
		"spec embeds *structwalk_test.PointerEmbedNamed by pointer",
		"spec.back embeds *structwalk_test.PointerEmbedInner by pointer",
		"spec.back embeds *structwalk_test.pointerEmbedUnexported by pointer",
		"spec.back.nested embeds *structwalk_test.PointerEmbedInner by pointer",
		"spec.deeper embeds *structwalk_test.PointerEmbedByValue by pointer",
	}, found)
}
