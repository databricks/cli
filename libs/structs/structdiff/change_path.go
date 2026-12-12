package structdiff

import (
	"fmt"
	"reflect"

	"github.com/databricks/cli/libs/structs/structaccess"
	"github.com/databricks/cli/libs/structs/structpath"
)

// ChangePath returns path spelled the way the paths of the Changes GetStructDiff returns spell it: each index
// into a slice that sliceKeys compares by key is replaced by the key of the element v holds there
// (tasks[0].task_key becomes tasks[task_key='main'].task_key), and each map key is in brackets
// (job_parameters.env becomes job_parameters['env']).
func ChangePath(v any, path *structpath.PathNode, sliceKeys map[string]KeyFunc) (*structpath.PathNode, error) {
	// result is what is returned; source is the same prefix as path spells it, by which v is read (a key in
	// result may be synthetic, such as a materialization set member's, and not readable).
	var result, source *structpath.PathNode
	for _, node := range path.AsSlice() {
		prev := source
		source = appendNode(source, node)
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
			elem, err := structaccess.Get(v, source)
			if err != nil {
				return nil, err
			}
			if elem == nil || !reflect.TypeOf(elem).AssignableTo(caller.argType) {
				return nil, fmt.Errorf("%s: element %T does not match the key function's %v", source, elem, caller.argType)
			}
			keyField, keyValue := caller.call(elem)
			result = structpath.NewKeyValue(result, keyField, keyValue)
		} else if key, value, ok := node.KeyValue(); ok {
			result = structpath.NewKeyValue(result, key, value)
		} else if key, ok := node.StringKey(); ok {
			container, err := structaccess.Get(v, prev)
			if err != nil {
				return nil, err
			}
			if isMap(container) {
				result = structpath.NewBracketString(result, key)
			} else {
				result = structpath.NewDotString(result, key)
			}
		} else {
			return nil, fmt.Errorf("unsupported path node in %s", path)
		}
	}
	return result, nil
}

func appendNode(prev, node *structpath.PathNode) *structpath.PathNode {
	if index, ok := node.Index(); ok {
		return structpath.NewIndex(prev, index)
	}
	if key, value, ok := node.KeyValue(); ok {
		return structpath.NewKeyValue(prev, key, value)
	}
	if key, ok := node.DotString(); ok {
		return structpath.NewDotString(prev, key)
	}
	key, _ := node.BracketString()
	return structpath.NewBracketString(prev, key)
}

func isMap(v any) bool {
	rv := reflect.ValueOf(v)
	for rv.Kind() == reflect.Pointer || rv.Kind() == reflect.Interface {
		if rv.IsNil() {
			return false
		}
		rv = rv.Elem()
	}
	return rv.Kind() == reflect.Map
}
