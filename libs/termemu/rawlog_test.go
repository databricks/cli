package termemu

import (
	"bytes"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// rawChunks is a stream split at points that cut an escape sequence and a
// grapheme, so the raw log is checked against bytes the screen holds back.
var rawChunks = []string{"ab\x1b[3", "1mred\x1b[0m ", "👍🏽 x", "\r\nlast"}

func TestRawLogGetsEveryByteUnfiltered(t *testing.T) {
	var raw bytes.Buffer
	s := NewScreen(20, 4, WithRawLog(&raw))
	t.Cleanup(func() { _ = s.Close() })
	for _, c := range rawChunks {
		_, err := s.Write([]byte(c))
		require.NoError(t, err)
	}
	assert.Equal(t, strings.Join(rawChunks, ""), raw.String())
}

// The raw log sees the text before the filter rewrites it, and the screen shows
// the rewritten text. The order of the two is what the log must preserve.
func TestRawLogGetsTextBeforeFilter(t *testing.T) {
	var raw bytes.Buffer
	upper := func(s string) string { return strings.ToUpper(s) }
	s := NewScreen(20, 4, WithRawLog(&raw), WithTextFilter(upper))
	t.Cleanup(func() { _ = s.Close() })
	for _, c := range rawChunks {
		_, err := s.Write([]byte(c))
		require.NoError(t, err)
	}
	s.Flush()
	assert.Equal(t, strings.Join(rawChunks, ""), raw.String())
	assert.Contains(t, s.Snapshot().Text(), "RED")
}

// The log's content does not depend on how the program's output was split into
// writes, just as the screen's does not.
func TestRawLogChunkInvariant(t *testing.T) {
	stream := chunkStream
	var whole bytes.Buffer
	ws := NewScreen(10, 6, WithRawLog(&whole))
	_, _ = ws.Write([]byte(stream))
	_ = ws.Close()

	for _, size := range []int{1, 2, 3, 7} {
		var split bytes.Buffer
		sc := NewScreen(10, 6, WithRawLog(&split), WithTextFilter(strings.ToUpper))
		for i := 0; i < len(stream); i += size {
			end := min(i+size, len(stream))
			_, _ = sc.Write([]byte(stream[i:end]))
		}
		_ = sc.Close()
		assert.Equal(t, whole.String(), split.String(), "chunk size %d", size)
	}
}

// The log keeps receiving bytes after Close. A caller that closes the screen
// early still has every byte the program wrote, while Write reports the closed
// screen.
func TestRawLogKeepsBytesAfterClose(t *testing.T) {
	var raw bytes.Buffer
	s := NewScreen(20, 4, WithRawLog(&raw))
	_, _ = s.Write([]byte("before"))
	require.NoError(t, s.Close())

	n, err := s.Write([]byte(" after"))
	require.ErrorIs(t, err, os.ErrClosed)
	assert.Equal(t, 0, n)
	assert.Equal(t, "before after", raw.String())
}

// The line feed mapping changes what the emulator is given, not what the log
// records: the log keeps the bytes the program wrote, LF and all.
func TestRawLogUnchangedByLFMapping(t *testing.T) {
	const stream = "ab\ncd\x1b[20l\nef\x1bc\ngh\r\n"
	var raw bytes.Buffer
	s := NewScreen(10, 4, WithRawLog(&raw), WithLFMapping())
	t.Cleanup(func() { _ = s.Close() })
	for i := range len(stream) {
		_, err := s.Write([]byte(stream[i : i+1]))
		require.NoError(t, err)
	}
	s.Flush()
	assert.Equal(t, stream, raw.String())
	// ESC c cleared the screen, so only what followed it is shown, with the mapping.
	assert.Equal(t, "\ngh", s.Snapshot().Text())
}

// The log is written synchronously, on the caller's goroutine: Write has not
// returned while the log is still blocked on it.
func TestRawLogWriteIsSynchronous(t *testing.T) {
	log := newGatedRawWriter()
	s := NewScreen(20, 4, WithRawLog(log))
	t.Cleanup(func() { _ = s.Close() })

	done := make(chan struct{})
	go func() {
		_, _ = s.Write([]byte("x"))
		close(done)
	}()
	<-log.entered
	select {
	case <-done:
		t.Fatal("Write returned before the raw log took its bytes")
	default:
	}
	close(log.release)
	<-done
}

// A blocked log holds the caller, not the screen's lock: Snapshot and Resize
// are not kept waiting by it.
func TestRawLogBlockDoesNotHoldScreenLock(t *testing.T) {
	log := newGatedRawWriter()
	s := NewScreen(20, 4, WithRawLog(log))
	t.Cleanup(func() { _ = s.Close() })

	done := make(chan struct{})
	go func() {
		_, _ = s.Write([]byte("x"))
		close(done)
	}()
	<-log.entered

	snapped := make(chan struct{})
	go func() {
		_ = s.Snapshot()
		s.Resize(30, 5)
		close(snapped)
	}()
	select {
	case <-snapped:
	case <-time.After(5 * time.Second):
		t.Fatal("Snapshot and Resize waited for the raw log")
	}
	close(log.release)
	<-done
}

// gatedRawWriter blocks its first write until release is closed. entered is
// closed once that write has started. Only the writing goroutine calls it.
type gatedRawWriter struct {
	entered chan struct{}
	release chan struct{}
	written bool
}

func newGatedRawWriter() *gatedRawWriter {
	return &gatedRawWriter{entered: make(chan struct{}), release: make(chan struct{})}
}

func (w *gatedRawWriter) Write(p []byte) (int, error) {
	if !w.written {
		w.written = true
		close(w.entered)
		<-w.release
	}
	return len(p), nil
}

// Insert mode is injected into the screen's copy of the stream only. The log keeps
// the program's bytes, so a replay of it reaches the same insert mode itself.
func TestRawLogKeepsInsertModeBytes(t *testing.T) {
	stream := "abc\x1b[2D\x1b[4hXYZ\x1b[4l\x1b[1;4H\x1b[4hW世\x1b[4l"
	var raw bytes.Buffer
	s := NewScreen(6, 2, WithRawLog(&raw))
	t.Cleanup(func() { _ = s.Close() })
	_, err := s.Write([]byte(stream))
	require.NoError(t, err)
	s.Flush()
	assert.Equal(t, stream, raw.String())
	assert.NotContains(t, raw.String(), "\x1b[2@")
}
