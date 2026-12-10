// Package termtest drives a program for a Go test through a driver.Driver. A failed
// call fails the test with the screen and the end of the raw output, the program is
// closed at cleanup, and Golden compares a settled screen with a file under
// testdata. It takes any driver.Terminal, so a ptyterm or pipeterm program is driven
// the same way.
//
// termtest does not parse tapes. A tape runs through package tape, and a Go test
// that needs a step the tape grammar cannot express calls the driver through the
// session's methods or Driver.
package termtest

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/databricks/cli/libs/termemu"
	"github.com/databricks/cli/libs/termemu/driver"
	"github.com/databricks/cli/libs/testdiff"
	"github.com/stretchr/testify/require"
)

const (
	// exitGrace bounds how long a write that failed is checked for the program's
	// exit: a program that exited drops the keys, and one that did not is a failure.
	exitGrace = 5 * time.Second
	// rawTailBytes is how much of the raw output a failure shows.
	rawTailBytes = 4 << 10
)

// Session is a Driver over a terminal, for one test.
type Session struct {
	t    testing.TB
	term driver.Terminal
	drv  *driver.Driver
	raw  func() []byte
	// closeOnce runs the closeFn New was given, once.
	closeOnce func()
}

// New drives term for t. raw returns every byte the program has written, for
// WaitFor and for failure reports. closeFn, which may be nil, ends the program; it
// runs once, at cleanup or at the first Close. Cleanup runs after the test's own
// context is canceled, so the program must not depend on that context to end.
func New(t testing.TB, term driver.Terminal, raw func() []byte, closeFn func()) *Session {
	t.Helper()
	s := &Session{
		t:    t,
		term: term,
		raw:  raw,
	}
	s.drv = driver.NewDriver(term, driver.Options{RawTail: s.tail})
	s.closeOnce = sync.OnceFunc(func() {
		if closeFn != nil {
			closeFn()
		}
	})
	t.Cleanup(s.Close)
	return s
}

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

// Type writes text to the program's input verbatim. A write that fails because the
// program has already exited is dropped, as the keys would be on a real terminal,
// and the screen that follows shows the early exit.
func (s *Session) Type(text string) {
	s.t.Helper()
	if err := s.drv.Type(s.t.Context(), text); err != nil {
		if s.exitedWithin(exitGrace) {
			return
		}
		s.fail("Type", err)
	}
}

// Key presses the named key n times. Names are termemu's, see termemu.Key.
func (s *Session) Key(name string, n int) {
	s.t.Helper()
	if err := s.drv.Key(s.t.Context(), name, n); err != nil {
		if s.exitedWithin(exitGrace) {
			return
		}
		s.fail("Key("+strconv.Quote(name)+")", err)
	}
}

// WaitFor waits until the program has written text, or shows it on the screen, and
// returns the raw output at that point. The raw output counts because a program can
// draw text and then replace it before a frame boundary.
func (s *Session) WaitFor(text string) string {
	s.t.Helper()
	// Text the program has already written is there, so it needs no frame to show it.
	if raw := s.Raw(); strings.Contains(raw, text) {
		return raw
	}
	_, err := s.drv.WaitFunc(s.t.Context(), func(snap *termemu.Snapshot) bool {
		return strings.Contains(s.Raw(), text) || snap.Contains(text)
	}, driver.WaitOptions{})
	if err != nil {
		s.fail("WaitFor("+strconv.Quote(text)+")", err)
	}
	return s.Raw()
}

// WaitForScreen waits until the screen shows text. Unlike WaitFor it does not
// match text that was written and then replaced.
func (s *Session) WaitForScreen(text string) {
	s.t.Helper()
	_, err := s.drv.WaitFunc(s.t.Context(), func(snap *termemu.Snapshot) bool {
		return snap.Contains(text)
	}, driver.WaitOptions{})
	if err != nil {
		s.fail("WaitForScreen("+strconv.Quote(text)+")", err)
	}
}

// WaitNot waits until the screen no longer shows text.
func (s *Session) WaitNot(text string) {
	s.t.Helper()
	if _, err := s.drv.WaitNot(s.t.Context(), text, 0); err != nil {
		s.fail("WaitNot("+strconv.Quote(text)+")", err)
	}
}

// WaitRegex waits until a boundary frame matches re.
func (s *Session) WaitRegex(re *regexp.Regexp) {
	s.t.Helper()
	if _, err := s.drv.WaitRegex(s.t.Context(), re, driver.WaitOptions{}); err != nil {
		s.fail("WaitRegex("+strconv.Quote(re.String())+")", err)
	}
}

// Settle waits until the screen has stayed unchanged for the default window, and
// returns the settled screen.
func (s *Session) Settle() *termemu.Snapshot {
	s.t.Helper()
	snap, err := s.drv.Snapshot(s.t.Context(), false)
	if err != nil {
		s.fail("Settle", err)
	}
	return snap
}

// Snapshot returns the screen as it is now, with its held run committed, as
// snapshot --now does. It does not wait for the program to settle; Settle and
// Golden do.
func (s *Session) Snapshot() *termemu.Snapshot {
	return s.drv.SnapshotNow(false)
}

// Raw returns every byte the program has written, escape sequences included.
func (s *Session) Raw() string {
	return string(s.raw())
}

// Golden compares the screen's text with testdata/<TestName>/<step>.golden. The
// file holds the text followed by a newline. The frame is judged once it matches;
// until a frame matches, the screen as it is now is compared, so the diff shows what
// the program drew. With the testdiff -update flag the file is written from the
// settled screen instead.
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
	want := string(wantBytes)
	got := s.Snapshot().Text() + "\n"
	if snap, err := s.drv.WaitFunc(s.t.Context(), func(snap *termemu.Snapshot) bool {
		return snap.Text()+"\n" == want
	}, driver.WaitOptions{}); err == nil {
		got = snap.Text() + "\n"
	}
	testdiff.AssertEqualTexts(s.t, path, "actual", want, got)
}

// Close ends the program with the closeFn New was given. It is safe to call more
// than once, and cleanup calls it, so a test calls it only to end a program early.
func (s *Session) Close() {
	s.closeOnce()
}

// exitedWithin reports whether the program exits within d.
func (s *Session) exitedWithin(d time.Duration) bool {
	// Close runs from cleanup, when the test's context is already canceled, so the
	// wait cannot inherit that cancellation.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(s.t.Context()), d)
	defer cancel()
	_, err := s.term.Wait(ctx)
	return err == nil
}

// fail stops the test with err, the failure view the driver read at the failure: the
// screen as it was then and the end of the raw output.
func (s *Session) fail(what string, err error) {
	s.t.Helper()
	view := s.drv.View()
	s.t.Fatalf("%s: %v\n--- screen ---\n%s\n--- raw output (last %d bytes) ---\n%q",
		what, err, view.Screen.Text(), rawTailBytes, string(view.Tail))
}
