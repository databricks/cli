package dspec

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode"
)

// Expr is a node of an expression of the rule language (LANG.md, "Expressions").
type Expr interface{ exprNode() }

// LitKind says which literal a Lit holds.
type LitKind int

const (
	LitStr LitKind = iota
	LitNum
	LitBool
	LitAbsent
)

type (
	// Lit is a string, number, boolean or absent literal. Text is the source text; for a string
	// it includes the quotes.
	Lit struct {
		Kind LitKind
		Text string
	}
	// Name is a context name or a root name such as bundle, targets, res or key.
	Name struct{ Name string }
	// Call is f(args) for a builtin or a function of the FUNCTIONS section.
	Call struct {
		Name string
		Args []Expr
	}
	// Select is X.name.
	Select struct {
		X    Expr
		Name string
	}
	// Index is X[I].
	Index struct{ X, I Expr }
	// Wild is X.* or X[*].
	Wild struct{ X Expr }
	// Accessor is X@userconfig or X@resolved (Name is "userconfig" or "resolved").
	Accessor struct {
		X    Expr
		Name string
	}
	// Macro is X.name(v, body) for name in MACROS.
	Macro struct {
		X    Expr
		Name string
		Var  string
		Body Expr
	}
	Unary struct {
		Op string
		X  Expr
	}
	Binary struct {
		Op   string
		L, R Expr
	}
	Ternary struct{ C, T, F Expr }
	ListLit struct{ Elems []Expr }
	// MapLit is {k: v, ...}; Keys holds the key text without quotes.
	MapLit struct {
		Keys []string
		Vals []Expr
	}
	// This is "value" alone: the field's own value.
	This struct{}
	// ThisField is "value.x": field x of this value.
	ThisField struct{ Name string }
	// Sibling is "parent.x": field x of the same map entry's parent.
	Sibling struct{ Name string }
)

func (*Lit) exprNode()       {}
func (*Name) exprNode()      {}
func (*Call) exprNode()      {}
func (*Select) exprNode()    {}
func (*Index) exprNode()     {}
func (*Wild) exprNode()      {}
func (*Accessor) exprNode()  {}
func (*Macro) exprNode()     {}
func (*Unary) exprNode()     {}
func (*Binary) exprNode()    {}
func (*Ternary) exprNode()   {}
func (*ListLit) exprNode()   {}
func (*MapLit) exprNode()    {}
func (This) exprNode()       {}
func (*ThisField) exprNode() {}
func (*Sibling) exprNode()   {}

// Builtins are the functions the language provides (LANG.md, "Builtins" and the later additions).
var Builtins = setOf(`is_present has_ref is_pure_ref refs segments len keys values flag env under is_abs rel abs dir
	base slash read exists stat glob to_json is_map is_list is_string contains starts_with ends_with
	matches lower upper split join base64 satisfies min max sort unique cluster_get type_of
	first_present first_nonzero count sum is_kind at flatten replace trim ancestors file_of to_map version command schema merge
	fail failed reason list_by_name cli_version cli_is_dev from_json ref_sites refs_in strip_marks text
	valid_glob latest_wheels script_exit defs file_resources parse byte_len content_type is_os_abs os loc path_of`)

// Macros are the list macros of the language.
var Macros = setOf("all exists exists_one filter map flat_map closure")

func setOf(s string) map[string]bool {
	m := map[string]bool{}
	for w := range strings.FieldsSeq(s) {
		m[w] = true
	}
	return m
}

type tokKind int

const (
	tStr tokKind = iota
	tNum
	tOp
	tID
)

type token struct {
	kind  tokKind
	text  string
	glued bool // no whitespace between this token and the one before it
}

// tokenize mirrors check.py tokenize: whitespace is skipped, and a bare "@" or any other
// character outside the grammar is an error.
func tokenize(s string) ([]token, error) {
	s = strings.TrimRightFunc(s, unicode.IsSpace)
	var out []token
	i, prevEnd := 0, 0
	for i < len(s) {
		start := i
		for i < len(s) && (s[i] == ' ' || s[i] == '\t' || s[i] == '\n' || s[i] == '\r' || s[i] == '\v' || s[i] == '\f') {
			i++
		}
		if i >= len(s) {
			break
		}
		glued := i == prevEnd && start == prevEnd
		tok, n, kind, err := scanToken(s[i:])
		if err != nil {
			return nil, fmt.Errorf("bad char at %d: %q", i, s[i:min(i+12, len(s))])
		}
		out = append(out, token{kind: kind, text: tok, glued: glued})
		i += n
		prevEnd = i
	}
	return out, nil
}

var twoCharOps = []string{"||", "&&", "==", "!=", "<=", ">=", "??", "@userconfig", "@resolved"}

// The context names of the field a rule is on (LANG "Expressions"): value is its own value, parent.x
// a field next to it. They are keywords, so no config field, let or variable can have either name.
const (
	ValueName  = "value"
	ParentName = "parent"
)

// scanToken reads one token at the start of s and returns its text, length and kind.
func scanToken(s string) (string, int, tokKind, error) {
	c := s[0]
	switch {
	case c == '"':
		end := strings.IndexByte(s[1:], '"')
		if end < 0 {
			return "", 0, 0, errors.New("unterminated string")
		}
		return s[:end+2], end + 2, tStr, nil
	case c >= '0' && c <= '9':
		n := 0
		for n < len(s) && s[n] >= '0' && s[n] <= '9' {
			n++
		}
		if n+1 < len(s) && s[n] == '.' && s[n+1] >= '0' && s[n+1] <= '9' {
			n++
			for n < len(s) && s[n] >= '0' && s[n] <= '9' {
				n++
			}
		}
		return s[:n], n, tNum, nil
	case c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z'):
		n := 1
		for n < len(s) && (s[n] == '_' || (s[n] >= 'a' && s[n] <= 'z') || (s[n] >= 'A' && s[n] <= 'Z') || (s[n] >= '0' && s[n] <= '9')) {
			n++
		}
		return s[:n], n, tID, nil
	}
	for _, op := range twoCharOps {
		if strings.HasPrefix(s, op) {
			return op, len(op), tOp, nil
		}
	}
	if strings.IndexByte("-+*/<>!?:.,()[]{}", c) >= 0 {
		return s[:1], 1, tOp, nil
	}
	return "", 0, 0, errors.New("bad char")
}

type parser struct {
	toks  []token
	pos   int
	funcs map[string]bool
}

// ParseExpr parses one expression. A call must name a builtin or an entry of funcs. Errors use check.py's wording, so a rule is executable
// exactly when ParseExpr succeeds.
func ParseExpr(src string, funcs map[string]bool) (Expr, error) {
	toks, err := tokenize(src)
	if err != nil {
		return nil, err
	}
	if len(toks) == 0 {
		return nil, errors.New("empty")
	}
	for i := range len(toks) - 1 {
		a, b := toks[i], toks[i+1]
		if isWordLike(a) && isWordLike(b) && b.text != "in" && a.text != "in" {
			return nil, errors.New("bare words")
		}
	}
	p := &parser{toks: toks, funcs: funcs}
	e, err := p.ternary()
	if err != nil {
		return nil, err
	}
	if p.pos != len(p.toks) {
		return nil, fmt.Errorf("unexpected %q", p.toks[p.pos].text)
	}
	return e, nil
}

func isWordLike(t token) bool { return t.kind == tID || t.kind == tStr || t.kind == tNum }

func (p *parser) peek() string {
	if p.pos < len(p.toks) {
		return p.toks[p.pos].text
	}
	return ""
}

func (p *parser) kind() (tokKind, bool) {
	if p.pos < len(p.toks) {
		return p.toks[p.pos].kind, true
	}
	return 0, false
}

func (p *parser) eat(want string) (token, error) {
	if p.pos >= len(p.toks) {
		return token{}, errors.New("unexpected end")
	}
	t := p.toks[p.pos]
	if want != "" && t.text != want {
		return token{}, fmt.Errorf("expected %q, got %q", want, t.text)
	}
	p.pos++
	return t, nil
}

func (p *parser) ternary() (Expr, error) {
	c, err := p.binary(0)
	if err != nil {
		return nil, err
	}
	if p.peek() != "?" {
		return c, nil
	}
	p.pos++
	t, err := p.ternary()
	if err != nil {
		return nil, err
	}
	if _, err := p.eat(":"); err != nil {
		return nil, err
	}
	f, err := p.ternary()
	if err != nil {
		return nil, err
	}
	return &Ternary{C: c, T: t, F: f}, nil
}

// levels are the binary operator levels, loosest first (check.py LEVELS).
var levels = [][]string{{"??"}, {"||"}, {"&&"}, {"==", "!=", "<", "<=", ">", ">=", "in"}, {"+", "-"}, {"*", "/"}}

func (p *parser) binary(lvl int) (Expr, error) {
	if lvl == len(levels) {
		return p.unary()
	}
	l, err := p.binary(lvl + 1)
	if err != nil {
		return nil, err
	}
	for {
		op := p.peek()
		if !containsStr(levels[lvl], op) || p.pos >= len(p.toks) {
			return l, nil
		}
		p.pos++
		r, err := p.binary(lvl + 1)
		if err != nil {
			return nil, err
		}
		l = &Binary{Op: op, L: l, R: r}
	}
}

func containsStr(xs []string, s string) bool {
	return slices.Contains(xs, s)
}

func (p *parser) unary() (Expr, error) {
	if op := p.peek(); (op == "!" || op == "-") && p.pos < len(p.toks) {
		p.pos++
		x, err := p.unary()
		if err != nil {
			return nil, err
		}
		return &Unary{Op: op, X: x}, nil
	}
	return p.postfix()
}

func (p *parser) postfix() (Expr, error) {
	x, err := p.primary()
	if err != nil {
		return nil, err
	}
	for {
		switch p.peek() {
		case ".":
			if p.pos >= len(p.toks) {
				return x, nil
			}
			p.pos++
			switch {
			case p.peek() == "*":
				p.pos++
				x = &Wild{X: x}
			case p.isKind(tID):
				name := p.toks[p.pos].text
				p.pos++
				if p.peek() == "(" {
					if !Macros[name] {
						return nil, fmt.Errorf("unknown method %s", name)
					}
					m, err := p.macro(x, name)
					if err != nil {
						return nil, err
					}
					x = m
				} else if _, this := x.(This); this {
					x = &ThisField{Name: name}
				} else {
					x = &Select{X: x, Name: name}
				}
			default:
				return nil, errors.New("bad path")
			}
		case "[":
			p.pos++
			if p.peek() == "*" {
				p.pos++
				x = &Wild{X: x}
			} else {
				i, err := p.ternary()
				if err != nil {
					return nil, err
				}
				x = &Index{X: x, I: i}
			}
			if _, err := p.eat("]"); err != nil {
				return nil, err
			}
		case "@userconfig", "@resolved":
			x = &Accessor{X: x, Name: p.toks[p.pos].text[1:]}
			p.pos++
		default:
			return x, nil
		}
	}
}

func (p *parser) isKind(k tokKind) bool {
	kind, ok := p.kind()
	return ok && kind == k
}

// macro parses (v, body) after a list macro name.
func (p *parser) macro(x Expr, name string) (Expr, error) {
	if _, err := p.eat("("); err != nil {
		return nil, err
	}
	if !p.isKind(tID) {
		return nil, errors.New("macro needs a variable")
	}
	v := p.toks[p.pos].text
	p.pos++
	if _, err := p.eat(","); err != nil {
		return nil, err
	}
	body, err := p.ternary()
	if err != nil {
		return nil, err
	}
	if _, err := p.eat(")"); err != nil {
		return nil, err
	}
	return &Macro{X: x, Name: name, Var: v, Body: body}, nil
}

func (p *parser) args() ([]Expr, error) {
	if _, err := p.eat("("); err != nil {
		return nil, err
	}
	var out []Expr
	if p.peek() != ")" {
		for {
			a, err := p.ternary()
			if err != nil {
				return nil, err
			}
			out = append(out, a)
			if p.peek() != "," {
				break
			}
			p.pos++
		}
	}
	if _, err := p.eat(")"); err != nil {
		return nil, err
	}
	return out, nil
}

// newlines is the text of a string literal with each `\n` as a newline (LANG literals): the one
// escape of a literal, which is raw otherwise. A backslash before the backslash keeps both characters.
func newlines(s string) string {
	if !strings.Contains(s, `\n`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) {
			if s[i+1] == 'n' {
				b.WriteByte('\n')
			} else {
				b.WriteString(s[i : i+2])
			}
			i++
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func (p *parser) primary() (Expr, error) {
	if p.pos >= len(p.toks) {
		return nil, errors.New("unexpected end")
	}
	t := p.toks[p.pos]
	switch {
	case t.kind == tStr:
		p.pos++
		return &Lit{Kind: LitStr, Text: newlines(t.text)}, nil
	case t.kind == tNum:
		p.pos++
		return &Lit{Kind: LitNum, Text: t.text}, nil
	case t.text == "(":
		p.pos++
		e, err := p.ternary()
		if err != nil {
			return nil, err
		}
		if _, err := p.eat(")"); err != nil {
			return nil, err
		}
		return e, nil
	case t.text == "[":
		p.pos++
		var elems []Expr
		if p.peek() != "]" {
			for {
				e, err := p.ternary()
				if err != nil {
					return nil, err
				}
				elems = append(elems, e)
				if p.peek() != "," {
					break
				}
				p.pos++
			}
		}
		if _, err := p.eat("]"); err != nil {
			return nil, err
		}
		return &ListLit{Elems: elems}, nil
	case t.text == "{":
		p.pos++
		m := &MapLit{}
		if p.peek() != "}" {
			for {
				if !p.isKind(tID) && !p.isKind(tStr) {
					return nil, errors.New("map key")
				}
				k := p.toks[p.pos].text
				if p.toks[p.pos].kind == tStr {
					k = k[1 : len(k)-1]
				}
				p.pos++
				if _, err := p.eat(":"); err != nil {
					return nil, err
				}
				v, err := p.ternary()
				if err != nil {
					return nil, err
				}
				m.Keys = append(m.Keys, k)
				m.Vals = append(m.Vals, v)
				if p.peek() != "," {
					break
				}
				p.pos++
			}
		}
		if _, err := p.eat("}"); err != nil {
			return nil, err
		}
		return m, nil
	case t.kind == tID && t.text == ValueName:
		p.pos++
		return This{}, nil
	case t.kind == tID && t.text == ParentName:
		p.pos++
		if p.peek() != "." || p.pos+1 >= len(p.toks) || p.toks[p.pos+1].kind != tID || !p.toks[p.pos+1].glued {
			return nil, errors.New("parent needs a field: parent.name")
		}
		name := p.toks[p.pos+1].text
		p.pos += 2
		return &Sibling{Name: name}, nil
	case t.kind == tID:
		p.pos++
		if p.peek() == "(" {
			if !p.funcs[t.text] && !Builtins[t.text] {
				return nil, fmt.Errorf("unknown function %s", t.text)
			}
			args, err := p.args()
			if err != nil {
				return nil, err
			}
			return &Call{Name: t.text, Args: args}, nil
		}
		switch t.text {
		case "true", "false":
			return &Lit{Kind: LitBool, Text: t.text}, nil
		case "absent", "null":
			return &Lit{Kind: LitAbsent, Text: t.text}, nil
		}
		return &Name{Name: t.text}, nil
	}
	return nil, fmt.Errorf("unexpected %q", t.text)
}
