package streammerge

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/databricks/cli/bundle/spec/dspec"
)

// Schema is what the merge reads from the spec (bundle/spec/initialize.dspec): the merge class of a
// list by its path (the let merge_class, §7) and the shapes of a full variable definition in a target
// (the let var_def_shapes, L8). The merge has no other knowledge of the bundle schema.
type Schema struct {
	classes []classRule
	// varDefShapes are the sorted key sets of a full variable definition.
	varDefShapes [][]string
}

type classRule struct {
	re *regexp.Regexp
	// class is "append", "set" or "keyed"; key is the key field of a keyed list.
	class, key string
}

// SchemaFromSpec reads the merge classes and the variable definition shapes from the spec source.
func SchemaFromSpec(src string) (*Schema, error) {
	lets := map[string]string{}
	for _, d := range dspec.Parse(src).Lets {
		lets[d.Name] = d.Expr
	}
	rows, err := stringRows(lets["merge_class"])
	if err != nil {
		return nil, fmt.Errorf("merge_class: %w", err)
	}
	s := &Schema{}
	for _, r := range rows {
		if len(r) != 2 {
			return nil, fmt.Errorf("merge_class: a row is not [pattern, class]: %v", r)
		}
		re, err := regexp.Compile(r[0])
		if err != nil {
			return nil, fmt.Errorf("merge_class: %w", err)
		}
		c := classRule{re: re, class: r[1]}
		if k, ok := strings.CutPrefix(r[1], "keyed("); ok {
			c.class, c.key = "keyed", strings.TrimSuffix(k, ")")
		}
		s.classes = append(s.classes, c)
	}
	if s.varDefShapes, err = stringRows(lets["var_def_shapes"]); err != nil {
		return nil, fmt.Errorf("var_def_shapes: %w", err)
	}
	for _, shape := range s.varDefShapes {
		slices.Sort(shape)
	}
	return s, nil
}

// stringRows reads a let that is a list of lists of string literals. A string literal of the spec is
// raw: its text between the quotes, as the interpreter reads it.
func stringRows(expr string) ([][]string, error) {
	e, err := dspec.ParseExpr(expr, map[string]bool{})
	if err != nil {
		return nil, err
	}
	outer, ok := e.(*dspec.ListLit)
	if !ok {
		return nil, fmt.Errorf("not a list: %s", expr)
	}
	var rows [][]string
	for _, el := range outer.Elems {
		inner, ok := el.(*dspec.ListLit)
		if !ok {
			return nil, fmt.Errorf("not a list of lists: %s", expr)
		}
		var row []string
		for _, x := range inner.Elems {
			lit, ok := x.(*dspec.Lit)
			if !ok || lit.Kind != dspec.LitStr {
				return nil, fmt.Errorf("not a string: %s", expr)
			}
			row = append(row, strings.Trim(lit.Text, `"`))
		}
		rows = append(rows, row)
	}
	return rows, nil
}

// classOf is the merge class of the list at path (dotted, "[i]" for an index): the first rule that
// matches. The table names the lists of a resource by its type, without "resources.".
func (s *Schema) classOf(path string) (class, key string) {
	p := strings.TrimPrefix(path, "resources.")
	for _, c := range s.classes {
		if c.re.MatchString(p) {
			return c.class, c.key
		}
	}
	return "append", ""
}

// fullVarDef reports whether sorted keys are the keys of a full variable definition.
func (s *Schema) fullVarDef(keys []string) bool {
	for _, shape := range s.varDefShapes {
		if slices.Equal(shape, keys) {
			return true
		}
	}
	return false
}
