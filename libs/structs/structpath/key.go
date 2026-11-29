package structpath

import (
	"fmt"
	"strconv"
	"strings"
)

// KeyString renders p as a resource key: keys joined by dots and indices in brackets,
// without quoting, e.g. "resources.jobs.daily job". State files, plans and deployment
// metadata use this form, so it must not change. Use [ParseKey] to read it back.
func (p *PathNode) KeyString() string {
	var b strings.Builder
	for i, n := range p.AsSlice() {
		if idx, ok := n.Index(); ok {
			fmt.Fprintf(&b, "[%d]", idx)
			continue
		}
		if i > 0 {
			b.WriteByte('.')
		}
		k, _ := n.StringKey()
		b.WriteString(k)
	}
	return b.String()
}

// ParsePathOrKey parses s as a path and, if that fails, as a resource key (see [ParseKey]).
func ParsePathOrKey(s string) (*PathNode, error) {
	p, err := ParsePath(s)
	if err == nil {
		return p, nil
	}
	if p, keyErr := ParseKey(s); keyErr == nil {
		return p, nil
	}
	return nil, err
}

// ParseKey parses a resource key written by [PathNode.KeyString]: keys may hold any
// character except dots, so a key with spaces, quotes or brackets needs no quoting. A
// component that ends in one or more [N] (N digits) is a key followed by indices; a key
// that itself ends in such a suffix (a resource named "foo[0]") cannot be told apart, as
// in the dyn path format these keys come from.
func ParseKey(s string) (*PathNode, error) {
	var p *PathNode
	for i, part := range strings.Split(s, ".") {
		key, indices := splitIndices(part)
		if key == "" && (i > 0 || len(indices) == 0) {
			return nil, fmt.Errorf("invalid key %q: empty component", s)
		}
		if key != "" {
			p = NewStringKey(p, key)
		}
		for _, idx := range indices {
			p = NewIndex(p, idx)
		}
	}
	return p, nil
}

// splitIndices splits the trailing [N] indices off a key component.
func splitIndices(part string) (string, []int) {
	var indices []int
	for strings.HasSuffix(part, "]") {
		open := strings.LastIndex(part, "[")
		if open < 0 {
			break
		}
		idx, err := strconv.Atoi(part[open+1 : len(part)-1])
		if err != nil || idx < 0 || part[open+1] == '+' || part[open+1] == '-' {
			break
		}
		indices = append([]int{idx}, indices...)
		part = part[:open]
	}
	return part, indices
}
