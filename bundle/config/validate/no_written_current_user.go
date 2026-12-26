package validate

import (
	"context"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/structs/structpath"
)

type noWrittenCurrentUser struct {
	bundle.RO
}

// NoWrittenCurrentUser rejects a workspace.current_user section in the configuration.
// The CLI fills the field in from the workspace, but a written section used to be
// taken as the current user instead, so paths and names followed a user the
// workspace never reported. It runs right after target selection, where the field
// holds only what the files wrote.
func NoWrittenCurrentUser() bundle.ReadOnlyMutator {
	return &noWrittenCurrentUser{}
}

func (m *noWrittenCurrentUser) Name() string {
	return "validate:no-written-current-user"
}

func (m *noWrittenCurrentUser) Apply(ctx context.Context, b *bundle.Bundle) diag.Diagnostics {
	if b.Config.Workspace.CurrentUser == nil {
		return nil
	}
	path := structpath.NewPath(nil, "workspace", "current_user")
	return diag.Diagnostics{{
		Severity:  diag.Error,
		Summary:   "workspace.current_user cannot be set in the configuration",
		Detail:    "The CLI sets workspace.current_user to the user it authenticates as. Remove the section; references such as ${workspace.current_user.short_name} keep working.",
		Locations: b.Config.GetLocationsOf(path),
		Paths:     []*structpath.PathNode{path},
	}}
}
