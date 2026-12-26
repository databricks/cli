package mutator

import (
	"context"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/structs/structpath"
)

type dropWrittenCurrentUser struct{}

// DropWrittenCurrentUser removes a workspace.current_user section that the
// configuration wrote and records where it was. The CLI fills the field in from the
// workspace; a written section used to be taken as the current user instead. Commands
// that only load the bundle ignore it; validate.WrittenCurrentUser reports it in the
// initialize phase. It runs right after target selection, where the field holds only
// what the files wrote, so Go callers that set the user later are unaffected.
func DropWrittenCurrentUser() bundle.Mutator {
	return &dropWrittenCurrentUser{}
}

func (m *dropWrittenCurrentUser) Name() string {
	return "DropWrittenCurrentUser"
}

func (m *dropWrittenCurrentUser) Apply(ctx context.Context, b *bundle.Bundle) diag.Diagnostics {
	if b.Config.Workspace.CurrentUser == nil {
		return nil
	}
	b.CurrentUserWritten = true
	b.CurrentUserWrittenAt = b.Config.GetLocationsOf(structpath.NewPath(nil, "workspace", "current_user"))
	b.Config.Workspace.CurrentUser = nil
	return nil
}
