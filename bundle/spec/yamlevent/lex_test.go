package yamlevent

import (
	"bytes"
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
			fmt.Fprintf(&sb, " %s %q", e.Tag.String(), s.Text(int32(i)))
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
	lexed, fellBack, failed, crlf := 0, 0, 0, 0
	for _, f := range files {
		src, err := os.ReadFile(f)
		require.NoError(t, err)
		if bytes.IndexByte(src, '\r') >= 0 {
			// a checkout with CRLF line ends (Windows): the lexer leaves CR to the fallback
			crlf++
		}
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
	assert.Greater(t, lexed, (len(files)-crlf)*9/10)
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

// TestLexerEdgeCases compares the lexer with go-yaml on inputs the corpus has few of. Each input is
// either read by the lexer with go-yaml's events, or left to the fallback.
func TestLexerEdgeCases(t *testing.T) {
	inputs := []string{
		"a: |\n  line1\n  line2\n\nb: 1\n",
		"a: |-\n  x\n\n\nb: 1\n",
		"a: |+\n  x\n\n\nb: 1\n",
		"a: >\n  folded\n  text\n\n  para\nb: 1\n",
		"a: >-\n  x\n  y\n",
		"a: |\n\n  after empty\n",
		"- |\n  in a list\n- b\n",
		"a: 'it''s'\nb: \"tab\\there \\u00e9 \\x41\"\nc: \"\"\nd: ''\n",
		"a: [1, 2,\n  3]\nb: {x: 1,\n  y: [a, b]}\n",
		"a: {\"k\":1, \"l\": null}\n",
		"a: -1\nb: -x\nc: 1.5e3\nd: 0o17\ne: 0x1F\nf: .inf\ng: +12\nh: 2001-12-14\ni: 12:30\n",
		"k: v # comment\n# full line\nl: 'q' # c\nm: x#y\n",
		"a:\n- 1\n- 2\nb: 3\n",
		"a:\n  - x: 1\n    y: 2\n  - - n1\n    - n2\n",
		"- a: 1\n  b: 2\n-\n- c\n",
		"a: &x 1\nb: *x\nc: &m\n  k: v\nd:\n  <<: *m\n",
		"\"quoted key\": 1\n'single': 2\n",
		"a: b: c\n",
		"a: multi\n  line plain\n",
		"a: \"multi\n  line\"\n",
		"a: !!str 1\n",
		"a: 1\n---\nb: 2\n",
		"? complex\n: key\n",
		"a: |2\n   x\n",
		"key with spaces  : v\n",
		"a:    \n  b: 1\n",
		"x: {}\ny: []\nz: [{}]\n",
		"é: ü\n",
		"a: 1\n  b: 2\n",
		"[1, 2]\n",
		"just a scalar\n",
		"{\"a\": [1, {\"b\": \"c\\\"d\"}], \"e\": 1.5}\n",
	}
	for _, in := range inputs {
		lex := &Stream{File: "f"}
		lexErr := lexYAML([]byte(in), lex)
		lib := &Stream{File: "f"}
		libErr := fallback("f", []byte(in), lib)
		if lexErr != nil {
			t.Logf("fallback: %q", in)
			continue
		}
		require.NoError(t, libErr, "the lexer read %q, which go-yaml rejects", in)
		assert.Equal(t, stripEnds(render(lib)), stripEnds(render(lex)), "%q", in)
	}
}

func TestDuplicateKeysInALargeMap(t *testing.T) {
	var sb strings.Builder
	for i := range 40 {
		fmt.Fprintf(&sb, "k%d: %d\n", i%30, i)
	}
	_, diags, err := Tokenize("f.yml", []byte(sb.String()))
	require.NoError(t, err)
	require.Len(t, diags, 10)
	assert.Equal(t, `duplicate key "k0" (first defined at line 1, column 1); the last value is used`, diags[0].Summary)
	assert.Equal(t, Loc{File: "f.yml", Line: 31, Col: 1}, diags[0].Loc)
	assert.Equal(t, "k9", diags[9].Path)
}
