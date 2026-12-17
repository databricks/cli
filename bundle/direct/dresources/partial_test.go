package dresources

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAsPartialState(t *testing.T) {
	adapter, err := NewAdapter(SupportedResources["catalogs"], "catalogs", nil)
	require.NoError(t, err)
	cause := errors.New("setting isolation_mode failed")

	partial, err := adapter.AsPartialState(cause)
	require.NoError(t, err)
	assert.Nil(t, partial)

	state := &CatalogState{}
	partial, err = adapter.AsPartialState(createdPartially("mycatalog", state, cause))
	require.NoError(t, err)
	assert.Equal(t, "mycatalog", partial.ID)
	assert.Same(t, state, partial.State)

	_, err = adapter.AsPartialState(createdPartially("mycatalog", CatalogState{}, cause))
	assert.EqualError(t, err, "internal error: partial state has type dresources.CatalogState, expected *dresources.CatalogState")
}
