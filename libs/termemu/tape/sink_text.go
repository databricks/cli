package tape

import (
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/databricks/cli/libs/termemu"
)

// NewTextSink writes the plain-text report. Snapshots and the exit status go to
// out. A failure goes to errOut, so a program can send its report to stdout and
// its failure to stderr. The format is what acceptance goldens record, so changes
// to it touch every golden.
func NewTextSink(out, errOut io.Writer) Sink {
	return &textSink{out: out, errOut: errOut}
}

type textSink struct {
	out    io.Writer
	errOut io.Writer
}

func (s *textSink) Snapshot(f Frame) error {
	header := fmt.Sprintf("--- snapshot: %s (%dx%d", f.Name, f.Snapshot.Cols, f.Snapshot.Rows)
	text := f.Snapshot.Text()
	if f.Scrollback {
		header += fmt.Sprintf(", scrollback %d", len(f.Snapshot.Scrollback))
		text = f.Snapshot.TextWithScrollback()
	}
	_, err := fmt.Fprintf(s.out, "%s) ---\n%s--- end snapshot ---\n", header, rows(text))
	return err
}

func (s *textSink) Exit(status termemu.ExitStatus) error {
	_, err := fmt.Fprintln(s.out, status.String())
	return err
}

func (s *textSink) Note(text string) error {
	_, err := fmt.Fprintf(s.out, "note: %s\n", text)
	return err
}

// The tail heading gives the byte count, so a reader knows how much output the
// dump covers without the report knowing how the terminal bounds it.
func (s *textSink) Failure(err error, screen *termemu.Snapshot, rawTail []byte, truncated bool) error {
	_, werr := fmt.Fprintf(s.errOut,
		"--- ptytest FAILED: %v ---\n--- screen at failure ---\n%s--- end screen at failure ---\n"+
			"--- raw tail (escaped, last %d bytes) ---\n%s",
		err, rows(screen.Text()), len(rawTail), escapedTail(rawTail))
	if werr != nil || !truncated {
		return werr
	}
	// The flag, not the tail, decides the note: the tail is read before the drain.
	_, werr = fmt.Fprintf(s.errOut, "note: %s\n", termemu.ErrOutputTruncated)
	return werr
}

// rows returns text with a newline after it, or nothing for an empty screen,
// so the end marker follows the last row directly.
func rows(text string) string {
	if text == "" {
		return ""
	}
	return text + "\n"
}

// escapedTail quotes each line of the raw bytes. Quoting makes escape sequences,
// carriage returns and invalid UTF-8 visible, which is what a failure dump is for.
func escapedTail(b []byte) string {
	if len(b) == 0 {
		return ""
	}
	var sb strings.Builder
	// The final newline ends the last line; splitting on it would add an empty line.
	for line := range strings.SplitSeq(strings.TrimSuffix(string(b), "\n"), "\n") {
		sb.WriteString(strconv.Quote(line))
		sb.WriteByte('\n')
	}
	return sb.String()
}
