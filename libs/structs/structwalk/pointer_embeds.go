package structwalk

import (
	"fmt"
	"reflect"
	"slices"
	"strings"

	"github.com/databricks/cli/libs/structs/structaccess"
	"github.com/databricks/cli/libs/structs/structpath"
)

// PointerEmbeds lists the structs that root embeds by pointer and flattens, as encoding/json
// does, at any depth WalkType reaches. A nil embedded pointer hides its promoted fields from
// structaccess, which walks values, while encoding/json still resolves names to them; embedding
// by value keeps the two in agreement. WalkType skips unexported fields, so an embedded pointer
// to an unexported struct is found by checking the fields of each struct WalkType visits; its
// own fields are not walked.
func PointerEmbeds(root reflect.Type) ([]string, error) {
	var found []string
	err := WalkType(root, func(path *structpath.PatternNode, typ reflect.Type, sf *reflect.StructField) bool {
		if sf != nil && typ.Kind() == reflect.Pointer && structaccess.IsFlattenedEmbed(*sf) {
			found = append(found, describePointerEmbed(path, typ))
		}
		st := typ
		for st.Kind() == reflect.Pointer {
			st = st.Elem()
		}
		if st.Kind() == reflect.Struct {
			for field := range st.Fields() {
				if !field.IsExported() && field.Type.Kind() == reflect.Pointer && structaccess.IsFlattenedEmbed(field) {
					found = append(found, describePointerEmbed(path, field.Type))
				}
			}
		}
		return true
	})
	slices.Sort(found)
	return found, err
}

func describePointerEmbed(path *structpath.PatternNode, typ reflect.Type) string {
	where := strings.TrimPrefix(path.String(), ".")
	if where == "" {
		where = "(root)"
	}
	return fmt.Sprintf("%s embeds %s by pointer", where, typ)
}
