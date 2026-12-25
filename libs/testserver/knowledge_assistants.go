package testserver

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"

	"github.com/databricks/databricks-sdk-go/service/knowledgeassistants"
)

type fakeKnowledgeAssistant struct {
	assistant knowledgeassistants.KnowledgeAssistant
	examples  map[string]knowledgeassistants.Example
	sources   map[string]knowledgeassistants.KnowledgeSource
}

func addKnowledgeAssistantHandlers(server *Server) {
	const assistants = "/api/2.1/knowledge-assistants"
	const assistant = assistants + "/{assistant}"
	const examples = assistant + "/examples"
	const sources = assistant + "/knowledge-sources"

	server.Handle("POST", assistants, createKnowledgeAssistant)
	server.Handle("GET", assistants, listKnowledgeAssistants)
	server.Handle("POST", examples, withAssistant(createAssistantExample))
	server.Handle("GET", examples, withAssistant(listAssistantExamples))
	server.Handle("POST", sources, withAssistant(createKnowledgeSource))
	server.Handle("GET", sources, withAssistant(listKnowledgeSources))
	server.Handle("POST", sources+":sync", withAssistant(syncKnowledgeSources))
	for _, method := range []string{"GET", "DELETE"} {
		server.Handle(method, assistant, withAssistant(knowledgeAssistant))
		server.Handle(method, examples+"/{example}", withAssistant(assistantExample))
		server.Handle(method, sources+"/{source}", withAssistant(knowledgeSource))
	}
}

func withAssistant(f func(*fakeKnowledgeAssistant, Request) Response) HandlerFunc {
	return func(req Request) any {
		defer req.Workspace.LockUnlock()()

		a := req.Workspace.KnowledgeAssistants[req.Vars["assistant"]]
		if a == nil {
			return namedResourceNotFound("knowledge-assistants/" + req.Vars["assistant"])
		}
		return f(a, req)
	}
}

func createKnowledgeAssistant(req Request) any {
	var input knowledgeassistants.KnowledgeAssistant
	if err := json.Unmarshal(req.Body, &input); err != nil {
		return invalidParameter(err.Error())
	}
	if input.DisplayName == "" || input.Description == "" {
		return invalidParameter("display_name and description are required")
	}

	defer req.Workspace.LockUnlock()()

	for _, a := range req.Workspace.KnowledgeAssistants {
		if a.assistant.DisplayName == input.DisplayName {
			return apiError(http.StatusConflict, "ALREADY_EXISTS",
				"Knowledge Assistant "+input.DisplayName+" already exists")
		}
	}

	id := req.Workspace.nextUUID()
	assistant := knowledgeassistants.KnowledgeAssistant{
		Name:         "knowledge-assistants/" + id,
		DisplayName:  input.DisplayName,
		Description:  input.Description,
		Instructions: input.Instructions,
		CreateTime:   nowTime(req.Workspace),
		Creator:      userForToken(req.Token).UserName,
		State:        knowledgeassistants.KnowledgeAssistantStateActive,
	}
	req.Workspace.KnowledgeAssistants[id] = &fakeKnowledgeAssistant{
		assistant: assistant,
		examples:  map[string]knowledgeassistants.Example{},
		sources:   map[string]knowledgeassistants.KnowledgeSource{},
	}
	return Response{Body: assistant}
}

func knowledgeAssistant(a *fakeKnowledgeAssistant, req Request) Response {
	if req.Method == http.MethodDelete {
		delete(req.Workspace.KnowledgeAssistants, req.Vars["assistant"])
		return Response{}
	}
	return Response{Body: a.assistant}
}

func listKnowledgeAssistants(req Request) any {
	defer req.Workspace.LockUnlock()()

	var items []knowledgeassistants.KnowledgeAssistant
	for _, a := range listChildren(req.Workspace.KnowledgeAssistants, "") {
		item := a.assistant
		// Only individual assistant responses include the state.
		item.State = ""
		items = append(items, item)
	}
	return agentList(req, "knowledge_assistants", items)
}

func createAssistantExample(a *fakeKnowledgeAssistant, req Request) Response {
	var example knowledgeassistants.Example
	if err := json.Unmarshal(req.Body, &example); err != nil {
		return invalidParameter(err.Error())
	}
	if example.Question == "" {
		return invalidParameter("question is required")
	}
	example.ExampleId = req.Workspace.nextUUID()
	example.Name = a.assistant.Name + "/examples/" + example.ExampleId
	example.CreateTime = nowTime(req.Workspace)
	example.UpdateTime = example.CreateTime
	a.examples[example.Name] = example
	return Response{Body: example}
}

func assistantExample(a *fakeKnowledgeAssistant, req Request) Response {
	return getOrDeleteChild(req, a.examples, strings.TrimPrefix(req.URL.Path, "/api/2.1/"))
}

func listAssistantExamples(a *fakeKnowledgeAssistant, req Request) Response {
	return agentList(req, "examples", listChildren(a.examples, ""))
}

func createKnowledgeSource(a *fakeKnowledgeAssistant, req Request) Response {
	var source knowledgeassistants.KnowledgeSource
	if err := json.Unmarshal(req.Body, &source); err != nil {
		return invalidParameter(err.Error())
	}
	if source.DisplayName == "" || source.Description == "" {
		return invalidParameter("display_name and description are required")
	}
	if !validSourceSpec(source) {
		return invalidParameter("provide the specification matching source_type")
	}
	source.Id = req.Workspace.nextUUID()
	source.Name = a.assistant.Name + "/knowledge-sources/" + source.Id
	source.CreateTime = nowTime(req.Workspace)
	source.State = knowledgeassistants.KnowledgeSourceStateUpdated
	source.KnowledgeCutoffTime = nil
	a.sources[source.Name] = source
	return Response{Body: source}
}

func validSourceSpec(source knowledgeassistants.KnowledgeSource) bool {
	switch source.SourceType {
	case "files":
		return source.Files != nil && source.Files.Path != "" &&
			source.FileTable == nil && source.Index == nil
	case "file_table":
		return source.FileTable != nil && source.FileTable.TableName != "" &&
			source.FileTable.FileCol != "" && source.Files == nil && source.Index == nil
	case "index":
		return source.Index != nil && source.Index.IndexName != "" &&
			source.Index.TextCol != "" && source.Index.DocUriCol != "" &&
			source.Files == nil && source.FileTable == nil
	default:
		return false
	}
}

func knowledgeSource(a *fakeKnowledgeAssistant, req Request) Response {
	return getOrDeleteChild(req, a.sources, strings.TrimPrefix(req.URL.Path, "/api/2.1/"))
}

func listKnowledgeSources(a *fakeKnowledgeAssistant, req Request) Response {
	return agentList(req, "knowledge_sources", listChildren(a.sources, ""))
}

func syncKnowledgeSources(a *fakeKnowledgeAssistant, req Request) Response {
	// The fake completes file ingestion immediately. Index sources never need a sync.
	cutoff := nowTime(req.Workspace)
	for name, source := range a.sources {
		if source.SourceType != "index" {
			source.KnowledgeCutoffTime = cutoff
			a.sources[name] = source
		}
	}
	return Response{}
}

// agentList paginates Knowledge Assistant and Supervisor Agent collections.
// These APIs cap pages at 100 items and require positive sizes when specified.
func agentList[T any](req Request, field string, items []T) Response {
	const maxPageSize = 100
	size := maxPageSize
	if query := req.URL.Query(); query.Has("page_size") {
		n, err := strconv.Atoi(query.Get("page_size"))
		if err != nil || n < 1 {
			return invalidParameter("page_size must be a positive integer")
		}
		size = min(n, maxPageSize)
	}
	page, next, invalid := pageAtOffset(req, items, size)
	if invalid != nil {
		return *invalid
	}
	body := map[string]any{field: page}
	if next != "" {
		body["next_page_token"] = next
	}
	return Response{Body: body}
}
