package tui

import (
	"bytes"
	"io"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRunRawKeysPrintsChunksAndExitsOnDoubleCtrlC(t *testing.T) {
	// The pipe stays open after the data, so EOF can't end the call: only the
	// second Ctrl+C can.
	r, w := io.Pipe()
	t.Cleanup(func() { _ = w.Close() })
	go func() { _, _ = w.Write([]byte("a\x03\x03b")) }()

	var out bytes.Buffer
	done := make(chan error, 1)
	go func() { done <- runRawKeys(r, &out, 0, nil) }()
	select {
	case err := <-done:
		require.NoError(t, err)
	case <-time.After(5 * time.Second):
		t.Fatal("runRawKeys did not return after two Ctrl+C")
	}
	assert.Equal(t, "raw bytes=61 03 03 62 text=\"a\\x03\\x03b\"\n", out.String())
}

func TestRunRawKeysReturnsOnEOF(t *testing.T) {
	var out bytes.Buffer
	err := runRawKeys(bytes.NewReader([]byte("hi")), &out, 0, nil)
	require.NoError(t, err)
	assert.Equal(t, "raw bytes=68 69 text=\"hi\"\n", out.String())
}

func TestRunRawKeysReadsARegularFile(t *testing.T) {
	// A regular file is not a terminal, so it is read directly: cancelreader
	// cannot wrap it on Linux.
	f, err := os.CreateTemp(t.TempDir(), "keys")
	require.NoError(t, err)
	// Windows refuses to remove an open file, which would fail TempDir cleanup.
	t.Cleanup(func() { _ = f.Close() })
	_, err = f.WriteString("hi")
	require.NoError(t, err)
	_, err = f.Seek(0, io.SeekStart)
	require.NoError(t, err)

	var out bytes.Buffer
	require.NoError(t, runRawKeys(f, &out, 0, nil))
	assert.Equal(t, "raw bytes=68 69 text=\"hi\"\n", out.String())
}

func TestRunRawKeysReturnsOnSignal(t *testing.T) {
	r, w, err := os.Pipe()
	require.NoError(t, err)
	t.Cleanup(func() {
		_ = r.Close()
		_ = w.Close()
	})

	signals := make(chan os.Signal, 1)
	signals <- syscall.SIGTERM
	var out bytes.Buffer
	done := make(chan error, 1)
	go func() { done <- runRawKeys(r, &out, 0, signals) }()
	select {
	case err := <-done:
		require.NoError(t, err)
	case <-time.After(5 * time.Second):
		t.Fatal("runRawKeys did not return on SIGTERM")
	}
}

func TestRunDecodedKeysExitsAtEOF(t *testing.T) {
	var out bytes.Buffer
	done := make(chan error, 1)
	go func() { done <- runDecodedKeys(strings.NewReader("a"), &out, 0, nil) }()
	select {
	case err := <-done:
		require.NoError(t, err)
	case <-time.After(5 * time.Second):
		t.Fatal("runDecodedKeys did not return at end of input")
	}
	assert.Contains(t, out.String(), `key="a" type=`)
	assert.Contains(t, out.String(), `runes="a" alt=false paste=false`)
}
