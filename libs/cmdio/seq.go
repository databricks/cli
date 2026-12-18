package cmdio

import (
	"context"
	"iter"
	"sync"

	"github.com/databricks/databricks-sdk-go/listing"
)

// RenderSeq renders the items of seq, such as the iterator of a list method of the
// modular Go SDK (github.com/databricks/sdk-go), as RenderIterator renders the items of
// an iterator: as a JSON list, through the command's template in batches or the pager,
// and no more than the limit that WithLimit sets. An error that seq yields ends the
// rendering with that error.
func RenderSeq[T any](ctx context.Context, seq iter.Seq2[T, error]) error {
	next, stop := iter.Pull2(seq)
	s := &pulledSeq[T]{next: next, stop: stop}
	defer s.close()
	return renderAnyIterator(ctx, s)
}

// pulledSeq is the item source of the renderers for a pulled iter.Seq2. The pager pulls
// on another goroutine and returns when the user quits, without waiting for a pull, so
// close stops the sequence only once no pull runs: iter.Pull2 forbids calling next and
// stop at once.
type pulledSeq[T any] struct {
	next func() (T, error, bool)
	stop func()

	mu sync.Mutex

	// item and err are the result that HasNext pulled and Next returns.
	item T
	err  error

	// pulled reports whether HasNext pulled a result that Next hasn't returned, and done
	// whether seq has no more items.
	pulled bool
	done   bool

	// pulling reports whether a call to next runs, and closed whether close was called.
	pulling bool
	closed  bool
}

var _ listing.Iterator[any] = (*pulledSeq[int])(nil)

// HasNext reports whether Next returns an item or the error that seq yields.
func (s *pulledSeq[T]) HasNext(context.Context) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.pulled && !s.done && !s.closed {
		s.pulling = true
		s.mu.Unlock()
		item, ok, err := s.pull()
		s.item, s.err = item, err
		s.pulled = ok
		s.done = !ok
	}
	return s.pulled
}

// pull calls next without s.mu and returns with s.mu held, also when seq panics, so that
// HasNext's deferred unlock holds. It stops the sequence when close was called meanwhile
// and next returned.
func (s *pulledSeq[T]) pull() (item T, ok bool, err error) {
	returned := false
	defer func() {
		s.mu.Lock()
		s.pulling = false
		if s.closed && returned {
			s.stop()
		}
	}()
	item, err, ok = s.next()
	returned = true
	return item, ok, err
}

// Next returns the next item, or the error that seq yields, which ends the sequence.
func (s *pulledSeq[T]) Next(ctx context.Context) (any, error) {
	hasNext := s.HasNext(ctx)
	s.mu.Lock()
	defer s.mu.Unlock()
	if !hasNext {
		if s.err != nil {
			return nil, s.err
		}
		return nil, listing.ErrNoMoreItems
	}
	s.pulled = false
	if s.err != nil {
		s.done = true
		return nil, s.err
	}
	return s.item, nil
}

// close stops the sequence, at once or, when a pull runs, once that pull returns.
func (s *pulledSeq[T]) close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	s.closed = true
	if !s.pulling {
		s.stop()
	}
}
