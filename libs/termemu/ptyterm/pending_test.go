//go:build linux || darwin

package ptyterm

import (
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"
)

// PendingInput is implemented only on Linux and Darwin (pending_other.go fails
// elsewhere), so this test is not built for the other Unix platforms.
func TestPendingInputCountsUnreadBytes(t *testing.T) {
	master, slave, err := Open(80, 24)
	require.NoError(t, err)
	t.Cleanup(func() {
		_ = master.Close()
		_ = slave.Close()
	})

	n, err := PendingInput(slave)
	require.NoError(t, err)
	assert.Equal(t, 0, n)

	_, err = master.WriteString("typed\n")
	require.NoError(t, err)
	// The line discipline moves typed bytes asynchronously, so poll for them.
	require.Eventually(t, func() bool {
		n, err = PendingInput(slave)
		return err == nil && n == len("typed\n")
	}, 5*time.Second, 10*time.Millisecond)
}

// A file opened by name is made non-blocking and registered with the poller, and
// File.Fd then switches it back to blocking mode, which stops the file's deadlines
// working. PendingInput must not do that, so this checks the flag before and after
// the call. It reads the flag through SyscallConn, since Fd would change it.
func TestPendingInputKeepsNonBlockingMode(t *testing.T) {
	master, slave, err := Open(80, 24)
	require.NoError(t, err)
	t.Cleanup(func() {
		_ = master.Close()
		_ = slave.Close()
	})

	f, err := os.OpenFile(slave.Name(), os.O_RDWR, 0)
	require.NoError(t, err)
	t.Cleanup(func() { _ = f.Close() })

	raw, err := f.SyscallConn()
	require.NoError(t, err)
	nonBlocking := func() bool {
		var flags int
		require.NoError(t, raw.Control(func(fd uintptr) {
			flags, _ = unix.FcntlInt(fd, unix.F_GETFL, 0)
		}))
		return flags&unix.O_NONBLOCK != 0
	}
	require.True(t, nonBlocking(), "os.NewFile should have made the descriptor non-blocking")

	_, err = PendingInput(f)
	require.NoError(t, err)
	assert.True(t, nonBlocking(), "PendingInput switched the file to blocking mode")
}
