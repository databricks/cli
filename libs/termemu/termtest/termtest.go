// Package termtest drives a program for a Go test through a driver.Driver. A failed
// call fails the test with the screen and the end of the raw output, the program is
// closed at cleanup, and Golden compares a settled screen with a file under
// testdata. It takes any driver.Terminal, so a ptyterm or pipeterm program is driven
// the same way.
//
// Screen waits return the frame they matched, so a test can assert on it. A wait
// judges the same frames a tape's wait does, and a call the driver refuses or cannot
// complete fails the test; nothing is dropped as a late write.
//
// termtest does not parse tapes. A tape runs through package tape, and a Go test
// that needs a step the tape grammar cannot express calls the driver through the
// session's methods or Driver.
package termtest

import (
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/databricks/cli/libs/termemu"
	"github.com/databricks/cli/libs/termemu/driver"
	"github.com/databricks/cli/libs/testdiff"
	"github.com/stretchr/testify/require"
)

// Session is a Driver over a terminal, for one test.
type Session struct {
	t    testing.TB
	term driver.Terminal
	drv  *driver.Driver
	raw  func() []byte
	// closeOnce runs the close New was given, once.
	closeOnce func()
}

// New drives term for t. raw returns every byte the program has written, for
// WaitForRaw and for failure reports; nil means none. closeFn ends the program; it
// runs once, at cleanup or at the first Close. A nil closeFn closes term itself when
// term is an io.Closer, so the program's streams and goroutines are released.
// Cleanup runs after the test's own context is canceled, so the program must not
// depend on that context to end.
//
// o tunes the driver. Its RawTail is set by the session, which needs it for failure
// reports, so a value given there is replaced.
func New(t testing.TB, term driver.Terminal, raw func() []byte, closeFn func(), o driver.Options) *Session {
	t.Helper()
	if raw == nil {
		raw = func() []byte { return nil }
	}
	s := &Session{t: t, term: term, raw: raw}
	o.RawTail = s.tail
	drv, err := driver.New(term, o)
	require.NoError(t, err)
	s.drv = drv
	if closeFn == nil {
		if c, ok := term.(io.Closer); ok {
			closeFn = func() { _ = c.Close() }
		}
	}
	s.closeOnce = sync.OnceFunc(func() {
		if closeFn != nil {
			closeFn()
		}
	})
	t.Cleanup(s.Close)
	return s
}

// rawTailBytes is how much of the raw output a failure shows.
const rawTailBytes = 4 << 10

// tail returns the end of the raw output that a failure shows.
func (s *Session) tail() []byte {
	raw := s.raw()
	if len(raw) > rawTailBytes {
		raw = raw[len(raw)-rawTailBytes:]
	}
	return raw
}

// Driver returns the driver the session's calls run on, for the calls the session
// does not wrap. Its errors are returned, not reported.
func (s *Session) Driver() *driver.Driver {
	return s.drv
}

// Type writes text to the program's input verbatim. A write the driver cannot make
// fails the test, with the screen as it was then.
func (s *Session) Type(text string) {
	s.t.Helper()
	if err := s.drv.Type(s.t.Context(), text); err != nil {
		s.fail("Type", err)
	}
}

// Key presses the named key n times. Names are termemu's, see termemu.Key.
func (s *Session) Key(name string, n int) {
	s.t.Helper()
	if err := s.drv.Key(s.t.Context(), name, n); err != nil {
		s.fail("Key("+strconv.Quote(name)+")", err)
	}
}

// WaitForRaw waits until the program has written text, and returns the raw output at
// that point. It matches the bytes the program wrote, escape sequences included, not
// the screen: text the program draws and then replaces still matches. Use WaitForScreen
// to wait for what a user sees.
//
// The raw output is checked when the call starts and then at each frame the driver
// accepts, so text whose write ends inside an escape or UTF-8 sequence, with nothing
// written after it, is found only if it was there when the call started.
func (s *Session) WaitForRaw(text string) string {
	s.t.Helper()
	// Text the program has already written is there, so it needs no frame to show it.
	if raw := s.Raw(); strings.Contains(raw, text) {
		return raw
	}
	_, err := s.drv.WaitFunc(s.t.Context(), func(*termemu.Snapshot) bool {
		return strings.Contains(s.Raw(), text)
	}, driver.WaitOptions{})
	if err != nil {
		s.fail("WaitForRaw("+strconv.Quote(text)+")", err)
	}
	return s.Raw()
}

// WaitForScreen waits until the screen shows text, as the wait command does, and
// returns the frame that matched. It matches the same way Driver.Wait does, so
// trailing spaces in text are not needed to match the end of a row.
func (s *Session) WaitForScreen(text string) *termemu.Snapshot {
	s.t.Helper()
	snap, err := s.drv.Wait(s.t.Context(), text, driver.WaitOptions{})
	if err != nil {
		s.fail("WaitForScreen("+strconv.Quote(text)+")", err)
	}
	return snap
}

// WaitNot waits until the screen no longer shows text, and returns the frame that
// matched.
func (s *Session) WaitNot(text string) *termemu.Snapshot {
	s.t.Helper()
	snap, err := s.drv.WaitNot(s.t.Context(), text, 0)
	if err != nil {
		s.fail("WaitNot("+strconv.Quote(text)+")", err)
	}
	return snap
}

// WaitRegex waits until a boundary frame matches re, and returns that frame.
func (s *Session) WaitRegex(re *regexp.Regexp) *termemu.Snapshot {
	s.t.Helper()
	snap, err := s.drv.WaitRegex(s.t.Context(), re, driver.WaitOptions{})
	if err != nil {
		s.fail("WaitRegex("+strconv.Quote(patternOf(re))+")", err)
	}
	return snap
}

// Settle waits until the screen has stayed unchanged for the default window, and
// returns the settled screen.
func (s *Session) Settle() *termemu.Snapshot {
	s.t.Helper()
	snap, err := s.drv.SettleSnapshot(s.t.Context(), false)
	if err != nil {
		s.fail("Settle", err)
	}
	return snap
}

// Snapshot returns the screen as it is now, with its held run as a commit would
// show it. It does not wait for the program to settle, and it changes nothing: the
// run stays held, so a mark the program writes next still joins its base. Settle and
// Golden wait.
func (s *Session) Snapshot() *termemu.Snapshot {
	return s.drv.Preview(false)
}

// Raw returns every byte the program has written, escape sequences included.
func (s *Session) Raw() string {
	return string(s.raw())
}

// Golden compares the screen's text with testdata/<TestName>/<step>.golden. The
// file holds the text followed by a newline, and both sides are compared with
// newlines normalized, so a file checked out with CRLF matches. The frame is judged
// once it matches. If no frame matches before the wait ends, the test fails with the
// wait's error and the screen as it was then, never with a capture from before the
// wait. With the testdiff -update flag the file is written from the settled screen.
func (s *Session) Golden(step string) {
	s.t.Helper()
	path := filepath.Join("testdata", strings.ReplaceAll(s.t.Name(), "/", "_"), step+".golden")

	if testdiff.OverwriteMode {
		snap := s.Settle()
		require.NoError(s.t, os.MkdirAll(filepath.Dir(path), 0o755))
		require.NoError(s.t, os.WriteFile(path, []byte(snap.Text()+"\n"), 0o644))
		return
	}

	wantBytes, err := os.ReadFile(path)
	if err != nil {
		s.t.Fatalf("read golden %s: %v\nrun with -update to create it\n--- current screen ---\n%s", path, err, s.Snapshot().Text())
	}
	want := testdiff.NormalizeNewlines(string(wantBytes))
	_, err = s.drv.WaitFunc(s.t.Context(), func(snap *termemu.Snapshot) bool {
		return testdiff.NormalizeNewlines(snap.Text()+"\n") == want
	}, driver.WaitOptions{})
	if err != nil {
		testdiff.AssertEqualTexts(s.t, path, "screen", want, testdiff.NormalizeNewlines(s.drv.View().Screen.Text()+"\n"))
		s.fail("Golden("+strconv.Quote(step)+") against "+path, err)
	}
}

// patternOf names re in a failure. The driver refuses a nil pattern, and the
// failure must report that rather than panic.
func patternOf(re *regexp.Regexp) string {
	if re == nil {
		return "<nil>"
	}
	return re.String()
}

// Close ends the program with the closeFn New was given, or with the terminal's own
// Close. It is safe to call more than once, and cleanup calls it, so a test calls it
// only to end a program early.
func (s *Session) Close() {
	s.closeOnce()
}

// fail stops the test with err, the failure view the driver reads at the failure: the
// screen as it was then and the end of the raw output.
func (s *Session) fail(what string, err error) {
	s.t.Helper()
	view := s.drv.View()
	s.t.Fatalf("%s: %v\n--- screen ---\n%s\n--- raw output (last %d bytes) ---\n%q",
		what, err, view.Screen.Text(), len(view.Tail), string(view.Tail))
}
