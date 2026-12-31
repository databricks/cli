package testserver

import (
	"encoding/json"
	"net/http"
	"slices"

	"github.com/databricks/databricks-sdk-go/service/cleanrooms"
)

func (s *FakeWorkspace) CleanRoomRuleCreate(req Request, name string) Response {
	var create cleanrooms.CreateCleanRoomAutoApprovalRuleRequest
	if err := json.Unmarshal(req.Body, &create); err != nil {
		return cleanRoomInvalid(err.Error())
	}
	rule := create.AutoApprovalRule
	if (rule.AuthorCollaboratorAlias == "") == (rule.AuthorScope == "") {
		return cleanRoomInvalid("Set either author_collaborator_alias or author_scope")
	}

	defer s.LockUnlock()()

	room, ok := s.CleanRooms[name]
	if !ok {
		return cleanRoomNotFound(name)
	}
	info := room.RemoteDetailedInfo
	if info.PackageProviderCollaboratorAlias != "" {
		return cleanRoomInvalid("Packaged clean rooms do not support auto-approval")
	}
	if rule.AuthorScope != "" {
		if rule.AuthorScope != "ANY_AUTHOR" {
			return cleanRoomInvalid("author_scope must be ANY_AUTHOR")
		}
		if len(info.Collaborators) < 3 {
			return cleanRoomInvalid("ANY_AUTHOR requires at least three collaborators")
		}
	} else if rule.AuthorCollaboratorAlias == room.LocalCollaboratorAlias {
		return cleanRoomInvalid("The author cannot be the rule owner")
	}
	var author, runner bool
	for _, collaborator := range info.Collaborators {
		if collaborator.CollaboratorAlias == rule.AuthorCollaboratorAlias {
			author = true
		}
		if collaborator.CollaboratorAlias == rule.RunnerCollaboratorAlias {
			runner = true
		}
	}
	if !runner || (!author && rule.AuthorScope == "") {
		return cleanRoomInvalid("The runner and author must be clean room collaborators")
	}

	rule.CleanRoomName = name
	rule.RuleOwnerCollaboratorAlias = room.LocalCollaboratorAlias
	rule.RuleId = s.nextUUID()
	rule.CreatedAt = req.nowMilli()
	// The service lists the caller's rules newest first.
	s.CleanRoomRules[name] = slices.Insert(s.CleanRoomRules[name], 0, rule)
	return Response{Body: rule}
}

func (s *FakeWorkspace) CleanRoomRule(req Request) Response {
	defer s.LockUnlock()()

	name, id := req.Vars["clean_room"], req.Vars["rule_id"]
	rules := s.CleanRoomRules[name]
	for i, rule := range rules {
		if rule.RuleId == id {
			if req.Method == http.MethodDelete {
				s.CleanRoomRules[name] = slices.Delete(rules, i, i+1)
				return Response{}
			}
			return Response{Body: rule}
		}
	}
	return apiError(http.StatusNotFound, "RESOURCE_DOES_NOT_EXIST",
		"Rule "+id+" does not exist in clean room "+name)
}

func (s *FakeWorkspace) CleanRoomRulesList(req Request, name string) Response {
	defer s.LockUnlock()()

	if _, ok := s.CleanRooms[name]; !ok {
		return cleanRoomNotFound(name)
	}
	page, next, invalid := pageWithLimits(req, s.CleanRoomRules[name], 100, 1000)
	if invalid != nil {
		return *invalid
	}
	return Response{Body: cleanrooms.ListCleanRoomAutoApprovalRulesResponse{
		Rules:         slices.Clone(page),
		NextPageToken: next,
	}}
}
