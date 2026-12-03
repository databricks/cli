package configsync

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/cli/libs/yamlutil"
	"go.yaml.in/yaml/v4"
)

// ApplyChangesToYAML generates YAML files for the given field changes.
func ApplyChangesToYAML(ctx context.Context, b *bundle.Bundle, fieldChanges []FieldChange) ([]FileChange, error) {
	originalFiles := make(map[string][]byte)
	docs := make(map[string]*yaml.Node)
	fileFieldChanges := make(map[string][]FieldChange)

	for _, fieldChange := range fieldChanges {
		filePath := fieldChange.FilePath

		if _, exists := docs[filePath]; !exists {
			content, err := os.ReadFile(filePath)
			if err != nil {
				return nil, fmt.Errorf("failed to read file %s: %w", filePath, err)
			}
			originalFiles[filePath] = content
			preserved, err := preserveBlankLines(content)
			if err != nil {
				return nil, fmt.Errorf("failed to parse file %s: %w", filePath, err)
			}
			doc := &yaml.Node{}
			if err := yaml.Unmarshal(preserved, doc); err != nil {
				return nil, fmt.Errorf("failed to parse file %s: %w", filePath, err)
			}
			docs[filePath] = doc
		}

		if err := applyChange(ctx, docs[filePath], fieldChange); err != nil {
			return nil, fmt.Errorf("failed to apply change to file %s for a field %s: %w", filePath, fieldChange.WritePath, err)
		}

		fileFieldChanges[filePath] = append(fileFieldChanges[filePath], fieldChange)
	}

	var result []FileChange
	for filePath, doc := range docs {
		// TODO: A good alternative approach is to remove parent nodes during the Resolve phase,
		// when all of their keys/items are removed, but this should be tested for edge cases.
		// In this case flow style will never appear because empty nodes are never serialized and we won't need clearFlowStyleAlongPath
		for _, fieldChange := range fileFieldChanges[filePath] {
			for _, candidate := range fieldChange.writePaths() {
				clearFlowStyleAlongPath(doc, candidate)
			}
		}
		modified, err := encodeYAML(doc)
		if err != nil {
			return nil, fmt.Errorf("failed to encode %s: %w", filePath, err)
		}
		result = append(result, FileChange{
			Path:            filePath,
			OriginalContent: string(originalFiles[filePath]),
			ModifiedContent: string(restoreBlankLines(modified)),
		})
	}

	slices.SortFunc(result, func(a, b FileChange) int {
		return cmp.Compare(a.Path, b.Path)
	})

	return result, nil
}

// applyChange applies a single field change to the parsed file. Each write path is tried
// in turn; an add that none of them takes is written through the first null ancestor,
// then the first missing one. sourceDocs.addSkipReason follows the same order to tell
// at resolve time where an add lands, so keep the two in step.
func applyChange(ctx context.Context, doc *yaml.Node, fieldChange FieldChange) error {
	if len(doc.Content) != 1 {
		return errors.New("the file holds no YAML document")
	}
	var paths []*structpath.PatternNode
	for _, candidate := range fieldChange.writePaths() {
		path, err := structpath.ParsePattern(candidate)
		if err != nil {
			return fmt.Errorf("failed to parse field path %q: %w", candidate, err)
		}
		paths = append(paths, path)
	}

	operation := fieldChange.Change.Operation
	value := fieldChange.Change.Value
	var firstErr error
	for _, path := range paths {
		var err error
		switch operation {
		case OperationRemove:
			err = removeYAML(doc, path)
		case OperationReplace:
			err = replaceYAML(doc, path, value)
		case OperationAdd:
			err = addYAML(doc, path, value)
		default:
			return fmt.Errorf("unknown operation type %q", operation)
		}
		if err == nil {
			log.Debugf(ctx, "Applied changes to %s", path)
			return nil
		}
		log.Debugf(ctx, "Failed to apply change to %s: %v", path, err)
		if firstErr == nil {
			firstErr = err
		}
	}

	if operation == OperationAdd {
		for _, path := range paths {
			added, err := addThroughNullAncestor(doc, path, value)
			if err != nil {
				return err
			}
			if added {
				log.Debugf(ctx, "Materialized null ancestor for %s", path)
				return nil
			}
		}
		for _, path := range paths {
			added, err := addMissingAncestors(doc, path, value)
			if err != nil {
				return err
			}
			if added {
				log.Debugf(ctx, "Created nested structure for %s", path)
				return nil
			}
		}
	}

	if pathErr, ok := errors.AsType[*yamlPathError](firstErr); ok && pathErr.notFound && operation != OperationAdd {
		return fmt.Errorf("field not found in YAML configuration: %w", firstErr)
	}
	return fmt.Errorf("failed to apply change: %w", firstErr)
}

// quoteWhitespaceOnlyLines double-quotes multi-line strings with whitespace-only lines or lines that
// end in a space. yaml.v4 writes them as block scalars, where editors strip trailing spaces.
func quoteWhitespaceOnlyLines(node *yaml.Node) {
	if node.Kind == yaml.ScalarNode && node.ShortTag() == "!!str" && hasWhitespaceOnlyLine(node.Value) {
		node.Style = yaml.DoubleQuotedStyle
	}
	for _, child := range node.Content {
		quoteWhitespaceOnlyLines(child)
	}
}

func hasWhitespaceOnlyLine(s string) bool {
	lines := strings.Split(s, "\n")
	return len(lines) > 1 && slices.ContainsFunc(lines, func(line string) bool {
		return (line != "" && strings.TrimRight(line, " \t") == "") || strings.HasSuffix(line, " ")
	})
}

// moveDroppedAnchors moves anchors off a node about to be removed or replaced, so no
// alias is left dangling. An anchor on or inside dropped, or on droppedKey, moves to its
// first alias elsewhere, which becomes a copy of the old value, so the aliases after it
// keep that value.
func moveDroppedAnchors(doc, dropped, droppedKey *yaml.Node) {
	anchors := map[*yaml.Node]bool{}
	walkYAML(dropped, func(n *yaml.Node) {
		if n.Anchor != "" {
			anchors[n] = true
		}
	})
	if droppedKey != nil && droppedKey.Anchor != "" {
		anchors[droppedKey] = true
	}
	if len(anchors) == 0 {
		return
	}

	// A copy keeps its aliases to anchors that stay, so it still follows them, unless
	// another anchor reuses the name and could take the alias at the copy's place.
	names := map[string]int{}
	walkYAML(doc, func(n *yaml.Node) {
		if n.Anchor != "" {
			names[n.Anchor]++
		}
	})
	droppedAnchors := maps.Clone(anchors)
	keepAlias := func(alias *yaml.Node) bool {
		return !droppedAnchors[alias.Alias] && names[alias.Alias.Anchor] == 1
	}

	moved := map[*yaml.Node]*yaml.Node{}
	var visit func(node, key *yaml.Node)
	visit = func(node, key *yaml.Node) {
		if node == dropped {
			return
		}
		if node.Kind == yaml.AliasNode && anchors[node.Alias] {
			anchored := node.Alias
			delete(anchors, anchored)
			replacement := inlineYAMLNode(anchored, keepAlias)
			replacement.Anchor = anchored.Anchor
			anchored.Anchor = ""
			replaceYAMLNode(node, key, replacement)
			moved[anchored] = node
			return
		}
		if node.Kind == yaml.MappingNode {
			for i := 0; i+1 < len(node.Content); i += 2 {
				visit(node.Content[i], nil)
				visit(node.Content[i+1], node.Content[i])
			}
			return
		}
		for _, child := range node.Content {
			visit(child, nil)
		}
	}
	visit(doc, nil)
	// Later changes follow the remaining aliases to where their anchor moved.
	walkYAML(doc, func(n *yaml.Node) {
		if n.Kind == yaml.AliasNode && moved[n.Alias] != nil {
			n.Alias = moved[n.Alias]
		}
	})
}

func walkYAML(node *yaml.Node, fn func(*yaml.Node)) {
	fn(node)
	for _, child := range node.Content {
		walkYAML(child, fn)
	}
}

// inlineYAMLNode copies node with its anchors dropped, so the copy cannot rebind an
// anchor name for the aliases that follow it, and expands the aliases keep rejects.
func inlineYAMLNode(node *yaml.Node, keep func(alias *yaml.Node) bool) *yaml.Node {
	if node.Kind == yaml.AliasNode {
		if keep(node) {
			c := *node
			return &c
		}
		return inlineYAMLNode(node.Alias, keep)
	}
	c := *node
	c.Anchor = ""
	c.Content = make([]*yaml.Node, len(node.Content))
	for i, child := range node.Content {
		c.Content[i] = inlineYAMLNode(child, keep)
	}
	return &c
}

// replaceYAMLNode replaces an alias in place and keeps its comments.
func replaceYAMLNode(alias, key, replacement *yaml.Node) {
	replacement.HeadComment = alias.HeadComment
	replacement.LineComment = ""
	replacement.FootComment = alias.FootComment
	// A block container would pass the alias's inline comment on to the next line, and
	// go-yaml cannot encode an anchored one after a key's inline comment, so it goes above.
	switch {
	case alias.LineComment == "":
	case replacement.Kind == yaml.ScalarNode || replacement.Style&yaml.FlowStyle != 0:
		replacement.LineComment = alias.LineComment
	case key != nil:
		key.HeadComment = strings.TrimSpace(key.HeadComment + "\n" + alias.LineComment)
	default:
		replacement.HeadComment = strings.TrimSpace(replacement.HeadComment + "\n" + alias.LineComment)
	}
	*alias = *replacement
}

// encodeYAML writes the document indented by two spaces.
func encodeYAML(doc *yaml.Node) ([]byte, error) {
	var buf bytes.Buffer
	if err := yamlutil.Encode(&buf, doc); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// yamlChild returns the child and its mapping key so callers can preserve comments.
// A nil child means the path component cannot be followed.
func yamlChild(current *yaml.Node, part *structpath.PathNode) (child, keyNode *yaml.Node) {
	switch current.Kind {
	case yaml.MappingNode:
		key, ok := part.StringKey()
		if !ok {
			return nil, nil
		}
		// current.Content: [key1, val1, key2, val2, ...]
		for i := 0; i+1 < len(current.Content); i += 2 {
			if current.Content[i].Value == key {
				return current.Content[i+1], current.Content[i]
			}
		}
	case yaml.SequenceNode:
		index, ok := part.Index()
		if ok && index >= 0 && index < len(current.Content) {
			return current.Content[index], nil
		}
	default:
		return nil, nil
	}
	return nil, nil
}

// sourceDocs caches files parsed as nodes, which unlike the merged configuration do not
// hold keys inherited through a merge key ('<<: *anchor'): an edit cannot reach those.
type sourceDocs map[string]*yaml.Node

// doc returns the parsed file, or nil when it cannot be read.
func (d sourceDocs) doc(file string) *yaml.Node {
	doc, ok := d[file]
	if !ok {
		doc = &yaml.Node{}
		content, err := os.ReadFile(file)
		if err != nil || yaml.Unmarshal(content, doc) != nil || len(doc.Content) != 1 {
			doc = nil
		}
		d[file] = doc
	}
	return doc
}

// written reports whether the key is written at either path, and the path whose mapping
// can take the key instead: writePath, unless only altWritePath has such a mapping or
// a key at writePath would not take effect (shadowed), which also discounts one written
// there. An unreadable file counts as written, leaving the outcome to the edit.
func (d sourceDocs) written(file, writePath, altWritePath string, shadowed bool) (key bool, addPath string) {
	doc := d.doc(file)
	if doc == nil {
		return true, ""
	}
	key, parent := keyWrittenAt(doc.Content[0], writePath)
	var altKey, altParent bool
	if altWritePath != "" {
		altKey, altParent = keyWrittenAt(doc.Content[0], altWritePath)
	}
	if shadowed {
		key = false
	}
	switch {
	case altParent && (shadowed || !parent):
		addPath = altWritePath
	case parent && !shadowed:
		addPath = writePath
	}
	return key || altKey, addPath
}

const sharedAddReason = "the mapping it would be added to is shared or inherited through a YAML anchor"

// addSkipReason says why adding a key the file does not write, at writePath or
// altWritePath, cannot change only that key, or returns "" when it can. The add lands
// where applyChange puts it: in an existing mapping, else through a null, else in
// ancestors it creates. A mapping an alias refers to would change everywhere the alias is
// used, and an ancestor created next to a merge key ('<<: *anchor') that supplies it
// would hide every key inherited under it. An add no path can take, such as one under a
// shared null or a scalar, would fail the edit. An unreadable file gets "", leaving the
// outcome to the edit.
func (d sourceDocs) addSkipReason(file, writePath, altWritePath string) string {
	doc := d.doc(file)
	if doc == nil {
		return ""
	}
	var landing yamlWalk
	var landingPath *structpath.PatternNode
	tier := 3
	noLanding := sharedAddReason
	for _, candidate := range []string{writePath, altWritePath} {
		path, err := structpath.ParsePattern(candidate)
		if candidate == "" || err != nil {
			continue
		}
		w := walkYAMLPath(doc.Content[0], path)
		var t int
		switch {
		case w.stop == yamlFound && !hasAnchor(w.node), w.stop == yamlMissing && w.depth == path.Len()-1 && w.node.Kind == yaml.MappingNode:
			t = 0
		case w.stop == yamlNull && !w.shared:
			t = 1
		case w.stop == yamlMissing:
			t = 2
		case w.stop == yamlScalar:
			noLanding = "the file sets a parent of it to a scalar"
			continue
		default:
			continue
		}
		if t < tier {
			landing, landingPath, tier = w, path, t
		}
	}
	if landingPath == nil {
		return noLanding
	}
	container := landing.depth
	if landing.stop == yamlFound {
		container--
	}
	if aliasedAlong(doc.Content[0], landingPath, container) || tier == 2 && mergeSupplies(landing.node, (*structpath.PathNode)(landingPath.AsSlice()[landing.depth])) {
		return sharedAddReason
	}
	return ""
}

// aliased reports whether an alias in the file refers to the node at writePath or to one
// on its path. An unreadable file gets false, leaving the outcome to the edit.
func (d sourceDocs) aliased(file, writePath string) bool {
	doc := d.doc(file)
	path, err := structpath.ParsePattern(writePath)
	if doc == nil || err != nil {
		return false
	}
	return aliasedAlong(doc.Content[0], path, path.Len())
}

// aliasedAlong reports whether an alias in root refers to a node that the first depth
// parts of path lead through, so an add under it shows up wherever the alias is used.
// An anchor that nothing refers to shares nothing.
func aliasedAlong(root *yaml.Node, path *structpath.PatternNode, depth int) bool {
	targets := map[*yaml.Node]bool{}
	walkYAML(root, func(n *yaml.Node) {
		if n.Kind == yaml.AliasNode {
			targets[n.Alias] = true
		}
	})
	for _, prefix := range path.AsSlice()[:depth] {
		if node := walkYAMLPath(root, prefix).node; node.Kind == yaml.AliasNode || targets[node] {
			return true
		}
	}
	return false
}

// mergeSupplies reports whether a merge key of mapping, or of a mapping it merges,
// supplies part.
func mergeSupplies(mapping *yaml.Node, part *structpath.PathNode) bool {
	if mapping.Kind != yaml.MappingNode {
		return false
	}
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		if mapping.Content[i].ShortTag() != "!!merge" {
			continue
		}
		sources := []*yaml.Node{mapping.Content[i+1]}
		if sources[0].Kind == yaml.SequenceNode {
			sources = sources[0].Content
		}
		for _, source := range sources {
			if source.Kind == yaml.AliasNode {
				source = source.Alias
			}
			if child, _ := yamlChild(source, part); child != nil || mergeSupplies(source, part) {
				return true
			}
		}
	}
	return false
}

// keyWrittenAt follows aliases like an edit does, but a parent reached through one, or
// under an anchor, is shared with whatever merges it and is no place to add the key.
func keyWrittenAt(root *yaml.Node, fieldPath string) (key, parent bool) {
	path, err := structpath.ParsePath(fieldPath)
	if err != nil {
		return true, true
	}
	w := walkYAMLPath(root, (*structpath.PatternNode)(path))
	switch {
	case w.stop == yamlFound:
		return true, w.parent.Kind == yaml.MappingNode && !w.shared
	case w.stop == yamlMissing && w.depth == path.Len()-1:
		return false, w.node.Kind == yaml.MappingNode && !w.shared
	}
	return false, false
}

// yamlKeyValue returns the value of the mapping key fieldPath ends at, or nil when the
// YAML does not write that key itself. An add at a sequence index inserts rather than
// replaces, and a key inherited through a merge key has no node of its own, so only
// written keys count.
func yamlKeyValue(content []byte, fieldPath string) *yaml.Node {
	pattern, err := structpath.ParsePattern(fieldPath)
	if err != nil {
		return nil
	}
	if _, ok := pattern.StringKey(); !ok {
		return nil
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(content, &doc); err != nil || len(doc.Content) != 1 {
		return nil
	}
	w := walkYAMLPath(doc.Content[0], pattern)
	if w.stop != yamlFound {
		return nil
	}
	return w.node
}

func hasAnchor(node *yaml.Node) bool {
	return node.Anchor != "" || slices.ContainsFunc(node.Content, hasAnchor)
}

// clearFlowStyleAlongPath navigates the YAML tree along the given structpath,
// clearing FlowStyle on every node from root to leaf (inclusive).
func clearFlowStyleAlongPath(doc *yaml.Node, pathStr string) {
	node, err := structpath.ParsePath(pathStr)
	if err != nil {
		return
	}

	current := doc
	if current.Kind == yaml.DocumentNode && len(current.Content) > 0 {
		current = current.Content[0]
	}

	for _, n := range node.AsSlice() {
		current.Style &^= yaml.FlowStyle
		current, _ = yamlChild(current, n)
		if current == nil {
			return
		}
	}

	clearFlowStyleNodes(current)
}

func clearFlowStyleNodes(node *yaml.Node) {
	node.Style &^= yaml.FlowStyle
	for _, child := range node.Content {
		clearFlowStyleNodes(child)
	}
}

const blankLineMarker = "# __YAMLPATCH_BLANK_LINE__"

// nodeProperties matches the anchor and tag a block scalar can have before its indicator.
const nodeProperties = `(?:[&!]\S*\s+)*`

// blockScalarRe matches YAML lines that start a block scalar (| or >).
// (.*?) — what comes before the indicator, which must not start a comment
// [-:]  — colon (mapping value) or dash (sequence item)
// [|>]  — literal or folded block scalar indicator
// [-+0-9]* — optional chomp (+/-) and indent indicators
// (?:#.*)? — optional comment
var blockScalarRe = sync.OnceValue(func() *regexp.Regexp {
	return regexp.MustCompile(`^(.*?)[-:]\s+` + nodeProperties + `([|>])([-+0-9]*)\s*(?:#.*)?$`)
})

// itemBlockScalarRe matches a sequence item's content that is a block scalar.
var itemBlockScalarRe = sync.OnceValue(func() *regexp.Regexp {
	return regexp.MustCompile(`^` + nodeProperties + `[|>]`)
})

// hasComment reports whether a comment starts in s: a # at its start or after a space or tab, outside
// quoted strings.
func hasComment(s string) bool {
	var quote byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case quote == '"' && c == '\\', quote == '\'' && c == '\'' && i+1 < len(s) && s[i+1] == '\'':
			i++
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '#' && (i == 0 || s[i-1] == ' ' || s[i-1] == '\t'):
			return true
		case (c == '"' || c == '\'') && (i == 0 || strings.IndexByte(" \t[{,", s[i-1]) >= 0):
			quote = c
		}
	}
	return false
}

// preserveBlankLines replaces blank lines with marker comments that survive YAML round-trips
func preserveBlankLines(content []byte) ([]byte, error) {
	lines := strings.Split(string(content), "\n")
	result := make([]string, 0, len(lines))
	inFlowScalar, err := flowScalarLines(lines)
	if err != nil {
		return nil, err
	}

	inBlockScalar := false
	blockScalarIndent := 0
	// contentIndent is the block scalar's content indentation, -1 until known.
	contentIndent := -1
	literalBlock := false
	keepsTabLines := false
	keepsTrailingLines := false
	var pendingBlanks []string

	for i, line := range lines {
		if inFlowScalar[i] {
			result = append(result, line)
			continue
		}

		trimmed := strings.TrimRight(line, " \t")

		// Buffer blank lines (except the trailing empty element from Split).
		if trimmed == "" && i < len(lines)-1 {
			pendingBlanks = append(pendingBlanks, line)
			continue
		}

		indent := len(line) - len(strings.TrimLeft(line, " "))

		// Exit block scalar when indentation decreases.
		if inBlockScalar && indent <= blockScalarIndent {
			inBlockScalar = false
			// Trailing lines up to the last tab line or space-only line indented past the
			// content still belong to the scalar, and keep chomping (+) keeps all of them.
			n := 0
			for j, blank := range pendingBlanks {
				if keepsTrailingLines || keepsTabLines && strings.HasSuffix(blank, "\t") ||
					contentIndent >= 0 && len(blank) > contentIndent && !strings.Contains(blank, "\t") {
					n = j + 1
				}
			}
			result = appendBlockScalarBlanks(result, pendingBlanks[:n], keepsTabLines, contentIndent >= 0)
			pendingBlanks = pendingBlanks[n:]
		}

		// Flush buffered blank lines: keep them inside block scalars,
		// replace with markers otherwise.
		if inBlockScalar {
			// A space-only line before the first content line could set the indentation,
			// so those are emptied unless an indicator sets it.
			result = appendBlockScalarBlanks(result, pendingBlanks, keepsTabLines, contentIndent >= 0)
			// Folding would change tab lines of folded scalars, and go-yaml rejects
			// a tab before the first content line, so those are emptied.
			keepsTabLines = literalBlock
			if contentIndent < 0 {
				contentIndent = indent
			}
		} else {
			for range pendingBlanks {
				result = append(result, blankLineMarker)
			}
		}
		pendingBlanks = nil

		if !inBlockScalar {
			if m := blockScalarRe().FindStringSubmatch(trimmed); m != nil && !hasComment(m[1]) {
				inBlockScalar = true
				blockScalarIndent = blockScalarParentIndent(line)
				literalBlock = m[2] == "|"
				keepsTabLines = false
				keepsTrailingLines = strings.Contains(m[3], "+")
				contentIndent = -1
				if d := strings.IndexAny(m[3], "123456789"); d >= 0 {
					contentIndent = blockScalarIndent + int(m[3][d]-'0')
				}
			}
		}

		result = append(result, line)
	}

	return []byte(strings.Join(result, "\n")), nil
}

// appendBlockScalarBlanks appends the whitespace-only lines of a block scalar. Lines ending in a tab
// are kept as is when keepTabLines is set, and space-only lines when keepSpaceLines is.
func appendBlockScalarBlanks(result, blanks []string, keepTabLines, keepSpaceLines bool) []string {
	for _, blank := range blanks {
		tabs := strings.Contains(blank, "\t")
		if tabs && (!keepTabLines || !strings.HasSuffix(blank, "\t")) || !tabs && !keepSpaceLines {
			blank = ""
		}
		result = append(result, blank)
	}
	return result
}

// blockScalarParentIndent returns the column a block scalar's content is indented past:
// the key's for "- key: |", the dash's for "- |".
func blockScalarParentIndent(line string) int {
	indent := len(line) - len(strings.TrimLeft(line, " "))
	rest := line[indent:]
	for strings.HasPrefix(rest, "- ") {
		item := strings.TrimLeft(rest[1:], " ")
		if itemBlockScalarRe().MatchString(item) {
			break
		}
		indent += len(rest) - len(item)
		rest = item
	}
	return indent
}

// yamlLine is one of the lines go-yaml reads: the line of the file it is on, the column (in runes,
// from 0) it starts at, and whether it is a blank line that adds a line feed to a plain value.
type yamlLine struct {
	line, col int
	blankFeed bool
}

// flowScalarLines returns the indexes of the lines preserveBlankLines copies unchanged: for each
// quoted or plain scalar whose value has a line feed, the lines after its first one, up to the
// closing quote or, for a plain scalar, its last blank line. A marker on such a line would end up in
// a quoted value or end a plain one.
func flowScalarLines(lines []string) (map[int]bool, error) {
	// Every whitespace-only line is emptied first, since go-yaml rejects some of them in block
	// scalars and emptying them doesn't change a quoted or plain value.
	normalized := make([]string, len(lines))
	// go-yaml also breaks lines at a lone CR, NEL, LS and PS, so each of its lines is mapped to the
	// line it is on here.
	var yamlLines []yamlLine
	for i, line := range lines {
		if strings.TrimRight(line, " \t") != "" {
			normalized[i] = line
		}
		r := []rune(line)
		from := 0
		// go-yaml skips a byte order mark at the start of the file.
		if i == 0 && len(r) > 0 && r[0] == 0xFEFF {
			from = 1
		}
		for j := from; j <= len(r); j++ {
			if j < len(r) && r[j] != 0x85 && r[j] != 0x2028 && r[j] != 0x2029 && (r[j] != '\r' || j+1 == len(r)) {
				continue
			}
			// go-yaml keeps an LS or PS in a value and turns the other line breaks into line feeds.
			feed := (j == len(r) || r[j] == 0x85 || r[j] == '\r') && strings.TrimRight(string(r[from:j]), " \t\r") == ""
			yamlLines = append(yamlLines, yamlLine{line: i, col: from, blankFeed: feed})
			from = j + 1
		}
	}
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(strings.Join(normalized, "\n")), &doc); err != nil {
		return nil, err
	}
	inside := map[int]bool{}
	var err error
	walkYAML(&doc, func(n *yaml.Node) {
		if err != nil || n.Kind != yaml.ScalarNode || n.Style&(yaml.LiteralStyle|yaml.FoldedStyle) != 0 || !strings.Contains(n.Value, "\n") {
			return
		}
		var start, col, end int
		pos := yamlLines[n.Line-1]
		if start, col, err = scalarStart(lines, pos.line, pos.col+n.Column-1); err != nil {
			return
		}
		switch {
		case n.Style&yaml.DoubleQuotedStyle != 0:
			end, err = quotedScalarEnd(lines, start, col, '"')
		case n.Style&yaml.SingleQuotedStyle != 0:
			end, err = quotedScalarEnd(lines, start, col, '\'')
		default:
			end, err = plainScalarEnd(yamlLines[n.Line-1:], start, col, strings.Count(n.Value, "\n"))
		}
		for i := start + 1; i <= end; i++ {
			inside[i] = true
		}
	})
	return inside, err
}

// scalarStart returns the line and column (in runes, from 0) where a scalar's content starts. A
// node's position is that of its anchor or tag, which comments and line breaks can follow.
func scalarStart(lines []string, line, col int) (int, int, error) {
	for i := line; i < len(lines); i, col = i+1, 0 {
		r := []rune(lines[i])
		for col < len(r) {
			switch r[col] {
			case ' ', '\t', '\r', 0x85, 0x2028, 0x2029:
				col++
			case '&', '!':
				for col < len(r) && !strings.ContainsRune(" \t\r\u0085\u2028\u2029", r[col]) {
					col++
				}
			case '#':
				for col < len(r) && !strings.ContainsRune("\r\u0085\u2028\u2029", r[col]) {
					col++
				}
			default:
				return i, col, nil
			}
		}
	}
	return 0, 0, fmt.Errorf("cannot find the scalar at line %d", line+1)
}

// quotedScalarEnd returns the line holding the closing quote of the scalar whose opening quote is
// at column col (in runes, from 0) of lines[start].
func quotedScalarEnd(lines []string, start, col int, quote rune) (int, error) {
	for i := start; i < len(lines); i++ {
		line := []rune(lines[i])
		j := 0
		if i == start {
			j = col + 1
		}
		for ; j < len(line); j++ {
			switch c := line[j]; {
			case quote == '"' && c == '\\', quote == '\'' && c == '\'' && j+1 < len(line) && line[j+1] == '\'':
				j++
			case c == quote:
				return i, nil
			}
		}
	}
	return 0, fmt.Errorf("cannot find the closing quote of the scalar at line %d", start+1)
}

// plainScalarEnd returns the line holding the last blank line of the plain scalar whose content
// starts at column col of lines[start], from the go-yaml lines of the scalar's node on. Every line
// feed of a plain value comes from a blank line inside it.
func plainScalarEnd(yamlLines []yamlLine, start, col, feeds int) (int, error) {
	for _, l := range yamlLines {
		if l.blankFeed && (l.line > start || l.line == start && l.col > col) {
			if feeds--; feeds == 0 {
				return l.line, nil
			}
		}
	}
	return 0, fmt.Errorf("cannot find the end of the scalar at line %d", start+1)
}

// flushBlanks appends blank lines to result. When markers are present,
// it emits exactly that many blanks (dropping encoder-added duplicates);
// otherwise it keeps all blanks as-is.
func flushBlanks(result []string, blanks, markers int) []string {
	n := blanks
	if markers > 0 {
		n = markers
	}
	for range n {
		result = append(result, "")
	}
	return result
}

// restoreBlankLines replaces marker comments back to blank lines.
func restoreBlankLines(content []byte) []byte {
	lines := strings.Split(string(content), "\n")
	result := make([]string, 0, len(lines))
	blanks := 0
	markers := 0

	for i, line := range lines {
		if strings.TrimSpace(line) == blankLineMarker {
			markers++
			continue
		}
		// The encoder writes whitespace-only lines only as block scalar content, never as blank lines.
		if line == "" && i < len(lines)-1 {
			blanks++
			continue
		}
		result = flushBlanks(result, blanks, markers)
		blanks = 0
		markers = 0
		result = append(result, line)
	}
	result = flushBlanks(result, blanks, markers)

	out := strings.Join(result, "\n")

	// Safety net: replace any markers that survived due to unexpected reasons
	out = strings.ReplaceAll(out, blankLineMarker, "")

	return []byte(out)
}
