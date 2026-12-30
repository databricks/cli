package resourcemutator

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/permissions"
	"github.com/databricks/cli/libs/diag"
)

type validatePermissionLevels struct{}

// ValidatePermissionLevels rejects a top-level permission whose level no resource accepts. It runs
// before the rules of the resources copy the permissions, so the error stops the run before Python
// sees the bundle, as it did when ApplyBundlePermissions checked the levels.
func ValidatePermissionLevels() bundle.Mutator {
	return &validatePermissionLevels{}
}

func (m *validatePermissionLevels) Name() string {
	return "ValidatePermissionLevels"
}

func (m *validatePermissionLevels) Apply(_ context.Context, b *bundle.Bundle) diag.Diagnostics {
	for _, p := range b.Config.Permissions {
		if !slices.Contains(permissions.AllowedLevels, string(p.Level)) {
			return diag.FromErr(fmt.Errorf("invalid permission level: %s, allowed values: [%s]", p.Level, strings.Join(permissions.AllowedLevels, ", ")))
		}
	}
	return nil
}
