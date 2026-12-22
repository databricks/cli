package engine

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Every field of every struct of the flat schema is found by its name, and a name between two
// fields is not.
func TestSchemaFieldLookup(t *testing.T) {
	structs := 0
	for i := range schemaTypes {
		st := &schemaTypes[i]
		if st.kind != skObj {
			continue
		}
		structs++
		for f := int(st.ref); f < int(st.ref)+int(st.n); f++ {
			name := schemaName(schemaFields[f].name)
			require.Same(t, &schemaFields[f], st.field(name), name)
			assert.Nil(t, st.field(name+"\x00"))
		}
	}
	assert.NotZero(t, structs)
	assert.NotNil(t, schemaTypes[schemaRoot].field("bundle"))
}
