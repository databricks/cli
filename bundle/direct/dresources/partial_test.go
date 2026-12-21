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
	cause := errors.New("permission denied")

	partial, err := adapter.AsPartialState(cause)
	require.NoError(t, err)
	assert.Nil(t, partial)

	state := &CatalogState{}
	partial, err = adapter.AsPartialState(createdPartially("mycatalog", state, "setting isolation_mode", cause))
	require.NoError(t, err)
	assert.Equal(t, "mycatalog", partial.ID)
	assert.Same(t, state, partial.State)

	_, err = adapter.AsPartialState(createdPartially("mycatalog", CatalogState{}, "setting isolation_mode", cause))
	assert.EqualError(t, err, "internal error: partial state has type dresources.CatalogState, expected *dresources.CatalogState")
}

func TestAcceptedCreateFailedWithoutRequestedID(t *testing.T) {
	cause := errors.New("operation failed")
	err := acceptedCreateFailed("", "projects/p/branches/b/roles/", &PostgresRoleState{}, cause)
	assert.Same(t, cause, err)

	err = acceptedCreateFailed("r", "projects/p/branches/b/roles/r", &PostgresRoleState{}, cause)
	partial, ok := errors.AsType[*PartialStateError](err)
	require.True(t, ok)
	assert.Equal(t, "projects/p/branches/b/roles/r", partial.ID)
}
