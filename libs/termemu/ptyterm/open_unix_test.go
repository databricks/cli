//go:build unix

package ptyterm

import (
	"errors"
	"io"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"
)

func isEIO(err error) bool {
	return errors.Is(err, unix.EIO)
}

func TestOpenSetsWindowSize(t *testing.T) {
	master, slave, err := Open(100, 30)
	require.NoError(t, err)
	t.Cleanup(func() {
		_ = master.Close()
		_ = slave.Close()
	})

	ws, err := unix.IoctlGetWinsize(int(slave.Fd()), unix.TIOCGWINSZ)
	require.NoError(t, err)
	assert.Equal(t, uint16(30), ws.Row)
	assert.Equal(t, uint16(100), ws.Col)
}

// Closing the parent's slave is what lets the master report EOF once the
// child exits. On Linux the master read fails with EIO rather than returning
// io.EOF, which the output pump must treat the same way.
func TestMasterReadEndsWhenSlaveIsClosed(t *testing.T) {
	master, slave, err := Open(80, 24)
	require.NoError(t, err)
	t.Cleanup(func() { _ = master.Close() })

	require.NoError(t, slave.Close())

	done := make(chan error, 1)
	go func() {
		_, err := master.Read(make([]byte, 16))
		done <- err
	}()
	select {
	case err := <-done:
		assert.True(t, errors.Is(err, io.EOF) || isEIO(err), "unexpected read error: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("master read did not end after the slave was closed")
	}
}
