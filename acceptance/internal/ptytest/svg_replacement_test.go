package main

import (
	"bytes"
	"encoding/xml"
	"errors"
	"io"
	"regexp"
	"strconv"
	"testing"

	"github.com/databricks/cli/libs/termemu"
	"github.com/databricks/cli/libs/termemu/svg"
	"github.com/databricks/cli/libs/testdiff"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// xmlValid returns an error if doc is not well-formed XML.
func xmlValid(doc []byte) error {
	dec := xml.NewDecoder(bytes.NewReader(doc))
	dec.Strict = true
	for {
		_, err := dec.Token()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

// svgMarkup returns doc with the text of each row removed: the elements and their
// attributes, which a replacement on the text must not touch.
func svgMarkup(doc string) string {
	return regexp.MustCompile(`>[^<]+<`).ReplaceAllString(doc, "><")
}

// svgOfText draws text on a screen of the given size and returns its SVG.
func svgOfText(t *testing.T, cols, rows int, text string) string {
	t.Helper()
	s := termemu.NewScreen(cols, rows)
	_, err := s.Write([]byte(text))
	require.NoError(t, err)
	doc, err := svg.Snapshot(s.FlushSnapshot(false), svg.ThemeDark)
	require.NoError(t, err)
	return doc
}

// The harness replaces the SVG file as it replaces output.txt, so a machine path
// shows as its placeholder, and the file stays well-formed.
func TestSVGShowsPlaceholderAfterHarnessReplacement(t *testing.T) {
	const tmpDir = "/tmp/acc/TestSVG/001"
	doc := svgOfText(t, 100, 3, "config at "+tmpDir+"/file.yml")
	require.Contains(t, doc, tmpDir+"/file.yml")

	var repls testdiff.ReplacementsContext
	repls.SetPathWithParents(tmpDir, "[TEST_TMP_DIR]")
	replaced := repls.Replace(doc)

	assert.NoError(t, xmlValid([]byte(replaced)))
	assert.NotContains(t, replaced, tmpDir)
	assert.Contains(t, replaced, "config at [TEST_TMP_DIR]/file.yml")
}

// Values the harness makes for IDs and sizes are numbers, which it matches as whole
// numbers, so they cannot reach the attributes, whose numbers all carry a unit. The
// screen's escapes and its markup must come through unchanged.
func TestSVGNumericReplacementLeavesMarkupAlone(t *testing.T) {
	doc := svgOfText(t, 40, 3, "<tag> & 'quoted' \"text\" 42 88 ")
	want := svgMarkup(doc)

	var repls testdiff.ReplacementsContext
	for i := 10; i < 100; i++ {
		repls.Set(strconv.Itoa(i), "[N]")
	}
	replaced := repls.Replace(doc)

	assert.NoError(t, xmlValid([]byte(replaced)))
	assert.Equal(t, want, svgMarkup(replaced))
	assert.Contains(t, replaced, "&lt;tag&gt; &amp; 'quoted' \"text\" [N] [N]")
}
