package cmdio

import (
	"io"
	"os"

	"github.com/mattn/go-isatty"
)

// IsOutputTTY reports whether w is connected to a terminal. Unlike
// SupportsColor this does NOT consult the color environment (NO_COLOR,
// CLICOLOR, CI, TERM), which are color preferences and not TTY signals.
// Use this when a command needs to decide "should I default to interactive
// output" or "should I auto-fall-back to machine-readable output on a pipe",
// and use SupportsColor only for the color-rendering decision itself.
func IsOutputTTY(w io.Writer) bool {
	return isTTY(w)
}

// isTTY detects if the given reader or writer is a terminal.
func isTTY(v any) bool {
	if w, ok := v.(io.Writer); ok {
		v = unwrapWriter(w)
	}
	// Check if it's a fakeTTY first.
	if _, ok := v.(*fakeTTY); ok {
		return true
	}
	if _, ok := v.(*fakeTTYReader); ok {
		return true
	}

	// Check if it's an actual TTY.
	f, ok := v.(*os.File)
	if !ok {
		return false
	}
	fd := f.Fd()
	return isatty.IsTerminal(fd) || isatty.IsCygwinTerminal(fd) //nolint:forbidigo
}

// fakeTTY wraps an io.Writer and makes IsTTY return true for it.
// This is useful for testing TTY-dependent behavior without requiring an actual terminal.
type fakeTTY struct {
	io.Writer
}

// FakeTTY creates a writer that IsTTY will recognize as a TTY.
// This is useful for testing terminal-dependent behavior.
func FakeTTY(w io.Writer) io.Writer {
	return &fakeTTY{Writer: w}
}

// fakeTTYReader is fakeTTY for a reader, so stdin can pose as a terminal.
type fakeTTYReader struct {
	io.Reader
}

// FakeTTYReader creates a reader that IsTTY will recognize as a TTY, for
// testing behavior that depends on stdin being a terminal.
func FakeTTYReader(r io.Reader) io.Reader {
	return &fakeTTYReader{Reader: r}
}
