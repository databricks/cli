package tape

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/databricks/cli/libs/termemu"
	"github.com/databricks/cli/libs/testdiff"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// screenOf builds a snapshot whose rows hold the given text, padded to cols.
func screenOf(cols int, rows ...string) *termemu.Snapshot {
	snap := &termemu.Snapshot{Cols: cols, Rows: len(rows)}
	for _, row := range rows {
		var line []termemu.Cell
		for _, r := range row {
			line = append(line, termemu.Cell{Content: string(r), Width: 1})
		}
		for len(line) < cols {
			line = append(line, termemu.Cell{Content: " ", Width: 1})
		}
		snap.Cells = append(snap.Cells, line)
	}
	return snap
}

// assertGolden compares got with the file at path. With -update it rewrites the
// file instead, the same way the acceptance goldens do. Newlines are normalized
// on both sides because Windows checkouts turn the golden's LF into CRLF.
func assertGolden(t *testing.T, path, got string) {
	t.Helper()
	if testdiff.OverwriteMode {
		require.NoError(t, os.WriteFile(path, []byte(got), 0o644))
		return
	}
	want, err := os.ReadFile(path)
	require.NoError(t, err)
	testdiff.AssertEqualTexts(t, path, path, testdiff.NormalizeNewlines(string(want)), testdiff.NormalizeNewlines(got))
}

// The golden holds both streams in one buffer, which is what acceptance
// records; TestTextSinkSplitsStreams checks each stream on its own.
func TestTextSinkGolden(t *testing.T) {
	var buf bytes.Buffer
	sink := NewTextSink(&buf, &buf)

	// Trailing blank rows are dropped and interior blank rows kept.
	require.NoError(t, sink.Snapshot(Frame{
		Name:     "agents",
		Snapshot: screenOf(10, "┃ Select", "  one", "", ""),
	}))
	// An empty screen still gets both markers.
	require.NoError(t, sink.Snapshot(Frame{
		Name:     "02",
		Snapshot: screenOf(10, "", "", "", ""),
	}))
	// With --all the header counts the scrollback and the body includes it.
	scrolled := screenOf(10, "new", "", "", "")
	scrolled.Scrollback = screenOf(10, "old line").Cells
	require.NoError(t, sink.Snapshot(Frame{
		Name:       "tail",
		Scrollback: true,
		Snapshot:   scrolled,
	}))
	require.NoError(t, sink.Exit(termemu.ExitStatus{Code: 0}))
	require.NoError(t, sink.Exit(termemu.ExitStatus{Signal: syscall.SIGINT}))
	require.NoError(t, sink.Failure(
		errors.New(`line 7: wait "Install?": timed out after 10s`),
		screenOf(10, "Install?"),
		[]byte("a\x1b[1m\nb\rc"),
		false,
	))

	assertGolden(t, filepath.Join("testdata", "text_sink.golden"), buf.String())
}

func TestTextSinkSplitsStreams(t *testing.T) {
	var out, errOut bytes.Buffer
	sink := NewTextSink(&out, &errOut)

	require.NoError(t, sink.Snapshot(Frame{Name: "01", Snapshot: screenOf(4, "ok")}))
	require.NoError(t, sink.Exit(termemu.ExitStatus{Code: 1}))
	require.NoError(t, sink.Failure(errors.New("boom"), screenOf(4, "bad"), []byte("x"), false))

	assert.Equal(t, "--- snapshot: 01 (4x1) ---\nok\n--- end snapshot ---\nexit code: 1\n", out.String())
	assert.Equal(t, "--- ptytest FAILED: boom ---\n--- screen at failure ---\nbad\n--- end screen at failure ---\n--- raw tail (escaped, last 1 bytes) ---\n\"x\"\n", errOut.String())
}

func TestTextSinkFailureWithoutTail(t *testing.T) {
	var out, errOut bytes.Buffer
	require.NoError(t, NewTextSink(&out, &errOut).Failure(errors.New("boom"), screenOf(4), nil, false))
	assert.Empty(t, out.String())
	assert.Equal(t, "--- ptytest FAILED: boom ---\n--- screen at failure ---\n--- end screen at failure ---\n--- raw tail (escaped, last 0 bytes) ---\n", errOut.String())
}

// recordingSink records the calls it receives and fails the ones in fail.
type recordingSink struct {
	name  string
	calls *[]string
	fail  error
}

func (r recordingSink) Snapshot(f Frame) error {
	*r.calls = append(*r.calls, r.name+" snapshot "+f.Name)
	return r.fail
}

func (r recordingSink) Exit(termemu.ExitStatus) error {
	*r.calls = append(*r.calls, r.name+" exit")
	return r.fail
}

func (r recordingSink) Note(string) error {
	*r.calls = append(*r.calls, r.name+" note")
	return r.fail
}

func (r recordingSink) Failure(error, *termemu.Snapshot, []byte, bool) error {
	*r.calls = append(*r.calls, r.name+" failure")
	return r.fail
}

// A failing sink does not stop the calls to the sinks after it, since the report
// of a failed run must reach each sink that can still write it.
func TestMultiSinkCallsEverySinkOnError(t *testing.T) {
	var calls []string
	boom := errors.New("boom")
	sink := MultiSink(
		recordingSink{name: "a", calls: &calls},
		recordingSink{name: "b", calls: &calls, fail: boom},
		recordingSink{name: "c", calls: &calls},
	)
	err := sink.Exit(termemu.ExitStatus{})
	assert.ErrorIs(t, err, boom)
	assert.Equal(t, []string{"a exit", "b exit", "c exit"}, calls)
}

func TestMultiSinkFansOut(t *testing.T) {
	var calls []string
	sink := MultiSink(
		recordingSink{name: "a", calls: &calls},
		recordingSink{name: "b", calls: &calls},
	)
	require.NoError(t, sink.Snapshot(Frame{Name: "01"}))
	assert.Equal(t, []string{"a snapshot 01", "b snapshot 01"}, calls)
}

// The note comes from the truncated flag the runner passes, not from the tail:
// the tail may be read before the drain that finds the truncation, and then it
// carries no marker.
func TestTextSinkNotesTruncationFromFlag(t *testing.T) {
	var out, errOut bytes.Buffer
	sink := NewTextSink(&out, &errOut)

	require.NoError(t, sink.Failure(errors.New("boom"), screenOf(4), []byte("x"), true))

	assert.Equal(t, "--- ptytest FAILED: boom ---\n--- screen at failure ---\n--- end screen at failure ---\n--- raw tail (escaped, last 1 bytes) ---\n\"x\"\nnote: output truncated: the terminal stayed open after the process exited\n", errOut.String())
	assert.Empty(t, out.String())
}
