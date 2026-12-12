package cmdio

import (
	"bytes"
	"context"
	"io"

	"github.com/charmbracelet/colorprofile"
)

// Stdout returns ctx's stdout stream wrapped so escape sequences written to it
// are stripped unless stdout is a color terminal, and downsampled otherwise.
// Cobra's cmd.OutOrStdout returns this writer once cmd/root installs it, so
// output written to a command's stdout needs no Renderer.Writer wrap.
func Stdout(ctx context.Context) io.Writer {
	c := fromContext(ctx)
	return c.wrapStream(c.out)
}

// Stderr is the stderr counterpart of Stdout.
func Stderr(ctx context.Context) io.Writer {
	c := fromContext(ctx)
	return c.wrapStream(c.err)
}

// streamWriter is the writer Stdout and Stderr return. It stands for the
// stream it wraps: unwrapWriter returns that stream, so color and terminal
// checks and Bubble Tea treat the wrapper as the stream itself.
type streamWriter struct {
	w       io.Writer
	profile colorprofile.Profile
}

// wrapStream decides color from w the way NewRenderer does, so that a
// writer and the stream it wraps always agree on whether to strip.
func (c *cmdIO) wrapStream(w io.Writer) io.Writer {
	return &streamWriter{w: w, profile: rendererFor(c.capabilities, c.capabilities.SupportsColor(w)).Profile()}
}

// Write passes writes without an ESC byte straight through. Those are the
// bulk of command output, such as JSON and files, and need no rewrite.
func (s *streamWriter) Write(b []byte) (int, error) {
	if bytes.IndexByte(b, 0x1b) < 0 {
		return s.w.Write(b)
	}
	return (&profileWriter{w: s.w, profile: s.profile}).Write(b)
}

// RawWriter returns the stream behind a Stdout or Stderr wrapper, for callers
// that need the stream itself: a type assertion to *os.File, or bytes that must
// not be rewritten. Other writers are returned unchanged.
func RawWriter(w io.Writer) io.Writer {
	return unwrapWriter(w)
}

// unwrapWriter returns the stream behind any cmdio wrappers around w, and w
// itself when it is not one.
func unwrapWriter(w io.Writer) io.Writer {
	for {
		s, ok := w.(*streamWriter)
		if !ok {
			return w
		}
		w = s.w
	}
}
