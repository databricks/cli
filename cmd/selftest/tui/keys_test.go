package tui

import (
	"bytes"
	"io"
	"os"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// waitForKeys fails the test when run does not return within a few seconds.
func waitForKeys(t *testing.T, run func() error) {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- run() }()
	select {
	case err := <-done:
		require.NoError(t, err)
	case <-time.After(5 * time.Second):
		t.Fatal("keys did not return")
	}
}

// lockedBuffer stands in for stderr: the model prints from the event loop
// while bubbletea's renderer writes from its own goroutine.
type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

func TestRunDecodedKeysExitsAtEOF(t *testing.T) {
	var out lockedBuffer
	waitForKeys(t, func() error { return runDecodedKeys(t.Context(), strings.NewReader("a"), &out, 0, nil) })
	assert.Contains(t, out.String(), `key="a" code=U+0061`)
	assert.Contains(t, out.String(), `decoded="a" text="a"`)
}

func TestRunDecodedKeysExitsOnDoubleCtrlC(t *testing.T) {
	// The pipe stays open after the data, so EOF can't end the program: only
	// the second Ctrl+C can.
	r, w := io.Pipe()
	t.Cleanup(func() { _ = w.Close() })
	go func() { _, _ = w.Write([]byte("a\x03\x03")) }()

	var out lockedBuffer
	waitForKeys(t, func() error { return runDecodedKeys(t.Context(), r, &out, 0, nil) })
	assert.Equal(t, 2, strings.Count(out.String(), `key="ctrl+c"`))
}

// openInput returns stdin that stays open, so only a quit can end the program.
// It is an io.Pipe, not an os.Pipe: bubbletea can't cancel its read of a pipe
// on Windows, and closing an os.Pipe there waits for that read, which hangs the
// test. Closing the io.Pipe writer ends the read with EOF on every OS.
func openInput(t *testing.T) io.Reader {
	r, w := io.Pipe()
	t.Cleanup(func() { _ = w.Close() })
	return r
}

func TestRunDecodedKeysReturnsOnSignal(t *testing.T) {
	r := openInput(t)

	signals := make(chan os.Signal, 1)
	signals <- syscall.SIGTERM
	var out lockedBuffer
	waitForKeys(t, func() error { return runDecodedKeys(t.Context(), r, &out, 0, signals) })
}

func TestRunDecodedKeysReturnsOnTimeout(t *testing.T) {
	r := openInput(t)

	// The timer fires before Run starts, so this checks that an early quit
	// is not dropped.
	var out lockedBuffer
	waitForKeys(t, func() error { return runDecodedKeys(t.Context(), r, &out, time.Nanosecond, nil) })
}
