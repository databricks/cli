package testserver

import (
	"cmp"
	"strconv"
)

func (s *Server) addGenieHandlers() {
	const root = "/api/2.0/genie"
	const space = root + "/spaces/{space_id}"
	const conversations = space + "/conversations"
	const conversation = conversations + "/{conversation_id}"
	const messages = conversation + "/messages"
	const message = messages + "/{message_id}"
	const attachment = message + "/attachments/{attachment_id}"
	const downloads = attachment + "/downloads"
	const runs = space + "/eval-runs"
	const run = runs + "/{eval_run_id}"
	const results = run + "/results"

	s.Handle("GET", root+"/agents", genieListAgents)
	s.Handle("GET", root+"/spaces", genieListSpaces)
	s.Handle("POST", space+"/start-conversation", genieHandler(s.genieCreateMessage))
	s.Handle("GET", conversations, genieHandler(genieListConversations))
	s.Handle("DELETE", conversation, genieHandler(genieDeleteConversation))
	s.Handle("POST", messages, genieHandler(s.genieCreateMessage))
	s.Handle("GET", messages, genieHandler(genieListMessages))
	s.Handle("GET", message, genieHandler(s.genieGetMessage))
	s.Handle("DELETE", message, genieHandler(genieDeleteMessage))
	s.Handle("POST", message+"/feedback", genieHandler(genieFeedback))
	s.Handle("POST", message+"/comments", genieHandler(genieCreateComment))
	s.Handle("GET", message+"/comments", genieHandler(genieListComments))
	s.Handle("GET", conversation+"/list-comments", genieHandler(genieListComments))

	// The streaming agent API creates in-flight responses outside the chat API.
	s.Handle("POST", "/__testserver/genie/spaces/{space_id}/responses",
		genieHandler(genieStartResponse))
	const responses = root + "/agents/{agent_id}/conversations/{conversation_id}/responses"
	s.Handle("POST", responses+"/{response_id}/cancel", genieHandler(genieCancelResponse))

	s.Handle("POST", attachment+"/execute-query", genieHandler(s.genieExecuteQuery))
	s.Handle("POST", message+"/execute-query", genieHandler(s.genieExecuteQuery))
	s.Handle("GET", attachment+"/query-result", genieHandler(s.genieQueryResult))
	s.Handle("GET", message+"/query-result", genieHandler(s.genieQueryResult))
	s.Handle("GET", message+"/query-result/{attachment_id}",
		genieHandler(s.genieQueryResult))
	s.Handle("POST", downloads, genieHandler(s.genieGenerateDownload))
	s.Handle("GET", downloads+"/{download_id}", genieHandler(s.genieGetDownload))

	s.Handle("POST", runs, genieHandler(s.genieCreateEvalRun))
	s.Handle("GET", runs, genieHandler(genieListEvalRuns))
	s.Handle("GET", run, genieHandler(genieGetEvalRun))
	s.Handle("GET", results, genieHandler(genieListEvalResults))
	s.Handle("GET", results+"/{result_id}", genieHandler(genieGetEvalResult))
}

type genieRequest struct {
	Request
	userID       int64
	userName     string
	space        *fakeGenieSpace
	conversation *genieConversation
	message      *genieMessage
	run          *genieEvalRun
}

// Resolve each ID within its parent so IDs from another space or run never match.
func genieHandler(handle func(genieRequest) any) HandlerFunc {
	return func(req Request) any {
		defer req.Workspace.LockUnlock()()

		user := userForToken(req.Token)
		r := genieRequest{Request: req, userName: user.UserName}
		r.userID, _ = strconv.ParseInt(user.Id, 10, 64)
		// Agent mode calls the space an agent and the message a response.
		spaceID := cmp.Or(req.Vars["space_id"], req.Vars["agent_id"])
		r.space = req.Workspace.GenieSpaces[spaceID]
		if r.space == nil {
			return genieNotFound("space")
		}
		if id := req.Vars["conversation_id"]; id != "" {
			r.conversation = r.space.conversations[id]
			if r.conversation == nil {
				return genieNotFound("conversation")
			}
		}
		if id := cmp.Or(req.Vars["message_id"], req.Vars["response_id"]); id != "" {
			r.message = r.conversation.messages[id]
			if r.message == nil {
				return genieNotFound("message")
			}
		}
		if id := req.Vars["eval_run_id"]; id != "" {
			r.run = r.space.runs[id]
			if r.run == nil {
				return genieNotFound("evaluation run")
			}
		}
		return handle(r)
	}
}

func genieNotFound(resource string) Response {
	return apiError(404, "RESOURCE_DOES_NOT_EXIST", "Genie "+resource+" not found")
}

func genieInvalid(message string) Response {
	return apiError(400, "INVALID_PARAMETER_VALUE", message)
}

func geniePage[T any](req Request, key string, items []T) any {
	page, next, err := pageByOffset(req, items, "page_size")
	if err != nil {
		return *err
	}
	response := map[string]any{key: page}
	if next != "" {
		response["next_page_token"] = next
	}
	return response
}
