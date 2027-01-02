package termemu

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// previewStreams are streams whose last write leaves text held, with the cases a
// projection must get right: wide glyphs, combining marks, variation selectors,
// a wrap at the margin, scrolling, insert mode and a line feed under WithLFMapping.
var previewStreams = []string{
	"plain text that wraps across the row and keeps going",
	"é and ❤️ then more",
	"你好世界 wide glyphs at the margin",
	"row one\r\nrow two\r\nrow three\r\nrow four runs off\r\nend",
	"abcdef\x1b[4hxyz\x1b[4lmore",
	"fill\x1b[2;1Hstart again and ́ mark",
	"\x1b[?7lno autowrap at the margin and the rest",
}

// TestPreviewMatchesFlushOfSameBytes is the contract of Preview: at every split of a
// stream, the preview shows what a Flush would commit, and the live screen takes no
// change from the preview.
func TestPreviewMatchesFlushOfSameBytes(t *testing.T) {
	for _, stream := range previewStreams {
		for cut := 0; cut <= len(stream); cut++ {
			prefix := stream[:cut]

			live := NewScreen(7, 3, WithLFMapping())
			t.Cleanup(func() { _ = live.Close() })
			_, err := live.Write([]byte(prefix))
			require.NoError(t, err)
			before := live.Snapshot()
			beforeWithScrollback := live.SnapshotWithScrollback()
			gen, pending := live.Progress()

			preview, _ := live.Preview(true)

			ref := NewScreen(7, 3, WithLFMapping())
			t.Cleanup(func() { _ = ref.Close() })
			_, err = ref.Write([]byte(prefix))
			require.NoError(t, err)
			ref.Flush()
			want := ref.FlushSnapshot(true)

			assert.Equal(t, want.Text(), preview.Text(), "text after %q", prefix)
			assert.Equal(t, want.Cells, preview.Cells, "cells after %q", prefix)
			assert.Equal(t, want.Cursor, preview.Cursor, "cursor after %q", prefix)
			assert.Equal(t, want.Scrollback, preview.Scrollback, "scrollback after %q", prefix)
			assert.Equal(t, want.CursorVisible, preview.CursorVisible)

			requireSameSnapshot(t, before, live.Snapshot())
			requireSameSnapshot(t, beforeWithScrollback, live.SnapshotWithScrollback())
			gen2, pending2 := live.Progress()
			assert.Equal(t, gen, gen2, "a preview does not move the generation")
			assert.Equal(t, pending, pending2, "a preview leaves the run held")
			assert.Equal(t, gen, preview.Generation, "the preview carries the live generation")
		}
	}
}

// A preview keeps the live scrollback's limit: the projected rows are appended to it,
// so without the trim a history wait could match a row that a flush evicts.
func TestPreviewScrollbackKeepsTheLimit(t *testing.T) {
	live := NewScreen(1, 1)
	t.Cleanup(func() { _ = live.Close() })
	_, err := live.Write([]byte(strings.Repeat("a\r\n", maxScrollback) + "ab"))
	require.NoError(t, err)

	preview, _ := live.Preview(true)
	live.Flush()
	assert.Len(t, preview.Scrollback, len(live.FlushSnapshot(true).Scrollback))
}

// A preview shows a held base as committed, and the mark that follows still joins it
// on the live screen. This is the regression the old harness pinned for a capture
// between a heart and its variation selector.
func TestPreviewBetweenBaseAndVariationSelectorDoesNotSplitIt(t *testing.T) {
	const base, selector, tail = "❤", "️", "x"
	want := feedWith(t, 20, 2, base+selector+tail)

	s := NewScreen(20, 2)
	t.Cleanup(func() { _ = s.Close() })
	_, err := s.Write([]byte(base))
	require.NoError(t, err)
	mid, _ := s.Preview(false)
	assert.Equal(t, base, mid.Text())

	_, err = s.Write([]byte(selector + tail))
	require.NoError(t, err)
	s.Flush()
	requireSameSnapshot(t, want, s.Snapshot())
	assert.Equal(t, base+selector+tail, s.Snapshot().Text())
}

// Preview draws the run with the screen's own rules, so a preview of a run that
// ends at the margin wraps it the way the commit does.
func TestPreviewOfRunAtMarginWrapsAsCommitDoes(t *testing.T) {
	s := NewScreen(4, 3)
	t.Cleanup(func() { _ = s.Close() })
	_, err := s.Write([]byte("abcdef"))
	require.NoError(t, err)
	preview, atBoundary := s.Preview(false)
	assert.Equal(t, "abcd\nef", preview.Text())
	assert.True(t, atBoundary, "a run that ends a write outside every sequence is a boundary")
}

// cvt keeps the wrap pending after a wide glyph at the margin through a NUL, so
// the glyph after the NUL wraps once, and the held x lands beside it rather than
// a row further down.
func TestPreviewOfRunAfterKeptWrapLandsOnTheWrappedRow(t *testing.T) {
	s := NewScreen(4, 3)
	t.Cleanup(func() { _ = s.Close() })
	_, err := s.Write([]byte("ab世\x00世x"))
	require.NoError(t, err)
	preview, _ := s.Preview(false)
	assert.Equal(t, "ab世\n世x", preview.Text())
}

// Preview reports the live generation and whether that generation is a boundary, from
// one read.
func TestPreviewReportsBoundaryOfLiveGeneration(t *testing.T) {
	s := NewScreen(10, 2)
	t.Cleanup(func() { _ = s.Close() })
	_, err := s.Write([]byte("ab\x1b["))
	require.NoError(t, err)
	snap, atBoundary := s.Preview(false)
	assert.False(t, atBoundary, "a write that ends inside a CSI is not a frame")
	assert.Equal(t, s.Generation(), snap.Generation)

	_, err = s.Write([]byte("1m"))
	require.NoError(t, err)
	snap, atBoundary = s.Preview(false)
	assert.True(t, atBoundary)
	assert.Equal(t, s.Generation(), snap.Generation)
}

// A preview writes nothing: not the raw log and not the replies, and it notifies no
// subscriber.
func TestPreviewWritesNothingAndNotifiesNobody(t *testing.T) {
	var raw bytes.Buffer
	var replies syncBuffer
	s := NewScreen(10, 2, WithRawLog(&raw), WithReplies(&replies))
	t.Cleanup(func() { _ = s.Close() })

	// Notifications are delivered after Write returns, so the subscriber takes the
	// one the write made before the previews run.
	notified := make(chan struct{}, 16)
	cancel := s.Subscribe(func() { notified <- struct{}{} })
	defer cancel()
	_, err := s.Write([]byte("held"))
	require.NoError(t, err)
	<-notified
	rawBefore := raw.Len()

	s.Preview(true)
	s.Preview(false)

	assert.Never(t, func() bool { return len(notified) > 0 }, 50*time.Millisecond, time.Millisecond)
	assert.Equal(t, rawBefore, raw.Len())
	assert.Empty(t, replies.String())
}

// The projection of a closed screen is its final screen, since Close committed it.
func TestPreviewAfterCloseIsFinal(t *testing.T) {
	s := NewScreen(10, 2)
	_, err := s.Write([]byte("end"))
	require.NoError(t, err)
	require.NoError(t, s.Close())
	snap, _ := s.Preview(false)
	assert.Equal(t, "end", snap.Text())
}
