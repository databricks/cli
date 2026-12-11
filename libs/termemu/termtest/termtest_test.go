package termtest_test

import (
	"bufio"
	"io"
	"regexp"
	"strings"
	"testing"

	"github.com/databricks/cli/libs/termemu"
	"github.com/databricks/cli/libs/termemu/driver"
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
	}, driver.Options{})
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
	assert.Contains(t, s.WaitForRaw("Name:"), "Name:")
	assert.Contains(t, s.WaitForScreen("Name:").Text(), "Name:")
	s.Type("bob\r")
	assert.Equal(t, "bob\r", <-result)
}

// Typing into a program that has returned is an error the driver returns, and the
// session's Type reports it as a failure. A test that expects the keys to be dropped
// calls the driver directly.
func TestTypeAfterTheProgramReturnsIsAnError(t *testing.T) {
	s, result := startProgram(t, func(_ *bufio.Reader, out io.Writer) (string, error) {
		_, _ = io.WriteString(out, "bye")
		return "", nil
	})
	<-result
	_, err := s.Driver().WaitExit(t.Context(), 0)
	require.NoError(t, err)
	assert.ErrorIs(t, s.Driver().Type(t.Context(), "ignored\r"), pipeterm.ErrReturned)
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
	snap, err := s.Driver().SettleSnapshot(t.Context(), false)
	require.NoError(t, err)
	assert.Equal(t, "ready", snap.Text())
}

// A wait for text that ends in a space matches the row the way a tape's wait does,
// since the screen's rows have no trailing spaces; the matched frame is returned.
func TestWaitForScreenMatchesTrailingSpaceAndReturnsFrame(t *testing.T) {
	s, result := startProgram(t, func(in *bufio.Reader, out io.Writer) (string, error) {
		_, _ = io.WriteString(out, "Name: ")
		line, err := in.ReadString('\r')
		return line, err
	})
	snap := s.WaitForScreen("Name: ")
	assert.Contains(t, snap.Text(), "Name:")
	s.Type("x\r")
	<-result
}

// New closes the terminal when no closer is given, so the program's input is released at
// cleanup rather than leaked.
func TestNewClosesTerminalWithoutCloser(t *testing.T) {
	pt, err := pipeterm.New(40, 5)
	require.NoError(t, err)
	t.Run("session", func(t *testing.T) {
		termtest.New(t, pt, nil, nil, driver.Options{})
	})
	_, err = pt.Write([]byte("x"))
	assert.Error(t, err, "the terminal is closed once its session's cleanup has run")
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
