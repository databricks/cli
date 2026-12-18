package softwareartifacts

import "golang.org/x/sys/windows"

// connectionRefused is the error of a dial to an address where nothing listens. Windows sockets report
// WSAECONNREFUSED, which is not syscall.ECONNREFUSED.
const connectionRefused = windows.WSAECONNREFUSED
