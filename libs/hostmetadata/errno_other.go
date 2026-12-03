//go:build !windows

package hostmetadata

import "syscall"

var connectionDroppedErrnos = []syscall.Errno{syscall.ECONNRESET, syscall.ECONNABORTED}
