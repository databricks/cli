package metricview

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/databricks/cli/libs/yamlutil"
	"go.yaml.in/yaml/v4"
)

// A metric view definition is handled as an untyped YAML tree rather than
// decoded into a struct, so that any version and any field, including ones
// this package does not know about, round-trips without loss. The only fields
// that get special treatment are the ones whose values the backend rewrites
// when it stores a definition; Equal applies those rewrites to
// both sides before comparing.

const (
	nullTag  = "!!null"
	boolTag  = "!!bool"
	strTag   = "!!str"
	intTag   = "!!int"
	floatTag = "!!float"
	mergeTag = "!!merge"

	// asciiSpace is the whitespace the backend trims; other whitespace, such
	// as U+00A0, is kept.
	asciiSpace = " \t\n\v\f\r"

	// maxTreeNodes bounds the size of a definition after alias expansion, so
	// that a small document whose anchors each alias the previous one several
	// times cannot exhaust memory.
	maxTreeNodes = 1 << 20
)

// parseYAMLDocument parses raw as exactly one YAML document and returns the
// document node and its root mapping.
func parseYAMLDocument(raw string) (*yaml.Node, *yaml.Node, error) {
	if !utf8.ValidString(raw) {
		return nil, nil, errors.New("metric view definition is not valid UTF-8")
	}
	// Normalize CRLF before decoding: go-yaml v4 leaves '\r' on HeadComment
	// and emits an extra blank line after each comment on re-encode.
	raw = strings.ReplaceAll(raw, "\r\n", "\n")
	dec := yaml.NewDecoder(strings.NewReader(raw))
	var doc yaml.Node
	if err := dec.Decode(&doc); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, nil, errors.New("metric view definition is empty")
		}
		return nil, nil, fmt.Errorf("parse metric view definition: %w", err)
	}
	var extra yaml.Node
	switch err := dec.Decode(&extra); {
	case errors.Is(err, io.EOF):
	case err != nil:
		return nil, nil, fmt.Errorf("parse metric view definition: %w", err)
	default:
		return nil, nil, errors.New("metric view definition must be a single YAML document")
	}
	root := &doc
	if root.Kind == yaml.DocumentNode && len(root.Content) > 0 {
		root = root.Content[0]
	}
	root = resolveAlias(root)
	if root.Kind == yaml.DocumentNode || isNullNode(root) {
		return nil, nil, errors.New("metric view definition is empty")
	}
	if root.Kind != yaml.MappingNode {
		return nil, nil, fmt.Errorf("line %d: metric view definition must be a mapping", root.Line)
	}
	return &doc, root, nil
}

func resolveAlias(node *yaml.Node) *yaml.Node {
	for node.Kind == yaml.AliasNode {
		node = node.Alias
	}
	return node
}

func isNullNode(node *yaml.Node) bool {
	return node.Kind == yaml.ScalarNode && node.ShortTag() == nullTag
}

// mappingIndex returns the index of the value of key in mapping, or -1.
func mappingIndex(mapping *yaml.Node, key string) int {
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		if resolveAlias(mapping.Content[i]).Value == key {
			return i + 1
		}
	}
	return -1
}

// mappingValue returns the value of key in mapping with aliases resolved, or
// nil when mapping is not a mapping or lacks the key.
func mappingValue(mapping *yaml.Node, key string) *yaml.Node {
	if mapping == nil || mapping.Kind != yaml.MappingNode {
		return nil
	}
	if i := mappingIndex(mapping, key); i >= 0 {
		return resolveAlias(mapping.Content[i])
	}
	return nil
}

// sequenceItems returns the items of a sequence with aliases resolved, or nil
// when node is not a sequence.
func sequenceItems(node *yaml.Node) []*yaml.Node {
	if node == nil || node.Kind != yaml.SequenceNode {
		return nil
	}
	items := make([]*yaml.Node, len(node.Content))
	for i, item := range node.Content {
		items[i] = resolveAlias(item)
	}
	return items
}

// parseBool returns the value of a boolean scalar.
func parseBool(node *yaml.Node) (bool, bool) {
	var b bool
	if err := node.Decode(&b); err != nil {
		return false, false
	}
	return b, true
}

// Validate checks that raw is a metric view definition that can
// be deployed: a single YAML document in UTF-8 holding a mapping, without
// duplicate keys, merge keys, or cyclic aliases at any depth, and no larger
// than parseTree accepts after alias expansion. It does not check keys or
// versions, which the backend validates, so that definitions using fields
// this package does not know about are accepted. It rejects "fields" next to
// its alias "dimensions", and materialization.dry_run, which only temporary
// metric views support.
func Validate(raw string) error {
	_, root, err := parseYAMLDocument(raw)
	if err != nil {
		return err
	}
	return validateDefinition(root)
}

func validateDefinition(root *yaml.Node) error {
	if err := checkTree(root); err != nil {
		return err
	}
	if err := checkColumnListKeys(root); err != nil {
		return err
	}
	materialization := mappingValue(root, "materialization")
	for _, mv := range sequenceItems(mappingValue(materialization, "materialized_views")) {
		if err := checkColumnListKeys(mv); err != nil {
			return err
		}
	}
	if dryRun := mappingValue(materialization, "dry_run"); dryRun != nil && isTrue(dryRun) {
		return errors.New("materialization.dry_run is supported only for temporary metric views")
	}
	return nil
}

// isTrue reports whether node is a boolean or string scalar that the backend
// reads as true.
func isTrue(node *yaml.Node) bool {
	tag := node.ShortTag()
	return node.Kind == yaml.ScalarNode && (tag == boolTag || tag == strTag) && strings.EqualFold(node.Value, "true")
}

// checkColumnListKeys rejects a mapping that sets both "fields" and its alias
// "dimensions", of which the backend would read only one.
func checkColumnListKeys(mapping *yaml.Node) error {
	if mapping == nil || mapping.Kind != yaml.MappingNode {
		return nil
	}
	i := mappingIndex(mapping, "fields")
	if i < 0 || mappingIndex(mapping, "dimensions") < 0 {
		return nil
	}
	return fmt.Errorf("line %d: \"fields\" and \"dimensions\" cannot both be set", mapping.Content[i-1].Line)
}

var errTreeTooLarge = errors.New("metric view definition is too large after alias expansion")

// checkTree checks the structure of a definition at any depth: scalar mapping
// keys without duplicates or merge keys, no cyclic aliases, and at most
// maxTreeNodes nodes after alias expansion. Validate and
// parseTree both call it, so that they accept the same definitions.
func checkTree(root *yaml.Node) error {
	c := yamlChecker{
		active: map[*yaml.Node]bool{},
		size:   map[*yaml.Node]int{},
	}
	size, err := c.check(root)
	if err != nil {
		return err
	}
	if size > maxTreeNodes {
		return errTreeTooLarge
	}
	return nil
}

// yamlChecker walks a YAML tree once per node, following aliases.
type yamlChecker struct {
	// active holds the collections on the current path; an alias to one of
	// them is a cycle.
	active map[*yaml.Node]bool
	// size holds the expanded size of each node already checked, capped at
	// maxTreeNodes+1, so that a node shared by many aliases is checked once.
	size map[*yaml.Node]int
}

// check returns the number of nodes that node expands to: one for the node,
// plus the expansion of its alias target, or of the values or items it holds.
// Mapping keys are not counted, because they are not expanded.
func (c *yamlChecker) check(node *yaml.Node) (int, error) {
	if node.Kind == yaml.AliasNode {
		if c.active[node.Alias] {
			return 0, fmt.Errorf("line %d: cyclic alias %q", node.Line, node.Value)
		}
		n, err := c.check(node.Alias)
		if err != nil {
			return 0, err
		}
		return capTreeSize(1 + n), nil
	}
	if n, ok := c.size[node]; ok {
		return n, nil
	}
	c.active[node] = true
	defer delete(c.active, node)
	total := 1
	var children []*yaml.Node
	if node.Kind == yaml.MappingNode {
		seen := map[string]bool{}
		for i := 0; i+1 < len(node.Content); i += 2 {
			if err := checkKey(resolveAlias(node.Content[i]), seen); err != nil {
				return 0, err
			}
			children = append(children, node.Content[i+1])
		}
	} else {
		children = node.Content
	}
	for _, child := range children {
		n, err := c.check(child)
		if err != nil {
			return 0, err
		}
		total = capTreeSize(total + n)
	}
	c.size[node] = total
	return total, nil
}

func capTreeSize(n int) int {
	return min(n, maxTreeNodes+1)
}

// checkKey rejects a mapping key that the backend would read differently from
// how the untyped tree reads it.
func checkKey(key *yaml.Node, seen map[string]bool) error {
	switch {
	case key.Kind != yaml.ScalarNode:
		return fmt.Errorf("line %d: mapping keys must be scalars", key.Line)
	case key.ShortTag() == mergeTag:
		return fmt.Errorf("line %d: merge keys are not supported", key.Line)
	}
	id := keyIdentity(key)
	if seen[id] {
		return fmt.Errorf("line %d: duplicate key %q", key.Line, key.Value)
	}
	seen[id] = true
	return nil
}

// keyIdentity returns the name that a scalar mapping key stands for. Spellings
// of the same null or boolean, such as ~ and null or True and true, name the
// same key, and so does a string with the same text, because the backend
// reads every key as a field name.
func keyIdentity(key *yaml.Node) string {
	switch key.ShortTag() {
	case nullTag:
		return "null"
	case boolTag:
		if b, ok := parseBool(key); ok {
			return strconv.FormatBool(b)
		}
	}
	return key.Value
}

// The scalar types of a definition tree. A scalar keeps its YAML type, so that
// true and "true", or 1.1 and "1.1", are different values, except where
// normalizeTree coerces them on a field whose type the backend knows.
type (
	yamlNull   struct{}
	yamlBool   bool
	yamlString string
	// yamlNumber is an integer or a float, spelled as written.
	yamlNumber string
	// yamlTagged is a scalar of any other type, such as a timestamp or a value
	// with a custom tag.
	yamlTagged struct {
		tag   string
		value string
	}
)

// parseTree parses raw into an untyped tree of map[string]any, []any, and the
// scalar types above, with aliases expanded.
func parseTree(raw string) (map[string]any, error) {
	_, root, err := parseYAMLDocument(raw)
	if err != nil {
		return nil, err
	}
	if err := checkTree(root); err != nil {
		return nil, err
	}
	tree, err := buildTree(root)
	if err != nil {
		return nil, err
	}
	return tree.(map[string]any), nil
}

// buildTree builds the tree of a node that checkTree accepted.
func buildTree(node *yaml.Node) (any, error) {
	node = resolveAlias(node)
	switch node.Kind {
	case yaml.MappingNode:
		out := make(map[string]any, len(node.Content)/2)
		for i := 0; i+1 < len(node.Content); i += 2 {
			value, err := buildTree(node.Content[i+1])
			if err != nil {
				return nil, err
			}
			out[keyIdentity(resolveAlias(node.Content[i]))] = value
		}
		return out, nil
	case yaml.SequenceNode:
		out := make([]any, 0, len(node.Content))
		for _, item := range node.Content {
			value, err := buildTree(item)
			if err != nil {
				return nil, err
			}
			out = append(out, value)
		}
		return out, nil
	case yaml.ScalarNode:
		return scalarValue(node)
	default:
		return nil, fmt.Errorf("line %d: unexpected YAML node", node.Line)
	}
}

func scalarValue(node *yaml.Node) (any, error) {
	switch tag := node.ShortTag(); tag {
	case nullTag:
		return yamlNull{}, nil
	case boolTag:
		b, ok := parseBool(node)
		if !ok {
			return nil, fmt.Errorf("line %d: invalid boolean %q", node.Line, node.Value)
		}
		return yamlBool(b), nil
	case intTag, floatTag:
		return yamlNumber(node.Value), nil
	case strTag:
		return yamlString(node.Value), nil
	default:
		return yamlTagged{
			tag:   tag,
			value: node.Value,
		}, nil
	}
}

// treeText returns the text of a string or number in a definition tree.
func treeText(v any) (string, bool) {
	switch v := v.(type) {
	case yamlString:
		return string(v), true
	case yamlNumber:
		return string(v), true
	default:
		return "", false
	}
}

// copyWithoutAnchors returns a deep copy of node without its anchors. Aliases
// in it keep pointing at their targets.
func copyWithoutAnchors(node *yaml.Node) *yaml.Node {
	c := *node
	c.Anchor = ""
	if node.Content != nil {
		c.Content = make([]*yaml.Node, len(node.Content))
		for i, child := range node.Content {
			c.Content[i] = copyWithoutAnchors(child)
		}
	}
	return &c
}

// inlineAliasesTo replaces every alias of target under node with a copy of
// target, so that target can be removed or changed without leaving an alias
// dangling or changing what the alias stands for.
func inlineAliasesTo(node, target *yaml.Node) {
	if target.Anchor == "" {
		return
	}
	for i, child := range node.Content {
		if child.Kind == yaml.AliasNode && child.Alias == target {
			node.Content[i] = copyWithoutAnchors(target)
			continue
		}
		inlineAliasesTo(child, target)
	}
}

// ownNode returns parent.Content[i] in a form that can be changed without
// changing any other part of the document: an alias is replaced with a copy
// of its target, and the aliases of an anchored node with copies of it.
func ownNode(doc, parent *yaml.Node, i int) *yaml.Node {
	node := parent.Content[i]
	if node.Kind == yaml.AliasNode {
		node = copyWithoutAnchors(resolveAlias(node))
		parent.Content[i] = node
		return node
	}
	inlineAliasesTo(doc, node)
	return node
}

// ExtractTopLevelComment returns the top-level comment of a metric view
// definition and the definition without it, so that the comment can be set
// in the view header instead. hasComment reports whether the key is present;
// a null comment is present and empty. When the key is absent, stripped is raw
// unchanged; otherwise it is raw re-encoded with every other key, value, and
// YAML comment kept. The definition must pass Validate.
func ExtractTopLevelComment(raw string) (comment string, hasComment bool, stripped string, err error) {
	doc, root, err := parseYAMLDocument(raw)
	if err != nil {
		return "", false, "", err
	}
	if err := validateDefinition(root); err != nil {
		return "", false, "", err
	}
	i := mappingIndex(root, "comment")
	if i < 0 {
		return "", false, raw, nil
	}
	key, value := root.Content[i-1], root.Content[i]
	switch resolved := resolveAlias(value); {
	case isNullNode(resolved):
	case resolved.Kind == yaml.ScalarNode && resolved.ShortTag() == strTag:
		comment = resolved.Value
	default:
		return "", false, "", fmt.Errorf("line %d: comment must be a string", resolved.Line)
	}
	inlineAliasesTo(doc, key)
	inlineAliasesTo(doc, value)
	// A comment above the first key belongs to the document, so it stays when
	// that key goes.
	if i == 1 && len(root.Content) > 2 {
		next := root.Content[2]
		next.HeadComment = joinYAMLComments(key.HeadComment, next.HeadComment)
	}
	root.Content = slices.Delete(root.Content, i-1, i+1)
	var buf bytes.Buffer
	if err := yamlutil.Encode(&buf, doc); err != nil {
		return "", false, "", err
	}
	return comment, true, buf.String(), nil
}

func joinYAMLComments(a, b string) string {
	if a == "" || b == "" {
		return a + b
	}
	return a + "\n" + b
}

// Version returns the top-level version of a metric view definition,
// spelled as written, so that an unquoted 1.0 is "1.0". It returns "" when the
// definition does not parse or has no scalar version, such as a null one.
func Version(raw string) string {
	_, root, err := parseYAMLDocument(raw)
	if err != nil {
		return ""
	}
	return rootVersion(root)
}

func rootVersion(root *yaml.Node) string {
	version := mappingValue(root, "version")
	if version == nil || version.Kind != yaml.ScalarNode || isNullNode(version) {
		return ""
	}
	return strings.TrimSpace(version.Value)
}

// supportsColumnComments reports whether a definition version accepts column
// comments, which versions below 1.1 reject.
func supportsColumnComments(version string) bool {
	return version != "0.1" && version != "1.0"
}

// columnListKeys are the keys of the column lists in a definition. "fields" is
// an alias of "dimensions".
var columnListKeys = []string{"dimensions", "fields", "measures"}

// namedColumn is a column of a definition tree that has a name.
type namedColumn struct {
	name   string
	column map[string]any
}

// namedColumns returns the named columns of a definition tree.
func namedColumns(tree map[string]any) []namedColumn {
	var out []namedColumn
	for _, key := range columnListKeys {
		for _, column := range listMaps(tree[key]) {
			if name, ok := treeText(column["name"]); ok {
				out = append(out, namedColumn{
					name:   name,
					column: column,
				})
			}
		}
	}
	return out
}

// columnKey normalizes a column name the same way Equal does: case-insensitive
// and without trailing ASCII whitespace, which the backend strips.
func columnKey(name string) string {
	return strings.ToLower(trimTrailing(name))
}

// RemovedColumnComments returns the sorted names of the named columns that
// have a comment in remoteYAML and none in desiredYAML. Column names are
// matched case-insensitively without trailing ASCII whitespace, and the names
// returned are spelled as in desiredYAML. Columns that desiredYAML drops are
// left out, because their comments go with them. It returns nil when either
// definition does not parse or desiredYAML uses a version that does not accept
// column comments.
func RemovedColumnComments(remoteYAML, desiredYAML string) []string {
	remote, err := parseTree(remoteYAML)
	if err != nil {
		return nil
	}
	desired, err := parseTree(desiredYAML)
	if err != nil {
		return nil
	}
	if version, _ := treeText(desired["version"]); !supportsColumnComments(strings.TrimSpace(version)) {
		return nil
	}
	commented := map[string]bool{}
	for _, c := range namedColumns(remote) {
		if comment, _ := treeText(c.column["comment"]); comment != "" {
			commented[columnKey(c.name)] = true
		}
	}
	var names []string
	for _, c := range namedColumns(desired) {
		if comment, _ := treeText(c.column["comment"]); comment != "" {
			continue
		}
		key := columnKey(c.name)
		if commented[key] {
			names = append(names, c.name)
			// Report each column once.
			delete(commented, key)
		}
	}
	slices.Sort(names)
	return names
}

// EncodeForDollarQuote renders a metric view definition as $$-quoted SQL
// text. Dollar-quoted text has no escapes, so a "$$" in the YAML would end it
// early. Every scalar that holds a "$" is double-quoted instead, and each "$"
// in it is written as the YAML escape \u0024, which the backend decodes when
// it parses the YAML. A "$" in a YAML comment is written as the text \u0024.
// Anchors and tags are kept as written, and rejected when they hold "$$".
// The structure and every key are kept.
func EncodeForDollarQuote(raw string) (string, error) {
	doc, _, err := parseYAMLDocument(raw)
	if err != nil {
		return "", err
	}
	return encodeDollarQuoted(doc)
}

func encodeDollarQuoted(doc *yaml.Node) (string, error) {
	if err := checkDollarQuotable(doc); err != nil {
		return "", err
	}
	// Each "$" in a scalar is encoded as a placeholder that occurs nowhere
	// else in the document, and the placeholder then replaced with the
	// escape, which the encoder would otherwise escape in turn.
	placeholder, err := dollarPlaceholder(doc)
	if err != nil {
		return "", err
	}
	escapeDollars(doc, placeholder)
	var buf bytes.Buffer
	if err := yamlutil.Encode(&buf, doc); err != nil {
		return "", err
	}
	return "$$\n" + strings.ReplaceAll(buf.String(), placeholder, `\u0024`) + "$$", nil
}

// walkYAML calls f for node and every node it holds. Alias nodes hold no
// nodes, so a cyclic alias does not recurse.
func walkYAML(node *yaml.Node, f func(*yaml.Node) error) error {
	if err := f(node); err != nil {
		return err
	}
	for _, child := range node.Content {
		if err := walkYAML(child, f); err != nil {
			return err
		}
	}
	return nil
}

// checkDollarQuotable rejects anchors and tags that hold "$$", which have no
// escapes and would end the dollar-quoted text.
func checkDollarQuotable(doc *yaml.Node) error {
	return walkYAML(doc, func(node *yaml.Node) error {
		switch {
		case strings.Contains(node.Anchor, "$$"):
			return fmt.Errorf("line %d: anchor %q must not contain \"$$\"", node.Line, node.Anchor)
		case strings.Contains(node.Tag, "$$"):
			return fmt.Errorf("line %d: tag %q must not contain \"$$\"", node.Line, node.Tag)
		}
		return nil
	})
}

// dollarPlaceholder returns a private-use character that no value, key, tag,
// anchor, or comment of the document holds. The encoder writes it as is.
func dollarPlaceholder(doc *yaml.Node) (string, error) {
	used := map[rune]bool{}
	_ = walkYAML(doc, func(node *yaml.Node) error {
		for _, s := range []string{node.Value, node.Tag, node.Anchor, node.HeadComment, node.LineComment, node.FootComment} {
			for _, r := range s {
				used[r] = true
			}
		}
		return nil
	})
	for r := rune(0xE000); r <= 0xEFFF; r++ {
		if !used[r] {
			return string(r), nil
		}
	}
	return "", errors.New("metric view definition uses every private-use character")
}

// escapeDollars double-quotes every scalar that holds a "$", because YAML
// decodes escapes only in double-quoted scalars, and replaces each "$" in it
// with placeholder. It writes each "$" in a comment as the text \u0024.
func escapeDollars(doc *yaml.Node, placeholder string) {
	_ = walkYAML(doc, func(node *yaml.Node) error {
		if node.Kind == yaml.ScalarNode && strings.Contains(node.Value, "$") {
			node.Value = strings.ReplaceAll(node.Value, "$", placeholder)
			node.Style = node.Style&yaml.TaggedStyle | yaml.DoubleQuotedStyle
		}
		for _, comment := range []*string{&node.HeadComment, &node.LineComment, &node.FootComment} {
			*comment = strings.ReplaceAll(*comment, "$", `\u0024`)
		}
		return nil
	})
}

// WithEmptyColumnComments returns raw with an explicit empty comment on each
// named column whose name is in columns, matched case-insensitively, because
// ALTER VIEW keeps a column's comment when the new definition omits it. It
// returns raw unchanged when columns is empty or the definition uses a version
// that does not accept column comments. The definition must pass Validate.
func WithEmptyColumnComments(raw string, columns []string) (string, error) {
	doc, root, err := parseYAMLDocument(raw)
	if err != nil {
		return "", err
	}
	if len(columns) == 0 || !supportsColumnComments(rootVersion(root)) {
		return raw, nil
	}
	setEmptyColumnComments(doc, root, columns)
	var buf bytes.Buffer
	if err := yamlutil.Encode(&buf, doc); err != nil {
		return "", err
	}
	return buf.String(), nil
}

// setEmptyColumnComments sets an explicit empty comment on each named column
// of the definition whose name is in columns, matched case-insensitively. A
// column or list shared through an alias is copied first, so that the change
// applies only where the definition lists the column.
func setEmptyColumnComments(doc, root *yaml.Node, columns []string) {
	clear := map[string]bool{}
	for _, name := range columns {
		clear[columnKey(name)] = true
	}
	for _, key := range columnListKeys {
		i := mappingIndex(root, key)
		if i < 0 || resolveAlias(root.Content[i]).Kind != yaml.SequenceNode {
			continue
		}
		list := ownNode(doc, root, i)
		for j, item := range list.Content {
			name := mappingValue(resolveAlias(item), "name")
			if name == nil || name.Kind != yaml.ScalarNode || !clear[columnKey(name.Value)] {
				continue
			}
			column := ownNode(doc, list, j)
			empty := &yaml.Node{
				Kind:  yaml.ScalarNode,
				Tag:   strTag,
				Style: yaml.DoubleQuotedStyle,
			}
			if k := mappingIndex(column, "comment"); k >= 0 {
				inlineAliasesTo(doc, column.Content[k])
				column.Content[k] = empty
			} else {
				column.Content = append(column.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: strTag, Value: "comment"}, empty)
			}
		}
	}
}

// EqualOptions selects the parts of two definitions that
// Equal ignores, because they are managed outside the YAML.
type EqualOptions struct {
	// IgnoreTopLevelComment ignores the view comment.
	IgnoreTopLevelComment bool
	// IgnoreColumnComments ignores the comments of dimensions and measures.
	IgnoreColumnComments bool
}

// Equal reports whether two metric view definitions are the
// same after applying the rewrites the backend makes when it stores a
// definition, so that a definition compares equal to the view_text that
// DESCRIBE reports for it. Every key is compared, including keys this package
// does not know about, and every scalar with its YAML type. Each rewrite
// applies only to a field the backend knows, where it has the expected type,
// so that unknown fields and other shapes are compared as written.
func Equal(localYAML, remoteYAML string, opts EqualOptions) (bool, error) {
	local, err := parseTree(localYAML)
	if err != nil {
		return false, err
	}
	remote, err := parseTree(remoteYAML)
	if err != nil {
		return false, err
	}
	return equalTree(normalizeTree(local, opts), normalizeTree(remote, opts)), nil
}

// equalTree reports whether two definition trees hold the same values.
func equalTree(a, b any) bool {
	switch a := a.(type) {
	case map[string]any:
		b, ok := b.(map[string]any)
		if !ok || len(a) != len(b) {
			return false
		}
		for key, value := range a {
			other, ok := b[key]
			if !ok || !equalTree(value, other) {
				return false
			}
		}
		return true
	case []any:
		b, ok := b.([]any)
		return ok && slices.EqualFunc(a, b, equalTree)
	case decimalDefault:
		b, ok := b.(decimalDefault)
		return ok && a.equal(b)
	default:
		return a == b
	}
}

// The fields of the definition objects that the backend knows, by object.
// The backend omits a known field that is null, an empty string, or an empty
// list. Its text fields have trailing whitespace trimmed from every line.
var (
	rootTextFields = []string{"source", "filter", "comment"}
	rootFields     = []string{"version", "source", "filter", "comment", "dimensions", "fields", "measures", "joins", "parameters", "materialization"}

	columnTextFields = []string{"name", "expr", "comment", "display_name"}
	columnFields     = []string{"name", "expr", "comment", "display_name", "synonyms", "format", "window"}
	windowFields     = []string{"order", "range", "offset", "semiadditive"}
	formatFields     = []string{"type", "currency_code", "abbreviation", "date_format", "time_format", "mappings"}

	joinTextFields = []string{"name", "source", "on"}
	joinFields     = []string{"name", "source", "on", "using", "cardinality", "rely", "joins"}

	// The default of a parameter is kept when it is null, which is a value.
	parameterFields = []string{"name", "data_type"}

	materializationFields           = []string{"schedule", "mode", "materialized_views"}
	materializedViewTextFields      = []string{"name", "replace_where"}
	materializedViewFields          = []string{"name", "type", "dimensions", "fields", "measures", "refresh_policy", "cluster_by", "replace_where", "parameters"}
	materializedViewParameterFields = []string{"name", "values"}
)

// normalizeTree rewrites a definition tree in place into the form the backend
// stores. The rewrites are:
//
//   - A numeric version is read as text, so that 1.1 is "1.1".
//   - Trailing ASCII whitespace is trimmed from every line of the text
//     fields, and a number in one is read as text. Parameter names are kept
//     verbatim.
//   - Known fields holding null, an empty string, or an empty list are
//     dropped. Parameter defaults and format mapping values are kept, because
//     null is a value there.
//   - Enums are trimmed and lowercased, currency codes uppercased, window
//     ranges, offsets, and schedules put in canonical form, an omitted window
//     semiadditive set to "last", and explicit false on dry_run,
//     cluster_by.auto, and rely.at_most_one_match dropped.
//   - "fields" is renamed to "dimensions", at the top level and in
//     materialized views.
//   - A parameter default that is a decimal number is compared by value with
//     one spelled the way the backend writes a floating-point number. Other
//     number and boolean defaults are read as text, as the backend writes
//     them back quoted.
func normalizeTree(tree map[string]any, opts EqualOptions) map[string]any {
	if version, ok := tree["version"].(yamlNumber); ok {
		tree["version"] = yamlString(version)
	}
	if opts.IgnoreTopLevelComment {
		delete(tree, "comment")
	}
	normalizeText(tree, rootTextFields...)
	for _, key := range columnListKeys {
		for _, column := range listMaps(tree[key]) {
			normalizeColumn(column, opts)
		}
	}
	for _, join := range listMaps(tree["joins"]) {
		normalizeJoin(join)
	}
	for _, param := range listMaps(tree["parameters"]) {
		normalizeParameter(param)
	}
	if materialization, ok := tree["materialization"].(map[string]any); ok {
		normalizeMaterialization(materialization)
	}
	dropEmpty(tree, rootFields...)
	renameFields(tree)
	return tree
}

func renameFields(m map[string]any) {
	if fields, ok := m["fields"]; ok {
		if _, ok := m["dimensions"]; !ok {
			m["dimensions"] = fields
			delete(m, "fields")
		}
	}
}

// normalizeText trims trailing whitespace from every line of the text fields
// keys of m, and reads a number in one as text.
func normalizeText(m map[string]any, keys ...string) {
	for _, key := range keys {
		if v, ok := m[key]; ok {
			m[key] = normalizedText(v)
		}
	}
}

// normalizeTextList applies normalizeText to the items of the list under key.
func normalizeTextList(m map[string]any, key string) {
	list, _ := m[key].([]any)
	for i, item := range list {
		list[i] = normalizedText(item)
	}
}

func normalizedText(v any) any {
	switch v := v.(type) {
	case yamlString:
		return yamlString(trimTrailingLines(string(v)))
	case yamlNumber:
		return yamlString(v)
	default:
		return v
	}
}

// dropEmpty drops the fields keys of m that hold null, an empty string, or an
// empty list.
func dropEmpty(m map[string]any, keys ...string) {
	for _, key := range keys {
		v, ok := m[key]
		if !ok {
			continue
		}
		switch v := v.(type) {
		case yamlNull:
			delete(m, key)
		case yamlString:
			if v == "" {
				delete(m, key)
			}
		case []any:
			if len(v) == 0 {
				delete(m, key)
			}
		}
	}
}

// listMaps returns the mapping items of a list.
func listMaps(v any) []map[string]any {
	list, _ := v.([]any)
	var out []map[string]any
	for _, item := range list {
		if m, ok := item.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

// updateString replaces the string value of key in m with f applied to it.
func updateString(m map[string]any, key string, f func(string) string) {
	if s, ok := m[key].(yamlString); ok {
		m[key] = yamlString(f(string(s)))
	}
}

// dropFalse drops an explicit false from a boolean that defaults to false.
func dropFalse(m map[string]any, key string) {
	if m[key] == yamlBool(false) {
		delete(m, key)
	}
}

// dropFalseInObject drops an explicit false from key in the mapping under
// field, and then the mapping itself when that leaves it empty.
func dropFalseInObject(m map[string]any, field, key string) {
	obj, ok := m[field].(map[string]any)
	if !ok {
		return
	}
	dropFalse(obj, key)
	if len(obj) == 0 {
		delete(m, field)
	}
}

func normalizeColumn(column map[string]any, opts EqualOptions) {
	if opts.IgnoreColumnComments {
		delete(column, "comment")
	}
	normalizeText(column, columnTextFields...)
	normalizeTextList(column, "synonyms")
	for _, window := range listMaps(column["window"]) {
		normalizeWindow(window)
	}
	if format, ok := column["format"].(map[string]any); ok {
		normalizeFormat(format)
	}
	dropEmpty(column, columnFields...)
}

func normalizeWindow(window map[string]any) {
	updateString(window, "range", normalizeWindowRange)
	updateString(window, "offset", normalizeWindowOffset)
	updateString(window, "semiadditive", lowerEnum)
	dropEmpty(window, windowFields...)
	if _, ok := window["semiadditive"]; !ok {
		window["semiadditive"] = yamlString("last")
	}
}

func normalizeFormat(format map[string]any) {
	for _, key := range []string{"type", "abbreviation", "date_format", "time_format"} {
		updateString(format, key, lowerEnum)
	}
	updateString(format, "currency_code", func(s string) string {
		return strings.ToUpper(strings.Trim(s, asciiSpace))
	})
	if places, ok := format["decimal_places"].(map[string]any); ok {
		updateString(places, "type", lowerEnum)
	}
	dropEmpty(format, formatFields...)
}

func normalizeJoin(join map[string]any) {
	normalizeText(join, joinTextFields...)
	normalizeTextList(join, "using")
	updateString(join, "cardinality", lowerEnum)
	dropFalseInObject(join, "rely", "at_most_one_match")
	for _, nested := range listMaps(join["joins"]) {
		normalizeJoin(nested)
	}
	dropEmpty(join, joinFields...)
}

func normalizeParameter(param map[string]any) {
	if d, ok := parseDecimalDefault(param["default"]); ok {
		param["default"] = d
	} else if n, ok := param["default"].(yamlNumber); ok {
		param["default"] = yamlString(n)
	} else if b, ok := param["default"].(yamlBool); ok {
		param["default"] = yamlString(strconv.FormatBool(bool(b)))
	}
	dropEmpty(param, parameterFields...)
}

func normalizeMaterialization(m map[string]any) {
	updateString(m, "mode", lowerEnum)
	dropFalse(m, "dry_run")
	updateString(m, "schedule", normalizeSchedule)
	for _, mv := range listMaps(m["materialized_views"]) {
		normalizeText(mv, materializedViewTextFields...)
		updateString(mv, "type", lowerEnum)
		updateString(mv, "refresh_policy", lowerKeywords)
		dropFalseInObject(mv, "cluster_by", "auto")
		for _, param := range listMaps(mv["parameters"]) {
			dropEmpty(param, materializedViewParameterFields...)
		}
		dropEmpty(mv, materializedViewFields...)
		renameFields(mv)
	}
	dropEmpty(m, materializationFields...)
}

// decimalDefault is a parameter default that is a decimal number. Its own type
// keeps it apart from an integer or expression default with the same text, so
// that "10.0" and "10" stay different.
type decimalDefault struct {
	text  string
	value float64
}

// equal reports whether two decimal defaults are the same. The backend reads
// a decimal default as a floating-point number and writes it back in its
// canonical form, so a default matches the canonical form of its value. Two
// spellings that are both not canonical are compared as written, because
// distinct decimals can round to the same floating-point number.
func (d decimalDefault) equal(other decimalDefault) bool {
	if d.text == other.text {
		return true
	}
	if d.value != other.value || math.Signbit(d.value) != math.Signbit(other.value) {
		return false
	}
	return d.isCanonical() || other.isCanonical()
}

// isCanonical reports whether d is spelled as the shortest representation of
// its value, in Go's or Java's form, such as 1e+21 or 100000.0.
func (d decimalDefault) isCanonical() bool {
	return d.text == strconv.FormatFloat(d.value, 'g', -1, 64) || d.text == javaDoubleString(d.value)
}

// javaDoubleString formats f the way Java's Double.toString does: plain
// decimal notation with at least one fractional digit from 10^-3 up to 10^7,
// and computerized scientific notation, such as 1.0E7, outside that range.
func javaDoubleString(f float64) string {
	if f == 0 {
		if math.Signbit(f) {
			return "-0.0"
		}
		return "0.0"
	}
	if abs := math.Abs(f); abs >= 1e-3 && abs < 1e7 {
		s := strconv.FormatFloat(f, 'f', -1, 64)
		if !strings.Contains(s, ".") {
			s += ".0"
		}
		return s
	}
	mantissa, exponent, _ := strings.Cut(strconv.FormatFloat(f, 'e', -1, 64), "e")
	if !strings.Contains(mantissa, ".") {
		mantissa += ".0"
	}
	n, _ := strconv.Atoi(exponent)
	return mantissa + "E" + strconv.Itoa(n)
}

// decimalPattern matches a decimal number with a fraction or an exponent.
// Integers are excluded, because the backend keeps them verbatim.
var decimalPattern = sync.OnceValue(func() *regexp.Regexp {
	return regexp.MustCompile(`^[-+]?(?:[0-9]+\.[0-9]*|\.[0-9]+|[0-9]+(?:\.[0-9]*)?[eE][-+]?[0-9]+|\.[0-9]+[eE][-+]?[0-9]+)$`)
})

// parseDecimalDefault returns the decimal default that a parameter default
// written as a string or a number holds.
func parseDecimalDefault(v any) (decimalDefault, bool) {
	s, ok := treeText(v)
	if !ok || !decimalPattern().MatchString(s) {
		return decimalDefault{}, false
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return decimalDefault{}, false
	}
	return decimalDefault{
		text:  s,
		value: f,
	}, true
}

// trimTrailing removes trailing ASCII whitespace only; the backend preserves
// leading and internal whitespace in scalar values.
func trimTrailing(s string) string {
	return strings.TrimRight(s, asciiSpace)
}

// trimTrailingLines trims trailing ASCII whitespace from every line, then
// drops the trailing empty lines that leaves behind.
func trimTrailingLines(s string) string {
	lines := strings.Split(s, "\n")
	for i := range lines {
		lines[i] = trimTrailing(lines[i])
	}
	return strings.TrimRight(strings.Join(lines, "\n"), "\n")
}

// lowerEnum canonicalizes an enum value to the backend's lowercase form.
func lowerEnum(s string) string {
	return strings.ToLower(strings.Trim(s, asciiSpace))
}

// lowerKeywords canonicalizes a value the backend tokenizes on whitespace and
// matches case-insensitively.
func lowerKeywords(s string) string {
	return strings.ToLower(strings.Join(strings.Fields(s), " "))
}

// normalizeWindowRange canonicalizes a window range: the backend lowercases
// the whole range, including parameter references, before tokenizing it.
func normalizeWindowRange(s string) string {
	return normalizeWindowOffset(strings.ToLower(s))
}

// windowOffsetUnits are the time units of a window offset.
var windowOffsetUnits = []string{
	"second", "seconds", "minute", "minutes", "hour", "hours", "day", "days",
	"week", "weeks", "month", "months", "quarter", "quarters", "year", "years",
}

// normalizeWindowOffset canonicalizes a window offset: lowercased time units,
// integers without leading zeros or a plus sign, single spaces, and parameter
// references kept verbatim.
func normalizeWindowOffset(s string) string {
	fields := strings.Fields(s)
	for i, field := range fields {
		if n, err := strconv.ParseInt(field, 10, 64); err == nil {
			fields[i] = strconv.FormatInt(n, 10)
		} else if unit := strings.ToLower(field); slices.Contains(windowOffsetUnits, unit) {
			fields[i] = unit
		}
	}
	return strings.Join(fields, " ")
}

// scheduleUnits are the singular and plural units of a periodic schedule.
var scheduleUnits = []string{
	"MINUTE", "MINUTES", "HOUR", "HOURS", "DAY", "DAYS", "WEEK", "WEEKS",
}

// normalizeSchedule writes a periodic schedule as "EVERY <n> <UNIT>", with the
// unit singular for 1 and plural otherwise, and uppercases the keywords of a
// CRON schedule. Other schedules are only trimmed.
func normalizeSchedule(s string) string {
	trimmed := strings.Trim(s, asciiSpace)
	fields := strings.Fields(trimmed)
	if len(fields) == 3 && strings.EqualFold(fields[0], "every") {
		n, err := strconv.ParseInt(fields[1], 10, 64)
		unit := strings.ToUpper(fields[2])
		if err == nil && slices.Contains(scheduleUnits, unit) {
			return "EVERY " + pluralUnit(n, strings.TrimSuffix(unit, "S"))
		}
	}
	if cron, ok := normalizeCron(trimmed); ok {
		return cron
	}
	return trimmed
}

// normalizeCron canonicalizes the keywords of a trimmed
// "CRON <quoted expression> [AT TIME ZONE <tz>]" schedule, keeping the
// expression and the time zone verbatim. It reports false when the schedule
// does not start with CRON and a quoted expression.
func normalizeCron(s string) (string, bool) {
	const keyword = "CRON"
	if len(s) <= len(keyword) || !strings.EqualFold(s[:len(keyword)], keyword) || !strings.ContainsRune(asciiSpace, rune(s[len(keyword)])) {
		return "", false
	}
	rest := strings.TrimLeft(s[len(keyword):], asciiSpace)
	if rest == "" || (rest[0] != '\'' && rest[0] != '"') {
		return "", false
	}
	end := strings.IndexByte(rest[1:], rest[0])
	if end < 0 {
		return "", false
	}
	out := keyword + " " + rest[:end+2]
	tail := strings.Fields(rest[end+2:])
	if len(tail) > 3 && strings.EqualFold(tail[0], "at") && strings.EqualFold(tail[1], "time") && strings.EqualFold(tail[2], "zone") {
		return out + " AT TIME ZONE " + strings.Join(tail[3:], " "), true
	}
	if len(tail) > 0 {
		out += " " + strings.Join(tail, " ")
	}
	return out, true
}

func pluralUnit(n int64, unit string) string {
	if n != 1 {
		unit += "S"
	}
	return strconv.FormatInt(n, 10) + " " + unit
}
