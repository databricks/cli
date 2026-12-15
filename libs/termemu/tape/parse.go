package tape

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/databricks/cli/libs/termemu"
)

// Tape is a parsed, validated script. Its operations are private; Runner is
// the only consumer.
type Tape struct {
	ops []op
}

// LineError is a parse or run error tied to a tape line. Line is 1-based, and
// 0 marks the implicit wait-exit at the end of the tape.
type LineError struct {
	Line int
	// Raw is the line as written, without surrounding whitespace.
	Raw string
	Err error
}

func (e *LineError) Error() string {
	switch {
	case e.Line == 0:
		return "end of tape: " + e.Err.Error()
	case e.Raw == "":
		// A read error has no line text to quote.
		return fmt.Sprintf("line %d: %v", e.Line, e.Err)
	}
	return fmt.Sprintf("line %d: %s: %v", e.Line, e.Raw, e.Err)
}

func (e *LineError) Unwrap() error { return e.Err }

// Parse reads a tape. Every error is reported before anything runs, with the
// line number and, for a command, the raw line.
func Parse(r io.Reader) (*Tape, error) {
	p := &parser{names: map[string]int{}}
	var t Tape
	sc := bufio.NewScanner(r)
	// One byte more than maxLine, because the scanner needs room for the newline
	// after a full-length line.
	sc.Buffer(nil, maxLine+1)
	for sc.Scan() {
		p.line++
		raw := strings.TrimSpace(sc.Text())
		o, err := p.parseLine(raw)
		if err != nil {
			return nil, &LineError{Line: p.line, Raw: raw, Err: err}
		}
		if o != nil {
			t.ops = append(t.ops, o)
		}
	}
	if err := sc.Err(); err != nil {
		// The scanner fails on the line after the last one it returned.
		if errors.Is(err, bufio.ErrTooLong) {
			err = fmt.Errorf("line longer than %d bytes", maxLine)
		}
		return nil, &LineError{Line: p.line + 1, Err: err}
	}
	return &t, nil
}

// maxLine is the longest tape line, in bytes. Nothing a terminal test types
// needs more, and a bound turns a runaway file into an error at its line.
const maxLine = 1 << 20

// maxRepeat bounds key repeat counts. Nothing a terminal test types needs more,
// and the cap keeps the error message readable.
const maxRepeat = 10000

// signalNames are the signals a tape may send or expect. WINCH is 28 on Linux
// and macOS; the syscall package does not define it on Windows.
var signalNames = map[string]os.Signal{
	"INT":   syscall.SIGINT,
	"TERM":  syscall.SIGTERM,
	"HUP":   syscall.SIGHUP,
	"WINCH": syscall.Signal(28),
	"KILL":  os.Kill,
}

// commandSpec gives the arguments and flags a command accepts. flags maps each
// flag to whether it takes a value.
type commandSpec struct {
	min, max int
	flags    map[string]bool
}

var commandSpecs = map[string]commandSpec{
	"type":          {min: 1, max: 1},
	"key":           {min: 1, max: 2},
	"wait":          {min: 1, max: 1, flags: map[string]bool{"--history": false, "--timeout": true}},
	"wait-not":      {min: 1, max: 1, flags: map[string]bool{"--timeout": true}},
	"wait-regex":    {min: 1, max: 1, flags: map[string]bool{"--history": false, "--timeout": true}},
	"settle":        {min: 0, max: 1, flags: map[string]bool{"--max": true}},
	"snapshot":      {min: 0, max: 1, flags: map[string]bool{"--now": false, "--all": false}},
	"resize":        {min: 2, max: 2},
	"signal":        {min: 1, max: 1},
	"eof":           {},
	"sleep":         {min: 1, max: 1},
	"wait-exit":     {flags: map[string]bool{"--timeout": true}},
	"expect-exit":   {min: 1, max: 1, flags: map[string]bool{"--timeout": true}},
	"expect-signal": {min: 1, max: 1, flags: map[string]bool{"--timeout": true}},
}

// parser carries the state that spans lines: the line number, and the snapshot
// names already used, which make auto-numbering and duplicate checks possible.
type parser struct {
	line    int
	names   map[string]int // snapshot name -> line that first used it
	unnamed int
}

func (p *parser) parseLine(raw string) (op, error) {
	words, err := splitWords(raw)
	if err != nil {
		return nil, err
	}
	if len(words) == 0 {
		return nil, nil
	}
	name := words[0].text
	spec, ok := commandSpecs[name]
	if !ok {
		return nil, fmt.Errorf("unknown command %q", name)
	}
	pos, flags, err := splitArgs(name, spec, words[1:])
	if err != nil {
		return nil, err
	}
	return p.build(base{line: p.line, raw: raw}, name, pos, flags)
}

// build turns a command and its checked arguments into an op.
func (p *parser) build(b base, name string, pos []string, flags map[string]string) (op, error) {
	_, history := flags["--history"]
	_, now := flags["--now"]
	_, all := flags["--all"]
	switch name {
	case "type":
		return &writeOp{base: b, data: []byte(pos[0]), repeat: 1}, nil
	case "key":
		data, ok := termemu.Key(pos[0])
		if !ok {
			return nil, fmt.Errorf("unknown key %q", pos[0])
		}
		repeat := 1
		if len(pos) == 2 {
			n, err := parseInt("repeat count", pos[1], 1, maxRepeat)
			if err != nil {
				return nil, err
			}
			repeat = n
		}
		return &writeOp{base: b, data: data, repeat: repeat}, nil
	case "eof":
		return &writeOp{base: b, data: []byte{0x04}, repeat: 1}, nil
	case "wait", "wait-regex":
		m := matcher{history: history}
		if name == "wait-regex" {
			// An empty pattern matches every screen, so the wait would pass at once.
			if pos[0] == "" {
				return nil, errors.New("empty pattern: nothing to wait for")
			}
			re, err := regexp.Compile(pos[0])
			if err != nil {
				return nil, err
			}
			m.re = re
		} else {
			text, err := needle(pos[0])
			if err != nil {
				return nil, err
			}
			m.text = text
		}
		timeout, err := durationFlag(flags, "--timeout")
		if err != nil {
			return nil, err
		}
		return &waitOp{base: b, m: m, timeout: timeout}, nil
	case "wait-not":
		text, err := needle(pos[0])
		if err != nil {
			return nil, err
		}
		timeout, err := durationFlag(flags, "--timeout")
		if err != nil {
			return nil, err
		}
		return &waitOp{base: b, m: matcher{text: text}, negate: true, timeout: timeout}, nil
	case "settle":
		var window time.Duration
		if len(pos) == 1 {
			d, err := parseDuration(pos[0])
			if err != nil {
				return nil, err
			}
			window = d
		}
		max, err := durationFlag(flags, "--max")
		if err != nil {
			return nil, err
		}
		if err := settleBoundsError(window, max); err != nil {
			return nil, err
		}
		return &settleOp{base: b, window: window, max: max}, nil
	case "snapshot":
		return p.snapshot(b, pos, now, all)
	case "resize":
		cols, err := parseInt("columns", pos[0], 1, math.MaxUint16)
		if err != nil {
			return nil, err
		}
		rows, err := parseInt("rows", pos[1], 1, math.MaxUint16)
		if err != nil {
			return nil, err
		}
		return &resizeOp{base: b, cols: cols, rows: rows}, nil
	case "signal":
		sig, err := parseSignal(pos[0])
		if err != nil {
			return nil, err
		}
		return &signalOp{base: b, sig: sig}, nil
	case "sleep":
		d, err := parseDuration(pos[0])
		if err != nil {
			return nil, err
		}
		return &sleepOp{base: b, d: d}, nil
	case "wait-exit":
		timeout, err := durationFlag(flags, "--timeout")
		if err != nil {
			return nil, err
		}
		return &waitExitOp{base: b, timeout: timeout}, nil
	case "expect-exit":
		code, err := parseInt("exit code", pos[0], 0, 255)
		if err != nil {
			return nil, err
		}
		timeout, err := durationFlag(flags, "--timeout")
		if err != nil {
			return nil, err
		}
		return &expectExitOp{base: b, code: code, timeout: timeout}, nil
	case "expect-signal":
		sig, err := parseSignal(pos[0])
		if err != nil {
			return nil, err
		}
		// SIGWINCH is ignored by default, so a program does not die of it and
		// expecting that exit would never hold.
		if pos[0] == "WINCH" {
			return nil, errors.New("WINCH does not end a program by default; want INT, TERM, HUP or KILL")
		}
		timeout, err := durationFlag(flags, "--timeout")
		if err != nil {
			return nil, err
		}
		return &expectSignalOp{base: b, sig: sig, name: pos[0], timeout: timeout}, nil
	}
	panic("tape: no builder for " + name) // commandSpecs and build list the same commands
}

// snapshot names the capture. An unnamed snapshot takes the next number among
// the unnamed ones, so names stay 01, 02, ... however many are named.
func (p *parser) snapshot(b base, pos []string, now, all bool) (op, error) {
	name := ""
	if len(pos) == 1 {
		name = pos[0]
	} else {
		p.unnamed++
		name = fmt.Sprintf("%02d", p.unnamed)
		// The author typed no name, so the error names the number rather than a
		// duplicate name they did not write.
		if first, dup := p.names[name]; dup {
			return nil, fmt.Errorf("the unnamed snapshot would be %q, which line %d already uses; "+
				"give one of them a name", name, first)
		}
	}
	if err := p.claimName(b, "snapshot", name); err != nil {
		return nil, err
	}
	return &snapshotOp{base: b, name: name, now: now, all: all}, nil
}

// claimName records name as used by the line b, so no later capture reuses it.
// what names the command in the errors. Frames are keyed by name in the reports,
// so two captures with one name would be indistinguishable in a golden.
func (p *parser) claimName(b base, what, name string) error {
	// A name becomes part of a report's file name, so it is limited to a set that
	// no path separator or shell metacharacter is in.
	if !nameChars.MatchString(name) {
		return fmt.Errorf("invalid %s name %q: want letters, digits, '.', '_' or '-'", what, name)
	}
	if first, dup := p.names[name]; dup {
		return fmt.Errorf("duplicate %s name %q, first used on line %d", what, name, first)
	}
	p.names[name] = b.line
	return nil
}

// nameChars is the set a snapshot name may use.
var nameChars = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

// settleBoundsError refuses a window that leaves no time before an explicit
// maximum. The settle could not pass even on a static screen, so the failure
// would blame the screen. A window equal to the maximum is refused as well,
// because the maximum's deadline is set before the quiet timer starts, so the
// deadline always ends the settle first. A zero window is the default, which the
// parser does not know; the runner checks that case with the default in place.
func settleBoundsError(window, max time.Duration) error {
	if max > 0 && window >= max {
		return fmt.Errorf("settle window %v leaves no time before --max %v; "+
			"the screen cannot stay unchanged for the whole window before its maximum wait ends", window, max)
	}
	return nil
}

// needle returns the text a wait looks for. Rows are read without trailing
// spaces, so a needle that kept them could never match the end of a row.
func needle(s string) (string, error) {
	n := strings.TrimRight(s, " ")
	if n == "" {
		return "", errors.New("empty text: nothing to wait for")
	}
	return n, nil
}

// splitWords splits a line into words. A '#' that starts a word ends the line.
func splitWords(line string) ([]word, error) {
	var sp wordSplitter
	for i := 0; i < len(line); {
		c := line[i]
		switch {
		case c == ' ' || c == '\t':
			sp.endWord()
			i++
			continue
		case c == '#' && !sp.inWord:
			i = len(line)
			continue
		}
		sp.inWord = true
		switch c {
		case '"':
			end := closingQuote(line, i)
			if end < 0 {
				return nil, errors.New("unterminated double quote")
			}
			s, err := strconv.Unquote(line[i : end+1])
			if err != nil {
				return nil, invalidEscape(line[i : end+1])
			}
			sp.cur.WriteString(s)
			sp.quoted = true
			i = end + 1
		case '\'':
			end := strings.IndexByte(line[i+1:], '\'')
			if end < 0 {
				return nil, errors.New("unterminated single quote")
			}
			sp.cur.WriteString(line[i+1 : i+1+end])
			sp.quoted = true
			i += end + 2
		default:
			sp.cur.WriteByte(c)
			i++
		}
	}
	sp.endWord()
	return sp.words, nil
}

// invalidEscape explains why a double-quoted word does not unquote. It names the
// first escape letter Go does not take, since that is what the author can fix.
// The hex escapes are valid in form, so when every letter is known, the hex digits
// are what is wrong.
func invalidEscape(quoted string) error {
	for i := 1; i+1 < len(quoted); i++ {
		if quoted[i] != '\\' {
			continue
		}
		if strings.IndexByte(`abfnrtv\"01234567xuU`, quoted[i+1]) < 0 {
			return fmt.Errorf("invalid escape \\%c in double-quoted word", quoted[i+1])
		}
		i++
	}
	return errors.New("invalid escape in double-quoted word: \\x, \\u and \\U must be followed by hex digits")
}

// wordSplitter accumulates the words of one line for splitWords.
type wordSplitter struct {
	words  []word
	cur    strings.Builder
	inWord bool
	quoted bool
}

// endWord completes the word being built, if any.
func (sp *wordSplitter) endWord() {
	if !sp.inWord {
		return
	}
	sp.words = append(sp.words, word{text: sp.cur.String(), quoted: sp.quoted})
	sp.cur.Reset()
	sp.inWord, sp.quoted = false, false
}

// closingQuote returns the index of the double quote that closes the one at
// open, skipping escaped characters, or -1.
func closingQuote(s string, open int) int {
	for j := open + 1; j < len(s); j++ {
		switch s[j] {
		case '\\':
			j++
		case '"':
			return j
		}
	}
	return -1
}

type word struct {
	text   string
	quoted bool
}

// splitArgs separates positional arguments from flags and checks both against
// the command's spec. A quoted word is always positional.
func splitArgs(name string, spec commandSpec, words []word) ([]string, map[string]string, error) {
	var pos []string
	flags := map[string]string{}
	for i := 0; i < len(words); i++ {
		w := words[i]
		if w.quoted || !strings.HasPrefix(w.text, "--") || w.text == "--" {
			pos = append(pos, w.text)
			continue
		}
		takesValue, ok := spec.flags[w.text]
		if !ok {
			return nil, nil, fmt.Errorf("unknown flag %s for %s; to type it as text, quote it", w.text, name)
		}
		if _, dup := flags[w.text]; dup {
			return nil, nil, fmt.Errorf("duplicate flag %s", w.text)
		}
		value := ""
		if takesValue {
			if i+1 == len(words) {
				return nil, nil, fmt.Errorf("%s needs a value", w.text)
			}
			i++
			value = words[i].text
		}
		flags[w.text] = value
	}
	if len(pos) < spec.min || len(pos) > spec.max {
		return nil, nil, arityError(spec, len(pos))
	}
	return pos, flags, nil
}

func arityError(spec commandSpec, got int) error {
	if spec.min == spec.max {
		return fmt.Errorf("want %d %s, got %d", spec.min, plural(spec.min, "argument", "arguments"), got)
	}
	return fmt.Errorf("want %d to %d arguments, got %d", spec.min, spec.max, got)
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// durationFlag returns the flag's duration, or zero when the flag is absent,
// which the runner reads as the Options default.
func durationFlag(flags map[string]string, name string) (time.Duration, error) {
	v, ok := flags[name]
	if !ok {
		return 0, nil
	}
	return parseDuration(v)
}

func parseDuration(s string) (time.Duration, error) {
	d, err := time.ParseDuration(s)
	if err != nil {
		return 0, fmt.Errorf("invalid duration %q", s)
	}
	if d <= 0 {
		return 0, fmt.Errorf("duration %q must be positive", s)
	}
	return d, nil
}

func parseInt(what, s string, lo, hi int) (int, error) {
	n, err := strconv.Atoi(s)
	if err != nil || n < lo || n > hi {
		return 0, fmt.Errorf("invalid %s %q: want a whole number from %d to %d", what, s, lo, hi)
	}
	return n, nil
}

func parseSignal(s string) (os.Signal, error) {
	sig, ok := signalNames[s]
	if !ok {
		return nil, fmt.Errorf("unknown signal %q: want INT, TERM, HUP, WINCH or KILL", s)
	}
	return sig, nil
}
