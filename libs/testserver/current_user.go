package testserver

import (
	"github.com/databricks/databricks-sdk-go/service/iam"
	"github.com/databricks/databricks-sdk-go/service/workspace"
)

// SetCurrentUser makes user the caller of every request, whatever the token, and gives it a
// home directory. A workspace that stands in for another one answers with that one's user,
// so that paths and names derived from the user match.
func (s *FakeWorkspace) SetCurrentUser(user iam.User) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.currentUser = &user
	for _, dir := range []string{"/Users/" + user.UserName, "/Workspace/Users/" + user.UserName} {
		if _, ok := s.directories[dir]; !ok {
			s.directories[dir] = workspace.ObjectInfo{ObjectType: "DIRECTORY", Path: dir, ObjectId: nextTreenodeID()}
		}
	}
}

// CurrentUserOverride returns the user SetCurrentUser set, if any.
func (s *FakeWorkspace) CurrentUserOverride() (iam.User, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.currentUser == nil {
		return iam.User{}, false
	}
	return *s.currentUser, true
}
