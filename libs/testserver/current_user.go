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
	s.addHomeLocked(user.UserName)
}

// SetSessionUser makes user the caller of every request in this process, unless
// SetCurrentUser set one. Unlike SetCurrentUser it is not saved with the workspace: it
// follows the identity of the command that runs. So it adds no home directory either, which
// would be saved and outlive it; a deploy creates the folders under the home it uses.
func (s *FakeWorkspace) SetSessionUser(user iam.User) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.sessionUser = &user
}

func (s *FakeWorkspace) addHomeLocked(userName string) {
	for _, dir := range []string{"/Users/" + userName, "/Workspace/Users/" + userName} {
		if _, ok := s.directories[dir]; !ok {
			s.directories[dir] = workspace.ObjectInfo{ObjectType: "DIRECTORY", Path: dir, ObjectId: nextTreenodeID()}
		}
	}
}

// userOverride returns the user that replaces the token's. It does not lock: handlers call
// it while they hold the lock.
func (s *FakeWorkspace) userOverride() (iam.User, bool) {
	switch {
	case s == nil:
		return iam.User{}, false
	case s.currentUser != nil:
		return *s.currentUser, true
	case s.sessionUser != nil:
		return *s.sessionUser, true
	}
	return iam.User{}, false
}

// userOr returns the name of the user that replaces the token's, or name when none does.
func (s *FakeWorkspace) userOr(name string) string {
	if user, ok := s.userOverride(); ok {
		return user.UserName
	}
	return name
}

// callerFor returns the user a request with token acts as: the override, if one is set, or
// the token's user.
func (s *FakeWorkspace) callerFor(token string) iam.User {
	if user, ok := s.userOverride(); ok {
		return user
	}
	return userForToken(token)
}

// SeedRecord is the deployment a workspace was seeded from for one bundle target.
type SeedRecord struct {
	Lineage   string   `json:"lineage"`
	Serial    int      `json:"serial"`
	Seeded    []string `json:"seeded,omitempty"`
	NotSeeded []string `json:"not_seeded,omitempty"`

	// Skipped says why the workspace was not seeded from that deployment, if it was not.
	Skipped string `json:"skipped,omitempty"`
}

// SetSeeded records that the workspace was seeded for target. It is kept with the rest of
// the workspace, so that the record and the objects it describes are saved and lost together.
func (s *FakeWorkspace) SetSeeded(target string, record SeedRecord) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.seeded == nil {
		s.seeded = map[string]SeedRecord{}
	}
	s.seeded[target] = record
}

// Seeded returns what SetSeeded recorded for target.
func (s *FakeWorkspace) Seeded(target string) (SeedRecord, bool) {
	if s == nil {
		return SeedRecord{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	record, ok := s.seeded[target]
	return record, ok
}
