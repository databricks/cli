package termemu

import (
	"fmt"
	"image/color"
	"strings"
	"sync"
	"testing"
	"time"

	"charm.land/cvt"
	"github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// feed writes stream to a fresh screen and returns its snapshot.
func feed(t *testing.T, cols, rows int, stream string) *Snapshot {
	t.Helper()
	s := NewScreen(cols, rows)
	t.Cleanup(func() { _ = s.Close() })
	_, err := s.Write([]byte(stream))
	require.NoError(t, err)
	s.Flush()
	return s.Snapshot()
}

func TestScreenPlainTextAndCursor(t *testing.T) {
	snap := feed(t, 10, 3, "hello\r\nwor")
	assert.Equal(t, "hello\nwor", snap.Text())
	assert.Equal(t, Position{Col: 3, Row: 1}, snap.Cursor)
	assert.True(t, snap.CursorVisible)
	assert.False(t, snap.AltScreen)
	assert.Nil(t, snap.Scrollback)
}

func TestScreenContains(t *testing.T) {
	snap := feed(t, 20, 3, "first\r\nsecond")
	assert.True(t, snap.Contains("second"))
	assert.True(t, snap.Contains("first\nsecond"))
	assert.False(t, snap.Contains("third"))
}

func TestScreenSGRGolden(t *testing.T) {
	stream := "\x1b[31mred\x1b[0m \x1b[1;38;5;196mbold256\x1b[0m \x1b[2mfaint\x1b[0m " +
		"\x1b[3mital\x1b[0m \x1b[4mul\x1b[0m\r\n" +
		"\x1b[48;2;10;20;30mrgbbg\x1b[0m \x1b[9;7mstrike-rev\x1b[0m " +
		"\x1b[4:3mcurly\x1b[0m \x1b[92;103mbright\x1b[0m"
	checkGolden(t, "sgr", describe(feed(t, 40, 4, stream)))
}

// 31 and 38;5;1 name the same palette entry, but a program that picks the
// 256-color form must not be reported as one that picked the 16-color form:
// the styled goldens record the difference.
func TestScreenIndexedColorsStayDistinctFromANSI(t *testing.T) {
	snap := feed(t, 10, 1, "\x1b[31ma\x1b[0m\x1b[38;5;1mb\x1b[0m\x1b[38;5;196mc\x1b[0m\x1b[92md")
	assert.Equal(t, Color{Kind: ColorANSI, Index: 1}, snap.Cells[0][0].Style.Fg)
	assert.Equal(t, Color{Kind: ColorIndexed, Index: 1}, snap.Cells[0][1].Style.Fg)
	assert.Equal(t, Color{Kind: ColorIndexed, Index: 196}, snap.Cells[0][2].Style.Fg)
	assert.Equal(t, Color{Kind: ColorANSI, Index: 10}, snap.Cells[0][3].Style.Fg)
}

func TestScreenWideAndCombiningGolden(t *testing.T) {
	stream := "中文|e\u0301|👍🏽|ok"
	checkGolden(t, "wide_combining", describe(feed(t, 20, 2, stream)))
}

func TestScreenWrapAtRightMarginGolden(t *testing.T) {
	checkGolden(t, "wrap", describe(feed(t, 10, 3, "0123456789abcdef\r\nend")))
}

func TestScreenScrollAndScrollbackGolden(t *testing.T) {
	s := NewScreen(8, 3)
	t.Cleanup(func() { _ = s.Close() })
	_, err := s.Write([]byte("one\r\ntwo\r\nthree\r\nfour\r\nfive"))
	require.NoError(t, err)
	s.Flush()

	visible := s.Snapshot()
	assert.Nil(t, visible.Scrollback, "plain Snapshot omits scrollback")
	assert.Equal(t, "three\nfour\nfive", visible.Text())

	withScrollback := s.SnapshotWithScrollback()
	assert.Equal(t, "one\ntwo\nthree\nfour\nfive", withScrollback.TextWithScrollback())
	checkGolden(t, "scroll_scrollback", describe(withScrollback))
}

func TestScreenAltScreenGolden(t *testing.T) {
	s := NewScreen(12, 3)
	t.Cleanup(func() { _ = s.Close() })
	_, err := s.Write([]byte("main"))
	require.NoError(t, err)
	_, err = s.Write([]byte("\x1b[?1049h\x1b[2J\x1b[1;1Halt"))
	require.NoError(t, err)
	s.Flush()
	onAlt := s.Snapshot()
	assert.True(t, onAlt.AltScreen)

	_, err = s.Write([]byte("\x1b[?1049l"))
	require.NoError(t, err)
	offAlt := s.Snapshot()
	assert.False(t, offAlt.AltScreen)
	assert.Equal(t, "main", offAlt.Text())

	checkGolden(t, "alt_screen", describe(onAlt)+"---\n"+describe(offAlt))
}

func TestScreenResizeGolden(t *testing.T) {
	s := NewScreen(10, 3)
	t.Cleanup(func() { _ = s.Close() })
	_, err := s.Write([]byte("abcdefghij\r\nxyz"))
	require.NoError(t, err)
	s.Flush()

	var out strings.Builder
	out.WriteString(describe(s.Snapshot()))
	s.Resize(5, 2)
	cols, rows := s.Size()
	assert.Equal(t, 5, cols)
	assert.Equal(t, 2, rows)
	out.WriteString("---\n" + describe(s.Snapshot()))
	s.Resize(12, 4)
	out.WriteString("---\n" + describe(s.Snapshot()))
	checkGolden(t, "resize", out.String())
}

func TestScreenCursorHideShow(t *testing.T) {
	s := NewScreen(10, 2)
	t.Cleanup(func() { _ = s.Close() })
	_, err := s.Write([]byte("\x1b[?25l"))
	require.NoError(t, err)
	assert.False(t, s.Snapshot().CursorVisible)
	_, err = s.Write([]byte("\x1b[?25h"))
	require.NoError(t, err)
	assert.True(t, s.Snapshot().CursorVisible)
}

func TestScreenGenerationAndSnapshotCopy(t *testing.T) {
	s := NewScreen(10, 2)
	t.Cleanup(func() { _ = s.Close() })
	g0 := s.Generation()

	_, err := s.Write([]byte("abc"))
	require.NoError(t, err)
	s.Flush()
	g1 := s.Generation()
	assert.Greater(t, g1, g0)

	_, err = s.Write(nil)
	require.NoError(t, err)
	assert.Equal(t, g1, s.Generation(), "an empty write does not advance the generation")

	first := s.Snapshot()
	assert.Equal(t, g1, first.Generation)
	first.Cells[0][0].Content = "X"

	_, err = s.Write([]byte("d"))
	require.NoError(t, err)
	s.Flush()
	second := s.Snapshot()
	assert.Equal(t, "a", second.Cells[0][0].Content)
	assert.Equal(t, "Xbc", first.Text())
}

func TestScreenWriteAfterCloseFails(t *testing.T) {
	s := NewScreen(10, 2)
	require.NoError(t, s.Close())
	require.NoError(t, s.Close(), "Close is idempotent")
	_, err := s.Write([]byte("x"))
	assert.Error(t, err)
}

// syncBuffer collects replies written from the drain goroutine.
type syncBuffer struct {
	mu  sync.Mutex
	buf strings.Builder
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// waitFor polls until the buffer contains want, failing the test on timeout.
func waitFor(t *testing.T, b *syncBuffer, want string) {
	t.Helper()
	require.Eventually(t, func() bool { return strings.Contains(b.String(), want) }, 5*time.Second, time.Millisecond,
		"reply %q not written; got %q", want, b.String())
}

// The screen is a dark terminal unless WithDefaultColors says otherwise, and the
// OSC 10 and 11 replies report whichever colors it was given.
func TestWithDefaultColorsSetsOSCReplies(t *testing.T) {
	cases := []struct {
		name           string
		fg, bg         color.Color
		wantFg, wantBg string
	}{
		{"default is dark", nil, nil, "rgb:ffff/ffff/ffff", "rgb:0000/0000/0000"},
		{"light", color.Black, color.White, "rgb:0000/0000/0000", "rgb:ffff/ffff/ffff"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var replies syncBuffer
			s := NewScreen(20, 5, WithReplies(&replies), WithDefaultColors(tc.fg, tc.bg))
			t.Cleanup(func() { _ = s.Close() })

			_, err := s.Write([]byte("\x1b]11;?\x1b\\"))
			require.NoError(t, err)
			waitFor(t, &replies, "\x1b]11;"+tc.wantBg+"\a")

			_, err = s.Write([]byte("\x1b]10;?\x1b\\"))
			require.NoError(t, err)
			waitFor(t, &replies, "\x1b]10;"+tc.wantFg+"\a")
		})
	}
}

func TestScreenRepliesGolden(t *testing.T) {
	var replies syncBuffer
	s := NewScreen(20, 5, WithReplies(&replies))
	t.Cleanup(func() { _ = s.Close() })

	_, err := s.Write([]byte("\x1b[3;5H\x1b[6n"))
	require.NoError(t, err)
	waitFor(t, &replies, "\x1b[3;5R")

	_, err = s.Write([]byte("\x1b]11;?\x1b\\"))
	require.NoError(t, err)
	// cvt answers OSC queries with BEL as the terminator whatever the query used;
	// both forms are valid replies, and termenv accepts either.
	waitFor(t, &replies, "\x1b]11;rgb:0000/0000/0000\a")

	_, err = s.Write([]byte("\x1b]10;?\x1b\\"))
	require.NoError(t, err)
	waitFor(t, &replies, "\x1b]10;rgb:ffff/ffff/ffff\a")

	checkGolden(t, "replies", escapeControls(replies.String())+"\n")
}

// blockingWriter never returns from Write until released, standing in for a
// reply sink that is slow or stuck.
type blockingWriter struct{ release chan struct{} }

func (w blockingWriter) Write(p []byte) (int, error) {
	<-w.release
	return len(p), nil
}

func TestScreenWriteDoesNotBlockOnStuckReplySink(t *testing.T) {
	release := make(chan struct{})
	s := NewScreen(20, 5, WithReplies(blockingWriter{release: release}))
	t.Cleanup(func() {
		close(release)
		_ = s.Close()
	})

	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = s.Write([]byte(strings.Repeat("\x1b[6n", 1000)))
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Write blocked on a reply sink that is not reading")
	}
}

// Without WithReplies the answers go to io.Discard. Write must still return:
// the emulator blocks on its reply pipe until it is read, so finishing 1000
// queries shows the answers were read and dropped, not held. The queries leave
// the screen as it was.
func TestScreenDefaultRepliesAreDiscarded(t *testing.T) {
	s := NewScreen(20, 5)
	t.Cleanup(func() { _ = s.Close() })
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = s.Write([]byte(strings.Repeat("\x1b[6n", 1000)))
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Write waited for replies that nobody reads")
	}
	snap := s.Snapshot()
	assert.Empty(t, snap.Text())
	assert.Equal(t, Position{}, snap.Cursor, "a cursor position query does not move the cursor")
}

func TestScreenSubscribeCoalescesBursts(t *testing.T) {
	s := NewScreen(20, 5)
	t.Cleanup(func() { _ = s.Close() })

	entered := make(chan struct{}, 1)
	gate := make(chan struct{})
	var calls int
	var mu sync.Mutex
	cancel := s.Subscribe(func() {
		// Calling into the screen from the callback must not deadlock.
		_ = s.Snapshot()
		_ = s.Generation()
		mu.Lock()
		calls++
		first := calls == 1
		mu.Unlock()
		if first {
			entered <- struct{}{}
			<-gate
		}
	})
	defer cancel()

	_, err := s.Write([]byte("x"))
	require.NoError(t, err)
	<-entered

	for range 100 {
		_, err := s.Write([]byte("y"))
		require.NoError(t, err)
	}
	close(gate)

	require.Eventually(t, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return calls >= 2
	}, 5*time.Second, time.Millisecond)
	// No third call can be pending: every write finished before the gate opened,
	// so the only notification left was the one the coalesced round ran for.
	mu.Lock()
	defer mu.Unlock()
	assert.Equal(t, 2, calls, "one call for the in-flight notification and one for the coalesced rest")
}

func TestScreenSubscribeNotifiesOnResizeAndCancel(t *testing.T) {
	s := NewScreen(20, 5)
	t.Cleanup(func() { _ = s.Close() })

	notified := make(chan struct{}, 10)
	cancel := s.Subscribe(func() { notified <- struct{}{} })

	s.Resize(30, 6)
	select {
	case <-notified:
	case <-time.After(5 * time.Second):
		t.Fatal("Resize did not notify")
	}

	cancel()
	// The dispatcher runs one round at a time. A subscriber registered after the
	// cancel and notified by the write below runs in a later round than any round
	// that could still reach the canceled callback, so once it has run, a
	// notification for the canceled callback would already be in notified.
	written := make(chan struct{}, 1)
	stop := s.Subscribe(func() {
		select {
		case written <- struct{}{}:
		default:
		}
	})
	defer stop()
	_, err := s.Write([]byte("z"))
	require.NoError(t, err)
	select {
	case <-written:
	case <-time.After(5 * time.Second):
		t.Fatal("write did not notify")
	}
	require.Empty(t, notified, "the canceled subscriber ran after cancel")
}

// Subscribing to a closed screen returns a cancel that does nothing and records
// nothing: no change can reach the callback once the screen is closed.
func TestScreenSubscribeAfterCloseIsNoop(t *testing.T) {
	s := NewScreen(20, 5)
	require.NoError(t, s.Close())
	cancel := s.Subscribe(func() { t.Error("subscriber ran on a closed screen") })
	require.NotNil(t, cancel)
	cancel()
	s.mu.Lock()
	defer s.mu.Unlock()
	assert.Empty(t, s.subs)
}

// A query split across writes must be answered when its final byte arrives,
// without waiting for a later write or snapshot.
func TestScreenSplitQueryAnsweredOnFinalByte(t *testing.T) {
	var replies syncBuffer
	s := NewScreen(20, 5, WithReplies(&replies))
	t.Cleanup(func() { _ = s.Close() })

	_, err := s.Write([]byte("\x1b[6"))
	require.NoError(t, err)
	_, err = s.Write([]byte("n"))
	require.NoError(t, err)
	waitFor(t, &replies, "\x1b[1;1R")
}

func TestScreenCloseFlushesHeldGrapheme(t *testing.T) {
	s := NewScreen(10, 2)
	_, err := s.Write([]byte("abc"))
	require.NoError(t, err)
	require.NoError(t, s.Close())
	assert.Equal(t, "abc", s.Snapshot().Text())
}

func TestScreenResizeAfterCloseIsNoop(t *testing.T) {
	s := NewScreen(10, 2)
	require.NoError(t, s.Close())
	gen := s.Generation()
	s.Resize(30, 9)
	cols, rows := s.Size()
	assert.Equal(t, 10, cols)
	assert.Equal(t, 2, rows)
	assert.Equal(t, gen, s.Generation())
}

// gatedSink records what it is given. Its first Write blocks until release is
// closed, so replies queue up behind an in-flight delivery.
type gatedSink struct {
	entered chan struct{}
	release chan struct{}
	mu      sync.Mutex
	got     strings.Builder
	calls   int
}

func newGatedSink() *gatedSink {
	return &gatedSink{entered: make(chan struct{}), release: make(chan struct{})}
}

func (g *gatedSink) Write(p []byte) (int, error) {
	g.mu.Lock()
	g.calls++
	first := g.calls == 1
	g.mu.Unlock()
	if first {
		close(g.entered)
		<-g.release
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.got.Write(p)
	return len(p), nil
}

func (g *gatedSink) delivered() string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.got.String()
}

func TestScreenCloseWhileSinkBlockedDiscardsQueuedReplies(t *testing.T) {
	sink := newGatedSink()
	s := NewScreen(20, 5, WithReplies(sink))

	_, err := s.Write([]byte("\x1b[6n"))
	require.NoError(t, err)
	<-sink.entered

	// These replies can only queue: the sink is holding the first one.
	_, err = s.Write([]byte("\x1b[6n\x1b[6n"))
	require.NoError(t, err)
	require.Eventually(t, func() bool { return s.replies.queuedBytes() == 2*len("\x1b[1;1R") }, 5*time.Second, time.Millisecond)

	closed := make(chan struct{})
	go func() {
		_ = s.Close()
		close(closed)
	}()
	select {
	case <-closed:
	case <-time.After(5 * time.Second):
		t.Fatal("Close waited for a blocked reply sink")
	}

	close(sink.release)
	// The writer exits after the in-flight delivery returns, so waiting for it
	// settles what the sink received, with no sleep.
	select {
	case <-s.replies.writeDone:
	case <-time.After(5 * time.Second):
		t.Fatal("reply writer did not exit after Close")
	}
	assert.Equal(t, "\x1b[1;1R", sink.delivered(), "queued replies must not be delivered after Close")
}

// Overflow caps the queue and drops whole replies. A sink that receives the
// tail of a reply whose head was dropped would parse it as a corrupt answer, so
// every byte the sink gets must belong to a complete reply.
func TestScreenReplyOverflowDropsWholeReplies(t *testing.T) {
	const reply = "\x1b[1;1R"
	sink := newGatedSink()
	s := NewScreen(20, 5, WithReplies(sink))
	t.Cleanup(func() { _ = s.Close() })

	// The writer hands the sink everything queued when it wakes, which can be
	// most of a burst, so the sink must hold exactly one reply before the burst
	// or the rest may never reach the cap.
	_, err := s.Write([]byte("\x1b[6n"))
	require.NoError(t, err)
	<-sink.entered

	_, err = s.Write([]byte(strings.Repeat("\x1b[6n", maxReplyQueue/len(reply)+100)))
	require.NoError(t, err)
	require.Eventually(t, func() bool { return s.replies.droppedBytes() > 0 }, 5*time.Second, time.Millisecond)
	assert.LessOrEqual(t, s.replies.queuedBytes(), maxReplyQueue)

	close(sink.release)
	// Replies are delivered in order, so the sentinel's reply arrives after every
	// reply that was kept, and the body before it can be checked exactly.
	_, err = s.Write([]byte(oscSentinelQuery))
	require.NoError(t, err)
	require.Eventually(t, func() bool { return strings.HasSuffix(sink.delivered(), oscSentinelReply) }, 5*time.Second, time.Millisecond)

	body := strings.TrimSuffix(sink.delivered(), oscSentinelReply)
	require.NotEmpty(t, body)
	require.Zero(t, len(body)%len(reply), "delivered %d bytes, not a whole number of replies", len(body))
	assert.Equal(t, strings.Repeat(reply, len(body)/len(reply)), body)
}

// A snapshot between a base character and its combining mark must not change
// the result: the mark joins the base, as it would with no snapshot.
func TestScreenSnapshotBetweenBaseAndMarkEqualsUninterrupted(t *testing.T) {
	want := snapshotAfterChunks(t, "e\u0301x")

	s := NewScreen(20, 6)
	t.Cleanup(func() { _ = s.Close() })
	_, err := s.Write([]byte("e"))
	require.NoError(t, err)
	require.Empty(t, s.Snapshot().Text(), "a snapshot shows the committed screen only, so the held e is not there yet")
	_, err = s.Write([]byte("\u0301x"))
	require.NoError(t, err)
	s.Flush()
	requireSameSnapshot(t, want, s.Snapshot())
	assert.Equal(t, "e\u0301x", s.Snapshot().Text())
}

// The base sits in the last column, so the cursor is in the pending-wrap state
// when the snapshot is taken. The mark must still join it, and x must wrap.
func TestScreenSnapshotAtRightMarginEqualsUninterrupted(t *testing.T) {
	want := snapshotAfterChunksSized(t, 4, 3, "abce\u0301x")
	s := NewScreen(4, 3)
	t.Cleanup(func() { _ = s.Close() })
	_, err := s.Write([]byte("abce"))
	require.NoError(t, err)
	_ = s.Snapshot()
	_, err = s.Write([]byte("\u0301x"))
	require.NoError(t, err)
	s.Flush()
	assert.Equal(t, describe(want), describe(s.Snapshot()))
}

// The fifth "a" wraps to row 1, and a snapshot before its mark must not make the
// mark join the first "a" on row 0. Matching the base by content would pick that
// cell, because the content is the same.
func TestScreenSnapshotAtRightMarginMarkJoinsWrappedBase(t *testing.T) {
	want := snapshotAfterChunksSized(t, 4, 3, "aaaaa\u0301x")
	s := NewScreen(4, 3)
	t.Cleanup(func() { _ = s.Close() })
	_, err := s.Write([]byte("aaaaa"))
	require.NoError(t, err)
	_ = s.Snapshot()
	_, err = s.Write([]byte("\u0301x"))
	require.NoError(t, err)
	s.Flush()
	assert.Equal(t, "aaaa\na\u0301x", s.Snapshot().Text())
	requireSameSnapshot(t, want, s.Snapshot())
}

// The base is the first character after a wrap, so the commit lands on the
// next row rather than where the cursor was before the write.
func TestScreenSnapshotOfWrappedBaseEqualsUninterrupted(t *testing.T) {
	want := snapshotAfterChunksSized(t, 4, 3, "abcde\u0301x")
	s := NewScreen(4, 3)
	t.Cleanup(func() { _ = s.Close() })
	_, err := s.Write([]byte("abcde"))
	require.NoError(t, err)
	_ = s.Snapshot()
	_, err = s.Write([]byte("\u0301x"))
	require.NoError(t, err)
	s.Flush()
	assert.Equal(t, describe(want), describe(s.Snapshot()))
}

// The mark must join the base that was written last, even when an earlier cell
// on the row holds the same text. Matching the base by its content picked the
// first "e" once a snapshot had committed the run.
func TestScreenSnapshotMarkJoinsLastRepeatedBase(t *testing.T) {
	want := snapshotAfterChunksSized(t, 4, 3, "abceéx")
	s := NewScreen(4, 3)
	t.Cleanup(func() { _ = s.Close() })
	_, err := s.Write([]byte("abcee"))
	require.NoError(t, err)
	_ = s.Snapshot()
	_, err = s.Write([]byte("́x"))
	require.NoError(t, err)
	s.Flush()
	assert.Equal(t, describe(want), describe(s.Snapshot()))
}

// Three equal bases on one row: the mark joins the last one, not the first.
func TestScreenSnapshotMarkJoinsLastOfThreeEqualBases(t *testing.T) {
	want := snapshotAfterChunksSized(t, 20, 3, "eeé")
	s := NewScreen(20, 3)
	t.Cleanup(func() { _ = s.Close() })
	_, err := s.Write([]byte("eee"))
	require.NoError(t, err)
	_ = s.Snapshot()
	_, err = s.Write([]byte("́"))
	require.NoError(t, err)
	s.Flush()
	assert.Equal(t, describe(want), describe(s.Snapshot()))
}

// Output that is not a mark must not join the earlier base.
func TestScreenSnapshotThenAsciiDoesNotJoin(t *testing.T) {
	s := NewScreen(20, 6)
	t.Cleanup(func() { _ = s.Close() })
	_, err := s.Write([]byte("e"))
	require.NoError(t, err)
	_ = s.Snapshot()
	_, err = s.Write([]byte("xy\u0301"))
	require.NoError(t, err)
	s.Flush()
	assert.Equal(t, "exy\u0301", s.Snapshot().Text())
}

// Snapshot shows the committed screen only. The trailing e is held until a
// byte or a Flush ends it, so reading the screen does not commit it.
func TestScreenSnapshotLeavesHeldGraphemeUncommitted(t *testing.T) {
	s := NewScreen(20, 3)
	t.Cleanup(func() { _ = s.Close() })
	_, err := s.Write([]byte("ab"))
	require.NoError(t, err)
	assert.Equal(t, "a", s.Snapshot().Text(), "b is held, so only a is committed")
	assert.Equal(t, "a", s.Snapshot().Text(), "a second snapshot changes nothing")
	s.Flush()
	assert.Equal(t, "ab", s.Snapshot().Text())
}

// An idle Flush commits the held e, and a mark that arrives after it still joins
// the e, as it would have without the pause.
func TestScreenFlushThenCombiningMarkJoinsBase(t *testing.T) {
	s := NewScreen(20, 3)
	t.Cleanup(func() { _ = s.Close() })
	_, err := s.Write([]byte("e"))
	require.NoError(t, err)
	s.Flush()
	_, err = s.Write([]byte("́x"))
	require.NoError(t, err)
	s.Flush()
	assert.Equal(t, "éx", s.Snapshot().Text())
}

// A shrinking resize moves the cursor, and the base cell of the last grapheme may
// then lie outside the screen. The anchor is cleared on resize, so a mark that
// follows does not reach for that cell and changes nothing on the screen.
func TestResizeClearsCombiningAnchor(t *testing.T) {
	s := NewScreen(20, 3)
	t.Cleanup(func() { _ = s.Close() })
	_, err := s.Write([]byte("xxxxxxxxe"))
	require.NoError(t, err)
	s.Resize(5, 3)
	_, err = s.Write([]byte("\u0301"))
	require.NoError(t, err)
	s.Flush()
	assert.Equal(t, "xxxx", s.Snapshot().Text())
}

// A bottom-row wrap scrolls the screen, and the cursor then sits in the last
// column, as it does after a write that stays on the row. An idle flush between
// the base and its mark must still join the mark to the base that scrolled to
// column 0, so the mark is not drawn as a cell of its own.
func TestFlushedBaseAfterBottomWrapTakesMark(t *testing.T) {
	s := NewScreen(2, 2)
	t.Cleanup(func() { _ = s.Close() })
	_, err := s.Write([]byte("aaaaa"))
	require.NoError(t, err)
	s.Flush()
	_, err = s.Write([]byte("\u0301"))
	require.NoError(t, err)
	s.Flush()
	assert.Equal(t, describe(feed(t, 2, 2, "aaaaa\u0301")), describe(s.Snapshot()))
}

// A mark after a flush joins its base in the cell cvt drew it in: on the next row
// when the wrap pending after a wide glyph at the margin survives a NUL, and in
// the last two columns when autowrap is off and the glyph does not fit. Matching
// the cell before the write accented the earlier glyph in the first case and
// erased the glyph in the second. The same bytes in one write are the expected
// screen.
func TestScreenMarkAfterFlushJoinsTheCellTheGlyphLandedIn(t *testing.T) {
	tests := []struct {
		name       string
		cols, rows int
		base, want string
	}{
		{
			name: "wrapped after NUL",
			cols: 4,
			rows: 3,
			base: "ab世\x00世",
			want: "ab世\n世\u0301",
		},
		{
			name: "moved to the last columns with autowrap off",
			cols: 4,
			rows: 2,
			base: "\x1b[?7labc世",
			want: "ab世\u0301",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := NewScreen(tt.cols, tt.rows)
			t.Cleanup(func() { _ = s.Close() })
			_, err := s.Write([]byte(tt.base))
			require.NoError(t, err)
			s.Flush()
			_, err = s.Write([]byte("\u0301"))
			require.NoError(t, err)
			s.Flush()
			assert.Equal(t, tt.want, s.Snapshot().Text())
			requireSameSnapshot(t, feed(t, tt.cols, tt.rows, tt.base+"\u0301"), s.Snapshot())
		})
	}
}

// pending is what lets the tape runner skip a frame that lacks held text. A
// flush clears it, for both paths, and the runner then reads the whole frame.
func TestScreenPendingUntilFlush(t *testing.T) {
	s := NewScreen(20, 3)
	t.Cleanup(func() { _ = s.Close() })
	_, _ = s.Write([]byte("\rab"))
	assert.True(t, s.pending())
	s.Flush()
	assert.False(t, s.pending())
}

// An incomplete UTF-8 sequence stays held after a flush until its bytes arrive,
// so it must not read as pending: that would hold every settle open.
func TestScreenPendingIgnoresIncompleteUTF8(t *testing.T) {
	s := NewScreen(20, 3)
	t.Cleanup(func() { _ = s.Close() })
	_, _ = s.Write([]byte("\xe2\x82"))
	assert.False(t, s.pending())
	s.Flush()
	assert.False(t, s.pending())
}

// A flush whose held bytes are all an incomplete UTF-8 sequence commits nothing,
// so it must not advance the generation. The observer would otherwise read a new
// generation with the same frame and nothing pending, on every idle flush. The
// generation moves once the rest of the sequence arrives and commits.
func TestScreenFlushOfIncompleteUTF8DoesNotAdvanceGeneration(t *testing.T) {
	s := NewScreen(20, 3)
	t.Cleanup(func() { _ = s.Close() })
	_, _ = s.Write([]byte("\xe2\x82"))
	before := s.Generation()

	s.Flush()
	assert.Equal(t, before, s.Generation(), "a flush that commits nothing is not a change")

	_, _ = s.Write([]byte("\xac"))
	s.Flush()
	assert.Greater(t, s.Generation(), before, "the completed euro sign is committed")
	assert.Contains(t, s.Snapshot().Text(), "€")
}

// FlushSnapshot is Flush and Snapshot in one step: the snapshot shows the held
// grapheme, the generation counts the commit, and the subscribers hear about it.
func TestScreenFlushSnapshotCommitsAndCaptures(t *testing.T) {
	s := NewScreen(20, 3)
	t.Cleanup(func() { _ = s.Close() })
	notified := make(chan struct{}, 1)
	cancel := s.Subscribe(func() {
		select {
		case notified <- struct{}{}:
		default:
		}
	})
	t.Cleanup(cancel)
	_, _ = s.Write([]byte("\rready"))
	before := s.Generation()
	<-notified // the write itself

	snap := s.FlushSnapshot(false)
	assert.Equal(t, "ready", snap.Text())
	assert.False(t, s.pending())
	assert.Greater(t, s.Generation(), before)
	assert.Equal(t, s.Generation(), snap.Generation)
	<-notified
}

// A variation selector that changes the width of its base (U+2764 becomes a
// two-cell emoji with U+FE0F) joins the base when both arrive in one write. After
// a flush of the base, the mark arrives alone and is not applied, so the emulator
// drops it. The two results differ, and both are pinned: a change to either shows.
func TestScreenWidthChangingMarkAfterFlush(t *testing.T) {
	t.Run("same write", func(t *testing.T) {
		s := NewScreen(20, 4)
		t.Cleanup(func() { _ = s.Close() })
		_, _ = s.Write([]byte("\u2764\ufe0fx"))
		s.Flush()
		snap := s.Snapshot()
		assert.Equal(t, "\u2764\ufe0fx", snap.Text())
		assert.Equal(t, 2, snap.Cells[0][0].Width)
	})
	t.Run("after flush", func(t *testing.T) {
		s := NewScreen(20, 4)
		t.Cleanup(func() { _ = s.Close() })
		_, _ = s.Write([]byte("\u2764"))
		s.Flush()
		_, _ = s.Write([]byte("\ufe0f"))
		_, _ = s.Write([]byte("x"))
		s.Flush()
		assert.Equal(t, "\u2764x", s.Snapshot().Text(), "the mark is dropped, not drawn as a cell of its own")
	})
}

// Observe reads the frame and the pending flag together, so the generation it
// returns is the one the flag describes. Its frame has the same generation as
// Generation reports, and a write that is still held shows as pending.
func TestScreenObserveReadsFrameAndPendingTogether(t *testing.T) {
	s := NewScreen(20, 3)
	t.Cleanup(func() { _ = s.Close() })
	_, _ = s.Write([]byte("\x1b[1;1Hab"))

	snap, pending := s.Observe()
	assert.True(t, pending)
	assert.Equal(t, s.Generation(), snap.Generation)
	assert.NotEqual(t, "ab", snap.Text(), "the held grapheme is not in the frame")

	s.Flush()
	snap, pending = s.Observe()
	assert.False(t, pending)
	assert.Equal(t, "ab", snap.Text())
	assert.Equal(t, s.Generation(), snap.Generation)
}

// ObserveWithScrollback is Observe with the scrollback, as SnapshotWithScrollback
// is to Snapshot.
func TestScreenObserveWithScrollbackIncludesScrollback(t *testing.T) {
	s := NewScreen(10, 1)
	t.Cleanup(func() { _ = s.Close() })
	_, _ = s.Write([]byte("one\r\ntwo\r\n"))
	s.Flush()

	snap, pending := s.ObserveWithScrollback()
	assert.False(t, pending)
	assert.Equal(t, "one\ntwo", snap.TextWithScrollback())
}

// A held grapheme that Close writes out is a commit like any other: subscribers are
// notified after it, and the generation moves, so a waiter sees the final text.
func TestScreenCloseNotifiesFinalCommit(t *testing.T) {
	s := NewScreen(20, 5)
	_, err := s.Write([]byte("abc"))
	require.NoError(t, err)
	before := s.Generation()

	seen := make(chan uint64, 8)
	cancel := s.Subscribe(func() { seen <- s.Generation() })
	t.Cleanup(cancel)

	require.NoError(t, s.Close())
	deadline := time.After(5 * time.Second)
	for {
		select {
		case gen := <-seen:
			if gen > before {
				assert.Equal(t, "abc", s.Snapshot().Text())
				return
			}
		case <-deadline:
			t.Fatal("no notification for the text Close committed")
		}
	}
}

// The reviewer's check: insert mode must shift the cells to the right, as a
// real terminal does, and ICH is the sequence the screen sends for it.
func TestScreenInsertModeShiftsCells(t *testing.T) {
	assert.Equal(t, "aXYZbc", feed(t, 10, 1, "abc\x1b[2D\x1b[4hXYZ\x1b[4l").Text())
	assert.Equal(t, "aXYbc", feed(t, 10, 1, "abc\x1b[2D\x1b[2@XY").Text())
}

// A wide glyph takes two cells, so the cells after the cursor move by two.
func TestScreenInsertModeWideGlyph(t *testing.T) {
	snap := feed(t, 10, 1, "abc\x1b[2D\x1b[4h世\x1b[4l")
	assert.Equal(t, "a世bc", snap.Text())
	assert.Equal(t, Position{Col: 3, Row: 0}, snap.Cursor)
}

// At the right margin the cell that moves off the row is lost, as in xterm, and
// a grapheme that does not fit wraps to the next row before the cells there move.
func TestScreenInsertModeAtRightMargin(t *testing.T) {
	tests := []struct {
		name, stream, want string
	}{
		{"last column, no pending wrap", "abcd\x1b[1;4H\x1b[4hX", "abcX"},
		{"wraps inside the run", "abc\x1b[1;3H\x1b[4hXYZ", "abXY\nZ"},
		{"pending wrap is honored", "abcd\x1b[4hX", "abcd\nX"},
		{"pending wrap survives SGR", "abcd\x1b[31m\x1b[4hX", "abcd\nX"},
		{"cursor move clears pending wrap", "abcd\x1b[4h\x1b[1;1HX", "Xabc"},
		{"wide glyph wraps at the margin", "abc\x1b[1;4H\x1b[4h世", "abc\n世"},
		{"wide glyph wraps after a pending wrap", "abcd\x1b[4h世", "abcd\n世"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rows := 1
			if strings.Contains(tt.want, "\n") {
				rows = 2
			}
			assert.Equal(t, tt.want, feed(t, 4, rows, tt.stream).Text())
		})
	}
}

// A pending wrap is held by cvt in the last column, and only some escape
// sequences clear it. The next row holds "wxyz", so an insert that lands on the
// wrong row shows. The expected text is what cvt does with each sequence: a
// sequence that keeps the wrap moves the insert to the next row.
func TestScreenInsertModeWrapKeptOrClearedByEscapes(t *testing.T) {
	const prefix = "\x1b[2;1Hwxyz\x1b[1;1Habcd"
	tests := []struct {
		name, escape, want string
	}{
		{"SGR keeps it", "\x1b[31m", "abcd\nXwxy"},
		{"DECTCEM keeps it", "\x1b[?25l", "abcd\nXwxy"},
		{"DECSC keeps it", "\x1b7", "abcd\nXwxy"},
		{"DSR keeps it", "\x1b[6n", "abcd\nXwxy"},
		{"DA keeps it", "\x1b[c", "abcd\nXwxy"},
		{"ICH keeps it", "\x1b[@", "abc\nXwxy"},
		{"IL keeps it, and moves the row", "\x1b[L", "\nXabc\nwxyz"},
		{"SU keeps it, and moves the row", "\x1b[S", "wxyz\nX"},
		{
			name:   "NUL keeps it",
			escape: "\x00",
			want:   "abcd\nXwxy",
		},
		{
			name:   "SCS keeps it",
			escape: "\x1b(B",
			want:   "abcd\nXwxy",
		},
		{
			name:   "DECSCUSR keeps it",
			escape: "\x1b[2 q",
			want:   "abcd\nXwxy",
		},
		{
			name:   "EL 1 keeps it",
			escape: "\x1b[1K",
			want:   "\nXwxy",
		},
		{"CR clears it", "\r", "Xabc\nwxyz"},
		{"CUP to the same column clears it", "\x1b[1;4H", "abcX\nwxyz"},
		{"ECH clears it", "\x1b[X", "abcX\nwxyz"},
		{"EL 0 clears it", "\x1b[K", "abcX\nwxyz"},
		{"BS clears it", "\b", "abXc\nwxyz"},
		{"IND clears it", "\x1bD", "abcd\nwxyX"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, feed(t, 4, 3, prefix+tt.escape+"\x1b[4hX").Text())
		})
	}
}

// cvtAlone returns the screen cvt shows for stream with no Screen in front of it.
// stream must hold no query: nothing reads cvt's replies here.
func cvtAlone(cols, rows int, stream string) *Snapshot {
	emu := cvt.NewEmulator(cols, rows)
	defer emu.Close()
	_, _ = emu.Write([]byte(stream))
	return (&Screen{cols: cols, rows: rows}).gridSnapshot(emu)
}

// The screen's copy of the pending wrap must be cleared exactly where cvt clears
// its own. Outside insert mode the screen prints what cvt alone would, so cvt
// alone is the expected screen. Each sequence follows a row that a narrow or a
// wide glyph ends, and two glyphs follow it, so a copy that cvt does not share
// wraps the second glyph a second time.
func TestScreenWrapCopyFollowsCvt(t *testing.T) {
	sequences := []string{
		"\x00", "\a", "\t", "\b", "\r", "\n", "\v", "\f", "\x84", "\x8d",
		"\x1b7", "\x1b8", "\x1bD", "\x1bE", "\x1bM", "\x1bc", "\x1b(B", "\x1b=",
		"\x1b[m", "\x1b[?25l", "\x1b[2 q", "\x1b[@", "\x1b[P", "\x1b[L", "\x1b[M",
		"\x1b[S", "\x1b[T", "\x1b[J", "\x1b[K", "\x1b[0K", "\x1b[1K", "\x1b[2K", "\x1b[?1K",
		"\x1b[X", "\x1b[A", "\x1b[B", "\x1b[C", "\x1b[D", "\x1b[E", "\x1b[F", "\x1b[G",
		"\x1b[1;4H", "\x1b[I", "\x1b[Z", "\x1b[`", "\x1b[a", "\x1b[d", "\x1b[e", "\x1b[f",
		"\x1b[r", "\x1b[s", "\x1b[u", "\x1b[?69h\x1b[1;4s", "\x1b[?1049h", "\x9b1K", "\x9bK",
		"\x1b]0;title\a", "\x1b_apc\x1b\\", "\x1b[3;3r", "\x1b[?69h\x1b[3;2s", "\x1b[?69h\x1b[2;2s",
	}
	edges := []struct{ row, next string }{
		{
			row:  "abcd",
			next: "xy",
		},
		{
			row:  "ab世",
			next: "世x",
		},
	}
	for _, seq := range sequences {
		for _, edge := range edges {
			stream := edge.row + seq + edge.next
			t.Run(fmt.Sprintf("%q", stream), func(t *testing.T) {
				want := cvtAlone(4, 3, stream)
				got := feed(t, 4, 3, stream)
				assert.Equal(t, want.Text(), got.Text())
				assert.Equal(t, want.Cursor, got.Cursor)
			})
		}
	}
}

// cvt prints a mark that no base takes, here one after an SGR, in a cell of its
// own, so in the last column it leaves a wrap pending, and so must the copy.
func TestScreenZeroWidthClusterAtMarginWrapsAsCvtDoes(t *testing.T) {
	const stream = "abc\x1b[m\u0301de"
	assert.Equal(t, cvtAlone(4, 3, stream).Text(), feed(t, 4, 3, stream).Text())
}

// RIS resets the modes, insert mode included, though cvt reports no change for
// it. The screen must forget insert mode too, or the text after RIS would shift.
func TestScreenResetClearsInsertMode(t *testing.T) {
	assert.Equal(t, "Xb", feed(t, 4, 2, "ab\x1b[4h\x1bcab\x1b[1;1HX").Text())
}

// REP repeats the last character as if the program had typed it again. Each
// repeat is one of the typed characters, so insert mode and the wrap treat it
// the same way.
func TestScreenREPMatchesRepeatedTyping(t *testing.T) {
	tests := []struct {
		name       string
		cols, rows int
		rep, typed string
	}{
		{"insert mode shifts each repeat", 12, 2, "abc\r\x1b[4hX\x1b[2b", "abc\r\x1b[4hXXX"},
		{"insert mode at a pending wrap", 4, 2, "abcd\x1b[4h\x1b[2b", "abcd\x1b[4hdd"},
		{"no insert mode, repeats past the margin", 4, 2, "abcd\x1b[2b", "abcddd"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, feed(t, tt.cols, tt.rows, tt.typed).Text(), feed(t, tt.cols, tt.rows, tt.rep).Text())
		})
	}
}

// Insert mode follows the cursor across Flush. A held grapheme committed in
// pieces opens exactly the cells that are printed.
func TestScreenInsertModeAcrossFlush(t *testing.T) {
	s := NewScreen(10, 1)
	t.Cleanup(func() { _ = s.Close() })
	_, _ = s.Write([]byte("abc\x1b[2D\x1b[4hX"))
	s.Flush()
	_, _ = s.Write([]byte("YZ\x1b[4l"))
	s.Flush()
	assert.Equal(t, "aXYZbc", s.Snapshot().Text())
}

// feedWith is feed with screen options.
func feedWith(t *testing.T, cols, rows int, stream string, opts ...ScreenOption) *Snapshot {
	t.Helper()
	s := NewScreen(cols, rows, opts...)
	t.Cleanup(func() { _ = s.Close() })
	_, err := s.Write([]byte(stream))
	require.NoError(t, err)
	s.Flush()
	return s.Snapshot()
}

// Without the mapping a line feed keeps the column, the staircase a log line
// shows on a terminal in raw mode. The mapping returns the column to 0.
func TestLFMappingReturnsColumn(t *testing.T) {
	assert.Equal(t, "ab\n  cd", feed(t, 10, 3, "ab\ncd").Text())
	assert.Equal(t, "ab\ncd", feedWith(t, 10, 3, "ab\ncd", WithLFMapping()).Text())
}

// The mapping belongs to the screen, so a program cannot turn it off with LNM
// or a full reset. Setting LNM does not double it either: no line feed reaches
// the emulator under the mapping.
func TestLFMappingSurvivesModeResets(t *testing.T) {
	for name, prefix := range map[string]string{
		"CSI 20 l": "\x1b[20l",
		"CSI 20 h": "\x1b[20h",
		"ESC c":    "\x1bc",
	} {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, "ab\ncd", feedWith(t, 10, 3, prefix+"ab\ncd", WithLFMapping()).Text())
		})
	}
}

// A line feed with a pending wrap clears the wrap, as CR does, so the text
// after it starts at column 0 of the next row rather than in the wrapped column.
func TestLFMappingWithPendingWrap(t *testing.T) {
	assert.Equal(t, "abcd\ne", feedWith(t, 4, 3, "abcd\ne", WithLFMapping()).Text())
}

// Insert mode shifts only the text that is printed: the line feed inserts
// nothing, and the text after it lands at column 0 of the row below.
func TestLFMappingWithInsertMode(t *testing.T) {
	snap := feedWith(t, 10, 3, "XYZ\x1b[1;1H\x1b[4hab\ncd", WithLFMapping())
	assert.Equal(t, "abXYZ\ncd", snap.Text())
}

// A line feed inside a control string is payload, not a control. The emulator
// keeps the title where the screen cannot read it, so the rule is checked on
// the decoder state the screen passes in.
func TestLFMappingRuleSkipsControlStrings(t *testing.T) {
	s := NewScreen(10, 3, WithLFMapping())
	t.Cleanup(func() { _ = s.Close() })
	lf := []byte{ansi.LF}
	assert.True(t, s.isMappedLineFeed(escState{state: ansi.NormalState}, lf))
	assert.True(t, s.isMappedLineFeed(escState{state: ansi.EscapeState}, lf))
	assert.False(t, s.isMappedLineFeed(escState{state: ansi.StringState}, lf))
	assert.False(t, s.isMappedLineFeed(escState{state: ansi.NormalState}, []byte("\x1b]0;a\nb\x07")))

	off := NewScreen(10, 3)
	t.Cleanup(func() { _ = off.Close() })
	assert.False(t, off.isMappedLineFeed(escState{state: ansi.NormalState}, lf))
}

// A write that leaves the stream at a boundary marks it, and the run it ends with
// stays held: committing it would split a grapheme that the next write completes.
func TestWriteMarksBoundaryAndKeepsRunHeld(t *testing.T) {
	s := NewScreen(20, 3)
	t.Cleanup(func() { _ = s.Close() })
	_, err := s.Write([]byte("prompt> "))
	require.NoError(t, err)
	assert.Equal(t, s.Generation(), s.Boundary())
	_, pending := s.Observe()
	assert.True(t, pending)
	assert.Equal(t, "prompt>", s.FlushSnapshot(false).Text())
}

// A write that ends inside a UTF-8 sequence is not a boundary: the next write
// completes the rune, and the text before it may still be extended.
func TestWriteEndingMidRuneIsNotBoundary(t *testing.T) {
	s := NewScreen(20, 3)
	t.Cleanup(func() { _ = s.Close() })
	_, err := s.Write([]byte("caf\xc3"))
	require.NoError(t, err)
	assert.NotEqual(t, s.Generation(), s.Boundary())

	_, err = s.Write([]byte("\xa9"))
	require.NoError(t, err)
	assert.Equal(t, s.Generation(), s.Boundary())
	assert.Equal(t, "café", s.FlushSnapshot(false).Text())
}

// A write that ends inside an escape sequence or a control string is not a boundary.
func TestWriteEndingInsideSequenceIsNotBoundary(t *testing.T) {
	s := NewScreen(20, 3)
	t.Cleanup(func() { _ = s.Close() })
	steps := []struct {
		write    string
		boundary bool
	}{
		{"\x1b[3", false},
		{"1m", true},
		{"\x1b]0;title", false},
		{"\a", true},
	}
	for _, st := range steps {
		_, err := s.Write([]byte(st.write))
		require.NoError(t, err)
		assert.Equal(t, st.boundary, s.Generation() == s.Boundary(), "after %q", st.write)
	}
}

// A flush that commits the held run is a change at a boundary, so the committed
// frame is one too.
func TestFlushCommitIsBoundary(t *testing.T) {
	s := NewScreen(20, 3)
	t.Cleanup(func() { _ = s.Close() })
	_, err := s.Write([]byte("a"))
	require.NoError(t, err)
	s.Flush()
	assert.Equal(t, s.Generation(), s.Boundary())
	_, pending := s.Observe()
	assert.False(t, pending)
}

// A resize marks a boundary unless a sequence is open, as a write does.
func TestResizeMarksBoundaryUnlessSequenceOpen(t *testing.T) {
	s := NewScreen(20, 3)
	t.Cleanup(func() { _ = s.Close() })
	_, err := s.Write([]byte("ab"))
	require.NoError(t, err)
	s.Resize(10, 2)
	assert.Equal(t, s.Generation(), s.Boundary())

	_, err = s.Write([]byte("\x1b["))
	require.NoError(t, err)
	s.Resize(12, 2)
	assert.NotEqual(t, s.Generation(), s.Boundary())
}

// Close writes out the held run, so the closed screen is final and is a boundary.
func TestCloseCommitIsBoundary(t *testing.T) {
	s := NewScreen(20, 3)
	_, err := s.Write([]byte("prompt> "))
	require.NoError(t, err)
	require.NoError(t, s.Close())
	assert.Equal(t, s.Generation(), s.Boundary())
	assert.Equal(t, "prompt>", s.Snapshot().Text())
}
