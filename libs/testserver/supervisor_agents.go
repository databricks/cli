package testserver

import (
	"encoding/json"
	"net/http"
	"regexp"
	"strings"
	"sync"

	"github.com/databricks/databricks-sdk-go/service/supervisoragents"
)

type fakeSupervisorAgent struct {
	agent    supervisoragents.SupervisorAgent
	examples map[string]supervisoragents.Example
	tools    map[string]supervisoragents.Tool
}

func addSupervisorAgentHandlers(server *Server) {
	const agents = "/api/2.1/supervisor-agents"
	const agent = agents + "/{agent}"
	const examples = agent + "/examples"
	const tools = agent + "/tools"

	server.Handle("POST", agents, createSupervisorAgent)
	server.Handle("GET", agents, listSupervisorAgents)
	server.Handle("POST", examples, withSupervisor(createSupervisorExample))
	server.Handle("GET", examples, withSupervisor(listSupervisorExamples))
	server.Handle("POST", tools, withSupervisor(createSupervisorTool))
	server.Handle("GET", tools, withSupervisor(listSupervisorTools))
	for _, method := range []string{"GET", "DELETE"} {
		server.Handle(method, agent, withSupervisor(supervisorAgent))
		server.Handle(method, examples+"/{example}", withSupervisor(supervisorExample))
		server.Handle(method, tools+"/{tool}", withSupervisor(supervisorTool))
	}
}

func withSupervisor(f func(*fakeSupervisorAgent, Request) Response) HandlerFunc {
	return func(req Request) any {
		defer req.Workspace.LockUnlock()()

		a := req.Workspace.SupervisorAgents[req.Vars["agent"]]
		if a == nil {
			return namedResourceNotFound("supervisor-agents/" + req.Vars["agent"])
		}
		return f(a, req)
	}
}

func createSupervisorAgent(req Request) any {
	var input supervisoragents.SupervisorAgent
	if err := json.Unmarshal(req.Body, &input); err != nil {
		return invalidParameter(err.Error())
	}
	if input.DisplayName == "" {
		return invalidParameter("display_name is required")
	}

	defer req.Workspace.LockUnlock()()

	for _, a := range req.Workspace.SupervisorAgents {
		if a.agent.DisplayName == input.DisplayName {
			return apiError(http.StatusConflict, "ALREADY_EXISTS",
				"Supervisor Agent "+input.DisplayName+" already exists")
		}
	}

	id := req.Workspace.nextUUID()
	agent := supervisoragents.SupervisorAgent{
		Name:              "supervisor-agents/" + id,
		SupervisorAgentId: id,
		DisplayName:       input.DisplayName,
		Description:       input.Description,
		Instructions:      input.Instructions,
		CreateTime:        nowTime(req.Workspace),
		Creator:           userForToken(req.Token).UserName,
	}
	req.Workspace.SupervisorAgents[id] = &fakeSupervisorAgent{
		agent:    agent,
		examples: map[string]supervisoragents.Example{},
		tools:    map[string]supervisoragents.Tool{},
	}
	return Response{Body: agent}
}

func supervisorAgent(a *fakeSupervisorAgent, req Request) Response {
	if req.Method == http.MethodDelete {
		delete(req.Workspace.SupervisorAgents, req.Vars["agent"])
		return Response{}
	}
	return Response{Body: a.agent}
}

func listSupervisorAgents(req Request) any {
	defer req.Workspace.LockUnlock()()

	var items []supervisoragents.SupervisorAgent
	for _, a := range listChildren(req.Workspace.SupervisorAgents, "") {
		items = append(items, a.agent)
	}
	return agentList(req, "supervisor_agents", items)
}

func createSupervisorExample(a *fakeSupervisorAgent, req Request) Response {
	var example supervisoragents.Example
	if err := json.Unmarshal(req.Body, &example); err != nil {
		return invalidParameter(err.Error())
	}
	if example.Question == "" || len(example.Guidelines) == 0 {
		return invalidParameter("question and guidelines are required")
	}
	example.ExampleId = req.Workspace.nextUUID()
	example.Name = a.agent.Name + "/examples/" + example.ExampleId
	a.examples[example.Name] = example
	return Response{Body: example}
}

func supervisorExample(a *fakeSupervisorAgent, req Request) Response {
	return getOrDeleteChild(req, a.examples, strings.TrimPrefix(req.URL.Path, "/api/2.1/"))
}

func listSupervisorExamples(a *fakeSupervisorAgent, req Request) Response {
	return agentList(req, "examples", listChildren(a.examples, ""))
}

var supervisorToolID = sync.OnceValue(func() *regexp.Regexp {
	return regexp.MustCompile(`^[A-Za-z0-9_.-]{4,63}$`)
})

func createSupervisorTool(a *fakeSupervisorAgent, req Request) Response {
	var input supervisoragents.Tool
	if err := json.Unmarshal(req.Body, &input); err != nil {
		return invalidParameter(err.Error())
	}
	id := req.URL.Query().Get("tool_id")
	if !supervisorToolID().MatchString(id) {
		return invalidParameter("invalid tool_id: " + id)
	}
	if !validToolSpec(input) {
		return invalidParameter("provide the specification matching tool_type")
	}
	name := a.agent.Name + "/tools/" + id
	if _, ok := a.tools[name]; ok {
		return apiError(http.StatusConflict, "ALREADY_EXISTS", name+" already exists")
	}
	tool := supervisoragents.Tool{
		Name:               name,
		ToolId:             id,
		ToolType:           input.ToolType,
		Description:        input.Description,
		App:                input.App,
		GenieSpace:         input.GenieSpace,
		KnowledgeAssistant: input.KnowledgeAssistant,
		UcConnection:       input.UcConnection,
		UcFunction:         input.UcFunction,
		Volume:             input.Volume,
	}
	a.tools[name] = tool
	return Response{Body: tool}
}

func validToolSpec(tool supervisoragents.Tool) bool {
	targets := map[string]string{}
	if tool.App != nil {
		targets["app"] = tool.App.Name
	}
	if tool.GenieSpace != nil {
		//nolint:staticcheck // The SDK still requires this ID for Genie space tools.
		targets["genie_space"] = tool.GenieSpace.Id
	}
	if tool.KnowledgeAssistant != nil {
		targets["knowledge_assistant"] = tool.KnowledgeAssistant.KnowledgeAssistantId
	}
	if tool.UcConnection != nil {
		targets["uc_connection"] = tool.UcConnection.Name
	}
	if tool.UcFunction != nil {
		targets["uc_function"] = tool.UcFunction.Name
	}
	if tool.Volume != nil {
		targets["volume"] = tool.Volume.Name
	}
	return len(targets) == 1 && targets[tool.ToolType] != ""
}

func supervisorTool(a *fakeSupervisorAgent, req Request) Response {
	return getOrDeleteChild(req, a.tools, strings.TrimPrefix(req.URL.Path, "/api/2.1/"))
}

func listSupervisorTools(a *fakeSupervisorAgent, req Request) Response {
	return agentList(req, "tools", listChildren(a.tools, ""))
}
