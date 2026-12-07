package termemu

import (
	"bytes"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
)

// An OSC ended by BEL is read by the decoder only when its introducer is in the
// bytes it is given. A filtered screen must read the text after such an OSC as
// ordinary text whatever the write boundaries, so a value after the title is
// still replaced.
func TestFilterAfterOSCSplitAtBELMatchesWholeWrite(t *testing.T) {
	const stream = "\x1b]0;title\x07ORIGINAL"
	filter := func(s string) string { return strings.ReplaceAll(s, "ORIGINAL", "[TOKEN]") }

	whole := NewScreen(40, 3, WithTextFilter(filter))
	t.Cleanup(func() { _ = whole.Close() })
	_, _ = whole.Write([]byte(stream))
	whole.Flush()
	want := whole.Snapshot().Text()
	assert.Equal(t, "[TOKEN]", want)

	for cut := 1; cut < len(stream); cut++ {
		split := NewScreen(40, 3, WithTextFilter(filter))
		_, _ = split.Write([]byte(stream[:cut]))
		_, _ = split.Write([]byte(stream[cut:]))
		split.Flush()
		assert.Equal(t, want, split.Snapshot().Text(), "split at %d", cut)
		_ = split.Close()
	}
}

// Writes from several goroutines share the raw log, which must see every byte
// without a data race. The race detector is what fails this test if the log is
// written outside the writer lock.
func TestConcurrentWritesShareRawLogSafely(t *testing.T) {
	var log bytes.Buffer
	s := NewScreen(20, 5, WithRawLog(&log))
	t.Cleanup(func() { _ = s.Close() })

	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for range 200 {
				_, _ = s.Write([]byte("x\r\n"))
			}
		})
	}
	wg.Wait()
	assert.Equal(t, 4*200*3, log.Len())
}

// Concealed text is drawn as blanks of its width, so a wait cannot match it.
func TestConcealedTextShowsAsBlanks(t *testing.T) {
	s := NewScreen(40, 3)
	t.Cleanup(func() { _ = s.Close() })
	_, _ = s.Write([]byte("\x1b[8mhidden\x1b[0m shown"))
	s.Flush()
	assert.Equal(t, "       shown", s.Snapshot().Text())
}
