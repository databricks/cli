package convert

import (
	"testing"

	"github.com/databricks/cli/libs/dyn"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestToTypedDuplicateKeyLastPairWins(t *testing.T) {
	type inner struct {
		A int `json:"a,omitempty"`
		B int `json:"b,omitempty"`
	}
	type outer struct {
		S inner  `json:"s"`
		P *inner `json:"p,omitempty"`
	}

	src := dyn.V(dyn.NewMappingFromPairs([]dyn.Pair{
		{Key: dyn.V("s"), Value: dyn.V(map[string]dyn.Value{"a": dyn.V(1)})},
		{Key: dyn.V("s"), Value: dyn.V(map[string]dyn.Value{"b": dyn.V(2)})},
		{Key: dyn.V("p"), Value: dyn.V(map[string]dyn.Value{"a": dyn.V(1)})},
		{Key: dyn.V("p"), Value: dyn.NilValue},
	}))

	var out outer
	require.NoError(t, ToTyped(&out, src))
	assert.Equal(t, inner{B: 2}, out.S)
	assert.Nil(t, out.P)
}
