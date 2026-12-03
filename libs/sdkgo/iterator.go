package sdkgo

import (
	"context"
	"iter"

	"github.com/databricks/databricks-sdk-go/listing"
)

// Iterator is the listing.Iterator, which cmdio.RenderIterator renders, over the items of
// an sdk-go iterator, such as the one that a paginated method's Iter method returns. Stop
// releases it when the caller stops before the last item.
type Iterator[T any] struct {
	next func() (T, error, bool)
	stop func()

	// item and err are the result that HasNext read and Next returns.
	item T
	err  error

	// read reports whether HasNext read a result that Next hasn't returned, and done
	// whether the sdk-go iterator has no more items.
	read bool
	done bool
}

var _ listing.Iterator[int] = (*Iterator[int])(nil)

// NewIterator returns an Iterator over the items of seq.
func NewIterator[T any](seq iter.Seq2[T, error]) *Iterator[T] {
	next, stop := iter.Pull2(seq)
	return &Iterator[T]{next: next, stop: stop}
}

// HasNext reports whether Next returns an item or an error, which an sdk-go iterator
// yields when it fails to fetch a page, as listing.Iterator says.
func (i *Iterator[T]) HasNext(context.Context) bool {
	if !i.read && !i.done {
		var ok bool
		i.item, i.err, ok = i.next()
		i.read = ok
		i.done = !ok
	}
	return i.read
}

// Next returns the next item, or the error of the page that holds it. After an error,
// or past the last item, it returns that error, or listing.ErrNoMoreItems.
func (i *Iterator[T]) Next(ctx context.Context) (T, error) {
	var zero T
	if !i.HasNext(ctx) {
		if i.err != nil {
			return zero, i.err
		}
		return zero, listing.ErrNoMoreItems
	}
	i.read = false
	if i.err != nil {
		// sdk-go iterators yield no item after an error.
		i.done = true
		i.stop()
		return zero, i.err
	}
	return i.item, nil
}

// Stop releases the sdk-go iterator.
func (i *Iterator[T]) Stop() {
	i.stop()
}
