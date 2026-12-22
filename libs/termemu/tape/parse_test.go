package tape

import (
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/databricks/cli/libs/termemu"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func parseString(t *testing.T, s string) *Tape {
	t.Helper()
	tape, err := Parse(strings.NewReader(s))
	require.NoError(t, err)
	return tape
}

func TestParseWordSplitting(t *testing.T) {
	tests := []struct {
		name string
		line string
		want string
	}{
		{
			name: "double quotes keep spaces",
			line: `type "a b"`,
			want: "a b",
		},
		{
			name: "single quotes are literal",
			line: `type 'a\nb'`,
			want: `a\nb`,
		},
		{
			name: "double quotes take Go escapes",
			line: `type "\x1b[A\r\n\t\\\""`,
			want: "\x1b[A\r\n\t\\\"",
		},
		{
			name: "adjacent pieces form one word",
			line: `type "a"'b'`,
			want: "ab",
		},
		{
			name: "quoted dashes are an argument, not a flag",
			line: `type "--x"`,
			want: "--x",
		},
		{
			name: "empty quotes are an empty argument",
			line: `type ""`,
			want: "",
		},
		{
			name: "comment after a command",
			line: `type "x" # note`,
			want: "x",
		},
		{
			name: "hash inside a word is literal",
			line: `type x#y`,
			want: "x#y",
		},
		{
			name: "hash inside quotes is literal",
			line: `type "a#b"`,
			want: "a#b",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			tape := parseString(t, tc.line+"\n")
			require.Len(t, tape.ops, 1)
			w, ok := tape.ops[0].(*typeOp)
			require.True(t, ok)
			assert.Equal(t, tc.want, w.text)
		})
	}
}

func TestParseFlagsAnywhere(t *testing.T) {
	tape := parseString(t, `wait --timeout 2s "ready" --history`+"\n")
	require.Len(t, tape.ops, 1)
	w := tape.ops[0].(*waitOp)
	assert.Equal(t, "ready", w.text)
	assert.True(t, w.history)
	assert.Equal(t, 2*time.Second, w.timeout)
}

func TestParseQuotedFlagIsArgument(t *testing.T) {
	tape := parseString(t, `wait "--history"`+"\n")
	w := tape.ops[0].(*waitOp)
	assert.Equal(t, "--history", w.text)
	assert.False(t, w.history)
}

func TestParseBareDoubleDashIsArgument(t *testing.T) {
	tape := parseString(t, "wait --\n")
	assert.Equal(t, "--", tape.ops[0].(*waitOp).text)
}

func TestParseBlankAndCommentLines(t *testing.T) {
	tape := parseString(t, "# header\n\n   \n\t# indented comment\ntype \"x\"\n\n")
	require.Len(t, tape.ops, 1)
	assert.Equal(t, 5, tape.ops[0].source().line)
	assert.Equal(t, `type "x"`, tape.ops[0].source().raw)
}

func TestParseEmptyTape(t *testing.T) {
	tape := parseString(t, "")
	assert.Empty(t, tape.ops)
}

func TestParseSnapshotNames(t *testing.T) {
	tape := parseString(t, "snapshot\neof\nsnapshot\neof\nsnapshot agents\nsnapshot --now\n")
	var names []string
	for _, o := range tape.ops {
		if s, ok := o.(*snapshotOp); ok {
			names = append(names, s.name)
		}
	}
	assert.Equal(t, []string{"01", "02", "agents", "03"}, names)
	assert.True(t, tape.ops[5].(*snapshotOp).now)
}

func TestParseSettleWindowDefaults(t *testing.T) {
	tape := parseString(t, "settle\nwait-exit\nsettle 1s --max 9s\n")
	s0 := tape.ops[0].(*settleOp)
	assert.Zero(t, s0.window)
	assert.Zero(t, s0.max)
	s1 := tape.ops[2].(*settleOp)
	assert.Equal(t, time.Second, s1.window)
	assert.Equal(t, 9*time.Second, s1.max)
}

func TestParseKeys(t *testing.T) {
	tests := []struct {
		name   string
		tape   string
		want   string
		repeat int
	}{
		{
			name:   "named key",
			tape:   "key Enter",
			want:   "\r",
			repeat: 1,
		},
		{
			name:   "repeated key",
			tape:   "key Down 3",
			want:   "\x1b[B",
			repeat: 3,
		},
		{
			name:   "control key is a byte",
			tape:   "key Ctrl-C",
			want:   "\x03",
			repeat: 1,
		},
		{
			name:   "lone escape",
			tape:   "key Esc",
			want:   "\x1b",
			repeat: 1,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			tape := parseString(t, tc.tape+"\n")
			require.Len(t, tape.ops, 1)
			w, ok := tape.ops[0].(*keyOp)
			require.True(t, ok)
			data, _ := termemu.Key(w.name)
			assert.Equal(t, tc.want, string(data))
			assert.Equal(t, tc.repeat, w.repeat)
		})
	}
}

func TestParseKeyErrors(t *testing.T) {
	tests := []struct {
		name string
		tape string
		want string
	}{
		{
			name: "unknown key",
			tape: "key Nope",
			want: `line 1: key Nope: unknown key "Nope"`,
		},
		{
			name: "zero repeat",
			tape: "key Enter 0",
			want: `line 1: key Enter 0: invalid repeat count "0": want a whole number from 1 to 10000`,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Parse(strings.NewReader(tc.tape))
			require.Error(t, err)
			assert.Equal(t, tc.want, err.Error())
		})
	}
}

func TestParseErrors(t *testing.T) {
	// The messages are part of the contract: they are what a failing acceptance
	// test prints. Each case is one line unless it needs an earlier line.
	tests := []struct {
		name string
		tape string
		want string
	}{
		{
			name: "unknown command",
			tape: `wiat "x"`,
			want: `line 1: wiat "x": unknown command "wiat"`,
		},
		{
			name: "missing argument",
			tape: `wait`,
			want: `line 1: wait: want 1 argument, got 0`,
		},
		{
			name: "extra argument",
			tape: `eof now`,
			want: `line 1: eof now: want 0 arguments, got 1`,
		},
		{
			name: "range arity",
			tape: `settle 1s 2s`,
			want: `line 1: settle 1s 2s: want 0 to 1 arguments, got 2`,
		},
		{
			name: "unknown flag",
			tape: `wait "x" --bogus`,
			want: `line 1: wait "x" --bogus: unknown flag --bogus for wait; to type it as text, quote it`,
		},
		{
			name: "flag not accepted by this command",
			tape: `wait-not "x" --history`,
			want: `line 1: wait-not "x" --history: unknown flag --history for wait-not; to type it as text, quote it`,
		},
		{
			name: "flag needs a value",
			tape: `wait "x" --timeout`,
			want: `line 1: wait "x" --timeout: --timeout needs a value`,
		},
		{
			name: "duplicate flag",
			tape: `wait "x" --history --history`,
			want: `line 1: wait "x" --history --history: duplicate flag --history`,
		},
		{
			name: "bad duration",
			tape: `wait "x" --timeout 10x`,
			want: `line 1: wait "x" --timeout 10x: invalid duration "10x"`,
		},
		{
			name: "zero duration",
			tape: `sleep 0`,
			want: `line 1: sleep 0: duration "0" must be positive`,
		},
		{
			name: "bad regexp",
			tape: "wait-regex \"(\"",
			want: "line 1: wait-regex \"(\": error parsing regexp: missing closing ): `(`",
		},
		{
			name: "unterminated double quote",
			tape: `type "abc`,
			want: `line 1: type "abc: unterminated double quote`,
		},
		{
			name: "unterminated single quote",
			tape: `type 'abc`,
			want: `line 1: type 'abc: unterminated single quote`,
		},
		{
			name: "invalid escape",
			tape: `type "\q"`,
			want: `line 1: type "\q": invalid escape \q in double-quoted word`,
		},
		{
			name: "unknown signal",
			tape: `signal HUP2`,
			want: `line 1: signal HUP2: unknown signal "HUP2": want INT, TERM, HUP, WINCH or KILL`,
		},
		{
			name: "expect-signal cannot expect WINCH",
			tape: `expect-signal WINCH`,
			want: `line 1: expect-signal WINCH: WINCH does not end a program by default; want INT, TERM, HUP or KILL`,
		},
		{
			name: "resize zero columns",
			tape: `resize 0 40`,
			want: `line 1: resize 0 40: invalid columns "0": want a whole number from 1 to 65535`,
		},
		{
			name: "exit code out of range",
			tape: `expect-exit 256`,
			want: `line 1: expect-exit 256: invalid exit code "256": want a whole number from 0 to 255`,
		},
		{
			name: "snapshot name with space",
			tape: `snapshot "a b"`,
			want: `line 1: snapshot "a b": invalid snapshot name "a b": want letters, digits, '.', '_' or '-'`,
		},
		{
			name: "duplicate snapshot name",
			tape: "snapshot a\nsnapshot a\n",
			want: `line 2: snapshot a: duplicate snapshot name "a", first used on line 1`,
		},
		{
			name: "auto name collides with a named snapshot",
			tape: "snapshot 02\nsnapshot\neof\nsnapshot\n",
			want: `line 4: snapshot: the unnamed snapshot would be "02", which line 1 already uses; give one of them a name`,
		},
		{
			name: "empty wait needle",
			tape: `wait "   "`,
			want: `line 1: wait "   ": empty text: nothing to wait for`,
		},
		{
			name: "empty wait-regex pattern",
			tape: `wait-regex ""`,
			want: `line 1: wait-regex "": empty pattern: nothing to wait for`,
		},
		{
			name: "settle window above max",
			tape: `settle 1s --max 500ms`,
			want: `line 1: settle 1s --max 500ms: settle window 1s leaves no time before the maximum 500ms; the screen cannot stay unchanged for the whole window before its maximum wait ends`,
		},
		{
			name: "snapshot name with a path separator",
			tape: `snapshot "../escape"`,
			want: `line 1: snapshot "../escape": invalid snapshot name "../escape": want letters, digits, '.', '_' or '-'`,
		},
		{
			name: "empty wait-not needle",
			tape: `wait-not ""`,
			want: `line 1: wait-not "": empty text: nothing to wait for`,
		},
		{
			name: "bad expect-exit timeout",
			tape: `expect-exit 0 --timeout 10x`,
			want: `line 1: expect-exit 0 --timeout 10x: invalid duration "10x"`,
		},
		{
			name: "error after blank and comment lines",
			tape: "# start\n\ntype \"x\"\nwait-exit --timeout\n",
			want: `line 4: wait-exit --timeout: --timeout needs a value`,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Parse(strings.NewReader(tc.tape))
			require.Error(t, err)
			assert.Equal(t, tc.want, err.Error())
		})
	}
}

func TestParseNeedleTrailingSpacesTrimmed(t *testing.T) {
	// Rows are read without trailing spaces, so a needle that keeps them could
	// never match the end of a row. Interior spaces and regexps are untouched.
	tests := []struct {
		name string
		line string
		want string
	}{
		{name: "wait drops trailing space", line: `wait "$ "`, want: "$"},
		{name: "wait-not drops trailing spaces", line: `wait-not "done   "`, want: "done"},
		{name: "interior spaces kept", line: `wait "a  b "`, want: "a  b"},
		{name: "regexp keeps its spaces", line: `wait-regex "x "`, want: "x "},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			tape := parseString(t, tc.line+"\n")
			require.Len(t, tape.ops, 1)
			w, ok := tape.ops[0].(*waitOp)
			require.True(t, ok)
			if w.re != nil {
				assert.Equal(t, tc.want, w.re.String())
				return
			}
			assert.Equal(t, tc.want, w.text)
		})
	}
}

func TestParseExpectTimeouts(t *testing.T) {
	tape := parseString(t, "expect-exit 0 --timeout 3s\nexpect-signal INT --timeout 4s\n")
	require.Len(t, tape.ops, 2)
	assert.Equal(t, 3*time.Second, tape.ops[0].(*expectExitOp).timeout)
	assert.Equal(t, 4*time.Second, tape.ops[1].(*expectSignalOp).timeout)
}

func TestParseLineLengthLimit(t *testing.T) {
	// A line of exactly the limit parses; one byte more is a LineError on that line.
	atLimit := "# " + strings.Repeat("a", maxLine-2)
	_, err := Parse(strings.NewReader("type \"x\"\n" + atLimit + "\n"))
	require.NoError(t, err)

	_, err = Parse(strings.NewReader("type \"x\"\n# " + strings.Repeat("a", maxLine) + "\n"))
	var le *LineError
	require.ErrorAs(t, err, &le)
	assert.Equal(t, 2, le.Line)
	assert.Equal(t, "line 2: line longer than 1048576 bytes", err.Error())
}

// failingReader returns its data and then err, as a pipe whose writer died would.
type failingReader struct {
	data io.Reader
	err  error
}

func (r failingReader) Read(p []byte) (int, error) {
	n, err := r.data.Read(p)
	if errors.Is(err, io.EOF) {
		return n, r.err
	}
	return n, err
}

func TestParseReaderErrorNamesLine(t *testing.T) {
	boom := errors.New("pipe closed")
	r := failingReader{data: strings.NewReader("type \"x\"\n"), err: boom}

	_, err := Parse(r)
	require.ErrorIs(t, err, boom)
	var le *LineError
	require.ErrorAs(t, err, &le)
	assert.Equal(t, 2, le.Line)
}

// A quoted word names the escape that is not valid, so the author can find it in
// a long line, rather than the whole word.
func TestParseInvalidEscapeNamesTheEscape(t *testing.T) {
	_, err := Parse(strings.NewReader(`type "ok\n bad\q"`))
	require.Error(t, err)
	assert.Equal(t, `line 1: type "ok\n bad\q": invalid escape \q in double-quoted word`, err.Error())
}

// An escape that is valid in form but has no hex digits gets the general hint,
// since the escape letter alone does not show what is wrong.
func TestParseTruncatedHexEscapeGetsHint(t *testing.T) {
	_, err := Parse(strings.NewReader(`type "\x1"`))
	require.Error(t, err)
	assert.Contains(t, err.Error(), `\x, \u and \U must be followed by hex digits`)
}

// A name that the report would put in a file path is refused for every
// character outside the set a golden name may use.
func TestParseNamesUseOnlyTheGoldenSet(t *testing.T) {
	for _, name := range []string{"agents", "step-1.final", "a_b", "V2"} {
		_, err := Parse(strings.NewReader("snapshot " + name + "\n"))
		assert.NoError(t, err, name)
	}
	for _, name := range []string{"a:b", "a/b", `a\b`, "a*", "é"} {
		_, err := Parse(strings.NewReader("snapshot \"" + name + "\"\n"))
		assert.Error(t, err, name)
	}
}

// settle with a window at or above its explicit max never passes, so the parser
// refuses the pair. An equal pair is refused as well: the maximum's deadline starts
// before the quiet window does, so the maximum always ends the settle first.
func TestParseSettleWindowEqualToMaxIsRefused(t *testing.T) {
	_, err := Parse(strings.NewReader("settle 1s --max 1s\n"))
	require.Error(t, err)
	assert.Equal(t, "line 1: settle 1s --max 1s: settle window 1s leaves no time before the maximum 1s; the screen cannot stay unchanged for the whole window before its maximum wait ends", err.Error())
}
