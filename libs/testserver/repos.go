package testserver

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/databricks/databricks-sdk-go/service/workspace"
)

// fakeHeadCommitID is the commit the fake reports a clone is checked out to.
// Nothing is cloned here, so the remote's real HEAD is unknowable. The counting
// prefix marks it as synthetic, so it is not mistaken for a real sha.
const fakeHeadCommitID = "0a1b2c3d4e5f6a7b8e7dadd73e50a69d8ba47d8f"

func (s *FakeWorkspace) ReposCreate(req Request) Response {
	defer s.LockUnlock()()

	var repoReq workspace.CreateRepoRequest

	if err := json.Unmarshal(req.Body, &repoReq); err != nil {
		return Response{
			Body:       fmt.Sprintf("internal error: %s", err),
			StatusCode: http.StatusInternalServerError,
		}
	}

	// The real API stores the path with duplicate and trailing slashes collapsed, so get, get-status
	// and workspace list report it cleaned, while the create response echoes it as sent. A create at
	// an existing repo's path, as stored or with duplicate or trailing slashes, returns that repo as
	// stored when it names the same remote, with or without the ".git" suffix, and is refused
	// otherwise (AWS, 2026-12). path.Clean also resolves dot segments, which the real repos create
	// API rejects; the fake keeps the /Workspace spelling of a path apart, so a create there makes a
	// second repo.
	// Repos created without a path all share the "" key without being at one path, so each such
	// create makes a new repo.
	repoPath := cleanWorkspacePath(repoReq.Path)
	if existingId, ok := s.repoIdByPath[repoPath]; ok && repoPath != "" {
		existing := s.Repos[strconv.FormatInt(existingId, 10)]
		if strings.TrimSuffix(existing.Url, ".git") != strings.TrimSuffix(repoReq.Url, ".git") {
			return Response{
				StatusCode: http.StatusBadRequest,
				Body: map[string]string{
					"error_code": "RESOURCE_ALREADY_EXISTS",
					"message":    fmt.Sprintf("a Workspace object at path %s already exists. Try a different path for your Git folder or rename the existing Workspace object.", repoPath),
				},
			}
		}
		return Response{
			Body: existing,
		}
	}

	repoId := nextTreenodeID()
	id := strconv.FormatInt(repoId, 10)

	repoInfo := workspace.RepoInfo{
		Id:           repoId,
		Path:         repoPath,
		Provider:     repoReq.Provider,
		Url:          repoReq.Url,
		Branch:       "main",
		HeadCommitId: fakeHeadCommitID,
	}

	s.Repos[id] = repoInfo
	s.repoIdByPath[repoInfo.Path] = repoId

	created := repoInfo
	created.Path = repoReq.Path
	return Response{
		Body: created,
	}
}

func (s *FakeWorkspace) ReposUpdate(req Request) Response {
	defer s.LockUnlock()()

	var repoReq workspace.UpdateRepoRequest

	if err := json.Unmarshal(req.Body, &repoReq); err != nil {
		return Response{
			Body:       fmt.Sprintf("internal error: %s", err),
			StatusCode: http.StatusInternalServerError,
		}
	}

	repoInfo, ok := s.Repos[req.Vars["repo_id"]]
	if !ok {
		return Response{
			StatusCode: 404,
		}
	}

	newRepoInfo := repoInfo

	if repoReq.Branch != "" {
		newRepoInfo.Branch = repoReq.Branch
	}

	s.Repos[req.Vars["repo_id"]] = newRepoInfo

	return Response{
		Body: newRepoInfo,
	}
}

func (s *FakeWorkspace) ReposDelete(req Request) Response {
	defer s.LockUnlock()()

	repoInfo, ok := s.Repos[req.Vars["repo_id"]]
	if !ok {
		return Response{
			StatusCode: 404,
		}
	}

	delete(s.Repos, req.Vars["repo_id"])
	delete(s.repoIdByPath, repoInfo.Path)
	// The clone goes with the repo, including what was written into it. A dashboard in it is
	// deleted, as on a recursive workspace delete of the Git folder (AWS, 2026-12).
	if repoInfo.Path != "" {
		s.deleteDashboardsUnder(repoInfo.Path, false)
		s.removePathsUnder(repoInfo.Path)
	}
	return Response{}
}
