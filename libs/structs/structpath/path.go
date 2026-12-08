package structpath

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"sync"
)

// rootVarDef and baseVarDef match the first and the later path segments of a ${...}
// reference. They are the grammar of structvar, which structpath cannot import;
// TestPureReferenceMatchesStructvar keeps them in agreement.
const (
	rootVarDef = `_*\p{L}+([-_]*[\p{L}\p{N}]+)*`
	baseVarDef = `_*[\p{L}\p{N}]+([-_]*[\p{L}\p{N}]+)*`
)

// pureReference matches a string that is a single ${...} reference.
var pureReference = sync.OnceValue(func() *regexp.Regexp {
	return regexp.MustCompile(`^\$\{(` + rootVarDef + `(\.` + baseVarDef + `(\[[0-9]+\])*)*(\[[0-9]+\])*)\}$`)
})

const (
	// Encodes wildcard after a dot: foo.*
	tagDotStar = -2

	// Encodes wildcard in brackets: foo[*]
	tagBracketStar = -3

	// Encodes key/value index, which is encoded as [key='value'] or [key="value"]
	tagKeyValue = -4

	// Encodes .field syntax
	// Note, most users should use StringKey() method which represents both DotString and BracketString
	tagDotString = -5

	// Encodes ["field"] syntax
	tagBracketString = -6
)

// PathNode represents a node in a path for struct diffing.
// It can represent struct fields, map keys, or array/slice indices.
type PathNode struct {
	prev *PathNode
	key  string // Computed key (JSON key for structs, string key for maps, or Go field name for fallback)
	// If index >= 0, the node specifies a slice/array index in index.
	// If index < 0, this describes the type of node
	index int
	value string // Used for tagKeyValue: stores the value part of [key='value']
}

// PatternNode is a PathNode that can also contain wildcards.
// Use type conversion to access PathNode methods: (*PathNode)(patternNode).Method()
type PatternNode PathNode

func (p *PathNode) IsRoot() bool {
	return p == nil
}

func (p *PathNode) Index() (int, bool) {
	if p == nil {
		return -1, false
	}
	if p.index >= 0 {
		return p.index, true
	}
	return -1, false
}

func (p *PathNode) KeyValue() (key, value string, ok bool) {
	if p == nil {
		return "", "", false
	}
	if p.index == tagKeyValue {
		return p.key, p.value, true
	}
	return "", "", false
}

func (p *PathNode) IsDotString() bool {
	return p != nil && p.index == tagDotString
}

func (p *PathNode) DotString() (string, bool) {
	if p == nil {
		return "", false
	}
	if p.index == tagDotString {
		return p.key, true
	}
	return "", false
}

func (p *PathNode) BracketString() (string, bool) {
	if p == nil {
		return "", false
	}
	if p.index == tagBracketString {
		return p.key, true
	}
	return "", false
}

// StringKey returns either Field() or MapKey() if either is available
func (p *PathNode) StringKey() (string, bool) {
	if p == nil {
		return "", false
	}
	if p.index == tagDotString || p.index == tagBracketString {
		return p.key, true
	}
	return "", false
}

func (p *PathNode) Parent() *PathNode {
	if p == nil {
		return nil
	}
	return p.prev
}

// AsSlice returns the path as a slice of PathNodes from root to current.
// Efficiently pre-allocates the exact length and fills in reverse order.
func (p *PathNode) AsSlice() []*PathNode {
	length := p.Len()
	segments := make([]*PathNode, length)

	// Fill in reverse order
	current := p
	for i := length - 1; i >= 0; i-- {
		segments[i] = current
		current = current.Parent()
	}

	return segments
}

// NewIndex creates a new PathNode for an array/slice index.
func NewIndex(prev *PathNode, index int) *PathNode {
	if index < 0 {
		panic("index must be non-negative")
	}
	return &PathNode{
		prev:  prev,
		index: index,
	}
}

// NewDotString creates a PathNode for dot notation (.field).
func NewDotString(prev *PathNode, fieldName string) *PathNode {
	return &PathNode{
		prev:  prev,
		key:   fieldName,
		index: tagDotString,
	}
}

// NewBracketString creates a PathNode for bracket notation (["field"]).
func NewBracketString(prev *PathNode, fieldName string) *PathNode {
	return &PathNode{
		prev:  prev,
		key:   fieldName,
		index: tagBracketString,
	}
}

// NewStringKey creates a PathNode, choosing dot notation if the fieldName is a valid field name,
// otherwise bracket notation.
func NewStringKey(prev *PathNode, fieldName string) *PathNode {
	if isValidField(fieldName) {
		return NewDotString(prev, fieldName)
	}
	return NewBracketString(prev, fieldName)
}

// AppendKeyString returns the [PathNode.String] of the path prefix (given as its
// String) followed by the key k, as [NewStringKey] would add it, without building the
// path.
func AppendKeyString(prefix, k string) string {
	switch {
	case !isValidField(k):
		return prefix + "[" + EncodeMapKey(k) + "]"
	case prefix == "":
		return k
	default:
		return prefix + "." + k
	}
}

// AppendIndexString is [AppendKeyString] for the index i.
func AppendIndexString(prefix string, i int) string {
	return prefix + "[" + strconv.Itoa(i) + "]"
}

// NewPath appends parts to prev: a string is a key (see [NewStringKey]) and an int is
// an index. Other types panic.
func NewPath(prev *PathNode, parts ...any) *PathNode {
	for _, part := range parts {
		switch v := part.(type) {
		case string:
			prev = NewStringKey(prev, v)
		case int:
			prev = NewIndex(prev, v)
		default:
			panic(fmt.Sprintf("structpath.NewPath: unsupported part %#v", part))
		}
	}
	return prev
}

// NewPathSlice returns the path of parts from the root (see [NewPath]) as a one-element
// slice, e.g. for diag.Diagnostic.Paths.
func NewPathSlice(parts ...any) []*PathNode {
	return []*PathNode{NewPath(nil, parts...)}
}

// Join appends the components of nodes (each node's own key, index or key-value, not
// its parents) to prefix.
func Join(prefix *PathNode, nodes ...*PathNode) *PathNode {
	for _, n := range nodes {
		prefix = &PathNode{prev: prefix, key: n.key, index: n.index, value: n.value}
	}
	return prefix
}

func NewKeyValue(prev *PathNode, key, value string) *PathNode {
	return &PathNode{
		prev:  prev,
		key:   key,
		index: tagKeyValue,
		value: value,
	}
}

// String returns the string representation of the path.
// The string keys are encoded in dot syntax (foo.bar) if they don't have any reserved characters (so can be parsed as fields).
// Otherwise they are encoded in brackets + single quotes: tags['name']. Single quote can escaped by placing two single quotes.
// This encoding is chosen over traditional double quotes because when encoded in JSON it does not need to be escaped:
//
//	{
//		"resources.jobs.foo.tags['cost-center']": {}
//	}
func (p *PathNode) String() string {
	if p == nil {
		return ""
	}

	// Get all path components from root to current
	components := p.AsSlice()

	var result strings.Builder

	for i, node := range components {
		if node.index >= 0 {
			// Array/slice index
			result.WriteString("[")
			result.WriteString(strconv.Itoa(node.index))
			result.WriteString("]")
		} else if node.index == tagDotStar {
			if i == 0 {
				result.WriteString("*")
			} else {
				result.WriteString(".*")
			}
		} else if node.index == tagBracketStar {
			result.WriteString("[*]")
		} else if node.index == tagKeyValue {
			result.WriteString("[")
			result.WriteString(node.key)
			result.WriteString("=")
			result.WriteString(EncodeMapKey(node.value))
			result.WriteString("]")
		} else if node.index == tagDotString {
			// Dot notation: .field
			if i != 0 {
				result.WriteString(".")
			}
			result.WriteString(node.key)
		} else if node.index == tagBracketString {
			// Bracket notation: ['field']
			result.WriteString("[")
			result.WriteString(EncodeMapKey(node.key))
			result.WriteString("]")
		}
	}

	return result.String()
}

func EncodeMapKey(s string) string {
	escaped := strings.ReplaceAll(s, "'", "''")
	return "'" + escaped + "'"
}

// PatternNode methods - delegate to PathNode via casting

func (p *PatternNode) IsRoot() bool {
	return (*PathNode)(p).IsRoot()
}

func (p *PatternNode) Index() (int, bool) {
	return (*PathNode)(p).Index()
}

func (p *PatternNode) DotStar() bool {
	if p == nil {
		return false
	}
	return p.index == tagDotStar
}

func (p *PatternNode) BracketStar() bool {
	if p == nil {
		return false
	}
	return p.index == tagBracketStar
}

func (p *PatternNode) KeyValue() (key, value string, ok bool) {
	return (*PathNode)(p).KeyValue()
}

func (p *PatternNode) StringKey() (string, bool) {
	return (*PathNode)(p).StringKey()
}

func (p *PatternNode) Parent() *PatternNode {
	return (*PatternNode)((*PathNode)(p).Parent())
}

func (p *PatternNode) Len() int {
	return (*PathNode)(p).Len()
}

func (p *PatternNode) Prefix(n int) *PatternNode {
	return (*PatternNode)((*PathNode)(p).Prefix(n))
}

func (p *PatternNode) String() string {
	return (*PathNode)(p).String()
}

// AsSlice returns the pattern as a slice of PatternNodes from root to current.
func (p *PatternNode) AsSlice() []*PatternNode {
	length := p.Len()
	segments := make([]*PatternNode, length)

	// Fill in reverse order
	current := p
	for i := length - 1; i >= 0; i-- {
		segments[i] = current
		current = current.Parent()
	}

	return segments
}

// PatternNode constructors

// NewPatternIndex creates a new PatternNode for an array/slice index.
func NewPatternIndex(prev *PatternNode, index int) *PatternNode {
	return (*PatternNode)(NewIndex((*PathNode)(prev), index))
}

// NewPatternDotString creates a PatternNode for dot notation (.field).
func NewPatternDotString(prev *PatternNode, fieldName string) *PatternNode {
	return (*PatternNode)(NewDotString((*PathNode)(prev), fieldName))
}

// NewPatternBracketString creates a PatternNode for bracket notation (["field"]).
func NewPatternBracketString(prev *PatternNode, fieldName string) *PatternNode {
	return (*PatternNode)(NewBracketString((*PathNode)(prev), fieldName))
}

// NewPatternStringKey creates a PatternNode, choosing dot notation if the fieldName is a valid field name,
// otherwise bracket notation.
func NewPatternStringKey(prev *PatternNode, fieldName string) *PatternNode {
	return (*PatternNode)(NewStringKey((*PathNode)(prev), fieldName))
}

func NewPatternDotStar(prev *PatternNode) *PatternNode {
	return (*PatternNode)(&PathNode{
		prev:  (*PathNode)(prev),
		index: tagDotStar,
	})
}

func NewPatternBracketStar(prev *PatternNode) *PatternNode {
	return (*PatternNode)(&PathNode{
		prev:  (*PathNode)(prev),
		index: tagBracketStar,
	})
}

// wildcard is a NewPattern part that matches any key or element.
type wildcard int

// Wildcards for [NewPattern]: AnyKey matches any map key or field (rendered ".*") and
// AnyIndex matches any sequence element (rendered "[*]").
const (
	AnyKey   wildcard = tagDotStar
	AnyIndex wildcard = tagBracketStar
)

// NewPattern appends parts to prev like [NewPath]; AnyKey and AnyIndex append wildcards.
func NewPattern(prev *PatternNode, parts ...any) *PatternNode {
	for _, part := range parts {
		switch v := part.(type) {
		case string:
			prev = NewPatternStringKey(prev, v)
		case int:
			prev = NewPatternIndex(prev, v)
		case wildcard:
			if v == AnyKey {
				prev = NewPatternDotStar(prev)
			} else {
				prev = NewPatternBracketStar(prev)
			}
		default:
			panic(fmt.Sprintf("structpath.NewPattern: unsupported part %#v", part))
		}
	}
	return prev
}

func NewPatternKeyValue(prev *PatternNode, key, value string) *PatternNode {
	return (*PatternNode)(NewKeyValue((*PathNode)(prev), key, value))
}

// parse parses a string representation of a path or pattern using a state machine.
// Returns *PatternNode on success. If wildcardAllowed is false and wildcards are
// encountered, returns an error.
//
// State Machine for Path Parsing:
//
// States:
//   - START: Beginning of parsing, expects field name, "[", or "*"
//   - FIELD_START: After a dot, expects field name or "*"
//   - FIELD: Reading field name characters
//   - DOT_STAR: Encountered "*" (at start or after dot), expects ".", "[", or EOF
//   - BRACKET_OPEN: Just encountered "[", expects digit, "'", "*", or identifier for key-value
//   - INDEX: Reading array index digits, expects more digits or "]"
//   - MAP_KEY: Reading map key content, expects any char or "'"
//   - MAP_KEY_QUOTE: Encountered "'" in map key, expects "'" (escape) or "]" (end)
//   - WILDCARD: Reading "*" in brackets, expects "]"
//   - KEYVALUE_KEY: Reading key part of [key='value'], expects identifier chars or "="
//   - KEYVALUE_EQUALS: After key, expecting "'" to start value
//   - KEYVALUE_VALUE: Reading value content, expects any char or quote
//   - KEYVALUE_VALUE_QUOTE: Encountered quote in value, expects same quote (escape) or "]" (end)
//   - EXPECT_DOT_OR_END: After bracket close, expects ".", "[" or end of string
//   - END: Successfully completed parsing
//
// Transitions:
//   - START: [a-zA-Z_-] -> FIELD, "[" -> BRACKET_OPEN, "*" -> DOT_STAR, EOF -> END
//   - FIELD_START: [a-zA-Z_-] -> FIELD, "*" -> DOT_STAR, other -> ERROR
//   - FIELD: [a-zA-Z0-9_-] -> FIELD, "." -> FIELD_START, "[" -> BRACKET_OPEN, EOF -> END
//   - DOT_STAR: "." -> FIELD_START, "[" -> BRACKET_OPEN, EOF -> END, other -> ERROR
//   - BRACKET_OPEN: [0-9] -> INDEX, "'" -> MAP_KEY, "*" -> WILDCARD, identifier -> KEYVALUE_KEY
//   - INDEX: [0-9] -> INDEX, "]" -> EXPECT_DOT_OR_END
//   - MAP_KEY: (any except "'") -> MAP_KEY, "'" -> MAP_KEY_QUOTE
//   - MAP_KEY_QUOTE: "'" -> MAP_KEY (escape), "]" -> EXPECT_DOT_OR_END (end key)
//   - WILDCARD: "]" -> EXPECT_DOT_OR_END
//   - KEYVALUE_KEY: identifier -> KEYVALUE_KEY, "=" -> KEYVALUE_EQUALS
//   - KEYVALUE_EQUALS: "'" or '"' -> KEYVALUE_VALUE
//   - KEYVALUE_VALUE: (any except quote) -> KEYVALUE_VALUE, quote -> KEYVALUE_VALUE_QUOTE
//   - KEYVALUE_VALUE_QUOTE: quote -> KEYVALUE_VALUE (escape), "]" -> EXPECT_DOT_OR_END
//   - EXPECT_DOT_OR_END: "." -> FIELD_START, "[" -> BRACKET_OPEN, EOF -> END
func parse(s string, wildcardAllowed bool) (*PatternNode, error) {
	if s == "" {
		return nil, nil
	}

	// State machine states
	const (
		stateStart = iota
		stateFieldStart
		stateField
		stateDotStar
		stateBracketOpen
		stateIndex
		stateMapKey
		stateMapKeyQuote
		stateWildcard
		stateKeyValueKey
		stateKeyValueEquals
		stateKeyValueValue
		stateKeyValueValueQuote
		stateExpectDotOrEnd
	)

	state := stateStart
	var result *PatternNode
	var currentToken strings.Builder
	var keyValueKey string // Stores the key part of [key='value']
	pos := 0

	for pos < len(s) {
		ch := s[pos]

		switch state {
		case stateStart:
			if ch == '[' {
				state = stateBracketOpen
			} else if ch == '*' {
				if !wildcardAllowed {
					return nil, errors.New("wildcards not allowed in path")
				}
				state = stateDotStar
			} else if !isReservedFieldChar(ch) {
				currentToken.WriteByte(ch)
				state = stateField
			} else {
				return nil, fmt.Errorf("unexpected character '%c' at position %d", ch, pos)
			}

		case stateFieldStart:
			if ch == '*' {
				if !wildcardAllowed {
					return nil, errors.New("wildcards not allowed in path")
				}
				state = stateDotStar
			} else if !isReservedFieldChar(ch) {
				currentToken.WriteByte(ch)
				state = stateField
			} else {
				return nil, fmt.Errorf("expected field name after '.' but got '%c' at position %d", ch, pos)
			}

		case stateField:
			if ch == '.' {
				result = NewPatternDotString(result, currentToken.String())
				currentToken.Reset()
				state = stateFieldStart
			} else if ch == '[' {
				result = NewPatternDotString(result, currentToken.String())
				currentToken.Reset()
				state = stateBracketOpen
			} else if !isReservedFieldChar(ch) {
				currentToken.WriteByte(ch)
			} else {
				return nil, fmt.Errorf("invalid character '%c' in field name at position %d", ch, pos)
			}

		case stateDotStar:
			switch ch {
			case '.':
				result = NewPatternDotStar(result)
				state = stateFieldStart
			case '[':
				result = NewPatternDotStar(result)
				state = stateBracketOpen
			default:
				return nil, fmt.Errorf("unexpected character '%c' after '.*' at position %d", ch, pos)
			}

		case stateBracketOpen:
			if ch >= '0' && ch <= '9' {
				currentToken.WriteByte(ch)
				state = stateIndex
			} else if ch == '\'' {
				state = stateMapKey
			} else if ch == '*' {
				if !wildcardAllowed {
					return nil, errors.New("wildcards not allowed in path")
				}
				state = stateWildcard
			} else if !isReservedFieldChar(ch) {
				currentToken.WriteByte(ch)
				state = stateKeyValueKey
			} else {
				return nil, fmt.Errorf("unexpected character '%c' after '[' at position %d", ch, pos)
			}

		case stateIndex:
			if ch >= '0' && ch <= '9' {
				currentToken.WriteByte(ch)
			} else if ch == ']' {
				index, err := strconv.Atoi(currentToken.String())
				if err != nil {
					return nil, fmt.Errorf("invalid index '%s' at position %d", currentToken.String(), pos-len(currentToken.String()))
				}
				result = NewPatternIndex(result, index)
				currentToken.Reset()
				state = stateExpectDotOrEnd
			} else {
				return nil, fmt.Errorf("unexpected character '%c' in index at position %d", ch, pos)
			}

		case stateMapKey:
			switch ch {
			case '\'':
				state = stateMapKeyQuote
			default:
				currentToken.WriteByte(ch)
			}

		case stateMapKeyQuote:
			switch ch {
			case '\'':
				// Escaped quote - add single quote to key and continue
				currentToken.WriteByte('\'')
				state = stateMapKey
			case ']':
				// End of map key
				result = NewPatternBracketString(result, currentToken.String())
				currentToken.Reset()
				state = stateExpectDotOrEnd
			default:
				return nil, fmt.Errorf("unexpected character '%c' after quote in map key at position %d", ch, pos)
			}

		case stateWildcard:
			if ch == ']' {
				result = NewPatternBracketStar(result)
				state = stateExpectDotOrEnd
			} else {
				return nil, fmt.Errorf("unexpected character '%c' after '*' at position %d", ch, pos)
			}

		case stateKeyValueKey:
			if ch == '=' {
				keyValueKey = currentToken.String()
				currentToken.Reset()
				state = stateKeyValueEquals
			} else if !isReservedFieldChar(ch) {
				currentToken.WriteByte(ch)
			} else {
				return nil, fmt.Errorf("unexpected character '%c' in key-value key at position %d", ch, pos)
			}

		case stateKeyValueEquals:
			if ch == '\'' {
				state = stateKeyValueValue
			} else {
				return nil, fmt.Errorf("expected quote after '=' but got '%c' at position %d", ch, pos)
			}

		case stateKeyValueValue:
			if ch == '\'' {
				state = stateKeyValueValueQuote
			} else {
				currentToken.WriteByte(ch)
			}

		case stateKeyValueValueQuote:
			switch ch {
			case '\'':
				// Escaped quote - add single quote to value and continue
				currentToken.WriteByte(ch)
				state = stateKeyValueValue
			case ']':
				// End of key-value
				result = NewPatternKeyValue(result, keyValueKey, currentToken.String())
				currentToken.Reset()
				keyValueKey = ""
				state = stateExpectDotOrEnd
			default:
				return nil, fmt.Errorf("unexpected character '%c' after quote in key-value at position %d", ch, pos)
			}

		case stateExpectDotOrEnd:
			switch ch {
			case '.':
				state = stateFieldStart
			case '[':
				state = stateBracketOpen
			default:
				return nil, fmt.Errorf("unexpected character '%c' at position %d", ch, pos)
			}

		}

		pos++
	}

	// Handle end-of-input based on final state
	switch state {
	case stateStart:
		// Empty path
	case stateField:
		result = NewPatternDotString(result, currentToken.String())
	case stateDotStar:
		result = NewPatternDotStar(result)
	case stateExpectDotOrEnd:
		// Already complete
	case stateFieldStart:
		return nil, errors.New("unexpected end of input after '.'")
	case stateBracketOpen:
		return nil, errors.New("unexpected end of input after '['")
	case stateIndex:
		return nil, errors.New("unexpected end of input while parsing index")
	case stateMapKey:
		return nil, errors.New("unexpected end of input while parsing map key")
	case stateMapKeyQuote:
		return nil, errors.New("unexpected end of input after quote in map key")
	case stateWildcard:
		return nil, errors.New("unexpected end of input after wildcard '*'")
	case stateKeyValueKey:
		return nil, errors.New("unexpected end of input while parsing key-value key")
	case stateKeyValueEquals:
		return nil, errors.New("unexpected end of input after '=' in key-value")
	case stateKeyValueValue:
		return nil, errors.New("unexpected end of input while parsing key-value value")
	case stateKeyValueValueQuote:
		return nil, errors.New("unexpected end of input after quote in key-value value")
	}

	return result, nil
}

// ParsePath parses a path string. Wildcards are not allowed.
func ParsePath(s string) (*PathNode, error) {
	pattern, err := parse(s, false)
	return (*PathNode)(pattern), err
}

// ParsePattern parses a pattern string. Wildcards are allowed.
func ParsePattern(s string) (*PatternNode, error) {
	return parse(s, true)
}

// MustParsePath parses a path string and panics on error. Wildcards are not allowed.
func MustParsePath(s string) *PathNode {
	path, err := ParsePath(s)
	if err != nil {
		panic(err)
	}
	return path
}

// MustParsePaths parses each of paths like [MustParsePath], e.g. for diag.Diagnostic.Paths.
func MustParsePaths(paths ...string) []*PathNode {
	out := make([]*PathNode, len(paths))
	for i, s := range paths {
		out[i] = MustParsePath(s)
	}
	return out
}

// isReservedFieldChar checks if character is reserved and cannot be used in field names
func isReservedFieldChar(ch byte) bool {
	switch ch {
	case ',': // Cannot appear in Golang JSON struct tag
		return true
	case '"': // Cannot appear in Golang struct tag
		return true
	case '`': // Cannot appear in Golang struct tag
		return true
	case '.': // Path separator
		return true
	case '[': // Bracket notation start
		return true
	case ']': // Bracket notation end
		return true
	case '\'':
		return true
	case ' ':
		return true
	case '}':
		return true
	case '{':
		return true
	default:
		return false
	}
}

func isValidField(s string) bool {
	for ind := range s {
		if isReservedFieldChar(s[ind]) {
			return false
		}
	}
	return len(s) > 0
}

// IsPureReference reports whether s is a single ${...} reference. Unlike
// [PureReferenceToPath] it doesn't parse the path, so it also accepts a reference
// whose index doesn't fit an int, as dynvar.IsPureVariableReference does.
func IsPureReference(s string) bool {
	return pureReference().MatchString(s)
}

// PureReferenceToPath returns a PathNode if s is a pure variable reference, otherwise false.
func PureReferenceToPath(s string) (*PathNode, bool) {
	m := pureReference().FindStringSubmatch(s)
	if m == nil {
		return nil, false
	}

	pattern, err := parse(m[1], false)
	if err != nil {
		return nil, false
	}

	return (*PathNode)(pattern), true
}

// SkipPrefix returns a new PathNode that skips the first n components of the path.
// If n is greater than or equal to the path length, returns nil (root).
func (p *PathNode) SkipPrefix(n int) *PathNode {
	if p.IsRoot() || n <= 0 {
		return p
	}

	length := p.Len()
	if n >= length {
		return nil // Return root
	}

	startNode := p.Prefix(n)

	var result *PathNode
	current := p
	for current != startNode {
		result = &PathNode{
			prev:  result,
			key:   current.key,
			value: current.value,
			index: current.index,
		}
		current = current.Parent()
	}

	return result.ReverseInPlace()
}

// ReverseInPlace returns a new PathNode with the order of components reversed.
func (p *PathNode) ReverseInPlace() *PathNode {
	var result *PathNode
	current := p
	for current != nil {
		next := current.prev
		current.prev = result
		result = current
		current = next
	}
	return result
}

// Len returns the number of components in the path.
func (p *PathNode) Len() int {
	length := 0
	current := p
	for current != nil {
		length++
		current = current.Parent()
	}
	return length
}

// Prefix returns the PathNode at the nth position (1-indexed from root).
// If n is greater than the path length, returns the entire path.
// If n <= 0, returns nil (root).
func (p *PathNode) Prefix(n int) *PathNode {
	if p.IsRoot() || n <= 0 {
		return nil // Return root
	}

	// Find the path length first to handle edge cases
	length := p.Len()
	if n >= length {
		return p // Return entire path
	}

	// Traverse from root to find the nth node (1-indexed)
	current := p
	// Move to root first
	for range length - n {
		current = current.Parent()
	}

	return current
}

// HasPrefix tests whether the path begins with the given prefix PathNode.
// Returns true if all components of prefix match the first components of this path.
// A nil prefix (root) always returns true.
//
// Examples:
//   - "a.b".HasPrefix("a") returns true
//   - "a.b".HasPrefix("a.b.c") returns false (prefix is longer)
//   - "items[0].name".HasPrefix("items[0]") returns true
//   - "items[0].name".HasPrefix("items[1]") returns false (different index)
func (p *PathNode) HasPrefix(prefix *PathNode) bool {
	// Nil prefix (root) is always a prefix
	if prefix.IsRoot() {
		return true
	}

	// Nil path (root) can only have nil prefix
	if p.IsRoot() {
		return false
	}

	// Get lengths
	pLen := p.Len()
	prefixLen := prefix.Len()

	// Prefix cannot be longer than the path
	if prefixLen > pLen {
		return false
	}

	// Get to the position in p that corresponds to the last node of prefix
	pAtPrefixLen := p.Prefix(prefixLen)

	// Walk both paths backwards and compare each node
	currentP := pAtPrefixLen
	currentPrefix := prefix

	for currentPrefix != nil {
		if !nodesEqual(currentP, currentPrefix) {
			return false
		}
		currentP = currentP.prev
		currentPrefix = currentPrefix.prev
	}

	return true
}

// nodesEqual compares two PathNodes for equality (without comparing prev pointers).
func nodesEqual(a, b *PathNode) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return a.key == b.key && a.index == b.index && a.value == b.value
}

// HasPatternPrefix returns true if the path starts with the given pattern prefix.
// Wildcards (.* and [*]) in the pattern match any single path component.
// Both .* and [*] are treated interchangeably.
func (p *PathNode) HasPatternPrefix(prefix *PatternNode) bool {
	if prefix.IsRoot() {
		return true
	}

	if p.IsRoot() {
		return false
	}

	pLen := p.Len()
	prefixLen := prefix.Len()

	if prefixLen > pLen {
		return false
	}

	pAtPrefixLen := p.Prefix(prefixLen)

	currentP := pAtPrefixLen
	currentPrefix := prefix

	for currentPrefix != nil {
		if !nodeMatchesPattern(currentP, currentPrefix) {
			return false
		}
		currentP = currentP.prev
		currentPrefix = (*PatternNode)((*PathNode)(currentPrefix).prev)
	}

	return true
}

// nodeMatchesPattern checks if a concrete path node matches a pattern node.
// Wildcards (.* and [*]) match any node. A * inside a bracket map key matches
// one dot-separated segment; a trailing * matches the remainder of the key.
func nodeMatchesPattern(concrete *PathNode, pattern *PatternNode) bool {
	if concrete == nil && pattern == nil {
		return true
	}
	if concrete == nil || pattern == nil {
		return false
	}
	if pattern.DotStar() || pattern.BracketStar() {
		return true
	}
	patternKey, patternIsBracket := (*PathNode)(pattern).BracketString()
	concreteKey, concreteIsBracket := concrete.BracketString()
	if patternIsBracket && concreteIsBracket && strings.Contains(patternKey, "*") {
		return matchDotSeparatedGlob(patternKey, concreteKey)
	}
	return nodesEqual(concrete, (*PathNode)(pattern))
}

// matchDotSeparatedGlob matches keys split on '.'. Each '*' consumes exactly one
// segment unless it is the last pattern segment, in which case it absorbs the
// remaining segments after the preceding '.'. That suffix must be present (a
// key ending in '.' has an empty final segment and still matches), so the key
// needs at least one segment beyond the '*'s position.
func matchDotSeparatedGlob(pattern, key string) bool {
	patternParts := strings.Split(pattern, ".")
	keyParts := strings.Split(key, ".")
	for i, p := range patternParts {
		if p == "*" && i == len(patternParts)-1 {
			return i < len(keyParts) // trailing '*' absorbs a non-empty suffix
		}
		if i >= len(keyParts) {
			return false // pattern still has segments, key ran out
		}
		if p != "*" && p != keyParts[i] {
			return false
		}
	}
	// Pattern exhausted with no trailing '*': the key must be too.
	return len(patternParts) == len(keyParts)
}

// MarshalYAML implements yaml.Marshaler for PathNode.
func (p *PathNode) MarshalYAML() (any, error) {
	return p.String(), nil
}

// UnmarshalYAML implements yaml.Unmarshaler for PathNode.
// Note: wildcards are not allowed in PathNode; use PatternNode for paths with wildcards.
func (p *PathNode) UnmarshalYAML(unmarshal func(any) error) error {
	var s string
	if err := unmarshal(&s); err != nil {
		return err
	}
	parsed, err := parse(s, false)
	if err != nil {
		return err
	}
	if parsed == nil {
		return nil
	}
	*p = *(*PathNode)(parsed)
	return nil
}

// MarshalYAML implements yaml.Marshaler for PatternNode.
func (p *PatternNode) MarshalYAML() (any, error) {
	return p.String(), nil
}

// UnmarshalYAML implements yaml.Unmarshaler for PatternNode.
// Wildcards (.* and [*]) are allowed.
func (p *PatternNode) UnmarshalYAML(unmarshal func(any) error) error {
	var s string
	if err := unmarshal(&s); err != nil {
		return err
	}
	parsed, err := parse(s, true)
	if err != nil {
		return err
	}
	if parsed == nil {
		return nil
	}
	*p = *parsed
	return nil
}

// KeyAt returns the string key of the i-th component of the path, or "" if it is not a key.
func (p *PathNode) KeyAt(i int) string {
	nodes := p.AsSlice()
	if i < 0 || i >= len(nodes) {
		return ""
	}
	k, _ := nodes[i].StringKey()
	return k
}
