//go:build !windows

package hostmetadata

import "syscall"

var connectionLostErrnos = []syscall.Errno{syscall.ECONNRESET, syscall.ECONNABORTED}
