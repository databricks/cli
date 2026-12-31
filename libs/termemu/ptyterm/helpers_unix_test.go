//go:build unix

package ptyterm_test

// Helpers for the session tests: startSession stops the child when the test ends,
// waitForText blocks until text shows on the screen, and checkGolden compares a
// screen with a file under testdata.

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/databricks/cli/libs/termemu"
	"github.com/databricks/cli/libs/termemu/ptyterm"
	"github.com/databricks/cli/libs/testdiff"
	"github.com/stretchr/testify/require"
)

// waitTimeout bounds waitForText. A passing wait returns as soon as the text
// appears, so the bound only matters for a failing test.
const waitTimeout = 10 * time.Second

// startSession runs argv with ptyterm.Start and closes the session in t.Cleanup.
// The child is not tied to t.Context: that context ends before cleanups run,
// which would kill the child without the TERM grace period Close allows.
func startSession(t testing.TB, argv []string, opts ptyterm.Options) *ptyterm.Session {
	t.Helper()
	s, err := ptyterm.Start(context.WithoutCancel(t.Context()), argv, opts)
	require.NoError(t, err)
	t.Cleanup(func() { _ = s.Close() })
	return s
}

// waitForText blocks until the screen shows substr. It wakes on screen changes
// rather than polling, and fails the test with the screen contents if the
// text does not appear within the timeout.
func waitForText(t testing.TB, s *ptyterm.Session, substr string) *termemu.Snapshot {
	t.Helper()
	changed := make(chan struct{}, 1)
	cancel := s.Screen().Subscribe(func() {
		select {
		case changed <- struct{}{}:
		default:
		}
	})
	defer cancel()

	deadline := time.After(waitTimeout)
	for {
		snap := s.Screen().Snapshot()
		if snap.Contains(substr) {
			return snap
		}
		select {
		case <-changed:
		case <-deadline:
			require.FailNowf(t, "screen never showed text", "wanted %q; screen:\n%s", substr, snap.Text())
		}
	}
}

// checkGolden compares the snapshot's text with testdata/<TestName>/<step>.golden.
// With the testdiff -update flag it writes the file instead. The text is
// stored with a trailing newline, as the other golden files in the repo are.
// Newlines are normalized on both sides, since Windows checkouts use CRLF.
func checkGolden(t testing.TB, step string, snap *termemu.Snapshot) {
	t.Helper()
	safeName := strings.ReplaceAll(t.Name(), "/", "_")
	path := filepath.Join("testdata", safeName, step+".golden")
	got := snap.Text() + "\n"

	if testdiff.OverwriteMode {
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
		require.NoError(t, os.WriteFile(path, []byte(got), 0o644))
		return
	}

	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read golden %s: %v\nrun with -update to create it\n--- current screen ---\n%s", path, err, got)
	}
	testdiff.AssertEqualTexts(t, path, "actual", testdiff.NormalizeNewlines(string(want)), testdiff.NormalizeNewlines(got))
}

func TestGoldenMatchesScreen(t *testing.T) {
	s := startSession(t, []string{"/bin/sh", "-c", "echo first; echo second"}, ptyterm.Options{})
	snap := waitForText(t, s, "second")

	checkGolden(t, "screen", snap)
}
