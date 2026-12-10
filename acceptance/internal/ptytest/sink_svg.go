package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/databricks/cli/libs/termemu"
	"github.com/databricks/cli/libs/termemu/driver"
	"github.com/databricks/cli/libs/termemu/svg"
	"github.com/databricks/cli/libs/termemu/tape"
)

// newSVGSink writes each capture as out.NAME.svg in dir, one screen per file. The
// name is the snapshot's, so the harness compares the file with a golden of the
// same name. A file is written when its snapshot is taken, so a run that fails
// later keeps the images of the snapshots it reached.
//
// Only the visible screen is drawn. Scrollback stays in the text report, because
// one file is one screen.
func newSVGSink(dir string, theme svg.Theme) tape.Sink {
	return &svgSink{dir: dir, theme: theme}
}

type svgSink struct {
	dir   string
	theme svg.Theme
}

func (s *svgSink) Snapshot(f tape.Frame) error {
	if strings.ContainsAny(f.Name, `/\`) {
		return errors.New("snapshot name " + f.Name + " has a path separator, so it cannot name an SVG file")
	}
	doc, err := svg.Snapshot(f.Snapshot, s.theme)
	if err != nil {
		return err
	}
	// Exclusive, since the name is unique within one tape only: a second ptytest run in
	// the same test would otherwise replace the first one's image, and the golden would
	// show only the last screen.
	path := filepath.Join(s.dir, "out."+f.Name+".svg")
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if errors.Is(err, fs.ErrExist) {
		return fmt.Errorf("snapshot %s: %s already exists, written by an earlier ptytest run in this test; give the snapshots distinct names", f.Name, filepath.Base(path))
	}
	if err != nil {
		return err
	}
	_, err = file.WriteString(doc)
	return errors.Join(err, file.Close())
}

func (s *svgSink) Exit(termemu.ExitStatus) error { return nil }

func (s *svgSink) Note(string) error { return nil }

// The image shows the screen, and the failure's screen is in the replay when one
// is written, so a failure adds nothing here.
func (s *svgSink) Failure(error, *termemu.Snapshot, []byte, bool) error { return nil }

// markSink names each capture in the recording, so the replay labels the frame the
// snapshot showed. The recorder already holds that frame: it records what the
// driver accepts, and a snapshot is taken from an accepted frame.
type markSink struct{ rec *driver.Recorder }

func (m markSink) Snapshot(f tape.Frame) error {
	m.rec.Mark(f.Name)
	return nil
}

func (markSink) Exit(termemu.ExitStatus) error { return nil }

func (markSink) Note(string) error { return nil }

func (markSink) Failure(error, *termemu.Snapshot, []byte, bool) error { return nil }
