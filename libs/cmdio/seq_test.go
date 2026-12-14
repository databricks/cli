package cmdio

import (
	"bytes"
	"context"
	"errors"
	"iter"
	"testing"

	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/databricks-sdk-go/listing"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type seqItem struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
}

func seqItems(n int) []seqItem {
	items := make([]seqItem, n)
	for i := range items {
		items[i] = seqItem{ID: i, Name: string(rune('a' + i%26))}
	}
	return items
}

// seqOf yields items and then err, if any, as a list method's iterator does when it fails
// to fetch a page.
func seqOf(items []seqItem, err error) iter.Seq2[seqItem, error] {
	return func(yield func(seqItem, error) bool) {
		for _, item := range items {
			if !yield(item, nil) {
				return
			}
		}
		if err != nil {
			yield(seqItem{}, err)
		}
	}
}

func renderBoth(
	t *testing.T,
	format flags.Output,
	template string,
	limit int,
	items []seqItem,
) (string, string) {
	t.Helper()
	render := func(f func(context.Context) error) string {
		var out bytes.Buffer
		c := NewTestIOWith(nil, &out, &out, TestOptions{})
		c.outputFormat = format
		c.template = template
		ctx := InContext(t.Context(), c)
		if limit > 0 {
			ctx = WithLimit(ctx, limit)
		}
		require.NoError(t, f(ctx))
		return out.String()
	}
	fromIterator := render(func(ctx context.Context) error {
		slice := listing.SliceIterator[seqItem](items)
		return RenderIterator[seqItem](ctx, &slice)
	})
	fromSeq := render(func(ctx context.Context) error {
		return RenderSeq(ctx, seqOf(items, nil))
	})
	return fromIterator, fromSeq
}

func TestRenderSeqMatchesRenderIterator(t *testing.T) {
	testCases := []struct {
		name     string
		format   flags.Output
		template string
		limit    int
		items    int
	}{
		{
			name:   "json",
			format: flags.OutputJSON,
			items:  3,
		},
		{
			name:   "json without items",
			format: flags.OutputJSON,
		},
		{
			name:   "json with a limit",
			format: flags.OutputJSON,
			limit:  2,
			items:  5,
		},
		{
			name:     "template over more than one batch",
			format:   flags.OutputText,
			template: "{{range .}}{{.ID}}\t{{.Name}}\n{{end}}",
			items:    45,
		},
		{
			name:     "template with a limit",
			format:   flags.OutputText,
			template: "{{range .}}{{.ID}}\t{{.Name}}\n{{end}}",
			limit:    3,
			items:    10,
		},
		{
			name:   "text without a template",
			format: flags.OutputText,
			items:  2,
		},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			fromIterator, fromSeq := renderBoth(
				t,
				tc.format,
				tc.template,
				tc.limit,
				seqItems(tc.items),
			)
			assert.Equal(t, fromIterator, fromSeq)
		})
	}
}

func TestRenderSeqReturnsTheError(t *testing.T) {
	failed := errors.New("page 2 failed")
	var out bytes.Buffer
	c := NewTestIOWith(nil, &out, &out, TestOptions{})
	c.outputFormat = flags.OutputJSON
	ctx := InContext(t.Context(), c)
	err := RenderSeq(ctx, seqOf(seqItems(2), failed))
	assert.ErrorIs(t, err, failed)
}

func TestRenderSeqStopsTheSeqAtTheLimit(t *testing.T) {
	yielded := 0
	stopped := false
	seq := func(yield func(seqItem, error) bool) {
		defer func() { stopped = true }()
		for _, item := range seqItems(10) {
			yielded++
			if !yield(item, nil) {
				return
			}
		}
	}
	var out bytes.Buffer
	c := NewTestIOWith(nil, &out, &out, TestOptions{})
	c.outputFormat = flags.OutputJSON
	ctx := InContext(t.Context(), c)
	require.NoError(t, RenderSeq(WithLimit(ctx, 2), seq))
	assert.True(t, stopped)
	assert.LessOrEqual(t, yielded, 3)
}

// The pager pulls on its own goroutine and returns when the user quits, without waiting
// for that pull, so RenderSeq closes the sequence while the pull may still run.
func TestPulledSeqStopsOnceTheRunningPullReturns(t *testing.T) {
	entered := make(chan struct{})
	release := make(chan struct{})
	stopped := make(chan struct{})
	seq := func(yield func(int, error) bool) {
		defer close(stopped)
		close(entered)
		<-release
		if !yield(1, nil) {
			return
		}
		yield(2, nil)
	}
	next, stop := iter.Pull2(iter.Seq2[int, error](seq))
	s := &pulledSeq[int]{next: next, stop: stop}

	hasNext := make(chan bool)
	go func() { hasNext <- s.HasNext(t.Context()) }()
	<-entered
	s.close()
	select {
	case <-stopped:
		t.Fatal("the sequence stopped while a pull ran")
	default:
	}

	close(release)
	assert.True(t, <-hasNext)
	<-stopped

	// The item that the running pull got is still returned, and nothing more is pulled.
	item, err := s.Next(t.Context())
	require.NoError(t, err)
	assert.Equal(t, 1, item)
	assert.False(t, s.HasNext(t.Context()))
}

func TestPulledSeqPassesOnAPanicOfTheSeq(t *testing.T) {
	seq := func(yield func(int, error) bool) {
		panic("seq failed")
	}
	next, stop := iter.Pull2(iter.Seq2[int, error](seq))
	s := &pulledSeq[int]{next: next, stop: stop}
	assert.PanicsWithValue(t, "seq failed", func() { s.HasNext(t.Context()) })
	require.True(t, s.mu.TryLock(), "the mutex is free after the panic")
	s.mu.Unlock()
}
