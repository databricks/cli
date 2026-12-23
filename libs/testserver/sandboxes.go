package testserver

import (
	"encoding/json"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"uuid"

	"github.com/databricks/databricks-sdk-go/service/sandbox"
)

var sandboxResourceID = sync.OnceValue(func() *regexp.Regexp {
	return regexp.MustCompile(`^[a-z]([a-z0-9-]{0,61}[a-z0-9])?$`)
})

func sandboxNotFound() Response {
	return apiError(404, "NOT_FOUND", "Sandbox not found")
}

func (s *FakeWorkspace) SandboxesCreate(req Request) Response {
	var sb sandbox.Sandbox
	if err := json.Unmarshal(req.Body, &sb); err != nil {
		return apiError(400, "INVALID_PARAMETER_VALUE", "Invalid sandbox")
	}
	id := req.URL.Query().Get("sandbox_id")
	if _, err := uuid.Parse(id); !sandboxResourceID().MatchString(id) || err == nil {
		return apiError(400, "INVALID_PARAMETER_VALUE", "Invalid sandbox_id")
	}
	defer s.LockUnlock()()
	if _, exists := s.Sandboxes[id]; exists {
		return apiError(409, "RESOURCE_ALREADY_EXISTS", "Sandbox already exists")
	}
	delete(s.deletedSandboxes, id)
	sb.Name = "sandboxes/" + id
	sb.Status = &sandbox.SandboxStatus{State: sandbox.SandboxStateSandboxStatePending}
	s.Sandboxes[id] = sb
	return Response{Body: sb}
}

func (s *FakeWorkspace) SandboxesGet(id string) Response {
	defer s.LockUnlock()()
	sb, ok := s.Sandboxes[id]
	if !ok {
		return sandboxNotFound()
	}
	// Complete accepted provisioning on the first poll, without real-time sleeps.
	if sb.Status != nil && sb.Status.State == sandbox.SandboxStateSandboxStatePending {
		sb.Status = &sandbox.SandboxStatus{State: sandbox.SandboxStateSandboxStateRunning}
		s.Sandboxes[id] = sb
	}
	// Expose STOPPING once before completing teardown on the next read.
	if sb.Status != nil && sb.Status.State == sandbox.SandboxStateSandboxStateStopping {
		stopped := sb
		stopped.Status = &sandbox.SandboxStatus{State: sandbox.SandboxStateSandboxStateStopped}
		s.Sandboxes[id] = stopped
	}
	return Response{Body: sb}
}

func (s *FakeWorkspace) SandboxesList(req Request) Response {
	defer s.LockUnlock()()
	ids := make([]string, 0, len(s.Sandboxes))
	for id := range s.Sandboxes {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	page, nextPageToken, invalid := pageByOffset(req, ids, "page_size")
	if invalid != nil {
		return *invalid
	}
	resp := sandbox.ListSandboxesResponse{NextPageToken: nextPageToken}
	for _, id := range page {
		resp.Sandboxes = append(resp.Sandboxes, s.Sandboxes[id])
	}
	return Response{Body: resp}
}

func (s *FakeWorkspace) SandboxesUpdate(req Request, id string) Response {
	var update sandbox.Sandbox
	if err := json.Unmarshal(req.Body, &update); err != nil {
		return apiError(400, "INVALID_PARAMETER_VALUE", "Invalid sandbox")
	}
	mask := req.URL.Query().Get("update_mask")
	if mask == "" {
		return apiError(400, "INVALID_PARAMETER_VALUE", "update_mask is required")
	}
	for field := range strings.SplitSeq(mask, ",") {
		if field != "display_name" && field != "spec.compute.inactivity_timeout" {
			return apiError(400, "INVALID_PARAMETER_VALUE", "Invalid update_mask")
		}
		if field == "spec.compute.inactivity_timeout" && (update.Spec == nil || update.Spec.Compute == nil || update.Spec.Compute.InactivityTimeout == nil) {
			return apiError(400, "INVALID_PARAMETER_VALUE", "inactivity_timeout is required")
		}
	}
	defer s.LockUnlock()()
	sb, ok := s.Sandboxes[id]
	if !ok {
		return sandboxNotFound()
	}
	for field := range strings.SplitSeq(mask, ",") {
		switch field {
		case "display_name":
			sb.DisplayName = update.DisplayName
		case "spec.compute.inactivity_timeout":
			spec := sandbox.SandboxSpec{}
			compute := sandbox.ComputeSpec{}
			if sb.Spec != nil {
				spec = *sb.Spec
				if sb.Spec.Compute != nil {
					compute = *sb.Spec.Compute
				}
			}
			compute.InactivityTimeout = update.Spec.Compute.InactivityTimeout
			spec.Compute = &compute
			sb.Spec = &spec
		}
	}
	s.Sandboxes[id] = sb
	return Response{Body: sb}
}

func (s *FakeWorkspace) SandboxesDelete(id string) Response {
	defer s.LockUnlock()()
	if _, ok := s.Sandboxes[id]; !ok {
		return sandboxNotFound()
	}
	delete(s.Sandboxes, id)
	delete(s.sandboxFiles, id)
	delete(s.sandboxCommands, id)
	if s.deletedSandboxes == nil {
		s.deletedSandboxes = map[string]bool{}
	}
	s.deletedSandboxes[id] = true
	return Response{}
}

func (s *FakeWorkspace) SandboxesSetState(id string, state sandbox.SandboxState) Response {
	defer s.LockUnlock()()
	sb, ok := s.Sandboxes[id]
	if !ok {
		return sandboxNotFound()
	}
	if state == sandbox.SandboxStateSandboxStateRunning && sb.Status != nil && sb.Status.State != sandbox.SandboxStateSandboxStateStopped {
		return apiError(400, "FAILED_PRECONDITION", "Sandbox must be stopped before starting")
	}
	if state == sandbox.SandboxStateSandboxStateRunning {
		state = sandbox.SandboxStateSandboxStatePending
	} else if state == sandbox.SandboxStateSandboxStateStopped && sb.Status != nil && sb.Status.State != sandbox.SandboxStateSandboxStateStopped {
		state = sandbox.SandboxStateSandboxStateStopping
	}
	sb.Status = &sandbox.SandboxStatus{State: state}
	s.Sandboxes[id] = sb
	return Response{Body: sb}
}

// Simulate echo so a test can populate command history without running host processes.
func sandboxExecuteCommand(req Request) any {
	var exec sandbox.ExecuteCommandSyncRequest
	if err := json.Unmarshal(req.Body, &exec); err != nil || exec.Cmd == "" {
		return apiError(400, "INVALID_ARGUMENT", "A command is required")
	}
	s := req.Workspace
	defer s.LockUnlock()()
	id := req.Vars["sandbox_id"]
	if _, ok := s.Sandboxes[id]; !ok {
		return sandboxNotFound()
	}
	if exec.Cmd != "echo" && exec.Cmd != "/bin/echo" {
		return apiError(400, "INVALID_ARGUMENT", "Test server only supports echo")
	}

	cmd := sandbox.Command{
		CommandId:       nextUUID(),
		Cmd:             exec.Cmd,
		Args:            exec.Args,
		Finished:        true,
		ForceSendFields: []string{"ExitCode"},
	}
	s.sandboxCommands[id] = append(s.sandboxCommands[id], cmd)
	return sandbox.ExecuteCommandSyncResponse{
		CommandId:       cmd.CommandId,
		Stdout:          strings.Join(exec.Args, " ") + "\n",
		Status:          sandbox.ExecuteCommandStatusExecuteCommandStatusCompleted,
		ForceSendFields: []string{"ExitCode"},
	}
}

func sandboxListCommands(req Request) any {
	s := req.Workspace
	defer s.LockUnlock()()
	id := req.Vars["sandbox_id"]
	if _, ok := s.Sandboxes[id]; !ok {
		return sandboxNotFound()
	}
	if n, _ := strconv.Atoi(req.URL.Query().Get("page_size")); n < 0 {
		return apiError(400, "INVALID_ARGUMENT", "page_size must not be negative")
	}
	// SandboxInterface.ListCommands specifies newest first, so reverse before paging.
	commands := slices.Clone(s.sandboxCommands[id])
	slices.Reverse(commands)
	page, next, invalid := pageByOffset(req, commands, "page_size")
	if invalid != nil {
		return *invalid
	}
	return sandbox.ListCommandsResponse{Commands: page, NextPageToken: next}
}
