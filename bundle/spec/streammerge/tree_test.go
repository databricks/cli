package streammerge

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/databricks/cli/bundle/spec/yamlevent"

	"github.com/stretchr/testify/require"
)

// toTree builds the generic tree of a merged stream (test only: the oracles compare trees). A null is
// nil; scalars are typed as the interpreter types them.
func toTree(m *Merged) any {
	if len(m.Events) == 0 {
		return map[string]any{}
	}
	v, _ := buildTree(m, 0)
	return v
}

func buildTree(m *Merged, i int) (any, int) {
	e := &m.Events[i]
	switch e.Kind {
	case yamlevent.KindMapStart:
		out := map[string]any{}
		j := i + 1
		for j < int(e.End) {
			k := m.Text(j)
			var v any
			v, j = buildTree(m, j+1)
			out[k] = v
		}
		return out, int(e.End) + 1
	case yamlevent.KindSeqStart:
		var out []any
		j := i + 1
		for j < int(e.End) {
			var v any
			v, j = buildTree(m, j)
			out = append(out, v)
		}
		return out, int(e.End) + 1
	case yamlevent.KindScalar, yamlevent.KindKey:
		return yamlevent.Value(m.Tag(i), m.Text(i)), i + 1
	case yamlevent.KindMapEnd, yamlevent.KindSeqEnd, yamlevent.KindAlias, yamlevent.KindInvalid:
	}
	panic(fmt.Sprintf("unexpected %s at %d", e.Kind, i))
}

// treeDiff lists the differences of two trees as "kind pattern" lines, where the pattern names map
// keys that are names (resources, targets, variables, artifacts) "*" and list indexes "[*]".
func treeDiff(a, b any) []string {
	var out []string
	walkDiff(nil, a, b, &out)
	slices.Sort(out)
	return out
}

func walkDiff(p []string, a, b any, out *[]string) {
	am, aok := a.(map[string]any)
	bm, bok := b.(map[string]any)
	if aok && bok {
		keys := map[string]bool{}
		for k := range am {
			keys[k] = true
		}
		for k := range bm {
			keys[k] = true
		}
		for k := range keys {
			av, ina := am[k]
			bv, inb := bm[k]
			cp := append(slices.Clone(p), k)
			switch {
			case !ina:
				*out = append(*out, "only-new "+pattern(cp)+" new="+short(bv))
			case !inb:
				*out = append(*out, "only-oracle "+pattern(cp)+" oracle="+short(av))
			default:
				walkDiff(cp, av, bv, out)
			}
		}
		return
	}
	al, aok := a.([]any)
	bl, bok := b.([]any)
	if aok && bok && len(al) == len(bl) {
		for i := range al {
			walkDiff(append(slices.Clone(p), "["+strconv.Itoa(i)+"]"), al[i], bl[i], out)
		}
		return
	}
	if !reflect.DeepEqual(a, b) {
		*out = append(*out, fmt.Sprintf("value %s oracle=%s new=%s", pattern(p), short(a), short(b)))
	}
}

func short(v any) string {
	s := fmt.Sprintf("%#v", v)
	if len(s) > 80 {
		s = s[:80] + "..."
	}
	return s
}

func pattern(p []string) string {
	out := make([]string, len(p))
	for i, s := range p {
		switch {
		case strings.HasPrefix(s, "["):
			out[i] = "[*]"
		case i == 1 && (p[0] == "targets" || p[0] == "variables" || p[0] == "artifacts" || p[0] == "environments"),
			i == 2 && p[0] == "resources",
			i == 3 && p[0] == "targets" && (p[2] == "variables" || p[2] == "artifacts"),
			i == 4 && p[0] == "targets" && p[2] == "resources":
			out[i] = "*"
		default:
			out[i] = s
		}
	}
	return strings.Join(out, ".")
}

// specSchema reads the merge tables from the spec next to this package.
func specSchema(t testing.TB) (*Schema, string) {
	b, err := os.ReadFile(filepath.Join("..", "initialize.dspec"))
	require.NoError(t, err)
	s, err := SchemaFromSpec(string(b))
	require.NoError(t, err)
	return s, string(b)
}

// repoRoot is the root of the repository, from this package's folder.
var repoRoot = filepath.Join("..", "..", "..")
