package termtest_test

import (
	"bufio"
	"io"
	"regexp"
	"strings"
	"testing"

	"github.com/databricks/cli/libs/termemu"
	"github.com/databricks/cli/libs/termemu/pipeterm"
	"github.com/databricks/cli/libs/termemu/termtest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// startProgram runs fn on a pipeterm terminal and returns the session that drives
// it. The result arrives on the returned channel, as a Go caller of a program
// would read it.
func startProgram(t *testing.T, fn func(in *bufio.Reader, out io.Writer) (string, error)) (*termtest.Session, <-chan string) {
	t.Helper()
	pt, err := pipeterm.New(40, 5, termemu.WithLFMapping())
	require.NoError(t, err)
	result := make(chan string, 1)
	pt.Run(func() error {
		v, err := fn(bufio.NewReader(pt.Stdin()), pt.Output())
		result <- v
		return err
	})
	s := termtest.New(t, pt, pt.Raw, func() {
		_ = pt.CloseInput()
		_ = pt.Close()
	})
	return s, result
}

// A prompt without a newline is a frame the driver's waits see, and the program's
// reply reaches the caller.
func TestSessionDrivesAPromptAndTheProgramsReply(t *testing.T) {
	s, result := startProgram(t, func(in *bufio.Reader, out io.Writer) (string, error) {
		_, _ = io.WriteString(out, "Name: ")
		line, err := in.ReadString('\r')
		return line, err
	})
	assert.Contains(t, s.WaitFor("Name:"), "Name:")
	s.WaitForScreen("Name:")
	s.Type("bob\r")
	assert.Equal(t, "bob\r", <-result)
}

// Typing into a program that has already returned is dropped, not a failure: the
// keys would be lost on a real terminal too.
func TestTypeAfterTheProgramReturnsIsNotAFailure(t *testing.T) {
	s, result := startProgram(t, func(_ *bufio.Reader, out io.Writer) (string, error) {
		_, _ = io.WriteString(out, "bye")
		return "", nil
	})
	<-result
	s.WaitForScreen("bye")
	s.Type("ignored\r")
	assert.Equal(t, "bye", s.Snapshot().Text())
}

// Driver returns the same driver the session's calls use, so a Go caller can ask
// for a settled frame and get its error back.
func TestDriverSettlesTheSameScreen(t *testing.T) {
	s, result := startProgram(t, func(_ *bufio.Reader, out io.Writer) (string, error) {
		_, _ = io.WriteString(out, "ready")
		return "", nil
	})
	<-result
	snap, err := s.Driver().Snapshot(t.Context(), false)
	require.NoError(t, err)
	assert.Equal(t, "ready", snap.Text())
}

// The verbs a test calls directly reach the program the same way a tape's commands
// do: a key is written, the text it removes is waited for away, and a regexp matches
// what the program draws in reply.
func TestSessionKeyWaitNotAndWaitRegex(t *testing.T) {
	s, _ := startProgram(t, func(in *bufio.Reader, out io.Writer) (string, error) {
		_, _ = io.WriteString(out, "Name: ")
		line, err := in.ReadString('\r')
		_, _ = io.WriteString(out, "\r\x1b[2KDone "+strings.TrimSpace(line))
		return line, err
	})
	s.WaitForScreen("Name:")
	s.Key("Enter", 1)
	s.WaitNot("Name:")
	s.WaitRegex(regexp.MustCompile(`Done\s*$`))
}
