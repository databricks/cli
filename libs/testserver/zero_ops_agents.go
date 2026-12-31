package testserver

import (
	"encoding/json"
	"strconv"
	"strings"

	sdktime "github.com/databricks/databricks-sdk-go/common/types/time"
	"github.com/databricks/databricks-sdk-go/service/zeroops"
)

const zeroOpsAgentNamePrefix = "agents/"

func (s *FakeWorkspace) ZeroOpsAgentCreate(req Request) Response {
	defer s.LockUnlock()()

	var agent zeroops.ZeroOpsAgent
	if err := json.Unmarshal(req.Body, &agent); err != nil {
		return zeroOpsAgentInvalidRequest("invalid request body: " + err.Error())
	}
	if resp := validateZeroOpsAgent(&agent, userForToken(req.Token).UserName); resp != nil {
		return *resp
	}

	agentID := req.URL.Query().Get("zero_ops_agent_id")
	if agentID == "" {
		agentID = strconv.FormatInt(s.nextID(), 10)
	}
	if _, exists := s.ZeroOpsAgents[agentID]; exists {
		return Response{
			StatusCode: 409,
			Body: map[string]string{
				"error_code": "ALREADY_EXISTS",
				"message":    "ZeroOps agent already exists",
			},
		}
	}
	agent.Name = zeroOpsAgentNamePrefix + agentID
	now := sdktime.New(s.now())
	agent.CreateTime = now
	agent.UpdateTime = now

	s.ZeroOpsAgents[agentID] = agent
	s.ZeroOpsNotifications[agentID] = zeroops.ZeroOpsAgentNotificationSubscription{
		Name: agent.Name + "/notificationSubscription",
	}
	return Response{Body: agent}
}

func (s *FakeWorkspace) ZeroOpsAgentsList(req Request) Response {
	defer s.LockUnlock()()

	agents := listChildren(s.ZeroOpsAgents, "")
	page, next, invalid := pageWithLimits(req, agents, 20, 20)
	if invalid != nil {
		return *invalid
	}
	return Response{Body: zeroops.ListZeroOpsAgentsResponse{
		ZeroOpsAgents: page,
		NextPageToken: next,
	}}
}

func (s *FakeWorkspace) ZeroOpsAgentGet(req Request) Response {
	defer s.LockUnlock()()

	agent, ok := s.ZeroOpsAgents[req.Vars["zero_ops_agent_id"]]
	if !ok {
		return zeroOpsAgentNotFound()
	}
	return Response{Body: agent}
}

// ZeroOpsAgentUpdate applies the fields named in update_mask, clearing the
// ones the body omits, and rejects unknown paths, matching the API contract.
func (s *FakeWorkspace) ZeroOpsAgentUpdate(req Request) Response {
	defer s.LockUnlock()()

	agentID := req.Vars["zero_ops_agent_id"]
	agent, ok := s.ZeroOpsAgents[agentID]
	if !ok {
		return zeroOpsAgentNotFound()
	}

	var body zeroops.ZeroOpsAgent
	if err := json.Unmarshal(req.Body, &body); err != nil {
		return zeroOpsAgentInvalidRequest("invalid request body: " + err.Error())
	}

	mask := req.URL.Query().Get("update_mask")
	if mask == "" {
		return zeroOpsAgentInvalidRequest("update_mask is required")
	}
	var caller string
	for path := range strings.SplitSeq(mask, ",") {
		switch path {
		case "*":
			caller = userForToken(req.Token).UserName
			agent.AutomaticMaintenance = body.AutomaticMaintenance
			agent.DisplayName = body.DisplayName
			agent.Description = body.Description
			agent.RunAs = body.RunAs
			agent.PauseStatus = body.PauseStatus
			agent.Scope = body.Scope
			agent.CustomInstructionsPath = body.CustomInstructionsPath
		case "automatic_maintenance":
			agent.AutomaticMaintenance = body.AutomaticMaintenance
		case "display_name":
			agent.DisplayName = body.DisplayName
		case "description":
			agent.Description = body.Description
		case "run_as":
			caller = userForToken(req.Token).UserName
			agent.RunAs = body.RunAs
		case "pause_status":
			agent.PauseStatus = body.PauseStatus
		case "scope":
			agent.Scope = body.Scope
		case "custom_instructions_path":
			agent.CustomInstructionsPath = body.CustomInstructionsPath
		default:
			return zeroOpsAgentInvalidRequest("unknown update_mask path: " + path)
		}
	}
	if resp := validateZeroOpsAgent(&agent, caller); resp != nil {
		return *resp
	}
	agent.UpdateTime = sdktime.New(s.now())

	s.ZeroOpsAgents[agentID] = agent
	return Response{Body: agent}
}

func (s *FakeWorkspace) ZeroOpsAgentDelete(req Request) Response {
	defer s.LockUnlock()()

	agentID := req.Vars["zero_ops_agent_id"]
	if _, ok := s.ZeroOpsAgents[agentID]; !ok {
		return zeroOpsAgentNotFound()
	}
	delete(s.ZeroOpsAgents, agentID)
	delete(s.Permissions, "/zero-ops-agents/"+agentID)
	delete(s.ZeroOpsNotifications, agentID)
	return Response{}
}

func validateZeroOpsAgent(agent *zeroops.ZeroOpsAgent, caller string) *Response {
	agent.DisplayName = strings.TrimSpace(agent.DisplayName)
	if agent.RunAs == nil {
		return new(zeroOpsAgentInvalidRequest("run_as is required"))
	}
	if caller != "" && agent.RunAs.UserName != "" && agent.RunAs.UserName != caller {
		return &Response{
			StatusCode: 403,
			Body:       map[string]string{"error_code": "PERMISSION_DENIED", "message": "run_as.user_name must be the caller"},
		}
	}
	if agent.Scope != nil {
		for _, include := range agent.Scope.Include {
			if tag := include.Tag; tag != nil {
				tag.Key = strings.TrimSpace(tag.Key)
				tag.Value = strings.TrimSpace(tag.Value)
			}
		}
	}
	return nil
}

// zeroOpsAgentNotFound matches the API's response for a missing agent, which
// does not distinguish it from one the caller cannot see.
func zeroOpsAgentNotFound() Response {
	return Response{
		StatusCode: 404,
		Body: map[string]string{
			"error_code": "NOT_FOUND",
			"message":    "ZeroOps configuration does not exist for the caller",
		},
	}
}

func zeroOpsAgentInvalidRequest(message string) Response {
	return Response{
		StatusCode: 400,
		Body: map[string]string{
			"error_code": "INVALID_PARAMETER_VALUE",
			"message":    message,
		},
	}
}
