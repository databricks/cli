//go:build !windows

package softwareartifacts

import "syscall"

// connectionRefused is the error of a dial to an address where nothing listens.
const connectionRefused = syscall.ECONNREFUSED
