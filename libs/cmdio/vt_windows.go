package cmdio

import (
	"os"

	"golang.org/x/sys/windows"
)

// enableVirtualTerminalProcessing makes the Windows console behind f interpret
// escape sequences, so colors and styles render instead of printing as text
// (for example "←[31m").
//
// A classic console window (conhost) starts programs with the mode off;
// Windows Terminal and other ConPTY hosts start them with it on, so there this
// changes nothing. It is a no-op when f is not a console (a pipe, a file or an
// MSYS2 pty pipe). It never restores the mode, like lipgloss v1, which set it
// lazily on the first styled render. PowerShell resets the mode once the CLI
// exits.
//
// This is temporary. Bubble Tea sets the mode when a program starts and
// restores it when the program exits, so styled output drawn by a program
// doesn't need it. Remove this once all styled output goes through Bubble Tea.
func enableVirtualTerminalProcessing(f *os.File) {
	h := windows.Handle(f.Fd())
	var mode uint32
	if windows.GetConsoleMode(h, &mode) != nil {
		return
	}
	if mode&windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING != 0 {
		return
	}
	// Fails on Windows before 10, which has no VT support; output stays as is.
	_ = windows.SetConsoleMode(h, mode|windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING)
}
