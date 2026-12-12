package structdiff

import (
	"fmt"
	"reflect"

	"github.com/databricks/cli/libs/structs/structaccess"
	"github.com/databricks/cli/libs/structs/structpath"
)

// KeyedPath returns path with each index into a slice that sliceKeys compares by key replaced by the key of
// the element v holds there, the way the paths of the Changes GetStructDiff returns spell it
// (tasks[0].task_key becomes tasks[task_key='main'].task_key).
func KeyedPath(v any, path *structpath.PathNode, sliceKeys map[string]KeyFunc) (*structpath.PathNode, error) {
	var result *structpath.PathNode
	for _, node := range path.AsSlice() {
		if index, ok := node.Index(); ok {
			keyFunc := sliceKeys[pathToPattern(result)]
			if keyFunc == nil {
				result = structpath.NewIndex(result, index)
				continue
			}
			caller, err := newKeyFuncCaller(keyFunc)
			if err != nil {
				return nil, err
			}
			elem, err := structaccess.Get(v, structpath.NewIndex(result, index))
			if err != nil {
				return nil, err
			}
			if elem == nil || !reflect.TypeOf(elem).AssignableTo(caller.argType) {
				return nil, fmt.Errorf("%s: element %T does not match the key function's %v", structpath.NewIndex(result, index), elem, caller.argType)
			}
			keyField, keyValue := caller.call(elem)
			result = structpath.NewKeyValue(result, keyField, keyValue)
		} else if key, value, ok := node.KeyValue(); ok {
			result = structpath.NewKeyValue(result, key, value)
		} else if key, ok := node.DotString(); ok {
			result = structpath.NewDotString(result, key)
		} else if key, ok := node.BracketString(); ok {
			result = structpath.NewBracketString(result, key)
		} else {
			return nil, fmt.Errorf("unsupported path node in %s", path)
		}
	}
	return result, nil
}
