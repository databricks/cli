package rules

import (
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/libs/tags"
	"github.com/databricks/databricks-sdk-go"
)

//spec:default workspace.current_user
func defaultCurrentUser(currentUser *config.User) *config.User {
	return currentUser
}

// Tagging is configured where the current user is read: that is where the workspace client is
// known to work.
//
//spec:output Tagging
//spec:arg user workspace.current_user@raw
func tagging(user *config.User, workspaceClient func() (*databricks.WorkspaceClient, error)) (tags.Cloud, bool) {
	if user != nil {
		return nil, false
	}
	w, err := workspaceClient()
	if err != nil {
		return nil, false
	}
	return tags.ForCloud(w.Config), true
}
