package tui

import (
	"bytes"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"
)

// openTerminal returns a pseudo-terminal pair: the controller side a test
// writes to, and the terminal side a program reads as its stdin.
func openTerminal(t *testing.T) (controller, terminal *os.File) {
	t.Helper()
	controller, err := os.OpenFile("/dev/ptmx", os.O_RDWR|unix.O_NOCTTY, 0)
	require.NoError(t, err)
	t.Cleanup(func() { _ = controller.Close() })
	require.NoError(t, unix.IoctlSetPointerInt(int(controller.Fd()), unix.TIOCSPTLCK, 0))
	n, err := unix.IoctlGetInt(int(controller.Fd()), unix.TIOCGPTN)
	require.NoError(t, err)
	terminal, err = os.OpenFile("/dev/pts/"+strconv.Itoa(n), os.O_RDWR|unix.O_NOCTTY, 0)
	require.NoError(t, err)
	t.Cleanup(func() { _ = terminal.Close() })
	return controller, terminal
}

// On a terminal the reader goroutine is stopped before runRawKeys returns, so
// what is typed afterwards stays in the terminal for the shell.
func TestRunRawKeysCancelsReaderOnTimeout(t *testing.T) {
	controller, terminal := openTerminal(t)

	var out bytes.Buffer
	require.NoError(t, runRawKeys(terminal, &out, 10*time.Millisecond, nil))

	_, err := controller.WriteString("future\n")
	require.NoError(t, err)
	// A reader that was not stopped takes the bytes right away; give it time to
	// do so before reading, so the failure is not decided by a race.
	time.Sleep(100 * time.Millisecond)
	got := make(chan string, 1)
	go func() {
		buf := make([]byte, 16)
		n, _ := terminal.Read(buf)
		got <- string(buf[:n])
	}()
	select {
	case s := <-got:
		assert.Contains(t, s, "future")
	case <-time.After(5 * time.Second):
		t.Fatal("reader consumed input written after runRawKeys returned")
	}
}
