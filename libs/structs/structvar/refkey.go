package structvar

import (
	"strconv"
	"strings"

	"github.com/databricks/cli/libs/structs/structpath"
)

// ParseRefKey parses a key of [StructVar.Refs]: the [structpath.PathNode.String] of
// the path the reference is at. Unlike [structpath.ParsePath], it reads every key that
// String writes, including a key that starts with "*" (a resource named "*job"), which
// ParsePath takes for a wildcard. It returns false for a key that is not such a path.
func ParseRefKey(s string) (*structpath.PathNode, bool) {
	cs, ok := refKeyComponents(s)
	if !ok {
		return nil, false
	}
	var p *structpath.PathNode
	for _, c := range cs {
		p = c.child(p)
	}
	return p, true
}

// refKeyComponents returns the keys and indices of a refs key. String writes a key in
// dot form only if it has none of . [ ] ' and space, so a dot key runs to the next "."
// or "["; other keys are quoted as ['...'], with ' doubled. A key-value selector or a
// wildcard has no position in a value, and is rejected.
func refKeyComponents(s string) ([]pathComponent, bool) {
	var out []pathComponent
	for i := 0; i < len(s); {
		if s[i] == '[' {
			if strings.HasPrefix(s[i:], "['") {
				var key strings.Builder
				j := i + 2
				for {
					q := strings.IndexByte(s[j:], '\'')
					if q < 0 {
						return nil, false
					}
					key.WriteString(s[j : j+q])
					j += q + 1
					if j < len(s) && s[j] == '\'' {
						key.WriteByte('\'')
						j++
						continue
					}
					break
				}
				if j >= len(s) || s[j] != ']' {
					return nil, false
				}
				out = append(out, pathComponent{key: key.String(), isKey: true})
				i = j + 1
				continue
			}
			end := strings.IndexByte(s[i:], ']')
			if end < 0 {
				return nil, false
			}
			idx, err := strconv.Atoi(s[i+1 : i+end])
			if err != nil || idx < 0 || s[i+1] == '+' || s[i+1] == '-' {
				return nil, false
			}
			out = append(out, pathComponent{index: idx})
			i += end + 1
			continue
		}
		if len(out) > 0 {
			if s[i] != '.' {
				return nil, false
			}
			i++
		}
		end := strings.IndexAny(s[i:], ".[")
		if end < 0 {
			end = len(s) - i
		}
		if end == 0 {
			return nil, false
		}
		out = append(out, pathComponent{key: s[i : i+end], isKey: true})
		i += end
	}
	return out, true
}
