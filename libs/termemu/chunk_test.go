package termemu

import (
	"fmt"
	"math/rand/v2"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// chunkStream mixes graphemes that span code points (combining marks, skin
// tone modifiers, ZWJ sequences), wide characters, escape sequences that get
// split, and a query whose reply depends on the bytes arriving in order.
const chunkStream = "ábc中é\x1b[31m👍🏽\x1b[0m\r\n" +
	"👨‍👩‍👧x\x1b[2;3H\x1b[6nŹ\r\n" +
	"日本語̈ ok"

// wrapStream repeats one base and puts marks, wide glyphs and a line break at
// the margin of every narrow width. Matching a mark to its base by content is
// wrong exactly when the bases repeat, so this stream is what the narrow widths
// need.
const wrapStream = "aaaaábbbb́b中中́ccc\r\n" +
	"eeeééxx́\r\naaáá"

// chunkColumns are the widths the invariance tests run at. At 20 columns neither
// stream reaches the right margin, so the narrow widths are what put a base in
// the pending-wrap state, where a mark has to join a cell on the next row.
var chunkColumns = []int{3, 4, 5, 10, 20}

// chunkStreams are the streams every invariance test runs over.
var chunkStreams = map[string]string{"mixed": chunkStream, "wrap": wrapStream}

// requireSameSnapshot compares two snapshots by value, cells and widths
// included. Generation is zeroed because it counts writes. The describe
// comparison runs first so that a failure prints a readable grid.
func requireSameSnapshot(t *testing.T, want, got *Snapshot, msgAndArgs ...any) {
	t.Helper()
	require.Equal(t, describe(want), describe(got), msgAndArgs...)
	wantValue, gotValue := *want, *got
	wantValue.Generation, gotValue.Generation = 0, 0
	require.Equal(t, wantValue, gotValue, msgAndArgs...)
}

func snapshotAfterChunks(t *testing.T, chunks ...string) *Snapshot {
	t.Helper()
	return snapshotAfterChunksSized(t, 20, 6, chunks...)
}

func snapshotAfterChunksSized(t *testing.T, cols, rows int, chunks ...string) *Snapshot {
	t.Helper()
	s := NewScreen(cols, rows)
	t.Cleanup(func() { _ = s.Close() })
	for _, c := range chunks {
		_, err := s.Write([]byte(c))
		require.NoError(t, err)
	}
	s.Flush()
	return s.Snapshot()
}

// snapshotAfterEachChunk observes the screen between every write, the way a
// subscriber or a waiting test does.
func snapshotAfterEachChunk(t *testing.T, cols, rows int, chunks ...string) *Snapshot {
	t.Helper()
	s := NewScreen(cols, rows)
	t.Cleanup(func() { _ = s.Close() })
	for _, c := range chunks {
		_, err := s.Write([]byte(c))
		require.NoError(t, err)
		_ = s.Snapshot()
	}
	// The stream has ended, so the held run is committed before the final read.
	s.Flush()
	return s.Snapshot()
}

func randomChunks(rng *rand.Rand, stream string) []string {
	var chunks []string
	rest := stream
	for len(rest) > 0 {
		n := 1 + rng.IntN(len(rest))
		chunks = append(chunks, rest[:n])
		rest = rest[n:]
	}
	return chunks
}

// forEachStreamAndColumns runs fn for every stream at every width in
// chunkColumns, so a wrap that only one width hits is still covered.
func forEachStreamAndColumns(t *testing.T, fn func(t *testing.T, stream string, cols int)) {
	for name, stream := range chunkStreams {
		for _, cols := range chunkColumns {
			t.Run(fmt.Sprintf("%s/cols=%d", name, cols), func(t *testing.T) {
				fn(t, stream, cols)
			})
		}
	}
}

func TestChunkInvarianceEveryByteOffset(t *testing.T) {
	forEachStreamAndColumns(t, func(t *testing.T, stream string, cols int) {
		want := snapshotAfterChunksSized(t, cols, 6, stream)
		for i := 0; i <= len(stream); i++ {
			requireSameSnapshot(t, want, snapshotAfterChunksSized(t, cols, 6, stream[:i], stream[i:]), "split at byte %d", i)
		}
	})
}

// Observing the screen between writes must not change what it ends up showing.
func TestChunkInvarianceSnapshotAtEverySplit(t *testing.T) {
	forEachStreamAndColumns(t, func(t *testing.T, stream string, cols int) {
		want := snapshotAfterChunksSized(t, cols, 6, stream)
		for i := 0; i <= len(stream); i++ {
			requireSameSnapshot(t, want, snapshotAfterEachChunk(t, cols, 6, stream[:i], stream[i:]), "snapshot at split %d", i)
		}
	})
}

func TestChunkInvarianceSnapshotAfterEveryByte(t *testing.T) {
	forEachStreamAndColumns(t, func(t *testing.T, stream string, cols int) {
		var chunks []string
		for i := range len(stream) {
			chunks = append(chunks, stream[i:i+1])
		}
		requireSameSnapshot(t, snapshotAfterChunksSized(t, cols, 6, stream), snapshotAfterEachChunk(t, cols, 6, chunks...))
	})
}

func TestChunkInvarianceRandomSplitsWithSnapshots(t *testing.T) {
	forEachStreamAndColumns(t, func(t *testing.T, stream string, cols int) {
		want := snapshotAfterChunksSized(t, cols, 6, stream)
		rng := rand.New(rand.NewPCG(2, 2))
		for iter := range 60 {
			chunks := randomChunks(rng, stream)
			requireSameSnapshot(t, want, snapshotAfterEachChunk(t, cols, 6, chunks...), "iteration %d, chunks %q", iter, chunks)
		}
	})
}

// A subscriber that snapshots on each notification runs on another goroutine,
// so its observations land at arbitrary points between the writes.
func TestChunkInvarianceWithSubscriberSnapshots(t *testing.T) {
	forEachStreamAndColumns(t, func(t *testing.T, stream string, cols int) {
		want := snapshotAfterChunksSized(t, cols, 6, stream)
		rng := rand.New(rand.NewPCG(3, 3))
		for iter := range 30 {
			chunks := randomChunks(rng, stream)
			s := NewScreen(cols, 6)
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
	})
}

func TestChunkInvarianceByteByByte(t *testing.T) {
	forEachStreamAndColumns(t, func(t *testing.T, stream string, cols int) {
		var chunks []string
		for i := range len(stream) {
			chunks = append(chunks, stream[i:i+1])
		}
		requireSameSnapshot(t, snapshotAfterChunksSized(t, cols, 6, stream), snapshotAfterChunksSized(t, cols, 6, chunks...))
	})
}

func TestChunkInvarianceRandomSplits(t *testing.T) {
	forEachStreamAndColumns(t, func(t *testing.T, stream string, cols int) {
		want := snapshotAfterChunksSized(t, cols, 6, stream)
		rng := rand.New(rand.NewPCG(1, 1))
		for iter := range 60 {
			chunks := randomChunks(rng, stream)
			requireSameSnapshot(t, want, snapshotAfterChunksSized(t, cols, 6, chunks...), "iteration %d, chunks %q", iter, chunks)
		}
	})
}

// querySplitStream has two queries whose replies must come out identically no
// matter where the reads split them. No snapshot is taken, so a reply that is
// held back shows up as a timeout rather than being masked by a flush.
const querySplitStream = "ab\x1b[2;3H\x1b[6nc\x1b]11;?\x1b\\d"

const querySplitReplies = "\x1b[2;3R\x1b]11;rgb:0000/0000/0000\a"

// oscSentinelQuery is written after the chunks under test. Its reply is the last
// one the screen owes, and replies are delivered in order, so once it has arrived
// every earlier reply is final. Comparing the replies before it exactly catches a
// late or duplicate reply, which waiting for the expected bytes alone would not.
const (
	oscSentinelQuery = "\x1b]10;?\x1b\\"
	oscSentinelReply = "\x1b]10;rgb:ffff/ffff/ffff\a"
)

func repliesAfterChunks(t *testing.T, chunks ...string) string {
	t.Helper()
	var replies syncBuffer
	s := NewScreen(20, 6, WithReplies(&replies))
	t.Cleanup(func() { _ = s.Close() })
	for _, c := range append(chunks, oscSentinelQuery) {
		_, err := s.Write([]byte(c))
		require.NoError(t, err)
	}
	require.Eventually(t, func() bool { return strings.HasSuffix(replies.String(), oscSentinelReply) }, 5*time.Second, time.Millisecond,
		"sentinel reply for chunks %q: got %q", chunks, replies.String())
	got := strings.TrimSuffix(replies.String(), oscSentinelReply)
	require.Equal(t, querySplitReplies, got, "replies for chunks %q", chunks)
	return got
}

func TestChunkInvarianceRepliesEveryByteOffset(t *testing.T) {
	for i := 0; i <= len(querySplitStream); i++ {
		repliesAfterChunks(t, querySplitStream[:i], querySplitStream[i:])
	}
}

// A snapshot between writes must leave the outcome alone. The cases are a wide
// grapheme and an ASCII run that reach the right margin on a two-column screen,
// and a line that fills a 20-column row. Each is fed once uninterrupted and once
// with a snapshot after every chunk, and the final screens must match.
func TestChunkInvarianceSnapshotsNeverChangeTheScreen(t *testing.T) {
	for _, tc := range []struct {
		name       string
		cols, rows int
		chunks     []string
	}{
		{"wide grapheme at margin", 2, 2, []string{"中", "中", "́", "́"}},
		{"ascii across a newline", 2, 2, []string{"a", "\n", "c", "c", "́", "b"}},
		{"base in last column", 20, 4, []string{"abcdefghijklmnopqrst", "́", "x"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			want := snapshotAfterChunksSized(t, tc.cols, tc.rows, tc.chunks...)
			s := NewScreen(tc.cols, tc.rows)
			t.Cleanup(func() { _ = s.Close() })
			for _, c := range tc.chunks {
				_, err := s.Write([]byte(c))
				require.NoError(t, err)
				_ = s.Snapshot()
			}
			s.Flush()
			requireSameSnapshot(t, want, s.Snapshot())
		})
	}
}

// Writes, observations, flushes and subscriber snapshots run at once. Under -race
// this checks the locking the screen's comments rely on, and the final screen
// must match a serial run of the same bytes whatever the interleaving was. Each
// round splits the stream differently, so a mark lands after a flush in some
// rounds and in the same write as its base in others.
func TestScreenConcurrentWriteObserveFlushSubscribe(t *testing.T) {
	stream := wrapStream + chunkStream
	want := snapshotAfterChunks(t, stream)
	rng := rand.New(rand.NewPCG(5, 5))
	for round := range 10 {
		chunks := randomChunks(rng, stream)
		s := NewScreen(20, 6)
		cancel := s.Subscribe(func() {
			_ = s.Snapshot()
			_ = s.Generation()
		})

		stop := make(chan struct{})
		done := make(chan struct{})
		go func() {
			defer close(done)
			var last uint64
			for {
				select {
				case <-stop:
					return
				default:
				}
				snap, _ := s.Observe()
				if snap.Generation < last {
					t.Errorf("generation went back from %d to %d", last, snap.Generation)
				}
				last = snap.Generation
				_ = s.FlushSnapshot(false)
				s.Flush()
				_, _ = s.ObserveWithScrollback()
			}
		}()

		for _, c := range chunks {
			_, err := s.Write([]byte(c))
			require.NoError(t, err)
		}
		close(stop)
		<-done
		cancel()
		s.Flush()
		requireSameSnapshot(t, want, s.Snapshot(), "round %d, chunks %q", round, chunks)
		require.NoError(t, s.Close())
	}
}

// insertStream puts insert mode through the middle of a line, a wide glyph, a
// pending wrap at the margin and a reset, so the IRM sequences are split at every
// byte as well as the text they affect.
const insertStream = "abcd\x1b[2D\x1b[4hXY\x1b[31m世\x1b[4l\x1b[2;2H\x1b[4hZ\x1b[4lQ" +
	"\x1b[1;4H\x1b[4hdd\x1b[4lW"

// Insert mode must not depend on where the program's writes end, including a
// write that ends inside a mode sequence.
func TestChunkInvarianceInsertMode(t *testing.T) {
	for _, cols := range chunkColumns {
		want := snapshotAfterChunksSized(t, cols, 6, insertStream)
		for i := 0; i <= len(insertStream); i++ {
			requireSameSnapshot(t, want, snapshotAfterChunksSized(t, cols, 6, insertStream[:i], insertStream[i:]), "cols %d, split at byte %d", cols, i)
		}
	}
}

// insertWrapCases are insert-mode streams whose result must not depend on the
// read boundaries. Each one is fed whole, then split at every byte offset, and
// every split must give the same screen as the whole write.
var insertWrapCases = []struct {
	name       string
	cols, rows int
	stream     string
	want       string
}{
	{"full row, CSI split after ESC", 4, 2, "abcd\x1b[4hX", "abcd\nX"},
	{"wide glyph fills the last two columns", 4, 2, "\x1b[4hab世X", "ab世\nX"},
	{"wrapped blank after a scroll", 4, 2, "abcdwxyz \x1b[4hX", "wxyz\n X"},
	{"plain wide glyph fills the last two columns", 4, 2, "ab世X", "ab世\nX"},
	{"wide glyph at the margin, then an insertion", 4, 2, "\x1b[4hab世XY", "ab世\nXY"},
	{"wide glyph at the margin, then a wide glyph", 4, 2, "\x1b[4hab世世", "ab世\n世"},
	{"insert before a wide glyph", 10, 2, "a世b\x1b[1;2H\x1b[4hX", "aX世b"},
	{"insert a wide glyph before a wide glyph", 10, 2, "a世b\x1b[1;2H\x1b[4h世", "a世世b"},
	{"REP repeats the inserted character", 12, 2, "abc\r\x1b[4hX\x1b[2b", "XXXabc"},
	{"wrap under origin mode with a top margin", 4, 6, "\x1b[2;5r\x1b[?6h\x1b[1;1Habcd\x1b[4hX", "\nabcd\nX"},
	{"wrap scrolls the margin under origin mode", 4, 6, "\x1b[2;5r\x1b[?6h\x1b[4;1Habcd\x1b[4hX", "\n\n\nabcd\nX"},
	{"wide glyph shifted to the margin", 4, 2, "a世\x1b[1;2H\x1b[4hX", "aX世"},
}

func TestChunkInvarianceInsertWrapCases(t *testing.T) {
	for _, tc := range insertWrapCases {
		t.Run(tc.name, func(t *testing.T) {
			want := snapshotAfterChunksSized(t, tc.cols, tc.rows, tc.stream)
			require.Equal(t, tc.want, want.Text())
			for i := 0; i <= len(tc.stream); i++ {
				requireSameSnapshot(t, want, snapshotAfterChunksSized(t, tc.cols, tc.rows, tc.stream[:i], tc.stream[i:]), "split at byte %d", i)
			}
		})
	}
}

// controlStringStreams hold a control string between insert-mode output and the
// visible text. The string's payload must never reach the grid or be cut short
// by an insertion, wherever the reads split it.
var controlStringStreams = []string{
	"\x1b[4h\x1bPqDATA\x1b\\V\r\n",
	"\x1b[4h\x1bP1;2|HIDDEN\x1b\\V\r\n",
	"\x1b[4h\x90qDATA\x9cV\r\n",
	"\x1b[4h\x1b_APCDATA\x1b\\V\r\n",
	"\x1b[4h\x1b^PMDATA\x1b\\V\r\n",
	"\x1b[4h\x1bXSOSDATA\x1b\\V\r\n",
	"\x1b[4h\x1b]0;HIDDEN\aV\r\n",
	"\x1b[4h\x1b]0;HIDDEN\x1b\\V\r\n",
}

func TestChunkInvarianceControlStrings(t *testing.T) {
	for _, stream := range controlStringStreams {
		t.Run(fmt.Sprintf("%q", stream), func(t *testing.T) {
			want := snapshotAfterChunksSized(t, 20, 6, stream)
			require.Equal(t, "V", want.Text())
			for i := 0; i <= len(stream); i++ {
				requireSameSnapshot(t, want, snapshotAfterChunksSized(t, 20, 6, stream[:i], stream[i:]), "split at byte %d", i)
			}
		})
	}
}

// distinctValues is a text filter that replaces each HIDDEN or VISIBLE with
// [VALUE] and the index of that value among the distinct ones it has seen. A
// HIDDEN that reaches the filter takes index 0 and shifts the visible value to 1,
// so the output shows a control string that leaked into the text.
func distinctValues() func(string) string {
	seen := map[string]int{}
	re := regexp.MustCompile(`HIDDEN|VISIBLE`)
	return func(s string) string {
		return re.ReplaceAllStringFunc(s, func(m string) string {
			if _, ok := seen[m]; !ok {
				seen[m] = len(seen)
			}
			return fmt.Sprintf("[VALUE][%d]", seen[m])
		})
	}
}

// A text filter must not see a control string's payload, so a value inside one
// is never replaced. The filter state is per screen, so each run gets its own.
func TestChunkInvarianceControlStringsWithFilter(t *testing.T) {
	streams := []string{
		"\x1bP1;2|HIDDEN\x1b\\VISIBLE\r\n",
		"\x1b]0;HIDDEN\aVISIBLE\r\n",
		"\x1b_HIDDEN\x1b\\VISIBLE\r\n",
	}
	for _, stream := range streams {
		t.Run(fmt.Sprintf("%q", stream), func(t *testing.T) {
			snapshotWith := func(chunks ...string) *Snapshot {
				s := NewScreen(20, 6, WithTextFilter(distinctValues()))
				t.Cleanup(func() { _ = s.Close() })
				for _, c := range chunks {
					_, err := s.Write([]byte(c))
					require.NoError(t, err)
				}
				s.Flush()
				return s.Snapshot()
			}
			want := snapshotWith(stream)
			require.Equal(t, "[VALUE][0]", want.Text())
			for i := 0; i <= len(stream); i++ {
				requireSameSnapshot(t, want, snapshotWith(stream[:i], stream[i:]), "split at byte %d", i)
			}
		})
	}
}

// The mapping is decided per token, so no split point can change it. The
// streams put a line feed next to each state the decoder can be in when a write
// ends: a CSI, a DCS or OSC payload, and a reset.
func TestChunkInvarianceLFMapping(t *testing.T) {
	streams := map[string]string{
		"modes":   "ab\ncd\x1b[20l\nef\x1bc\ngh\x1b[20h\nij\r\n",
		"strings": "ab\x1bP\nq\x1b\\\x1b]0;x\ny\x07z\ncd\n",
		"wrap":    wrapStream + "\n",
	}
	for name, stream := range streams {
		t.Run(name, func(t *testing.T) {
			snapshotWith := func(chunks ...string) *Snapshot {
				s := NewScreen(4, 6, WithLFMapping())
				t.Cleanup(func() { _ = s.Close() })
				for _, c := range chunks {
					_, err := s.Write([]byte(c))
					require.NoError(t, err)
				}
				s.Flush()
				return s.Snapshot()
			}
			want := snapshotWith(stream)
			for i := 0; i <= len(stream); i++ {
				requireSameSnapshot(t, want, snapshotWith(stream[:i], stream[i:]), "split at byte %d", i)
			}
			bytewise := make([]string, 0, len(stream))
			for i := range len(stream) {
				bytewise = append(bytewise, stream[i:i+1])
			}
			requireSameSnapshot(t, want, snapshotWith(bytewise...), "one byte per write")
		})
	}
}
