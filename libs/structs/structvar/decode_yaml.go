package structvar

import (
	"errors"
	"fmt"
	"io"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/structs/structpath"
	"go.yaml.in/yaml/v4"
)

// LocationError is a YAML syntax error with the location it occurred at.
type LocationError struct {
	Loc     diag.Location
	Summary string
}

func (e *LocationError) Error() string {
	return fmt.Sprintf("yaml (%s): %s", e.Loc, e.Summary)
}

// yamlSource is a [source] backed by a YAML node. Aliases are followed, merge keys
// are applied, and scalars are resolved by their tag.
type yamlSource struct {
	file string
	node *yaml.Node

	// The node the value comes from, after following aliases.
	target *yaml.Node

	// Aliases followed on the way from the document root to this value, to detect
	// cyclic anchors.
	aliases *aliasChain

	// If set, mapLocations is applied to the locations of the value at path.
	mapLocations LocationMapper
	path         *structpath.PathNode

	// Resolved scalar.
	k Kind
	v any

	// The value this one is a child of, and its position there in the order decoding
	// visits them, to sort the diagnostics of a document (see [yamlSource.position]).
	parent *yamlSource
	index  int
}

// position returns the indices of the values on the way from the document to s.
// Decoding visits the values of a document in the order of their positions.
func (s *yamlSource) position() []int {
	var out []int
	for ; s.parent != nil; s = s.parent {
		out = append(out, s.index)
	}
	slices.Reverse(out)
	return out
}

// root returns the document value s is in.
func (s *yamlSource) root() *yamlSource {
	for s.parent != nil {
		s = s.parent
	}
	return s
}

// adopt records that the values of pairs are the children of s, in this order.
func (s *yamlSource) adopt(pairs []sourcePair) []sourcePair {
	for i, p := range pairs {
		c := p.value.(*yamlSource)
		c.parent, c.index = s, i
	}
	return pairs
}

// ParseYAML parses the YAML document in r. It returns nil for an empty document.
func ParseYAML(r io.Reader) (*yaml.Node, error) {
	var doc yaml.Node
	err := yaml.NewDecoder(r).Decode(&doc)
	if errors.Is(err, io.EOF) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return doc.Content[0], nil
}

// ValidateYAMLNode reports the first YAML error in the document node (nil if it is empty)
// that decoding would report, also in values that decoding drops: a merge key with an
// invalid value, two merge keys in a mapping, or a key that is not a string.
func ValidateYAMLNode(file string, node *yaml.Node) error {
	if node == nil {
		return nil
	}
	src, err := newYAMLSource(file, node, nil)
	if err != nil {
		return err
	}
	return validate(src)
}

// aliasChain is an immutable list of alias nodes.
type aliasChain struct {
	node *yaml.Node
	prev *aliasChain
}

func (c *aliasChain) contains(n *yaml.Node) bool {
	for ; c != nil; c = c.prev {
		if c.node == n {
			return true
		}
	}
	return false
}

func newYAMLSource(file string, node *yaml.Node, aliases *aliasChain) (*yamlSource, error) {
	s := &yamlSource{file: file, node: node, target: node, aliases: aliases}
	loc := s.loc(node)
	for s.target.Kind == yaml.AliasNode {
		// The same alias may be reached again through another path, which is not a
		// cycle; only an alias inside its own expansion is.
		if s.aliases.contains(s.target) {
			return nil, yamlErrorf(loc, "cyclic reference to anchor %q", s.target.Value)
		}
		s.aliases = &aliasChain{node: s.target, prev: s.aliases}
		s.target = s.target.Alias
	}

	switch s.target.Kind {
	case yaml.MappingNode:
		s.k = KindMap
	case yaml.SequenceNode:
		s.k = KindSequence
	case yaml.ScalarNode:
		if err := s.resolveScalar(loc); err != nil {
			return nil, err
		}
	default:
		return nil, yamlErrorf(loc, "unknown node kind: %v", s.target.Kind)
	}
	return s, nil
}

func yamlErrorf(loc diag.Location, format string, args ...any) error {
	return fmt.Errorf("yaml (%s): %s", loc, fmt.Sprintf(format, args...))
}

func (s *yamlSource) loc(n *yaml.Node) diag.Location {
	return diag.Location{File: s.file, Line: n.Line, Column: n.Column}
}

func intValue(i64 int64) any {
	// Use regular int type instead of int64 if possible.
	if i64 >= math.MinInt32 && i64 <= math.MaxInt32 {
		return int(i64)
	}
	return i64
}

func (s *yamlSource) resolveScalar(loc diag.Location) error {
	n := s.target
	switch st := n.ShortTag(); st {
	case "!!str":
		s.k, s.v = KindString, n.Value
	case "!!bool":
		switch strings.ToLower(n.Value) {
		case "true":
			s.k, s.v = KindBool, true
		case "false":
			s.k, s.v = KindBool, false
		default:
			return yamlErrorf(loc, "invalid bool value: %v", n.Value)
		}
	case "!!int":
		// Try to parse the integer value in base 10. Trim leading zeros to avoid
		// octal parsing of the "0" prefix (YAML 1.2 spec example 2.19).
		i64, err := strconv.ParseInt(strings.TrimLeft(n.Value, "0"), 10, 64)
		if err != nil {
			// Let ParseInt figure out the base.
			i64, err = strconv.ParseInt(n.Value, 0, 64)
		}
		if err != nil {
			return yamlErrorf(loc, "invalid int value: %v", n.Value)
		}
		s.k, s.v = KindInt, intValue(i64)
	case "!!float":
		f64, err := strconv.ParseFloat(n.Value, 64)
		if err == nil {
			s.k, s.v = KindFloat, f64
			break
		}
		// Deal with infinity prefixes.
		v := strings.ToLower(n.Value)
		switch {
		case strings.HasPrefix(v, "+"):
			v = strings.TrimPrefix(v, "+")
			f64 = math.Inf(1)
		case strings.HasPrefix(v, "-"):
			v = strings.TrimPrefix(v, "-")
			f64 = math.Inf(-1)
		default:
			f64 = math.Inf(1)
		}
		switch v {
		case ".inf":
			s.k, s.v = KindFloat, f64
		case ".nan":
			s.k, s.v = KindFloat, math.NaN()
		default:
			return yamlErrorf(loc, "invalid float value: %v", n.Value)
		}
	case "!!null":
		s.k = KindNil
	case "!!timestamp":
		if !isTimestamp(n.Value) {
			return yamlErrorf(loc, "invalid timestamp value: %v", n.Value)
		}
		// Timestamps are kept as the string they were written as.
		s.k, s.v = KindTime, n.Value
	default:
		return yamlErrorf(loc, "unknown tag: %v", st)
	}
	return nil
}

func isTimestamp(s string) bool {
	for _, layout := range []string{
		"2006-1-2T15:4:5.999999999Z07:00", // RCF3339Nano with short date fields.
		"2006-1-2t15:4:5.999999999Z07:00", // RFC3339Nano with short date fields and lower-case "t".
		"2006-1-2 15:4:5.999999999",       // space separated with no time zone
		"2006-1-2",                        // date only
	} {
		if _, err := time.Parse(layout, s); err == nil {
			return true
		}
	}
	return false
}

func (s *yamlSource) kind() Kind {
	return s.k
}

func (s *yamlSource) locations() []diag.Location {
	// An alias has the location of the anchored value.
	locs := []diag.Location{s.loc(s.target)}
	if s.mapLocations != nil {
		return s.mapLocations(s.path, locs)
	}
	return locs
}

func (s *yamlSource) anchor() bool {
	return s.node.Anchor != "" || s.target.Anchor != ""
}

func (s *yamlSource) scalar() any {
	return s.v
}

// child returns the source of n, the value at path below this one (computed by path,
// only when locations are mapped).
func (s *yamlSource) child(n *yaml.Node, path func() *structpath.PathNode) (*yamlSource, error) {
	c, err := newYAMLSource(s.file, n, s.aliases)
	if err != nil {
		return nil, err
	}
	if s.mapLocations != nil {
		c.mapLocations = s.mapLocations
		c.path = path()
	}
	return c, nil
}

func (s *yamlSource) pairs() ([]sourcePair, error) {
	node := s.target
	loc := s.loc(node)
	var merge *yaml.Node
	var acc pairSet
	for i := 0; i < len(node.Content); i += 2 {
		key := node.Content[i]
		val := node.Content[i+1]

		if key.Kind != yaml.ScalarNode {
			return nil, yamlErrorf(loc, "key is not a scalar")
		}

		switch st := key.ShortTag(); st {
		case "!!str":
		case "!!null":
			// A literal unquoted "null" is treated as a null value by the YAML parser.
			// However, when used as a key, it is treated as the string "null".
		case "!!merge":
			if merge != nil {
				// The YAML merge key spec allows a single '<<' key per mapping.
				return nil, &LocationError{
					Loc:     s.loc(key),
					Summary: "duplicate YAML merge key ('<<') is not allowed; to merge multiple maps, use a sequence: '<<: [*anchor1, *anchor2]'",
				}
			}
			merge = val
			continue
		default:
			return nil, yamlErrorf(loc, "invalid key tag: %v", st)
		}

		v, err := s.child(val, func() *structpath.PathNode { return structpath.NewStringKey(s.path, key.Value) })
		if err != nil {
			return nil, err
		}
		acc.set(sourcePair{key: key.Value, keyLoc: s.loc(key), value: v})
	}

	if merge == nil {
		return s.adopt(acc.pairs), nil
	}

	mloc := s.loc(merge)
	merr := yamlErrorf(mloc, "map merge requires map or sequence of maps as the value")

	var mnodes []*yaml.Node
	switch merge.Kind {
	case yaml.SequenceNode:
		mnodes = merge.Content
	case yaml.MappingNode, yaml.AliasNode:
		mnodes = []*yaml.Node{merge}
	default:
		return nil, merr
	}

	// Merged maps come first; the entries of this mapping take precedence.
	var out pairSet
	for _, n := range mnodes {
		// The merged mapping's values are at the paths of this mapping's.
		ms, err := s.child(n, func() *structpath.PathNode { return s.path })
		if err != nil {
			return nil, err
		}
		if ms.kind() != KindMap {
			return nil, merr
		}
		mps, err := ms.pairs()
		if err != nil {
			return nil, err
		}
		for _, p := range mps {
			out.set(p)
		}
	}
	for _, p := range acc.pairs {
		out.set(p)
	}
	return s.adopt(out.pairs), nil
}

// validateAll reports the first YAML error in the value: a key that is not a string, two
// merge keys in a mapping, or a merge key with a value that is not a mapping or a sequence
// of mappings. Unlike [yamlSource.pairs] it visits the values that a later duplicate key
// shadows.
func (s *yamlSource) validateAll() error {
	switch s.k {
	case KindSequence:
		for _, n := range s.target.Content {
			c, err := s.child(n, noPath)
			if err != nil {
				return err
			}
			if err := c.validateAll(); err != nil {
				return err
			}
		}
	case KindMap:
		return s.validateMapping()
	default:
	}
	return nil
}

// noPath is the path of a value that is only validated.
func noPath() *structpath.PathNode { return nil }

func (s *yamlSource) validateMapping() error {
	node := s.target
	loc := s.loc(node)
	var merge *yaml.Node
	for i := 0; i < len(node.Content); i += 2 {
		key := node.Content[i]
		val := node.Content[i+1]

		if key.Kind != yaml.ScalarNode {
			return yamlErrorf(loc, "key is not a scalar")
		}
		switch st := key.ShortTag(); st {
		case "!!str", "!!null":
		case "!!merge":
			if merge != nil {
				return &LocationError{
					Loc:     s.loc(key),
					Summary: "duplicate YAML merge key ('<<') is not allowed; to merge multiple maps, use a sequence: '<<: [*anchor1, *anchor2]'",
				}
			}
			merge = val
			continue
		default:
			return yamlErrorf(loc, "invalid key tag: %v", st)
		}
		c, err := s.child(val, noPath)
		if err != nil {
			return err
		}
		if err := c.validateAll(); err != nil {
			return err
		}
	}
	if merge == nil {
		return nil
	}

	merr := yamlErrorf(s.loc(merge), "map merge requires map or sequence of maps as the value")
	var mnodes []*yaml.Node
	switch merge.Kind {
	case yaml.SequenceNode:
		mnodes = merge.Content
	case yaml.MappingNode, yaml.AliasNode:
		mnodes = []*yaml.Node{merge}
	default:
		return merr
	}
	for _, n := range mnodes {
		c, err := s.child(n, noPath)
		if err != nil {
			return err
		}
		if c.k != KindMap {
			return merr
		}
		if err := c.validateAll(); err != nil {
			return err
		}
	}
	return nil
}

// setPair sets the pair in pairs: an existing key keeps its position and key location.
// pairSet is a list of pairs with unique keys, in the order the keys were first set.
type pairSet struct {
	pairs []sourcePair
	index map[string]int
}

// pairSetIndexMin is the size from which a pairSet indexes its keys; smaller sets (most
// mappings) are searched linearly, which allocates nothing.
const pairSetIndexMin = 16

// set adds p, or replaces the value of the pair with the same key (keeping its key
// location and position).
func (s *pairSet) set(p sourcePair) {
	if i, ok := s.find(p.key); ok {
		s.pairs[i].value = p.value
		return
	}
	if s.index != nil {
		s.index[p.key] = len(s.pairs)
	}
	s.pairs = append(s.pairs, p)
	if s.index == nil && len(s.pairs) >= pairSetIndexMin {
		s.index = make(map[string]int, 2*len(s.pairs))
		for i, q := range s.pairs {
			s.index[q.key] = i
		}
	}
}

func (s *pairSet) find(key string) (int, bool) {
	if s.index != nil {
		i, ok := s.index[key]
		return i, ok
	}
	for i := range s.pairs {
		if s.pairs[i].key == key {
			return i, true
		}
	}
	return 0, false
}

func (s *yamlSource) elems() ([]source, error) {
	var out []source
	for i, n := range s.target.Content {
		v, err := s.child(n, func() *structpath.PathNode { return structpath.NewIndex(s.path, i) })
		if err != nil {
			return nil, err
		}
		v.parent, v.index = s, i
		out = append(out, v)
	}
	return out, nil
}
