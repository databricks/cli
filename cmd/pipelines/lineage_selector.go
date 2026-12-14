package pipelines

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// lineageSelector is a DATASET argument of pipelines lineage: a dataset name
// with dbt-style graph operators. The name syntax follows the selections of
// pipeline updates: Spark SQL identifiers, and a "+" before or after the name
// is an operator. A depth before the leading "+" or after the trailing "+"
// limits the levels walked.
type lineageSelector struct {
	name datasetName

	upstream bool
	// Levels upstream; 0 means all.
	upstreamDepth int

	downstream bool
	// Levels downstream; 0 means all.
	downstreamDepth int
}

// datasetName is a name of one to three parts, such as main.sales.orders.
type datasetName []namePart

type namePart struct {
	text string
	// Quoted parts were written in backticks and compare literally.
	quoted bool
}

// maxNameParts allows catalog.schema.table.
const maxNameParts = 3

// String writes the name back in the selector syntax.
func (n datasetName) String() string {
	parts := make([]string, len(n))
	for i, p := range n {
		parts[i] = p.text
		if p.quoted {
			parts[i] = "`" + strings.ReplaceAll(p.text, "`", "``") + "`"
		}
	}
	return strings.Join(parts, ".")
}

// walks returns the lineage walks the operators select. A name without
// operators shows both directions, all levels.
func (s lineageSelector) walks() []lineageWalk {
	if !s.upstream && !s.downstream {
		return []lineageWalk{{upstream: true}, {upstream: false}}
	}
	var walks []lineageWalk
	if s.upstream {
		walks = append(walks, lineageWalk{upstream: true, maxDepth: s.upstreamDepth})
	}
	if s.downstream {
		walks = append(walks, lineageWalk{upstream: false, maxDepth: s.downstreamDepth})
	}
	return walks
}

func (s lineageSelector) hasOperators() bool {
	return s.upstream || s.downstream
}

func parseLineageSelector(arg string) (lineageSelector, error) {
	var sel lineageSelector
	if arg == "" {
		return sel, errors.New("DATASET must not be empty")
	}
	if arg == "*" {
		return sel, invalidSelectorError(arg, `"*" is reserved; omit DATASET to show the whole pipeline`)
	}

	rest := arg
	// A leading "+", or a depth followed by "+". A bare part is never all
	// digits, so digits followed by "+" can only be a depth.
	if i := countLeadingDigits(rest); i < len(rest) && rest[i] == '+' {
		depth, err := parseSelectorDepth(arg, rest[:i])
		if err != nil {
			return sel, err
		}
		sel.upstream, sel.upstreamDepth = true, depth
		rest = rest[i+1:]
	}
	// A trailing "+", or "+" followed by a depth. A "+" inside backticks is
	// always followed by the closing backtick, so it is never matched here.
	if j := len(rest) - countTrailingDigits(rest); j > 0 && rest[j-1] == '+' {
		depth, err := parseSelectorDepth(arg, rest[j:])
		if err != nil {
			return sel, err
		}
		sel.downstream, sel.downstreamDepth = true, depth
		rest = rest[:j-1]
	}

	name, err := parseDatasetName(arg, rest)
	if err != nil {
		return sel, err
	}
	sel.name = name
	return sel, nil
}

func countLeadingDigits(s string) int {
	i := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	return i
}

func countTrailingDigits(s string) int {
	i := 0
	for i < len(s) && s[len(s)-1-i] >= '0' && s[len(s)-1-i] <= '9' {
		i++
	}
	return i
}

func parseSelectorDepth(arg, digits string) (int, error) {
	if digits == "" {
		return 0, nil
	}
	depth, err := strconv.Atoi(digits)
	if err != nil || depth <= 0 || depth > math.MaxInt32 {
		return 0, invalidSelectorError(arg, fmt.Sprintf("the depth %s must be a positive integer", digits))
	}
	return depth, nil
}

func parseDatasetName(arg, s string) (datasetName, error) {
	if s == "" {
		return nil, invalidSelectorError(arg, "a dataset name is missing")
	}
	var name datasetName
	i := 0
	for {
		var part namePart
		if s[i] == '`' {
			text, next, err := parseQuotedPart(arg, s, i)
			if err != nil {
				return nil, err
			}
			part, i = namePart{text: text, quoted: true}, next
		} else {
			start := i
			for i < len(s) && s[i] != '.' {
				r, size := utf8.DecodeRuneInString(s[i:])
				if !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '_' {
					return nil, reservedCharacterError(arg, r)
				}
				i += size
			}
			text := s[start:i]
			if text == "" {
				return nil, invalidSelectorError(arg, "a name part is empty")
			}
			if countLeadingDigits(text) == len(text) {
				return nil, invalidSelectorError(arg, fmt.Sprintf("the name part %s is all digits; quote it in backticks: `%s`", text, text))
			}
			part = namePart{text: text}
		}
		name = append(name, part)

		if i == len(s) {
			break
		}
		if s[i] != '.' {
			return nil, invalidSelectorError(arg, fmt.Sprintf("expected \".\" after the quoted part %s", name[len(name)-1:]))
		}
		i++
		if i == len(s) {
			return nil, invalidSelectorError(arg, "a name part is empty")
		}
	}
	if len(name) > maxNameParts {
		return nil, invalidSelectorError(arg, "a name has at most 3 parts: table, schema.table or catalog.schema.table")
	}
	return name, nil
}

// parseQuotedPart reads the backtick-quoted part that starts at s[start] and
// returns its text and the index after the closing backtick. A doubled
// backtick stands for one backtick.
func parseQuotedPart(arg, s string, start int) (string, int, error) {
	var text strings.Builder
	for i := start + 1; i < len(s); i++ {
		if s[i] != '`' {
			text.WriteByte(s[i])
			continue
		}
		if i+1 < len(s) && s[i+1] == '`' {
			text.WriteByte('`')
			i++
			continue
		}
		if text.Len() == 0 {
			return "", 0, invalidSelectorError(arg, "a quoted name part is empty")
		}
		return text.String(), i + 1, nil
	}
	return "", 0, invalidSelectorError(arg, "a backtick is not closed")
}

func reservedCharacterError(arg string, r rune) error {
	switch {
	case r == '@':
		return invalidSelectorError(arg, `"@" is reserved for a future operator`)
	case r == ',':
		return invalidSelectorError(arg, `"," is reserved; name one dataset`)
	case r == '`':
		return invalidSelectorError(arg, "a backtick can only start a name part")
	case unicode.IsSpace(r):
		return invalidSelectorError(arg, "whitespace is reserved; quote a name part that contains it in backticks, for example `my table`")
	default:
		return invalidSelectorError(arg, fmt.Sprintf("%q is reserved; quote a name part that contains it in backticks, for example `my-table`", string(r)))
	}
}

func invalidSelectorError(arg, reason string) error {
	return fmt.Errorf("invalid DATASET %q: %s", arg, reason)
}

// matches reports whether the dataset identifier id is the name, or ends with
// it at a part boundary. Bare parts compare case-insensitively, as Unity
// Catalog names do; quoted parts compare literally.
func (n datasetName) matches(id string) (exact, partial bool) {
	joined := len(n) - 1
	for _, p := range n {
		joined += len(p.text)
	}
	if len(id) < joined {
		return false, false
	}
	offset := len(id) - joined
	if offset > 0 && id[offset-1] != '.' {
		return false, false
	}
	for i, p := range n {
		if i > 0 {
			if id[offset] != '.' {
				return false, false
			}
			offset++
		}
		segment := id[offset : offset+len(p.text)]
		if p.quoted && segment != p.text || !p.quoted && !strings.EqualFold(segment, p.text) {
			return false, false
		}
		offset += len(p.text)
	}
	return len(id) == joined, len(id) > joined
}
