package cmdiotest_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/cmdio/cmdiotest"
	"github.com/databricks/cli/libs/termemu"
	"github.com/databricks/cli/libs/termemu/driver"
	"github.com/databricks/cli/libs/testdiff"
	"github.com/stretchr/testify/require"
)

// newPrompt runs [cmdio.RunPrompt] on a pipeterm terminal.
func newPrompt(t *testing.T, opts cmdio.PromptOptions) *cmdiotest.Program[string] {
	t.Helper()
	return cmdiotest.StartOnPipeterm(t, func(ctx context.Context) (string, error) {
		return cmdio.RunPrompt(ctx, opts)
	})
}

// newSecret runs [cmdio.Secret] on a pipeterm terminal.
func newSecret(t *testing.T, label string) *cmdiotest.Program[string] {
	t.Helper()
	return cmdiotest.StartOnPipeterm(t, func(ctx context.Context) (string, error) {
		return cmdio.Secret(ctx, label)
	})
}

// newSelect runs [cmdio.RunSelect] on a pipeterm terminal.
func newSelect(t *testing.T, opts cmdio.SelectOptions) *cmdiotest.Program[int] {
	t.Helper()
	return cmdiotest.StartOnPipeterm(t, func(ctx context.Context) (int, error) {
		return cmdio.RunSelect(ctx, opts)
	})
}

// newSelectOrdered runs [cmdio.SelectOrdered] on a pipeterm terminal.
func newSelectOrdered(t *testing.T, items []cmdio.Tuple, label string) *cmdiotest.Program[string] {
	t.Helper()
	return cmdiotest.StartOnPipeterm(t, func(ctx context.Context) (string, error) {
		return cmdio.SelectOrdered(ctx, items, label)
	})
}

// paste wraps text in bracketed-paste markers, as a terminal delivers a paste
// when the program has enabled bracketed paste mode.
func paste(text string) string {
	return "\x1b[200~" + text + "\x1b[201~"
}

// typeBurst writes keys in a single write, the way input arrives when the user
// types faster than the program reads.
func typeBurst[T any](tm *cmdiotest.Program[T], keys ...string) {
	tm.Type(strings.Join(keys, ""))
}

// logRawOnFailure logs the raw output when the test fails, so a flake shows the
// escape sequences that produced the screen.
func logRawOnFailure[T any](t *testing.T, tm *cmdiotest.Program[T]) {
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("raw output:\n%q", tm.Raw())
		}
	})
}

// golden compares what render returns with testdata/<TestName>/<file>, the file
// holding the text followed by a newline. render is given each frame the driver
// accepts until one matches or the wait ends, so the golden is judged on a frame
// the driver picked; a render that reads the raw output reads it at that frame.
// When no frame matches, the diff is against the screen as it is then. With the
// testdiff -update flag the file is written from the settled frame.
func golden[T any](t *testing.T, tm *cmdiotest.Program[T], file string, render func(*termemu.Snapshot) string) {
	t.Helper()
	path := filepath.Join("testdata", strings.ReplaceAll(t.Name(), "/", "_"), file)

	if testdiff.OverwriteMode {
		snap := tm.Settle()
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
		require.NoError(t, os.WriteFile(path, []byte(render(snap)+"\n"), 0o644))
		return
	}

	wantBytes, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read golden %s: %v\nrun with -update to create it\n--- current screen ---\n%s", path, err, tm.Snapshot().Text())
	}
	want := testdiff.NormalizeNewlines(string(wantBytes))
	var got string
	_, err = tm.Driver().WaitFunc(t.Context(), func(snap *termemu.Snapshot) bool {
		got = testdiff.NormalizeNewlines(render(snap) + "\n")
		return got == want
	}, driver.WaitOptions{})
	if err != nil {
		t.Logf("golden %s: %v", path, err)
		got = testdiff.NormalizeNewlines(render(tm.Driver().View().Screen) + "\n")
	}
	testdiff.AssertEqualTexts(t, path, "actual", want, got)
}

// goldenStyled is [golden] for the styled screen, stored as <step>.styled.golden.
func goldenStyled[T any](t *testing.T, tm *cmdiotest.Program[T], step string) {
	t.Helper()
	golden(t, tm, step+".styled.golden", func(*termemu.Snapshot) string { return tm.SnapshotStyled() })
}

// goldenModes is [golden] for the terminal modes, stored as <step>.modes.golden.
func goldenModes[T any](t *testing.T, tm *cmdiotest.Program[T], step string) {
	t.Helper()
	golden(t, tm, step+".modes.golden", func(*termemu.Snapshot) string { return tm.SnapshotModes() })
}

// goldenQueries is [golden] for the terminal queries, stored as
// <step>.queries.golden.
func goldenQueries[T any](t *testing.T, tm *cmdiotest.Program[T], step string) {
	t.Helper()
	golden(t, tm, step+".queries.golden", func(*termemu.Snapshot) string { return tm.SnapshotQueries() })
}

// goldenText compares text with testdata/<TestName>/<step>.golden, or writes it
// there with -update. Use it to pin values that are not a screen, such as a
// prompt's result or the input left unread.
func goldenText(t *testing.T, step, text string) {
	t.Helper()
	path := filepath.Join("testdata", strings.ReplaceAll(t.Name(), "/", "_"), step+".golden")
	if !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	if testdiff.OverwriteMode {
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
		require.NoError(t, os.WriteFile(path, []byte(text), 0o644))
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read golden %s: %v\nrun with -update to create it\n--- actual ---\n%s", path, err, text)
	}
	testdiff.AssertEqualTexts(t, path, "actual", string(want), text)
}
