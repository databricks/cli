package streammerge

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// repoRoot is the root of the repository, from this package's folder.
var repoRoot = filepath.Join("..", "..", "..")

// render prints a stream one event per line, with what a reader of the stream can observe: the kind,
// the tag, the text, the position, and the structure (the relative end of a container, the target of
// an alias).
func render(s *Stream) string {
	var sb strings.Builder
	for i := range s.Events {
		e := &s.Events[i]
		fmt.Fprintf(&sb, "%d %s %d:%d", i, e.Kind, e.Line, e.Col)
		switch e.Kind {
		case KindScalar, KindKey:
			fmt.Fprintf(&sb, " %s %q", tagName(e.Tag), s.Text(int32(i)))
		case KindMapStart, KindSeqStart, KindAlias:
			fmt.Fprintf(&sb, " ->%d", e.End)
		case KindMapEnd, KindSeqEnd, KindInvalid:
		}
		sb.WriteByte('\n')
	}
	return sb.String()
}

// corpusFiles are the YAML and JSON files of the acceptance tests.
func corpusFiles(t testing.TB) []string {
	var files []string
	err := filepath.WalkDir(filepath.Join(repoRoot, "acceptance"), func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		switch strings.ToLower(filepath.Ext(p)) {
		case ".yml", ".yaml", ".json":
			files = append(files, p)
		}
		return nil
	})
	require.NoError(t, err)
	return files
}

// TestLexerMatchesLibrary tokenizes every YAML and JSON file of the acceptance tests with the lexer
// and with go-yaml (the fallback) and requires the same events. The container end positions are not
// compared: go-yaml's nodes do not have them.
func TestLexerMatchesLibrary(t *testing.T) {
	files := corpusFiles(t)
	lexed, fellBack, failed := 0, 0, 0
	for _, f := range files {
		src, err := os.ReadFile(f)
		require.NoError(t, err)
		lex := &Stream{File: f}
		lexErr := lexYAML(src, lex)
		lib := &Stream{File: f}
		libErr := fallback(f, src, lib)
		if lexErr != nil {
			fellBack++
			continue
		}
		if libErr != nil {
			failed++
			t.Errorf("%s: the lexer read a file go-yaml rejects: %v", f, libErr)
			continue
		}
		lexed++
		if a, b := stripEnds(render(lib)), stripEnds(render(lex)); a != b {
			t.Errorf("%s: %s", f, firstDiff(a, b))
		}
	}
	t.Logf("%d files: %d lexed, %d fell back to go-yaml", len(files), lexed, fellBack)
	assert.Greater(t, lexed, len(files)*9/10)
}

// stripEnds drops the positions of the closing events, which go-yaml does not report.
func stripEnds(s string) string {
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		if strings.Contains(l, " endmap ") || strings.Contains(l, " endseq ") {
			f := strings.Fields(l)
			lines[i] = f[0] + " " + f[1]
		}
	}
	return strings.Join(lines, "\n")
}

func firstDiff(a, b string) string {
	al, bl := strings.Split(a, "\n"), strings.Split(b, "\n")
	for i := range min(len(al), len(bl)) {
		if al[i] != bl[i] {
			return fmt.Sprintf("go-yaml %q, lexer %q", al[i], bl[i])
		}
	}
	return fmt.Sprintf("lengths %d and %d", len(al), len(bl))
}
