package structwalk

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"

	"github.com/databricks/cli/libs/structs/structaccess"
	"github.com/databricks/cli/libs/structs/structpath"
)

// PointerEmbeds lists the structs that root embeds by pointer and flattens, as encoding/json
// does, at any depth. A nil embedded pointer hides its promoted fields from structaccess, which
// walks values, while encoding/json still resolves names to them; embedding by value keeps the
// two in agreement.
//
// WalkType skips unexported fields, but encoding/json and structaccess still descend an
// unexported embedded struct. So for each struct WalkType visits, an unexported embedded
// pointer is reported as well, and an unexported struct embedded by value is walked the same
// way, starting at the path of the struct that embeds it.
func PointerEmbeds(root reflect.Type) ([]string, error) {
	var found []string
	err := walkPointerEmbeds(root, "", map[reflect.Type]bool{}, &found)
	slices.Sort(found)
	return found, err
}

// walkPointerEmbeds walks root as if it sat at prefix. active holds the unexported embedded
// types being walked further up, so a pointer back to an enclosing type ends the walk while the
// same type at another path is still walked there.
func walkPointerEmbeds(root reflect.Type, prefix string, active map[reflect.Type]bool, found *[]string) error {
	var errs []error
	err := WalkType(root, func(path *structpath.PatternNode, typ reflect.Type, sf *reflect.StructField) bool {
		where := joinPath(prefix, path.String())
		if sf != nil && typ.Kind() == reflect.Pointer && structaccess.IsFlattenedEmbed(*sf) {
			*found = append(*found, describePointerEmbed(where, typ))
		}
		st := typ
		for st.Kind() == reflect.Pointer {
			st = st.Elem()
		}
		if st.Kind() != reflect.Struct {
			return true
		}
		for field := range st.Fields() {
			if field.IsExported() || !structaccess.IsFlattenedEmbed(field) {
				continue
			}
			if field.Type.Kind() == reflect.Pointer {
				*found = append(*found, describePointerEmbed(where, field.Type))
				continue
			}
			if !active[field.Type] {
				active[field.Type] = true
				errs = append(errs, walkPointerEmbeds(field.Type, where, active, found))
				delete(active, field.Type)
			}
		}
		return true
	})
	return errors.Join(append(errs, err)...)
}

// joinPath appends a path that WalkType printed, which has no leading dot for a field at its
// first level, to prefix.
func joinPath(prefix, path string) string {
	if prefix == "" || path == "" || strings.HasPrefix(path, ".") || strings.HasPrefix(path, "[") {
		return prefix + path
	}
	return prefix + "." + path
}

func describePointerEmbed(where string, typ reflect.Type) string {
	where = strings.TrimPrefix(where, ".")
	if where == "" {
		where = "(root)"
	}
	return fmt.Sprintf("%s embeds %s by pointer", where, typ)
}
