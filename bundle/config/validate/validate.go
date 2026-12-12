package validate

import (
	"context"

	"github.com/databricks/cli/bundle"
)

func Validate(ctx context.Context, b *bundle.Bundle, skipFolderPermissions bool) {
	mutators := []bundle.ReadOnlyMutator{
		FastValidate(),

		// Slow mutators that require network or file i/o. These are only
		// run in the `bundle validate` command.
		FilesToSync(),
	}
	if !skipFolderPermissions {
		mutators = append(mutators, ValidateFolderPermissions())
	}
	mutators = append(mutators, ValidateSyncPatterns())
	bundle.ApplyParallel(ctx, b, mutators...)
}
