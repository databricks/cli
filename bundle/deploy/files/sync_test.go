package files

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestProtectedSyncPaths(t *testing.T) {
	files := "/Workspace/Users/u/.bundle/b/default/files"
	tests := []struct {
		statePath string
		want      []string
	}{
		{"/Workspace/Users/u/.bundle/b/default/state", nil},
		{files + "/state", []string{"state"}},
		{files + "/a/state/", []string{"a/state"}},
		{files, []string{"deploy.lock"}},
		{files + "-state", nil},
		{"/Workspace/Users/u/.bundle/b/default", nil},
	}
	for _, tc := range tests {
		assert.Equal(t, tc.want, protectedSyncPaths(files, tc.statePath), tc.statePath)
	}
	assert.Nil(t, protectedSyncPaths("", files))
}
