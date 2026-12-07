//go:build unix

package ptyterm

import (
	"os"

	"github.com/charmbracelet/x/xpty"
)

// Open returns a new pseudo-terminal of cols by rows cells as its two ends.
// Bytes written to master arrive as input on slave, and output written to
// slave can be read from master. The caller closes both files.
func Open(cols, rows int) (master, slave *os.File, err error) {
	pty, err := xpty.NewUnixPty(cols, rows)
	if err != nil {
		return nil, nil, err
	}
	return pty.Master(), pty.Slave(), nil
}
