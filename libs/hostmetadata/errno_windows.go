//go:build windows

package hostmetadata

import "syscall"

// Windows reports a reset as WSAECONNRESET; syscall.ECONNRESET is a value Go
// defines for portability that Windows sockets never return.
var connectionDroppedErrnos = []syscall.Errno{syscall.WSAECONNRESET, syscall.WSAECONNABORTED}
