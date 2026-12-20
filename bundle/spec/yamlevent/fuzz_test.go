package yamlevent

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
)

// differ compares what the lexer made of an input with what go-yaml makes of it. It returns "" when
// the lexer refused the input (lexed is false), or when its events, and what the check pass says of
// them, are go-yaml's: the kind, tag, text and position of every event, the structure, the flags,
// the duplicate key warnings and the error. The position of a closing event is not compared, since
// a node of go-yaml does not have it.
func differ(src []byte) (diff string, lexed bool) {
	lex := &Stream{File: "f"}
	lexErr := lexYAML(src, lex)
	if errors.Is(lexErr, errFallback) {
		return "", false
	}
	if lexErr != nil {
		return "the lexer failed without refusing: " + lexErr.Error(), true
	}
	lib := &Stream{File: "f"}
	if err := fallback("f", src, lib); err != nil {
		return "the lexer read an input go-yaml rejects: " + err.Error(), true
	}
	lexDiags, lexCheck := lex.check()
	libDiags, libCheck := lib.check()
	if d := diffEvents(lib, lex); d != "" {
		return d, true
	}
	if fmt.Sprint(libCheck) != fmt.Sprint(lexCheck) {
		return fmt.Sprintf("check: go-yaml %v, lexer %v", libCheck, lexCheck), true
	}
	if fmt.Sprint(libDiags) != fmt.Sprint(lexDiags) {
		return fmt.Sprintf("diagnostics: go-yaml %v, lexer %v", libDiags, lexDiags), true
	}
	return "", true
}

func diffEvents(lib, lex *Stream) string {
	if len(lib.Events) != len(lex.Events) {
		return fmt.Sprintf("go-yaml has %d events, the lexer %d", len(lib.Events), len(lex.Events))
	}
	for i := range lib.Events {
		a, b := lib.Events[i], lex.Events[i]
		at := int32(i)
		same := a.Kind == b.Kind
		if a.Kind != KindMapEnd && a.Kind != KindSeqEnd {
			same = same && a.Tag == b.Tag && a.Flags == b.Flags && a.End == b.End && a.Line == b.Line && a.Col == b.Col && bytes.Equal(lib.Bytes(at), lex.Bytes(at))
		}
		if !same {
			return fmt.Sprintf("event %d: go-yaml %s, lexer %s", i, describe(lib, at), describe(lex, at))
		}
	}
	return ""
}

func describe(s *Stream, i int32) string {
	e := &s.Events[i]
	return fmt.Sprintf("%s %s %q %d:%d end %d flags %d", e.Kind, e.Tag, s.Bytes(i), e.Line, e.Col, e.End, e.Flags)
}

// withCRLF is src with every line break written as CR LF, as a checkout on Windows has it.
func withCRLF(src []byte) []byte {
	return bytes.ReplaceAll(src, []byte("\n"), []byte("\r\n"))
}

// edgeCases are inputs the files of the tests have few of. Each is either read by the lexer with
// go-yaml's events or refused; TestEdgeCases says which, so that a change of the lexer that starts
// to refuse (or to read) one of them shows.
var edgeCases = []struct {
	name  string
	src   string
	lexed bool
}{
	// how a plain scalar is typed
	{"yes no on off", "a: yes\nb: no\nc: on\nd: off\ne: Yes\nf: NO\ng: y\nh: n\n", true},
	{"booleans", "a: true\nb: True\nc: TRUE\nd: false\ne: False\nf: FALSE\ng: tRue\n", true},
	{"nulls", "a: ~\nb: null\nc: Null\nd: NULL\ne: nUll\nf:\ng: \"\"\n", true},
	{"hex octal", "a: 0x1f\nb: 0X1F\nc: 0o17\nd: 017\ne: 0b101\nf: 0x\ng: 0o8\nh: 08\ni: 09.5\n", true},
	{"exponent", "a: 1e3\nb: 1E3\nc: 1.5e-3\nd: 1e\ne: e3\nf: 1.e3\ng: .5e3\nh: 1e+3\n", true},
	{"infinity nan", "a: .inf\nb: -.inf\nc: +.Inf\nd: .NaN\ne: .nan\nf: .INF\ng: .iNf\nh: inf\ni: nan\n", true},
	{"underscores", "a: 1_000\nb: 1_000.5\nc: _1\nd: 1_\ne: 0x_ff\nf: 1__0\ng: .0_0\nh: ._5\ni: 1_.5e1_0\nj: +_1\nk: -._5\n", true},
	{"signs", "a: +1\nb: -1\nc: +1.5\nd: -0\ne: -0.0\nf: +\nh: --1\ni: +-1\nj: -x\n", true},
	{"dash as a value", "a: -\n", false},
	{"leading zeros", "a: 007\nb: 0012345678901234\nc: 00\nd: 0\ne: 0.0\nf: 00.5\ng: 0123456789\n", true},
	{"large numbers", "a: 9223372036854775807\nb: 9223372036854775808\nc: 18446744073709551615\nd: 18446744073709551616\ne: -9223372036854775808\nf: -9223372036854775809\ng: 123456789012345678901234567890\n", true},
	{"dates", "a: 2001-12-14\nb: 2001-12-14T21:59:43.10-05:00\nc: 2001-12-14 21:59:43.10\nd: 2001-1-1\ne: 2001-13-41\nf: 2001-12-14t21:59:43Z\ng: 12:30\nh: 12:30:45\ni: 2001-12\nj: 20011214\n", true},
	{"floats", "a: 1.5\nb: .5\nc: 5.\nd: 1.2.3\ne: 1.5x\nf: 1,5\ng: 0.1e10\nh: 1e400\n", true},
	{"version strings", "a: 1.2.3\nb: v1\nc: 1.x\nd: 13.3.x-scala2.12\ne: 3.10\n", true},
	{"merge and tilde text", "a: <<\nb: ~x\nc: <\nd: =\ne: \"<<\"\n", true},
	// quoting
	{"single quotes", "a: 'it''s'\nb: ''\nc: ''''\nd: 'a # b'\ne: 'a: b'\nf: '\\n'\ng: '\"'\n", true},
	{"double quotes", "a: \"\"\nb: \"a\\\"b\"\nc: \"\\\\\"\nd: \"a # b\"\ne: \"a: b\"\nf: \"'\"\n", true},
	{"escapes", "a: \"\\0\\a\\b\\t\\n\\v\\f\\r\\e\\ \\\"\\/\\\\\\N\\_\\L\\P\"\nb: \"\\x41\\u00e9\\U0001F600\"\n", true},
	{"bad escapes", "a: \"\\q\"\n", false},
	{"short escape", "a: \"\\x4\"\n", false},
	{"surrogate escape", "a: \"\\ud800\"\n", false},
	{"quoted keys", "\"a b\": 1\n'c: d': 2\n\"e\\tf\": 3\n\"\": 4\n", true},
	{"quoted then text", "a: \"x\" y\n", false},
	{"quoted numbers", "a: \"1\"\nb: '1'\nc: \"true\"\nd: 'null'\ne: \"~\"\n", true},
	{"unterminated quote", "a: \"x\n", false},
	{"multi-line quoted", "a: \"x\n  y\"\n", false},
	// comments and the characters that start them
	{"hash in scalars", "a: x#y\nb: x #y\nc: #y\nd: 'x #y'\ne: x# y\nf: \"#\"\n", true},
	{"colon in scalars", "a: x:y\nb: x: y\n", false},
	{"colon in values", "a: x:y\nb: http://h:80/p\nc: 'x: y'\nd: x :y\n", true},
	{"colons as a value", "a: ::\n", false},
	{"colon at the end", "a: x:\n", false},
	{"key with spaces", "a b : 1\n  c: 2\n", false},
	{"key with spaces only", "a b  : 1\nc d: 2\n", true},
	{"trailing spaces", "a: 1   \nb:   \nc: x  # c  \n  \nd: 2\n", true},
	{"comment lines", "# a\n\n  # b\na: 1 # c\n# d\n", true},
	{"only comments", "# a\n# b\n", true},
	{"empty", "", true},
	{"blank lines", "\n\n\n", true},
	{"no final line break", "a: 1", true},
	{"spaces only", "   ", true},
	// line breaks and bytes outside the subset
	{"two CRs before an LF", "a: 1\r\r\nb: 2\n", false},
	{"CR at the end", "a: 1\r", false},
	{"lone CR", "a: 1\rb: 2\n", false},
	{"CR in a quoted scalar", "a: \"x\ry\"\n", false},
	{"tab indentation", "a:\n\tb: 1\n", false},
	{"tab after a value", "a: 1\t# c\n", false},
	{"tab in a quoted scalar", "a: \"x\ty\"\n", false},
	{"BOM", "\xef\xbb\xbfa: 1\n", false},
	{"invalid UTF-8", "a: \xff\n", false},
	{"truncated UTF-8", "a: \xe2\x82\n", false},
	{"overlong UTF-8", "a: \xc0\xaf\n", false},
	{"NUL", "a: \x00\n", false},
	{"control character", "a: \x01\n", false},
	{"DEL", "a: \x7f\n", false},
	{"C1 control", "a: \u0080\n", false},
	{"next line character", "a: x\u0085b: 1\n", false},
	{"line separator", "a: x\u2028b: 1\n", false},
	{"paragraph separator", "a: x\u2029b: 1\n", false},
	{"non-character", "a: \ufffe\n", false},
	{"unicode", "é: ü\n日本: 語 # 注\nk: \"😀\"\n- wide: 😀 x\n", false},
	{"unicode columns", "é: [ü, {ö: 1}]\n日本:\n  語: 1\n", true},
	// block scalars
	{"literal", "a: |\n  x\n  y\nb: 1\n", true},
	{"literal chomping", "a: |-\n  x\n\nb: |+\n  x\n\nc: |\n  x\n\nd: 1\n", true},
	{"folded", "a: >\n  x\n  y\n\n  z\nb: >-\n  x\nc: >+\n  x\n\nd: 1\n", true},
	{"folded more indented", "a: >\n  x\n    y\n  z\n", false},
	{"indentation indicator", "a: |2\n    x\nb: |-2\n    x\nc: |2-\n    x\nd: >1\n  x\n", false},
	{"block scalar at the end", "a: |\n  x", true},
	{"block scalars without a final break", "- |+\n  x\n- >\n  x", true},
	{"block scalar spaces at the end", "a: |\n  x\n  ", false},
	{"empty keep at the end", "a: |+\n\n\n", true},
	{"empty block scalars", "a: |\nb: |-\nc: |+\nd: >\ne: 1\n", true},
	{"block scalar keep at the end", "a: |+\n  x\n\n\n", true},
	{"block scalar leading blank", "a: |\n\n  x\nb: >\n\n  x\n", true},
	{"block scalar leading spaces", "a: |\n   \n  x\n", false},
	{"block scalar comment", "a: | # c\n  x\n", true},
	{"block scalar with hash", "a: |\n  # not a comment\n  x: y\n", true},
	{"block scalar in a list", "- |\n  x\n- >-\n  y\n", true},
	{"block scalar less indented", "a:\n  b: |\n    x\n   y: 1\n", false},
	{"block scalar at the root", "|\n  x\n", true},
	{"block scalar trailing spaces", "a: |\n  x  \n  y\n", true},
	// flow collections
	{"flow", "a: [1, 2]\nb: {x: 1, y: 2}\nc: []\nd: {}\ne: [[], {}]\n", true},
	{"flow trailing comma", "a: [1, 2,]\nb: {x: 1,}\n", true},
	{"flow dash", "a: {k: -}\nb: [-]\nc: [-, x]\n", false},
	{"flow negative", "a: {k: -1}\nb: [-x, -1]\n", true},
	{"flow lone comma", "a: [,]\n", false},
	{"flow nested", "a: [[1, [2, [3]]], {x: {y: [z]}}]\n", true},
	{"flow over lines", "a: [1,\n  2,\n  3]\nb: {x: 1,\n  y: 2\n}\n", true},
	{"flow continued at the key's column", "a:\n  b: [1,\n  2\n  ]\n", true},
	{"flow continued before the key's column", "a:\n  b: [1,\n 2]\n", false},
	{"flow comments", "a: [1, # one\n  2]\n", true},
	{"flow unclosed", "a: [1, 2\n", false},
	{"flow key without value", "a: {x, y: 1}\n", false},
	{"flow empty value", "a: {x: , y: 1}\n", false},
	{"flow adjacent value after a plain key", "a: {x:[1]}\n", false},
	{"flow adjacent value", "a: {\"x\":1, \"y\":[2]}\n", true},
	{"flow plain colon", "a: [x:y, http://h]\n", true},
	{"flow pair in a sequence", "a: [x: 1]\n", false},
	{"flow quoted", "a: ['x, y', \"z]\"]\n", true},
	{"flow at the root", "[1, 2]\n", true},
	{"flow map at the root", "{a: 1}\n", true},
	{"flow multi-line scalar", "a: [x\n  y]\n", false},
	{"text after flow", "a: [1] x\n", false},
	{"JSON", "{\"a\": [1, 2.5, true, null, \"s\"], \"b\": {\"c\": \"d\\\"e\"}}\n", true},
	{"JSON on one line", "{\"a\":{\"b\":[{\"c\":1}]}}", true},
	// empty values, duplicate keys
	{"empty values", "a:\nb:\n  c:\n  d:\ne:\n- \n-\n", true},
	{"empty items", "-\n-\n- a\n", true},
	{"duplicate keys", "a: 1\na: 2\nb:\n  c: 1\n  c: 2\n", true},
	{"duplicate keys in flow", "a: {x: 1, x: 2}\n", true},
	{"duplicate quoted key", "a: 1\n\"a\": 2\n'a': 3\n", true},
	{"null keys", "~: 1\nnull: 2\n", true},
	{"number key", "1: a\n", true},
	{"bool key", "true: a\n", true},
	// anchors, aliases, merge keys
	{"anchors", "a: &x 1\nb: *x\nc: &y [1]\nd: *y\ne: &z\n  k: v\nf: *z\n", true},
	{"merge key", "a: &m\n  k: v\nb:\n  <<: *m\n  l: w\nc:\n  <<: [*m, *m]\n", true},
	{"second merge key", "a: &m {k: v}\nb:\n  <<: *m\n  <<: *m\n", true},
	{"alias unknown", "a: *x\n", false},
	{"alias cycle", "a: &x\n  b: *x\n", false},
	{"anchor on a key", "&k a: 1\n", false},
	{"anchor redefined", "a: &x 1\nb: &x 2\nc: *x\n", true},
	{"anchor on an alias", "a: &x 1\nb: &y *x\n", false},
	{"anchor on a null", "a: &x\nb: *x\n", false},
	{"anchor in flow", "a: [&x 1, *x]\nb: {k: &y v, l: *y}\n", true},
	{"anchor on a list item", "- &x a\n- *x\n- &y\n  k: v\n- *y\n", true},
	{"alias as a key", "a: &x k\n*x : 1\n", false},
	{"anchor name characters", "a: &a-b_C1 1\nb: *a-b_C1\n", true},
	{"anchor name with a dot", "a: &a.b 1\nb: *a.b\n", false},
	{"anchor name with a colon", "b: &0: 00\n", false},
	{"anchor before a flow collection", "a: &x{}\n", false},
	{"anchor without a name", "a: & 1\nb: [& 2]\n", false},
	{"alias without a name", "a: &x 1\nb: *\n", false},
	{"alias then text", "a: &x 1\nb: *x y\n", false},
	// tags, directives, documents, explicit keys
	{"tags", "a: !!str 1\nb: !custom x\nc: !!binary aGk=\n", false},
	{"directive", "%YAML 1.2\n---\na: 1\n", false},
	{"document start", "---\na: 1\n", true},
	{"document start with a value", "--- a\n", false},
	{"document end", "a: 1\n...\n", false},
	{"document end only", "...\n", false},
	{"document start in a flow collection", "a: [\n---\n]\n", false},
	{"document start in a block scalar", "|\n---\n", false},
	{"dashes that are no marker", "a: |\n  ---\nb: [\n ---x]\n---x: 1\n", true},
	{"two documents", "a: 1\n---\nb: 2\n", false},
	{"explicit key", "? a\n: 1\n", false},
	{"dashes", "a: ---\nb: -\nc: - x\n", false},
	{"dash values", "a: -x\nb: -1\nc: --\n", true},
	// structure
	{"sequence at the key's column", "a:\n- 1\n- 2\nb: 3\n", true},
	{"compact nesting", "- a: 1\n  b: 2\n- - x\n  - y\n- - k: v\n", true},
	{"sequence of sequences", "- - - a\n", true},
	{"bad indentation", "a: 1\n  b: 2\n", false},
	{"less indented", "a:\n    b: 1\n  c: 2\n", false},
	{"scalar then map", "a\nb: 1\n", false},
	{"scalar at the root", "just text\n", true},
	{"multi-line plain", "a: x\n  y\n", false},
	{"key on the value's line", "a: b: c\n", false},
	{"indicators as values", "a: @x\nb: `x\nc: %x\nd: !x\ne: |x\nf: >x\n", false},
	{"question mark", "a: ?x\nb: ? x\n", false},
	{"indented root", "  a: 1\n  b: 2\n", true},
	{"dash key", "-: 1\n", true},
	{"colon key", ": 1\n", false},
}

func deep(open, sep, close string, n int) string {
	return strings.Repeat(open, n) + sep + strings.Repeat(close, n)
}

func deepBlock(n int) string {
	var sb strings.Builder
	for i := range n {
		sb.WriteString(strings.Repeat(" ", i) + "a:\n")
	}
	sb.WriteString(strings.Repeat(" ", n) + "b: 1\n")
	return sb.String()
}

// generatedCases are the edge cases that are large: deep nesting and long lines.
func generatedCases() map[string]string {
	return map[string]string{
		"deep flow sequences":  "a: " + deep("[", "1", "]", 200) + "\n",
		"deep flow maps":       "a: " + deep("{k: ", "1", "}", 200) + "\n",
		"deeper flow":          deep("[", "", "]", 20000) + "\n",
		"deep block maps":      deepBlock(200),
		"deeper block maps":    deepBlock(3000),
		"deep block sequences": strings.Repeat("- ", 3000) + "a\n",
		"long plain scalar":    "a: " + strings.Repeat("x ", 50000) + "\n",
		"long quoted scalar":   "a: \"" + strings.Repeat("\\n", 50000) + "\"\n",
		"long key":             strings.Repeat("k", 100000) + ": 1\n",
		"long flow":            "a: [" + strings.Repeat("1, ", 50000) + "]\n",
		"long comment":         "a: 1 #" + strings.Repeat("c", 100000) + "\n",
		"many keys":            strings.Repeat("k: v\n", 20000),
		"for_each nesting":     deepForEach(30),
	}
}

func deepForEach(n int) string {
	var sb strings.Builder
	sb.WriteString("resources:\n  jobs:\n    j:\n      tasks:\n        - task_key: t\n")
	ind := "          "
	for range n {
		sb.WriteString(ind + "for_each_task:\n" + ind + "  inputs: \"[1]\"\n" + ind + "  task:\n" + ind + "    task_key: t\n")
		ind += "    "
	}
	return sb.String()
}

func TestEdgeCases(t *testing.T) {
	for _, c := range edgeCases {
		for _, src := range [][]byte{[]byte(c.src), withCRLF([]byte(c.src))} {
			diff, lexed := differ(src)
			if diff != "" || lexed != c.lexed {
				t.Errorf("%s: lexed %v, want %v; %s\n%q", c.name, lexed, c.lexed, diff, src)
			}
		}
	}
	for name, src := range generatedCases() {
		if diff, _ := differ([]byte(src)); diff != "" {
			t.Errorf("%s: %s", name, diff)
		}
	}
}

// FuzzLexer is the safety net of owning a tokenizer: for any input the lexer either refuses it (the
// file is then read by go-yaml) or gives go-yaml's events, and it never panics. Every input is also
// tried with CR LF line breaks. The seeds are the YAML and JSON files of the tests and the edge
// cases; an input the fuzzer found is kept under testdata/fuzz.
func FuzzLexer(f *testing.F) {
	for _, c := range edgeCases {
		f.Add([]byte(c.src))
	}
	for _, src := range generatedCases() {
		f.Add([]byte(src))
	}
	for _, file := range corpusFiles(f) {
		src, err := os.ReadFile(file)
		if err == nil && len(src) < 1<<16 {
			f.Add(src)
		}
	}
	f.Fuzz(func(t *testing.T, src []byte) {
		if d, _ := differ(src); d != "" {
			t.Fatalf("%s\ninput: %q", d, src)
		}
		if bytes.IndexByte(src, '\r') >= 0 {
			return
		}
		if d, _ := differ(withCRLF(src)); d != "" {
			t.Fatalf("with CR LF: %s\ninput: %q", d, src)
		}
	})
}
