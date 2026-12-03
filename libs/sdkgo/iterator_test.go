package sdkgo

import (
	"errors"
	"iter"
	"testing"

	"github.com/databricks/databricks-sdk-go/listing"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// pages yields the items of each page as an sdk-go iterator does, and the error after
// them.
func pages(items []string, err error) iter.Seq2[*string, error] {
	return func(yield func(*string, error) bool) {
		for i := range items {
			if !yield(&items[i], nil) {
				return
			}
		}
		if err != nil {
			yield(nil, err)
		}
	}
}

func TestIteratorReturnsEveryItem(t *testing.T) {
	items, err := listing.ToSlice[*string](
		t.Context(),
		NewIterator(pages([]string{"a", "b"}, nil)),
	)
	require.NoError(t, err)
	require.Len(t, items, 2)
	assert.Equal(t, "a", *items[0])
	assert.Equal(t, "b", *items[1])
}

func TestIteratorReturnsTheErrorAfterTheItems(t *testing.T) {
	failed := errors.New("page 2 failed")
	it := NewIterator(pages([]string{"a"}, failed))
	ctx := t.Context()

	require.True(t, it.HasNext(ctx))
	item, err := it.Next(ctx)
	require.NoError(t, err)
	assert.Equal(t, "a", *item)

	require.True(t, it.HasNext(ctx))
	_, err = it.Next(ctx)
	assert.ErrorIs(t, err, failed)

	assert.False(t, it.HasNext(ctx))
	_, err = it.Next(ctx)
	assert.ErrorIs(t, err, failed)
}

func TestIteratorPastTheLastItem(t *testing.T) {
	it := NewIterator(pages(nil, nil))
	assert.False(t, it.HasNext(t.Context()))
	_, err := it.Next(t.Context())
	assert.ErrorIs(t, err, listing.ErrNoMoreItems)
}

func TestIteratorStopEndsTheSDKIterator(t *testing.T) {
	stopped := false
	seq := func(yield func(*string, error) bool) {
		defer func() { stopped = true }()
		for _, s := range []string{"a", "b"} {
			if !yield(&s, nil) {
				return
			}
		}
	}
	it := NewIterator[*string](seq)
	require.True(t, it.HasNext(t.Context()))
	it.Stop()
	assert.True(t, stopped)
}
