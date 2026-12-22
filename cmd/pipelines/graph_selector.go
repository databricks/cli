package pipelines

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/databricks/cli/libs/shellquote"
)

// graphSelector is the SELECTOR argument of pipelines graph: a dataset name
// with dbt-style graph operators. The name syntax follows the selections of
// pipeline updates: Spark SQL identifiers, and a "+" before or after the name
// is an operator. A depth before the leading "+" or after the trailing "+"
// limits the levels walked.
type graphSelector struct {
	name datasetName

	upstream bool
	// Levels upstream; 0 means all.
	upstreamDepth int

	downstream bool
	// Levels downstream; 0 means all.
	downstreamDepth int

	// The operators as written, such as "2+" and "+", for error hints.
	leadingOperator, trailingOperator string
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

// walks returns the graph walks the operators select. A name without
// operators shows both directions, all levels.
func (s graphSelector) walks() []graphWalk {
	if !s.upstream && !s.downstream {
		return []graphWalk{{upstream: true}, {upstream: false}}
	}
	var walks []graphWalk
	if s.upstream {
		walks = append(walks, graphWalk{upstream: true, maxDepth: s.upstreamDepth})
	}
	if s.downstream {
		walks = append(walks, graphWalk{upstream: false, maxDepth: s.downstreamDepth})
	}
	return walks
}

func parseGraphSelector(arg string) (graphSelector, error) {
	var sel graphSelector
	if arg == "" {
		return sel, errors.New("SELECTOR must not be empty")
	}
	if arg == "*" {
		return sel, invalidSelectorError(arg, `"*" is reserved; omit SELECTOR to show the whole pipeline`)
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
		sel.leadingOperator, rest = rest[:i+1], rest[i+1:]
	}
	// A trailing "+", or "+" followed by a depth. A "+" inside backticks is
	// always followed by the closing backtick, so it is never matched here.
	if j := len(rest) - countTrailingDigits(rest); j > 0 && rest[j-1] == '+' {
		depth, err := parseSelectorDepth(arg, rest[j:])
		if err != nil {
			return sel, err
		}
		sel.downstream, sel.downstreamDepth = true, depth
		rest, sel.trailingOperator = rest[:j-1], rest[j-1:]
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
				// Only ASCII digits are digits, as in Spark SQL identifiers.
				if !unicode.IsLetter(r) && (r < '0' || r > '9') && r != '_' {
					part, _, _ := strings.Cut(s[start:], ".")
					return nil, reservedCharacterError(arg, r, part)
				}
				i += size
			}
			text := s[start:i]
			if text == "" {
				return nil, invalidSelectorError(arg, "a name part is empty")
			}
			if countLeadingDigits(text) == len(text) {
				return nil, invalidSelectorError(arg, fmt.Sprintf("the name part %s is all digits; quote it in backticks: %s", text, shellquote.BashArg("`"+text+"`")))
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

func reservedCharacterError(arg string, r rune, part string) error {
	quoted := shellquote.BashArg(datasetName{{text: part, quoted: true}}.String())
	switch {
	case r == '@':
		return invalidSelectorError(arg, `"@" is reserved for a future operator`)
	case r == ',':
		return invalidSelectorError(arg, `"," is reserved; name one dataset`)
	case r == '`':
		return invalidSelectorError(arg, "a backtick can only start a name part")
	case unicode.IsSpace(r):
		return invalidSelectorError(arg, "whitespace is reserved; quote the name part in backticks: "+quoted)
	default:
		return invalidSelectorError(arg, fmt.Sprintf("%q is reserved; quote the name part in backticks: %s", string(r), quoted))
	}
}

func invalidSelectorError(arg, reason string) error {
	return fmt.Errorf("invalid SELECTOR %q: %s", arg, reason)
}

// matches reports whether the dataset identifier id is the name, or ends with
// it at a part boundary. Bare parts compare case-insensitively, as Unity
// Catalog names do; quoted parts compare literally. The API returns
// identifiers unquoted, so a quoted part with a dot spans several of their
// parts.
func (n datasetName) matches(id string) (exact, partial bool) {
	var want []namePart
	for _, p := range n {
		if !p.quoted {
			want = append(want, p)
			continue
		}
		for piece := range strings.SplitSeq(p.text, ".") {
			want = append(want, namePart{text: piece, quoted: true})
		}
	}
	got := strings.Split(id, ".")
	offset := len(got) - len(want)
	if offset < 0 {
		return false, false
	}
	for i, p := range want {
		g := got[offset+i]
		if p.quoted && g != p.text || !p.quoted && !strings.EqualFold(g, p.text) {
			return false, false
		}
	}
	return offset == 0, offset > 0
}

// quotedAlternative is a name to suggest when the selector names no dataset
// but its operators may belong to the name, as in a dataset named "+orders".
type quotedAlternative struct {
	name datasetName
	// What to type to select it.
	selector string
}

func (s graphSelector) quotedAlternatives() []quotedAlternative {
	var alternatives []quotedAlternative
	if s.leadingOperator != "" && s.trailingOperator != "" {
		alternatives = append(alternatives, s.withOperatorsInName(s.leadingOperator, s.trailingOperator))
	}
	if s.leadingOperator != "" {
		alternatives = append(alternatives, s.withOperatorsInName(s.leadingOperator, ""))
	}
	if s.trailingOperator != "" {
		alternatives = append(alternatives, s.withOperatorsInName("", s.trailingOperator))
	}
	return alternatives
}

// withOperatorsInName moves the leading and trailing operator text into the
// first and last name parts, which then need backticks.
func (s graphSelector) withOperatorsInName(leading, trailing string) quotedAlternative {
	name := slices.Clone(s.name)
	if leading != "" {
		name[0] = namePart{text: leading + name[0].text, quoted: true}
	}
	if trailing != "" {
		last := len(name) - 1
		name[last] = namePart{text: name[last].text + trailing, quoted: true}
	}
	selector := strings.TrimSuffix(s.leadingOperator, leading) + name.String() + strings.TrimPrefix(s.trailingOperator, trailing)
	return quotedAlternative{name: name, selector: selector}
}
