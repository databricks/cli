//go:build !windows

package cmdio

import "os"

// enableVirtualTerminalProcessing is only needed for Windows consoles.
func enableVirtualTerminalProcessing(*os.File) {}
