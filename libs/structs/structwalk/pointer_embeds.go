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
// by value keeps the two in agreement. An embedded pointer to an unexported struct is not
// reported: WalkType skips unexported fields.
func PointerEmbeds(root reflect.Type) ([]string, error) {
	var found []string
	err := WalkType(root, func(path *structpath.PatternNode, typ reflect.Type, sf *reflect.StructField) bool {
		if sf != nil && typ.Kind() == reflect.Pointer && structaccess.IsFlattenedEmbed(*sf) {
			where := strings.TrimPrefix(path.String(), ".")
			if where == "" {
				where = "(root)"
			}
			found = append(found, fmt.Sprintf("%s embeds %s by pointer", where, typ))
		}
		return true
	})
	slices.Sort(found)
	return found, err
}
