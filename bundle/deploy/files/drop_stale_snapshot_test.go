package files_test

import (
	"net/http"
	"testing"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/deploy/files"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/experimental/mocks"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
)

// An error other than a 404 is left to lock.Acquire and Upload, which turn a 403 into
// a permission hint, so the check must not fail the deploy with the raw API error.
func TestDropStaleSnapshotIgnoresErrorsOtherThanMissing(t *testing.T) {
	const filePath = "/Workspace/Users/u/.bundle/b/default/files"
	b := &bundle.Bundle{Config: config.Root{Workspace: config.Workspace{FilePath: filePath, StatePath: filePath + "/state"}}}

	m := mocks.NewMockWorkspaceClient(t)
	m.GetMockWorkspaceAPI().EXPECT().
		GetStatusByPath(mock.Anything, filePath).
		Return(nil, &apierr.APIError{StatusCode: http.StatusForbidden, ErrorCode: "PERMISSION_DENIED", Message: "denied"}).
		Once()
	b.SetWorkpaceClient(m.WorkspaceClient)

	diags := bundle.Apply(t.Context(), b, files.DropStaleSnapshot())
	assert.Empty(t, diags)
}
