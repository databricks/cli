package validate

import (
	"context"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/structs/structpath"
)

type writtenCurrentUser struct {
	bundle.RO
}

// WrittenCurrentUser reports a workspace.current_user section the configuration wrote
// (recorded by mutator.DropWrittenCurrentUser) as an error.
func WrittenCurrentUser() bundle.ReadOnlyMutator {
	return &writtenCurrentUser{}
}

func (m *writtenCurrentUser) Name() string {
	return "validate:written-current-user"
}

func (m *writtenCurrentUser) Apply(ctx context.Context, b *bundle.Bundle) diag.Diagnostics {
	if !b.CurrentUserWritten {
		return nil
	}
	return diag.Diagnostics{{
		Severity:  diag.Error,
		Summary:   "workspace.current_user cannot be set in the configuration",
		Detail:    "The CLI sets workspace.current_user to the user it authenticates as. Remove the section; references such as ${workspace.current_user.short_name} keep working.",
		Locations: b.CurrentUserWrittenAt,
		Paths:     []*structpath.PathNode{structpath.NewPath(nil, "workspace", "current_user")},
	}}
}
