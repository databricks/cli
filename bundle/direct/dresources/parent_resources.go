package dresources

import (
	"fmt"
	"strings"

	"github.com/databricks/cli/libs/structs/structaccess"
)

func (rule ParentResourceRule) ParentID(id string, state any) (string, error) {
	if rule.IDPrefix {
		separator := strings.LastIndexByte(id, '.')
		if separator <= 0 {
			return "", fmt.Errorf("expected a qualified resource ID, got %q", id)
		}
		return id[:separator], nil
	}

	value, err := structaccess.Get(state, rule.Field)
	if err != nil || value == nil {
		return "", err
	}
	parentID, ok := value.(string)
	if !ok {
		return "", fmt.Errorf("parent field %s is not a string", rule.Field)
	}
	return parentID, nil
}
