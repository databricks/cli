package convert

import (
	"fmt"

	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/dyn"
)

type TypeError struct {
	value dyn.Value
	msg   string
}

func (e TypeError) Error() string {
	// A value created in code has no location.
	if e.value.Location() == (diag.Location{}) {
		return e.msg
	}
	return fmt.Sprintf("%s: %s", e.value.Location(), e.msg)
}
