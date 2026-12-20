package yamlevent

import (
	"bytes"
	"errors"
	"slices"
	"strconv"
	"unicode/utf8"
)

// errFallback means the input is outside the subset the lexer reads: the file is read with go-yaml
// instead (fallback.go). Anything the lexer is not sure about falls back, so the lexer never decides a
// question of YAML differently from the library; the library also gives the error of a bad file.
var errFallback = errors.New("outside the lexer's YAML subset")

// The subset: one document of block maps, block sequences, flow collections (so JSON), plain and
// quoted single-line scalars, literal and folded block scalars, comments, anchors, aliases and merge
// keys. Outside it: tags, directives, explicit keys, multi-line plain and quoted scalars, block scalar
// indentation indicators, a tab or a CR in the input, a BOM, and a second document.

// lexer emits the events of one file directly from its bytes, without a token layer.
type lexer struct {
	src       []byte
	buf       []byte
	pos       int
	line      int32
	lineStart int
	ev        []Event
	anchors   map[string]int32
	// anchorAt is the position of the last anchor read: go-yaml gives an anchored node the position of
	// its anchor. The node it names is emitted before another anchor is read.
	anchorLine, anchorCol int32
}

func lexYAML(src []byte, s *Stream) error {
	if bytes.IndexByte(src, '\t') >= 0 || bytes.IndexByte(src, '\r') >= 0 || bytes.HasPrefix(src, []byte("\xef\xbb\xbf")) {
		return errFallback
	}
	// Bundle YAML has two to three events per line; a good guess saves the regrowth copies.
	l := &lexer{src: src, buf: src, line: 1, ev: make([]Event, 0, 3*bytes.Count(src, []byte{'\n'})+16)}
	if err := l.document(); err != nil {
		return err
	}
	s.Buf, s.Events = l.buf, l.ev
	return nil
}

func (l *lexer) document() error {
	ind := l.skipToContent()
	if ind < 0 {
		return nil
	}
	if l.src[l.pos] == '%' {
		return errFallback
	}
	if l.atDocMarker("---") {
		l.pos += 3
		if !l.restIsBlank() {
			return errFallback
		}
		if ind = l.skipToContent(); ind < 0 {
			return errFallback
		}
	}
	if err := l.node(-1, ind, false, -1); err != nil {
		return err
	}
	if l.skipToContent() >= 0 {
		// a second document or "...": the library's rules for those apply
		return errFallback
	}
	return nil
}

func (l *lexer) atDocMarker(m string) bool {
	return l.pos == l.lineStart && bytes.HasPrefix(l.src[l.pos:], []byte(m)) && l.blankAt(l.pos+3)
}

// skipToContent moves past spaces, comments and line breaks to the next content character and
// returns its column (the indentation of its line when it starts the line), or -1 at the end.
func (l *lexer) skipToContent() int {
	for l.pos < len(l.src) {
		switch l.src[l.pos] {
		case ' ':
			l.pos++
		case '\n':
			l.newline()
		case '#':
			l.skipComment()
		default:
			return l.pos - l.lineStart
		}
	}
	return -1
}

func (l *lexer) newline() {
	l.pos++
	l.line++
	l.lineStart = l.pos
}

func (l *lexer) skipComment() {
	if i := bytes.IndexByte(l.src[l.pos:], '\n'); i >= 0 {
		l.pos += i
	} else {
		l.pos = len(l.src)
	}
}

func (l *lexer) skipSpaces() {
	for l.pos < len(l.src) && l.src[l.pos] == ' ' {
		l.pos++
	}
}

// restIsBlank skips spaces and a comment and reports whether the line ends there.
func (l *lexer) restIsBlank() bool {
	l.skipSpaces()
	if l.pos < len(l.src) && l.src[l.pos] == '#' {
		l.skipComment()
	}
	return l.pos >= len(l.src) || l.src[l.pos] == '\n'
}

func (l *lexer) blankAt(i int) bool {
	return i >= len(l.src) || l.src[i] == ' ' || l.src[i] == '\n'
}

func (l *lexer) firstOnLine() bool {
	for i := l.lineStart; i < l.pos; i++ {
		if l.src[i] != ' ' {
			return false
		}
	}
	return true
}

// col is the 1-based column of byte offset i on the current line, in characters.
func (l *lexer) col(i int) int32 {
	n := int32(1)
	for _, c := range l.src[l.lineStart:i] {
		if c < utf8.RuneSelf || c >= 0xC0 {
			n++
		}
	}
	return n
}

func (l *lexer) emit(k Kind, at int) int32 {
	l.ev = append(l.ev, Event{Kind: k, Line: l.line, Col: l.col(at)})
	i := int32(len(l.ev) - 1)
	l.ev[i].End = i
	return i
}

func (l *lexer) close(open int32, k Kind) {
	i := l.emit(k, l.pos)
	l.ev[open].End = i
}

// scalar emits a scalar or key event whose text is src[from:to].
func (l *lexer) scalar(k Kind, at, from, to int, tag Tag) int32 {
	i := l.emit(k, at)
	l.ev[i].Tag, l.ev[i].Off, l.ev[i].Len = tag, uint32(from), uint32(to-from)
	return i
}

// decoded emits a scalar whose text is not a slice of the source (escapes, block scalars): the text
// goes after the source in buf. The first append copies the source, so the input is never written.
func (l *lexer) decoded(k Kind, at int, text []byte) int32 {
	if len(l.buf) == len(l.src) {
		l.buf = append(slices.Clip(l.src), text...)
	} else {
		l.buf = append(l.buf, text...)
	}
	i := l.emit(k, at)
	l.ev[i].Off, l.ev[i].Len = uint32(len(l.buf)-len(text)), uint32(len(text))
	return i
}

func (l *lexer) setAnchor(name string, i int32) {
	if name == "" {
		return
	}
	if l.anchors == nil {
		l.anchors = map[string]int32{}
	}
	l.anchors[name] = i
	l.ev[i].Line, l.ev[i].Col = l.anchorLine, l.anchorCol
	l.ev[i].Flags |= FlagAnchor
}

// node reads a block node that starts at the current position, column col. parent is the
// indentation of the enclosing node; inline says the node follows "key: " on the same line, where it
// cannot start a mapping; emptyAt is where an empty value is (after the indicator), or -1.
func (l *lexer) node(parent, col int, inline bool, emptyAt int) error {
	var anchor string
	if l.src[l.pos] == '&' {
		anchor = l.anchorName()
		if l.restIsBlank() {
			// the anchor names the node on the next lines
			if emptyAt < 0 {
				return errFallback
			}
			ind := l.skipToContent()
			if ind <= parent {
				return errFallback
			}
			col, inline = ind, false
		} else if inline || !l.firstOnLine() {
			// "key: &a value", "- &a value": an anchor on a scalar or a flow node; an anchor before an
			// implicit key would name the key, which the lexer does not read
			return l.inlineScalarOrFlow(parent, anchor)
		} else {
			return errFallback
		}
	}
	c := l.src[l.pos]
	switch {
	case c == '-' && l.blankAt(l.pos+1):
		if inline {
			return errFallback
		}
		return l.blockSeq(col, anchor)
	case c == '[' || c == '{' || c == '*' || c == '|' || c == '>':
		return l.inlineScalarOrFlow(parent, anchor)
	case c == '"' || c == '\'':
		start := l.pos
		text, ok, err := l.quoted()
		if err != nil {
			return err
		}
		if l.atKeyColon() {
			if inline {
				return errFallback
			}
			return l.blockMap(col, anchor, key{at: start, quoted: true, text: text, inSource: ok})
		}
		l.emitQuoted(KindScalar, start, text, ok)
		l.setAnchor(anchor, int32(len(l.ev)-1))
		return l.endValue(parent)
	case !l.plainStart():
		return errFallback
	}
	start := l.pos
	end, isKey := l.plain()
	if isKey {
		if inline {
			return errFallback
		}
		return l.blockMap(col, anchor, key{at: start, end: end})
	}
	i := l.scalar(KindScalar, start, start, end, resolvePlain(l.src[start:end]))
	l.setAnchor(anchor, i)
	return l.endValue(parent)
}

// inlineScalarOrFlow reads a node that cannot be a key here: a flow collection, an alias, a block
// scalar, or a scalar after an anchor.
func (l *lexer) inlineScalarOrFlow(parent int, anchor string) error {
	switch l.src[l.pos] {
	case '|', '>':
		return l.blockScalar(parent, anchor)
	case '*':
		if anchor != "" {
			return errFallback
		}
		if err := l.alias(); err != nil {
			return err
		}
	case '[', '{':
		if err := l.flowNode(anchor); err != nil {
			return err
		}
	case '"', '\'':
		start := l.pos
		text, ok, err := l.quoted()
		if err != nil {
			return err
		}
		l.emitQuoted(KindScalar, start, text, ok)
		l.setAnchor(anchor, int32(len(l.ev)-1))
	default:
		if !l.plainStart() {
			return errFallback
		}
		start := l.pos
		end, isKey := l.plain()
		if isKey {
			return errFallback
		}
		i := l.scalar(KindScalar, start, start, end, resolvePlain(l.src[start:end]))
		l.setAnchor(anchor, i)
	}
	if l.atKeyColon() {
		return errFallback
	}
	return l.endValue(parent)
}

// endValue checks that a value ends its line and that the next line does not continue it (a
// multi-line plain scalar, or bad indentation: both are left to the library).
func (l *lexer) endValue(parent int) error {
	if !l.restIsBlank() {
		return errFallback
	}
	if ind := l.skipToContent(); ind > parent {
		return errFallback
	}
	return nil
}

// plainStart reports whether a plain scalar starts at the position: not at an indicator, except a
// "-" followed by a non-space (a negative number).
func (l *lexer) plainStart() bool {
	c := l.src[l.pos]
	return !isIndicator(c) || c == '-' && !l.blankAt(l.pos+1)
}

func isIndicator(c byte) bool {
	switch c {
	case '!', '%', '@', '`', ',', ']', '}', '#', '?', ':', '-', '&', '*', '[', '{', '|', '>', '"', '\'':
		return true
	}
	return false
}

func (l *lexer) anchorName() string {
	l.anchorLine, l.anchorCol = l.line, l.col(l.pos)
	l.pos++
	start := l.pos
	for l.pos < len(l.src) && !l.blankAt(l.pos) && !isFlowIndicator(l.src[l.pos]) {
		l.pos++
	}
	name := string(l.src[start:l.pos])
	l.skipSpaces()
	return name
}

func (l *lexer) alias() error {
	at := l.pos
	l.pos++
	start := l.pos
	for l.pos < len(l.src) && !l.blankAt(l.pos) && !isFlowIndicator(l.src[l.pos]) {
		l.pos++
	}
	target, ok := l.anchors[string(l.src[start:l.pos])]
	if !ok || l.ev[target].End == target && l.ev[target].Kind != KindScalar {
		// an unknown anchor, or one whose node is still open (a cycle): the library reports it
		return errFallback
	}
	i := l.emit(KindAlias, at)
	l.ev[i].End = target
	l.skipSpaces()
	return nil
}

func isFlowIndicator(c byte) bool {
	return c == ',' || c == '[' || c == ']' || c == '{' || c == '}'
}

// atKeyColon skips spaces and reports whether a ": " (or ":" at the end of the line) follows, which
// makes the scalar before it a key; the position is then after the colon.
func (l *lexer) atKeyColon() bool {
	save := l.pos
	l.skipSpaces()
	if l.pos < len(l.src) && l.src[l.pos] == ':' && l.blankAt(l.pos+1) {
		l.pos++
		return true
	}
	l.pos = save
	return false
}

// plain scans a plain scalar in block context. It returns the end of its text and whether it is a
// key (a ": " follows), with the position after the colon; else the position is at the end of the
// text.
func (l *lexer) plain() (end int, isKey bool) {
	i := l.pos
	end = i
	for i < len(l.src) {
		c := l.src[i]
		if c == '\n' {
			break
		}
		if c == ':' && l.blankAt(i+1) {
			l.pos = i + 1
			return end, true
		}
		if c == '#' && l.src[i-1] == ' ' {
			break
		}
		i++
		if c != ' ' {
			end = i
		}
	}
	l.pos = end
	return end, false
}

// quoted scans a single-line quoted scalar. ok says the text is the source between the quotes;
// otherwise text is the decoded text.
func (l *lexer) quoted() (text []byte, ok bool, err error) {
	q := l.src[l.pos]
	l.pos++
	start := l.pos
	var out []byte
	for l.pos < len(l.src) {
		c := l.src[l.pos]
		switch {
		case c == '\n':
			return nil, false, errFallback
		case c == q && q == '\'':
			if l.pos+1 < len(l.src) && l.src[l.pos+1] == '\'' {
				if out == nil {
					out = append([]byte{}, l.src[start:l.pos]...)
				}
				out = append(out, '\'')
				l.pos += 2
				continue
			}
			fallthrough
		case c == q:
			if out == nil {
				text, ok = l.src[start:l.pos], true
			} else {
				text = out
			}
			l.pos++
			return text, ok, nil
		case c == '\\' && q == '"':
			if out == nil {
				out = append([]byte{}, l.src[start:l.pos]...)
			}
			var n int
			if out, n = unescape(out, l.src[l.pos:]); n == 0 {
				return nil, false, errFallback
			}
			l.pos += n
			continue
		}
		if out != nil {
			out = append(out, c)
		}
		l.pos++
	}
	return nil, false, errFallback
}

// unescape decodes the escape at the start of s and appends it to out; n is its length, 0 for an
// escape the lexer does not read.
func unescape(out, s []byte) (_ []byte, n int) {
	if len(s) < 2 {
		return out, 0
	}
	if r := simpleEscape(s[1]); r >= 0 {
		return utf8.AppendRune(out, r), 2
	}
	var width int
	switch s[1] {
	case 'x':
		width = 2
	case 'u':
		width = 4
	case 'U':
		width = 8
	}
	if width == 0 || len(s) < 2+width {
		return out, 0
	}
	v, err := strconv.ParseUint(string(s[2:2+width]), 16, 32)
	if err != nil || !utf8.ValidRune(rune(v)) {
		return out, 0
	}
	return utf8.AppendRune(out, rune(v)), 2 + width
}

// simpleEscape is the character of a one-letter escape of a double-quoted scalar, or -1.
func simpleEscape(c byte) rune {
	switch c {
	case '0':
		return 0
	case 'a':
		return 7
	case 'b':
		return 8
	case 't':
		return 9
	case 'n':
		return 10
	case 'v':
		return 11
	case 'f':
		return 12
	case 'r':
		return 13
	case 'e':
		return 0x1b
	case ' ', '"', '/', '\\':
		return rune(c)
	case 'N':
		return 0x85
	case '_':
		return 0xa0
	case 'L':
		return 0x2028
	case 'P':
		return 0x2029
	}
	return -1
}

func (l *lexer) emitQuoted(k Kind, at int, text []byte, inSource bool) int32 {
	if inSource {
		from := at + 1
		return l.scalar(k, at, from, from+len(text), TagStr)
	}
	return l.decoded(k, at, text)
}

// key is a scanned block mapping key: a plain key (at to end) or a quoted one (text, inSource).
type key struct {
	at, end  int
	quoted   bool
	text     []byte
	inSource bool
}

// blockMap reads a block mapping at column col whose first key k was just scanned. The position is
// after the key's colon.
func (l *lexer) blockMap(col int, anchor string, k key) error {
	m := l.emit(KindMapStart, k.at)
	l.setAnchor(anchor, m)
	for {
		if k.quoted {
			l.emitQuoted(KindKey, k.at, k.text, k.inSource)
		} else {
			l.scalar(KindKey, k.at, k.at, k.end, resolvePlain(l.src[k.at:k.end]))
		}
		if err := l.value(col, l.pos, true); err != nil {
			return err
		}
		ind := l.skipToContent()
		if ind < col {
			break
		}
		if ind > col || l.src[l.pos] == '-' && l.blankAt(l.pos+1) {
			return errFallback
		}
		k = key{at: l.pos}
		switch c := l.src[k.at]; {
		case c == '"' || c == '\'':
			var err error
			if k.text, k.inSource, err = l.quoted(); err != nil {
				return err
			}
			k.quoted = true
			if !l.atKeyColon() {
				return errFallback
			}
		case !l.plainStart():
			return errFallback
		default:
			end, isKey := l.plain()
			if !isKey {
				return errFallback
			}
			k.end = end
		}
	}
	l.close(m, KindMapEnd)
	return nil
}

// value reads the value after an indicator ("key:" or "-") that ends at emptyAt. parent is the
// column of the key or the dash.
func (l *lexer) value(parent, emptyAt int, mapValue bool) error {
	l.skipSpaces()
	if l.pos < len(l.src) && l.src[l.pos] == '&' {
		return l.node(parent, l.pos-l.lineStart, mapValue, emptyAt)
	}
	if l.restIsBlank() {
		line, lineStart := l.line, l.lineStart
		ind := l.skipToContent()
		if ind > parent || ind == parent && mapValue && l.src[l.pos] == '-' && l.blankAt(l.pos+1) {
			return l.node(parent, ind, false, emptyAt)
		}
		// an empty value is a null where the indicator ends
		l.ev = append(l.ev, Event{Kind: KindScalar, Tag: TagNull, Line: line, End: int32(len(l.ev))})
		save := l.lineStart
		l.lineStart = lineStart
		l.ev[len(l.ev)-1].Col = l.col(emptyAt)
		l.lineStart = save
		return nil
	}
	// a seq item may hold a compact mapping or sequence at the column of its content
	return l.node(parent, l.pos-l.lineStart, mapValue, emptyAt)
}

func (l *lexer) blockSeq(col int, anchor string) error {
	s := l.emit(KindSeqStart, l.pos)
	l.setAnchor(anchor, s)
	for {
		l.pos++
		if err := l.value(col, l.pos, false); err != nil {
			return err
		}
		ind := l.skipToContent()
		if ind < col {
			break
		}
		if ind > col {
			return errFallback
		}
		if l.src[l.pos] != '-' || !l.blankAt(l.pos+1) {
			break
		}
	}
	l.close(s, KindSeqEnd)
	return nil
}

// blockScalar reads a literal (|) or folded (>) scalar with an optional chomping indicator.
func (l *lexer) blockScalar(parent int, anchor string) error {
	at := l.pos
	folded := l.src[l.pos] == '>'
	l.pos++
	chomp := byte(0)
	if l.pos < len(l.src) && (l.src[l.pos] == '-' || l.src[l.pos] == '+') {
		chomp = l.src[l.pos]
		l.pos++
	}
	if !l.blankAt(l.pos) || !l.restIsBlank() {
		return errFallback
	}
	line, lineStart := l.line, l.lineStart
	// The content lines: each is the text after the content indentation, the indentation of the first
	// non-empty line. nil is an empty line.
	var lines [][]byte
	indent := -1
	for l.pos < len(l.src) {
		l.newline()
		i := l.pos
		for i < len(l.src) && l.src[i] == ' ' {
			i++
		}
		spaces := i - l.pos
		if i >= len(l.src) || l.src[i] == '\n' {
			if indent >= 0 && spaces > indent || indent < 0 && spaces > parent+1 {
				return errFallback
			}
			lines = append(lines, nil)
			l.pos = i
			continue
		}
		if indent < 0 {
			if spaces <= parent {
				break
			}
			indent = spaces
		}
		if spaces < indent {
			break
		}
		if folded && spaces > indent {
			return errFallback
		}
		end := bytes.IndexByte(l.src[i:], '\n')
		if end < 0 {
			end = len(l.src) - i
		}
		lines = append(lines, l.src[l.pos+indent:i+end])
		l.pos = i + end
	}
	// The position is now at the start of the line that ends the scalar (or the end of the input);
	// trailing empty lines are counted for the chomping.
	trailing := 0
	for trailing < len(lines) && lines[len(lines)-1-trailing] == nil {
		trailing++
	}
	content := lines[:len(lines)-trailing]
	var text []byte
	for i, ln := range content {
		switch {
		case !folded && i > 0:
			text = append(text, '\n')
		case !folded:
		case ln == nil:
			// folded: an empty line is a line break, and the break before it is folded away
			text = append(text, '\n')
		case i > 0 && content[i-1] != nil:
			text = append(text, ' ')
		}
		text = append(text, ln...)
	}
	switch {
	case len(content) == 0:
		if chomp == '+' {
			text = bytes.Repeat([]byte{'\n'}, trailing)
		}
	case chomp == '+':
		text = append(text, bytes.Repeat([]byte{'\n'}, trailing+1)...)
	case chomp == 0:
		text = append(text, '\n')
	}
	if l.pos < len(l.src) && l.src[l.pos] != '\n' {
		// the scalar ended at a less indented line, whose start is the position
		l.pos = l.lineStart
	}
	save, saveLine := l.lineStart, l.line
	l.lineStart, l.line = lineStart, line
	i := l.decoded(KindScalar, at, text)
	l.lineStart, l.line = save, saveLine
	l.setAnchor(anchor, i)
	ind := l.skipToContent()
	if ind > parent {
		return errFallback
	}
	return nil
}

// flowNode reads a flow collection, or a scalar or alias inside one. Flow content may span lines.
func (l *lexer) flowNode(anchor string) error {
	if err := l.skipFlowSpace(); err != nil {
		return err
	}
	if l.pos >= len(l.src) {
		return errFallback
	}
	switch c := l.src[l.pos]; c {
	case '[':
		s := l.emit(KindSeqStart, l.pos)
		l.setAnchor(anchor, s)
		l.pos++
		for {
			if err := l.skipFlowSpace(); err != nil {
				return err
			}
			if l.pos < len(l.src) && l.src[l.pos] == ']' {
				break
			}
			if err := l.flowNode(""); err != nil {
				return err
			}
			if err := l.skipFlowSpace(); err != nil {
				return err
			}
			if l.pos < len(l.src) && l.src[l.pos] == ',' {
				l.pos++
				continue
			}
			if l.pos >= len(l.src) || l.src[l.pos] != ']' {
				return errFallback
			}
		}
		l.close(s, KindSeqEnd)
		l.pos++
		return nil
	case '{':
		m := l.emit(KindMapStart, l.pos)
		l.setAnchor(anchor, m)
		l.pos++
		for {
			if err := l.skipFlowSpace(); err != nil {
				return err
			}
			if l.pos >= len(l.src) {
				return errFallback
			}
			if l.src[l.pos] == '}' {
				break
			}
			if err := l.flowKey(); err != nil {
				return err
			}
			if err := l.flowNode(""); err != nil {
				return err
			}
			if err := l.skipFlowSpace(); err != nil {
				return err
			}
			if l.pos < len(l.src) && l.src[l.pos] == ',' {
				l.pos++
				continue
			}
			if l.pos >= len(l.src) || l.src[l.pos] != '}' {
				return errFallback
			}
		}
		l.close(m, KindMapEnd)
		l.pos++
		return nil
	case '&':
		if anchor != "" {
			return errFallback
		}
		return l.flowNode(l.anchorName())
	case '*':
		if anchor != "" {
			return errFallback
		}
		return l.alias()
	case '"', '\'':
		start := l.pos
		text, ok, err := l.quoted()
		if err != nil {
			return err
		}
		l.setAnchor(anchor, l.emitQuoted(KindScalar, start, text, ok))
		return nil
	}
	if !l.plainStart() {
		return errFallback
	}
	start := l.pos
	end, ok := l.flowPlain()
	if !ok || end == start {
		return errFallback
	}
	l.setAnchor(anchor, l.scalar(KindScalar, start, start, end, resolvePlain(l.src[start:end])))
	return nil
}

// flowKey reads the key of a flow mapping entry and its colon. A key with no value is not read.
func (l *lexer) flowKey() error {
	start := l.pos
	switch c := l.src[l.pos]; {
	case c == '"' || c == '\'':
		text, ok, err := l.quoted()
		if err != nil {
			return err
		}
		l.emitQuoted(KindKey, start, text, ok)
	case !l.plainStart():
		return errFallback
	default:
		end, ok := l.flowPlain()
		if !ok || end == start {
			return errFallback
		}
		l.scalar(KindKey, start, start, end, resolvePlain(l.src[start:end]))
	}
	l.skipSpaces()
	if l.pos >= len(l.src) || l.src[l.pos] != ':' {
		return errFallback
	}
	l.pos++
	if err := l.skipFlowSpace(); err != nil {
		return err
	}
	if l.pos >= len(l.src) || l.src[l.pos] == ',' || l.src[l.pos] == '}' {
		// an empty value in a flow mapping
		return errFallback
	}
	return nil
}

// flowPlain scans a plain scalar in flow context and returns the end of its text. ok is false for a
// plain scalar that continues on the next line: that is left to the library.
func (l *lexer) flowPlain() (end int, ok bool) {
	end = l.pos
	for l.pos < len(l.src) {
		c := l.src[l.pos]
		if c == '\n' || isFlowIndicator(c) || c == ':' && (l.blankAt(l.pos+1) || isFlowIndicator(l.src[l.pos+1])) {
			break
		}
		if c == '#' && l.src[l.pos-1] == ' ' {
			break
		}
		l.pos++
		if c != ' ' {
			end = l.pos
		}
	}
	at := l.pos
	l.pos = end
	if at < len(l.src) && (l.src[at] == '\n' || l.src[at] == '#') {
		// what follows on the next lines must be a flow indicator, not more of the scalar
		save, saveLine, saveStart := l.pos, l.line, l.lineStart
		_ = l.skipFlowSpace()
		if l.pos < len(l.src) && !isFlowIndicator(l.src[l.pos]) && l.src[l.pos] != ':' {
			return 0, false
		}
		l.pos, l.line, l.lineStart = save, saveLine, saveStart
	}
	return end, true
}

// skipFlowSpace skips spaces, line breaks and comments inside a flow collection.
func (l *lexer) skipFlowSpace() error {
	for l.pos < len(l.src) {
		switch l.src[l.pos] {
		case ' ':
			l.pos++
		case '\n':
			l.newline()
		case '#':
			if l.pos > 0 && l.src[l.pos-1] != ' ' && l.src[l.pos-1] != '\n' {
				return errFallback
			}
			l.skipComment()
		default:
			return nil
		}
	}
	return nil
}
