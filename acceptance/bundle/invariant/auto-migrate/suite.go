// Package automigrate checks that a deploy over Terraform state migrates it and leaves nothing to plan.
package automigrate

import (
	"github.com/databricks/cli/acceptance/bundle/invariant"
	"github.com/databricks/cli/acceptance/bundle/invariant/migrate"
)

func init() {
	invariant.Register("auto-migrate", func(v invariant.Variant) { migrate.Run(v, true) })
}
