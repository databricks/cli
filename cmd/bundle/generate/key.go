package generate

import (
	"fmt"

	"github.com/databricks/cli/libs/textutil"
)

// resourceKeyFromName derives the resource key from the resource's name when --key is not set.
// A name without letters or digits normalizes to an empty key, which no bundle can load.
func resourceKeyFromName(name string) (string, error) {
	key := textutil.NormalizeString(name)
	if key == "" {
		return "", fmt.Errorf("cannot derive a resource key from the name %q; use --key to set one", name)
	}
	return key, nil
}
