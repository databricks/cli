package cmdio

import (
	"errors"
	"io"
	"strings"
	"sync"
	"testing"

	"github.com/charmbracelet/colorprofile"
	"github.com/stretchr/testify/assert"
)

// partialWriter accepts n bytes and then fails with err.
type partialWriter struct {
	n   int
	err error
}

func (w partialWriter) Write([]byte) (int, error) {
	return w.n, w.err
}

func TestProfileWriterCountsCallerBytes(t *testing.T) {
	errBoom := errors.New("boom")
	styled := "\x1b[1mhello\x1b[0m"

	// Plain input reaches the destination unchanged, so a short write carries
	// through as the destination reported it.
	w := &profileWriter{w: partialWriter{2, errBoom}, profile: colorprofile.NoTTY}
	n, err := w.Write([]byte("hello"))
	assert.Equal(t, 2, n)
	assert.ErrorIs(t, err, errBoom)

	// Once escapes were stripped the destination's count has no position in
	// the input, so an error reports nothing written.
	n, err = w.Write([]byte(styled))
	assert.Equal(t, 0, n)
	assert.ErrorIs(t, err, errBoom)

	// A successful stripped write is counted in the caller's bytes.
	var b strings.Builder
	w = &profileWriter{w: &b, profile: colorprofile.NoTTY}
	n, err = w.Write([]byte(styled))
	assert.NoError(t, err)
	assert.Equal(t, len(styled), n)
	assert.Equal(t, "hello", b.String())
}

func TestProfileWriterConcurrentWrites(t *testing.T) {
	// One Renderer writer is shared by every goroutine that logs, such as the deploy's parallel
	// resource workers; its destination need not be safe for concurrent writes.
	var b strings.Builder
	w := &profileWriter{w: &b, profile: colorprofile.NoTTY}
	const n = 50
	var wg sync.WaitGroup
	for range n {
		wg.Go(func() {
			_, err := w.Write([]byte("\x1b[1mline\x1b[0m\n"))
			assert.NoError(t, err)
		})
	}
	wg.Wait()
	assert.Equal(t, strings.Repeat("line\n", n), b.String())
}

func TestTeaColorProfile(t *testing.T) {
	c := NewTestIO(nil, io.Discard, io.Discard).capabilities
	assert.Equal(t, colorprofileFromTermenv(c.termProfile), teaColorProfile(c, true))
	assert.NotEqual(t, colorprofile.Ascii, teaColorProfile(c, true))
	assert.Equal(t, colorprofile.Ascii, teaColorProfile(c, false))
}

func TestWriterDownsamplesToProfile(t *testing.T) {
	r := &Renderer{profile: colorprofile.ANSI}
	link := Hyperlink("https://h.test", "docs")
	styled := "\x1b[38;2;143;179;220mlabel\x1b[m " + link

	var b strings.Builder
	_, err := r.Writer(&b).Write([]byte(styled))
	assert.NoError(t, err)
	// Truecolor SGR becomes the nearest 16-color code; the hyperlink survives.
	assert.Equal(t, "\x1b[94mlabel\x1b[m "+link, b.String())
}
