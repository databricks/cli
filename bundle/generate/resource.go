package generate

import (
	"fmt"
	"strings"

	"github.com/databricks/cli/bundle/internal/validation/generated"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/dyn/yamlsaver"
)

// ConvertResourceToValue serializes a bundle resource of the given resource key
// ("catalogs") for a generated YAML file. Nil fields are dropped and the remaining
// keys are sorted alphabetically.
//
// lifecycle is left out: for clusters and warehouses the remote read reports the
// current run state there, and writing it would make every deploy start or stop them.
//
// A resource missing a field its schema requires is rejected: the workspace did not
// return it, and the file would not deploy.
func ConvertResourceToValue(resourceKey string, resource any) (dyn.Value, error) {
	v, err := yamlsaver.ConvertToMapValue(resource, yamlsaver.NewOrder(nil), []string{"lifecycle"}, make(map[string]dyn.Value))
	if err != nil {
		return dyn.InvalidValue, err
	}

	var missing []string
	for _, field := range generated.RequiredFields["resources."+resourceKey+".*"] {
		if f := v.Get(field); f.Kind() == dyn.KindInvalid || f.Kind() == dyn.KindNil {
			missing = append(missing, field)
		}
	}
	if len(missing) > 0 {
		return dyn.InvalidValue, fmt.Errorf("generating %s is not supported yet: the workspace does not return the required field(s) %s", resourceKey, strings.Join(missing, ", "))
	}
	return v, nil
}
