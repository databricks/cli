package termemu

import (
	"math/rand/v2"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// replaceTmp is a filter in the style of the acceptance replacements: a path
// prefix becomes a placeholder, so the text is shorter than the value.
func replaceTmp(s string) string {
	return strings.ReplaceAll(s, "/tmp/dir", "[TMP]")
}

// filteredChunks writes chunks to a screen with replaceTmp, optionally
// snapshotting after every write, then flushes the held run the way an idle
// gap does, and returns the final snapshot.
func filteredChunks(t *testing.T, cols, rows int, observe bool, chunks ...string) *Snapshot {
	t.Helper()
	s := NewScreen(cols, rows, WithTextFilter(replaceTmp))
	t.Cleanup(func() { _ = s.Close() })
	for _, c := range chunks {
		_, err := s.Write([]byte(c))
		require.NoError(t, err)
		if observe {
			_ = s.Snapshot()
		}
	}
	s.Flush()
	return s.Snapshot()
}

// feed2 writes stream to a fresh screen with the filter f and returns its
// snapshot after a Flush, which the caller needs when the stream ends in a run.
func feed2(t *testing.T, cols, rows int, f func(string) string, stream string) *Snapshot {
	t.Helper()
	s := NewScreen(cols, rows, WithTextFilter(f))
	t.Cleanup(func() { _ = s.Close() })
	_, err := s.Write([]byte(stream))
	require.NoError(t, err)
	s.Flush()
	return s.Snapshot()
}

func TestTextFilterReplacesWithinOneWrite(t *testing.T) {
	snap := feed2(t, 20, 3, replaceTmp, "cd /tmp/dir/x\r\n")
	assert.Equal(t, "cd [TMP]/x", snap.Text())
}

// A value split at any byte, with or without observations between the parts,
// must come out exactly as the unsplit value does.
func TestTextFilterSplitAtEveryByte(t *testing.T) {
	stream := "run /tmp/dir/some/long/path ok\r\nend /tmp/dir\r\n"
	want := filteredChunks(t, 40, 6, false, stream)
	require.True(t, want.Contains("run [TMP]/some/long/path ok"), want.Text())
	for i := 0; i <= len(stream); i++ {
		requireSameSnapshot(t, want, filteredChunks(t, 40, 6, false, stream[:i], stream[i:]), "split at %d", i)
		requireSameSnapshot(t, want, filteredChunks(t, 40, 6, true, stream[:i], stream[i:]), "observed split at %d", i)
	}
}

func TestTextFilterRandomSplitsWithObservations(t *testing.T) {
	stream := "a /tmp/dir/b\x1b[2;1Hc /tmp/dir\r\n\x1b[0mz /tmp/di"
	stream += "r/q"
	want := filteredChunks(t, 30, 5, false, stream)
	rng := rand.New(rand.NewPCG(7, 7))
	for iter := range 100 {
		chunks := randomChunks(rng, stream)
		requireSameSnapshot(t, want, filteredChunks(t, 30, 5, true, chunks...), "iteration %d, chunks %q", iter, chunks)
	}
}

// An escape sequence inside a value ends the printable run, so the value is
// not replaced. The filter sees text, not the rendition changes that split it.
func TestTextFilterDoesNotReplaceValueSplitByEscape(t *testing.T) {
	snap := feed2(t, 40, 3, replaceTmp, "/tmp/\x1b[31mdir\x1b[0m\r\n")
	assert.True(t, snap.Contains("/tmp/dir"), snap.Text())
	assert.False(t, snap.Contains("[TMP]"), snap.Text())
}

// Replacement output shorter or longer than the value is laid out at the
// width of the replacement, so a wrap happens where the terminal would wrap.
func TestTextFilterLayoutFollowsReplacementWidth(t *testing.T) {
	longer := func(s string) string { return strings.ReplaceAll(s, "AB", "0123456789XY") }
	snap := feed2(t, 10, 3, longer, "x AB y\r\n")
	assert.Equal(t, "x 01234567\n89XY y", snap.Text())

	// The unfiltered value would wrap after "/tmp/dir/a"; the placeholder is
	// shorter, so the same row wraps later.
	shorter := func(s string) string { return strings.ReplaceAll(s, "/tmp/dir", "T") }
	snap = feed2(t, 10, 3, shorter, "01234567 /tmp/dir/ab\r\n")
	assert.Equal(t, "01234567 T\n/ab", snap.Text())
}

// The held run is invisible until something commits it: Snapshot shows only
// the committed screen, so an observation cannot split a value.
func TestTextFilterHeldRunInvisibleUntilFlush(t *testing.T) {
	s := NewScreen(40, 3, WithTextFilter(replaceTmp))
	t.Cleanup(func() { _ = s.Close() })

	_, _ = s.Write([]byte("prompt: /tmp/dir"))
	assert.Empty(t, s.Snapshot().Text(), "a held run is not shown before a flush")

	gen := s.Generation()
	s.Flush()
	assert.Equal(t, "prompt: [TMP]", s.Snapshot().Text())
	assert.Greater(t, s.Generation(), gen, "a flush that commits bumps the generation")

	gen = s.Generation()
	s.Flush()
	assert.Equal(t, gen, s.Generation(), "a flush with nothing held changes nothing")
}

// A value that arrives in two parts with a flush between them is not replaced:
// the flush commits the first part as text, and the second part does not join it.
func TestTextFilterFlushAfterPartialValueCommitsWhatIsHeld(t *testing.T) {
	s := NewScreen(40, 3, WithTextFilter(replaceTmp))
	t.Cleanup(func() { _ = s.Close() })
	_, _ = s.Write([]byte("x /tmp/d"))
	s.Flush()
	assert.Equal(t, "x /tmp/d", s.Snapshot().Text(), "a flush commits the text it has, which is what an idle gap does")
	_, _ = s.Write([]byte("ir/x"))
	s.Flush()
	assert.Equal(t, "x /tmp/dir/x", s.Snapshot().Text(), "a value split by a flush is not replaced")
}

func TestTextFilterCloseCommitsHeldRun(t *testing.T) {
	s := NewScreen(40, 3, WithTextFilter(replaceTmp))
	_, _ = s.Write([]byte("end /tmp/dir"))
	require.NoError(t, s.Close())
	assert.Equal(t, "end [TMP]", s.Snapshot().Text())
}

func TestTextFilterResizeCommitsHeldRunOnOldScreen(t *testing.T) {
	s := NewScreen(20, 3, WithTextFilter(replaceTmp))
	t.Cleanup(func() { _ = s.Close() })
	_, _ = s.Write([]byte("x /tmp/dir"))
	s.Resize(8, 3)
	snap := s.Snapshot()
	assert.Equal(t, 8, snap.Cols)
	assert.Equal(t, "x [TMP]", snap.Text())
}

// Filtering is applied only to the text of the run. The identity filter must
// leave every snapshot the same as a screen without the option.
func TestTextFilterIdentityMatchesUnfiltered(t *testing.T) {
	want := snapshotAfterChunks(t, chunkStream)
	s := NewScreen(20, 6, WithTextFilter(func(s string) string { return s }))
	t.Cleanup(func() { _ = s.Close() })
	for i := range len(chunkStream) {
		_, _ = s.Write([]byte(chunkStream[i : i+1]))
		_ = s.Snapshot()
	}
	s.Flush()
	requireSameSnapshot(t, want, s.Snapshot())
}

func TestTextFilterRepliesUnaffected(t *testing.T) {
	var replies syncBuffer
	s := NewScreen(20, 6, WithReplies(&replies), WithTextFilter(replaceTmp))
	t.Cleanup(func() { _ = s.Close() })
	for i := range len(querySplitStream) {
		_, _ = s.Write([]byte(querySplitStream[i : i+1]))
	}
	require.Eventually(t, func() bool { return replies.String() == querySplitReplies }, 5*time.Second, time.Millisecond)
}

// A run longer than the hold-back cap is committed in parts, and the filter
// still sees every byte, so the text comes out whole.
func TestTextFilterLongRunIsCommittedInParts(t *testing.T) {
	long := strings.Repeat("ab", 5000)
	s := NewScreen(120, 60, WithTextFilter(func(s string) string { return strings.ReplaceAll(s, "b", "B") }))
	t.Cleanup(func() { _ = s.Close() })
	for i := 0; i < len(long); i += 700 {
		end := min(i+700, len(long))
		_, _ = s.Write([]byte(long[i:end]))
	}
	s.Flush()
	assert.Equal(t, strings.Repeat("aB", 60), s.Snapshot().Text()[:120])
}

func TestTextFilterSubscriberSnapshotsMatchPlain(t *testing.T) {
	want := snapshotAfterChunks(t, chunkStream)
	rng := rand.New(rand.NewPCG(4, 4))
	for iter := range 30 {
		chunks := randomChunks(rng, chunkStream)
		s := NewScreen(20, 6, WithTextFilter(func(s string) string { return s }))
		cancel := s.Subscribe(func() { _ = s.Snapshot() })
		for _, c := range chunks {
			_, err := s.Write([]byte(c))
			require.NoError(t, err)
		}
		cancel()
		s.Flush()
		requireSameSnapshot(t, want, s.Snapshot(), "iteration %d, chunks %q", iter, chunks)
		require.NoError(t, s.Close())
	}
}

// A pause inside a grapheme cluster must not split it, with or without a
// filter: the mark that arrives after the flush joins its base. The identity
// filter isolates the grapheme handling from the replacement itself.
func TestFilteredFlushKeepsCombiningMarkWithBase(t *testing.T) {
	for _, tc := range []struct {
		name   string
		filter func(string) string
	}{
		{"identity", func(s string) string { return s }},
		{"unrelated replacement", replaceTmp},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := NewScreen(20, 3, WithTextFilter(tc.filter))
			t.Cleanup(func() { _ = s.Close() })
			_, err := s.Write([]byte("e"))
			require.NoError(t, err)
			s.Flush()
			_, err = s.Write([]byte("́x"))
			require.NoError(t, err)
			s.Flush()
			assert.Equal(t, "éx", s.Snapshot().Text())
		})
	}
}

// A shrinking resize moves the cursor, and the base cell of the last
// grapheme may then lie outside the screen. A mark that follows must not
// reach for that cell: the filtered screen must match an unfiltered one, which
// clears the anchor on every resize.
func TestFilteredResizeClearsCombiningAnchor(t *testing.T) {
	run := func(s *Screen) *Snapshot {
		t.Helper()
		_, err := s.Write([]byte("xxxxxxxxe"))
		require.NoError(t, err)
		s.Resize(5, 3)
		_, err = s.Write([]byte("́"))
		require.NoError(t, err)
		s.Flush()
		return s.Snapshot()
	}
	ref := NewScreen(20, 3)
	t.Cleanup(func() { _ = ref.Close() })
	want := run(ref)
	for _, tc := range []struct {
		name   string
		filter func(string) string
	}{
		{"identity", func(s string) string { return s }},
		{"unrelated replacement", replaceTmp},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := NewScreen(20, 3, WithTextFilter(tc.filter))
			t.Cleanup(func() { _ = s.Close() })
			requireSameSnapshot(t, want, run(s))
		})
	}
}
