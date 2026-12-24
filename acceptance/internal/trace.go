package internal

import (
	"fmt"
	"regexp"
	"strings"
)

// traceWord matches a trace call anywhere on a line of shell code.
var traceWord = regexp.MustCompile(`(^|[^A-Za-z0-9_.-])trace[ \t]`)

// groupRedirect matches the end of a { ... } or ( ... ) group that sends its output to a file or
// runs in the background; trace headers do not follow such a redirect unless fd 9 does.
var groupRedirect = regexp.MustCompile(`(^|[^0-9&])(\d?>>?|&>>?)\s*[^&\s]|[^&]&\s*$`)

// assignOrAbort matches the inside of a ${...} expansion that assigns a variable or aborts.
var assignOrAbort = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*(\[[^]]*\])?:?[=?]`)

// runsString matches commands whose string arguments run as shell code.
var runsString = regexp.MustCompile(`(^|[^A-Za-z0-9_.-])((trap|eval)|(bash|sh|zsh)([ \t]+-[A-Za-z]+)*[ \t]+-[A-Za-z]*c[A-Za-z]*)[ \t]`)

// traceCommand matches a line that starts a trace command.
var traceCommand = regexp.MustCompile(`^[ \t]*trace[ \t]`)

// RewriteTraceLines prepares a test script for the trace helper in acceptance/script.prepare.
//
// Each command that starts with `trace` becomes `_trace_line "<header>" ...` on the same line, so
// line numbers do not change. The header is the whole command as written, pipeline and comments
// included, with only its variable references left for bash to expand: `trace $CLI jobs get
// "$id" | jq .name` prints `>>> [CLI] jobs get "[ID]" | jq .name`. Command substitutions and
// quoted text are printed as written and never run twice.
//
// trace anywhere else on a line (after musterr, after a pipe, in $(...) or a trap string) is an
// error, as are commands whose header cannot be built safely.
func RewriteTraceLines(name, script string) (string, error) {
	lines := strings.Split(script, "\n")
	// A Windows checkout has CRLF line endings, which bash there ignores: the lines are read
	// without the \r, so a \ before it still continues the line, and get it back at the end.
	crlf := make([]bool, len(lines))
	for i, line := range lines {
		lines[i], crlf[i] = strings.CutSuffix(line, "\r")
	}
	var heredocs []heredoc
	var state shellState
	// groups holds the number of trace commands in each open multi-line group.
	var groups []int
	// argument is set when the line goes on from a \ at the end of the previous one, so a
	// leading "trace" on it is an argument, not a command.
	argument := false
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		if len(heredocs) > 0 {
			if heredocs[0].ends(line) {
				heredocs = heredocs[1:]
			}
			continue
		}

		body := strings.TrimLeft(line, " \t")
		indent := line[:len(line)-len(body)]
		if state.ctx == 0 {
			trimmed := strings.TrimSpace(body)
			switch {
			case strings.HasPrefix(trimmed, "}") || strings.HasPrefix(trimmed, ")"):
				if n := len(groups); n > 0 {
					traces := groups[n-1]
					groups = groups[:n-1]
					// A redirect after a pipe belongs to the last command, not to the group.
					redirect, _, _ := strings.Cut(trimmed[1:], "|")
					if traces > 0 && groupRedirect.MatchString(redirect) && !strings.Contains(redirect, "9>") {
						return "", fmt.Errorf("%s:%d: the trace headers in this group would not follow its redirect; redirect each trace line instead, or add 9>&2 to keep the headers with the output: %s", name, i+1, trimmed)
					}
					if n > 1 {
						groups[n-2] += traces
					}
				}
			case strings.HasSuffix(trimmed, "{") || strings.HasSuffix(trimmed, "("):
				groups = append(groups, 0)
			}
		}
		if state.ctx != 0 || argument || !traceCommand.MatchString(line) {
			// Other lines only need their quoting and heredoc state; their header is unused.
			wasArgument := argument
			r := scanShell(line, state)
			argument = r.state.ctx == 0 && endsWithBackslash(r.cmd.String())
			if wasArgument && traceCommand.MatchString(line) {
				r.cmd.Reset()
			}
			if traceWord.MatchString(r.cmd.String()) || (runsString.MatchString(r.cmd.String()) && traceWord.MatchString(r.text.String())) {
				return "", fmt.Errorf("%s:%d: trace must be the first word on its line, e.g. `trace musterr $CLI ...` or `trace VAR=value $CLI ...`: %s", name, i+1, strings.TrimSpace(line))
			}
			state = r.state
			heredocs = append(heredocs, r.heredocs...)
			continue
		}

		r, last := scanTraceCommand(lines, i, strings.TrimLeft(body[len("trace"):], " \t"))
		if r.err != nil {
			return "", fmt.Errorf("%s:%d: cannot print this trace command safely (%w); split it or simplify it: %s", name, i+1, r.err, strings.TrimSpace(line))
		}
		if traceWord.MatchString(r.cmd.String()) {
			return "", fmt.Errorf("%s:%d: only one trace call per command is allowed: %s", name, i+1, strings.TrimSpace(line))
		}
		if background(r) {
			return "", fmt.Errorf("%s:%d: a background job prints its trace header whenever it gets to run, racing the commands after it; run it without trace: %s", name, i+1, strings.TrimSpace(line))
		}

		for _, l := range lines[i : last+1] {
			state = scanShell(l, state).state
		}
		if n := len(groups); n > 0 {
			groups[n-1]++
		}
		lines[i] = indent + `_trace_line "` + r.header.String() + `"` + body[len("trace"):]
		heredocs = append(heredocs, r.heredocs...)
		i = last
	}
	if len(heredocs) > 0 {
		return "", fmt.Errorf("%s: heredoc %q is never closed", name, heredocs[0].delimiter)
	}
	for i := range lines {
		if crlf[i] {
			lines[i] += "\r"
		}
	}
	return strings.Join(lines, "\n"), nil
}

// scanTraceCommand scans a trace command that starts on lines[first] with the given text after
// `trace`. The command may go on to the next lines: an open quote, a trailing \, |, |& or &&. It
// returns the scan and the index of the command's last line.
func scanTraceCommand(lines []string, first int, command string) (*scanResult, int) {
	last := first
	for {
		r := scanShell(strings.TrimRight(command, " \t"), shellState{})
		if r.err != nil || len(r.heredocs) > 0 || last+1 == len(lines) || !continues(r) {
			return r, last
		}
		last++
		command += "\n" + lines[last]
	}
}

// endsWithBackslash reports whether code ends with an unescaped \, which continues the line.
func endsWithBackslash(code string) bool {
	n := len(code) - len(strings.TrimRight(code, "\\"))
	return n%2 == 1
}

// continues reports whether a command goes on past the end of the scanned text.
func continues(r *scanResult) bool {
	if r.state.open() {
		return true
	}
	code := strings.TrimRight(r.cmd.String(), " \t")
	return strings.HasSuffix(code, `\`) || strings.HasSuffix(code, "|") || strings.HasSuffix(code, "|&") || strings.HasSuffix(code, "&&")
}

// background reports whether a command starts a background job: it has a & that is not part
// of &&, |&, >&, <&, &> or &>>, at the end or in the middle of the line.
func background(r *scanResult) bool {
	code := r.cmd.String()
	for i := range len(code) {
		if code[i] != '&' {
			continue
		}
		before := i > 0 && strings.ContainsRune("&|<>", rune(code[i-1]))
		after := i+1 < len(code) && strings.ContainsRune("&>", rune(code[i+1]))
		if !before && !after {
			return true
		}
	}
	return false
}

type scanResult struct {
	// header is the text as a bash double-quoted string body: variables expand, nothing else does.
	header strings.Builder
	// cmd is the shell code without comments, with quoted text and other data blanked out, to
	// look for trace calls and operators.
	cmd strings.Builder
	// text is the shell code without comments, quoted text included.
	text     strings.Builder
	state    shellState
	heredocs []heredoc
	err      error
}

// shellState is the quoting state at a point of a script.
type shellState struct {
	ctx   byte // open quote: 0, '\'', '"' or '$' for $'...'
	depth int  // open parentheses since the innermost $(
	// subst holds the states to return to when each open $(...) closes; quotes start afresh in it.
	subst []shellState
}

func (s shellState) open() bool { return s.ctx != 0 || len(s.subst) > 0 }

// scanShell walks shell text, tracking quotes, comments and heredocs, and builds the header.
func scanShell(text string, state shellState) *scanResult {
	r := &scanResult{state: state}
	st := &r.state
	for i := 0; i < len(text); i++ {
		c := text[i]
		if st.ctx == '$' {
			// The rest of a $'...' string that started on an earlier line.
			end := ansiQuoteClose(text[i:])
			if end < 0 {
				end = len(text) - i
			} else {
				st.ctx = 0
			}
			i += r.literal(text[i:], end) - 1
			continue
		}
		if st.ctx == '\'' {
			if c == '\'' {
				st.ctx = 0
			}
			r.lit(c)
			continue
		}

		switch {
		case st.ctx == 0 && strings.HasPrefix(text[i:], "$'"):
			end := ansiQuoteClose(text[i+2:])
			if end < 0 {
				// The string goes on to the next line.
				st.ctx = '$'
				end = len(text) - i - 2
			}
			i += r.literal(text[i:], end+2) - 1
		case strings.HasPrefix(text[i:], "$(("), st.ctx == 0 && strings.HasPrefix(text[i:], "(("):
			// Arithmetic: printed as written, so ++ and RANDOM do not run twice, and << is a shift.
			i += r.literal(text[i:], arithmeticEnd(text[i:])) - 1
		case strings.HasPrefix(text[i:], "$("):
			r.lit('$')
			r.lit('(')
			st.subst = append(st.subst, shellState{ctx: st.ctx, depth: st.depth})
			st.ctx, st.depth = 0, 0
			i++
		case st.ctx == 0 && c == '(':
			st.depth++
			r.lit(c)
		case st.ctx == 0 && c == ')':
			if st.depth > 0 {
				st.depth--
			} else if n := len(st.subst); n > 0 {
				outer := st.subst[n-1]
				st.subst = st.subst[:n-1]
				st.ctx, st.depth = outer.ctx, outer.depth
			}
			r.lit(c)
		case st.ctx == 0 && c == '#' && (i == 0 || isShellSpace(text[i-1])):
			end := strings.IndexByte(text[i:], '\n')
			if end < 0 {
				end = len(text) - i
			}
			for _, b := range []byte(text[i : i+end]) {
				r.header.WriteString(escapeHeader(b))
			}
			i += end - 1
		case c == '\\':
			if i+1 == len(text) || text[i+1] == '\n' {
				// A line continuation.
				r.lit(c)
			} else {
				// An escaped character is data, never an operator.
				i += r.literal(text[i:], 2) - 1
			}
		case c == '\'' && st.ctx == 0:
			st.ctx = '\''
			r.lit(c)
		case c == '"':
			if st.ctx == '"' {
				st.ctx = 0
			} else {
				st.ctx = '"'
			}
			r.lit(c)
		case c == '`':
			r.fail("backticks; use $(...)")
			r.lit(c)
		case c == '$':
			i += r.variable(text[i:]) - 1
		case st.ctx == 0 && strings.HasPrefix(text[i:], "<<<"):
			r.lit('<')
			r.lit('<')
			r.lit('<')
			i += 2
		case st.ctx == 0 && strings.HasPrefix(text[i:], "<<"):
			n, h, ok := parseHeredoc(text[i:])
			if !ok {
				r.fail("unrecognized heredoc")
				n = 2
			} else {
				r.heredocs = append(r.heredocs, h)
			}
			for _, b := range []byte(text[i : i+n]) {
				r.lit(b)
			}
			i += n - 1
		default:
			r.lit(c)
		}
	}
	return r
}

// variable handles text starting with '$' and returns how many bytes it consumed.
func (r *scanResult) variable(text string) int {
	if len(text) < 2 {
		r.lit('$')
		return 1
	}
	c := text[1]
	switch {
	case c == '{':
		end := strings.IndexByte(text, '}')
		if end < 0 || strings.Contains(text[:end], "$(") || strings.ContainsAny(text[2:end], "{`") {
			r.fail("complex ${...} expansion")
			r.lit('$')
			return 1
		}
		if assignOrAbort.MatchString(text[2:end]) {
			// The header is built before the command runs, also for a part that && or || skips.
			r.fail("${...} that assigns or aborts (=, :=, ?, :?)")
			r.lit('$')
			return 1
		}
		name := text[2:end]
		switch {
		case isShellName(name) && !dynamicVariables[name]:
			r.writeCode(text[:end+1])
			// A variable set later on the line itself (`| while read l`) is printed as written.
			r.header.WriteString("${" + name + `-\$` + name + "}")
		case isArrayAll(name):
			r.writeCode(text[:end+1])
			// "${list[@]}" would split the header into several arguments.
			r.header.WriteString("${" + name[:len(name)-3] + "[*]}")
		default:
			// Other forms (${#x}, ${x/a/b}, ${x:-d}) can fail under set -u or change the value,
			// so they are printed as written.
			return r.literal(text, end+1)
		}
		return end + 1
	case c == '_' || isLetter(c):
		n := 2
		for n < len(text) && (text[n] == '_' || isLetter(text[n]) || isDigit(text[n])) {
			n++
		}
		if dynamicVariables[text[1:n]] {
			return r.literal(text, n)
		}
		r.writeCode(text[:n])
		r.header.WriteString("${" + text[1:n] + `-\` + text[:n] + "}")
		return n
	case c == '?':
		// The header prints before the command runs, so $? there is the previous command's status.
		return r.literal(text, 2)
	case isDigit(c) || c == '#' || c == '*':
		r.writeCode(text[:2])
		r.header.WriteString("${" + text[1:2] + `-\` + text[:2] + "}")
		return 2
	case c == '@':
		// "$@" would split the header into several arguments.
		r.writeCode(text[:2])
		r.header.WriteString(`${*-\$@}`)
		return 2
	default:
		r.lit('$')
		return 1
	}
}

// fail records the first reason the header cannot be built; scanning goes on for the quoting state.
func (r *scanResult) fail(reason string) {
	if r.err == nil {
		r.err = fmt.Errorf("%s", reason)
	}
}

// writeCode adds shell code that is not data, such as a variable reference.
func (r *scanResult) writeCode(code string) {
	r.cmd.WriteString(code)
	r.text.WriteString(code)
}

// lit adds c as written. Quoted text goes to cmd as placeholders: a quoted "trace" is data.
func (r *scanResult) lit(c byte) {
	r.text.WriteByte(c)
	if r.state.ctx != 0 && c != r.state.ctx {
		r.cmd.WriteByte(dataPlaceholder)
	} else {
		r.cmd.WriteByte(c)
	}
	r.header.WriteString(escapeHeader(c))
}

// dataPlaceholder stands in cmd for each byte of data, so that data is neither read as an
// operator nor dropped: `| ${f:-cat}` still ends with a command, not with a pipe.
const dataPlaceholder = '_'

// literal adds the first n bytes of text as written, as data, and returns n.
func (r *scanResult) literal(text string, n int) int {
	r.text.WriteString(text[:n])
	for _, b := range []byte(text[:n]) {
		r.header.WriteString(escapeHeader(b))
		if b == '\n' {
			r.cmd.WriteByte(b)
		} else {
			r.cmd.WriteByte(dataPlaceholder)
		}
	}
	return n
}

// dynamicVariables change on each read, so the header would not show the value the command got.
var dynamicVariables = map[string]bool{
	"RANDOM": true, "SRANDOM": true, "SECONDS": true, "LINENO": true, "BASHPID": true,
	"EPOCHREALTIME": true, "EPOCHSECONDS": true, "BASH_COMMAND": true,
}

func isArrayAll(name string) bool {
	base, ok := strings.CutSuffix(name, "[@]")
	if !ok {
		base, ok = strings.CutSuffix(name, "[*]")
	}
	return ok && isShellName(base)
}

// ansiQuoteClose returns the length of text up to and including the ' that closes a $'...'
// string, or -1 if text does not close it.
func ansiQuoteClose(text string) int {
	for i := 0; i < len(text); i++ {
		switch text[i] {
		case '\\':
			i++
		case '\'':
			return i + 1
		}
	}
	return -1
}

// arithmeticEnd returns the length of the $((...)) or ((...)) that text starts with, or
// len(text) if it is not closed on this text.
func arithmeticEnd(text string) int {
	depth := 0
	for i := 0; i < len(text); i++ {
		switch text[i] {
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return i + 1
			}
		}
	}
	return len(text)
}

// escapeHeader returns c as it must appear inside a bash double-quoted string to print as is.
func escapeHeader(c byte) string {
	switch c {
	case '\\', '"', '$', '`':
		return `\` + string(c)
	case '\n':
		return `"$'\n'"`
	default:
		// string(c) would encode the byte as a rune, which turns each byte of a UTF-8
		// character into a character of its own.
		return string([]byte{c})
	}
}

// heredoc is a heredoc whose body is still to come.
type heredoc struct {
	delimiter string
	// tabs is set for <<-, whose closing line may start with tabs.
	tabs bool
}

// ends reports whether line closes the heredoc.
func (h heredoc) ends(line string) bool {
	if h.tabs {
		line = strings.TrimLeft(line, "\t")
	}
	return line == h.delimiter
}

// parseHeredoc parses a heredoc operator such as <<EOF, <<-EOF, << 'EOF', <<\EOF or <<"END-1".
// It returns the length of that text, the heredoc, and whether there was a delimiter word at
// all: an empty quoted word, such as two single or double quotes, is a heredoc that ends at the
// first empty line.
func parseHeredoc(text string) (int, heredoc, bool) {
	var h heredoc
	i := 2
	if i < len(text) && text[i] == '-' {
		h.tabs = true
		i++
	}
	for i < len(text) && isShellSpace(text[i]) {
		i++
	}
	// The delimiter is a word with its quotes and backslashes removed.
	start := i
	var delimiter strings.Builder
	for i < len(text) && !isShellSpace(text[i]) && !strings.ContainsRune(";&|<>()", rune(text[i])) {
		switch c := text[i]; c {
		case '\'', '"':
			end := strings.IndexByte(text[i+1:], c)
			if end < 0 {
				return 0, heredoc{}, false
			}
			delimiter.WriteString(text[i+1 : i+1+end])
			i += end + 2
		case '\\':
			if i+1 < len(text) {
				delimiter.WriteByte(text[i+1])
			}
			i += 2
		default:
			delimiter.WriteByte(c)
			i++
		}
	}
	h.delimiter = delimiter.String()
	return min(i, len(text)), h, i > start
}

func isShellName(s string) bool {
	if s == "" || isDigit(s[0]) {
		return false
	}
	for i := range len(s) {
		if s[i] != '_' && !isLetter(s[i]) && !isDigit(s[i]) {
			return false
		}
	}
	return true
}

func isShellSpace(c byte) bool { return c == ' ' || c == '\t' || c == '\n' }
func isLetter(c byte) bool     { return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') }
func isDigit(c byte) bool      { return c >= '0' && c <= '9' }
