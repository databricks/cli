package testserver

import "github.com/databricks/cli/libs/testserver/filesapi"

// HandleFiles implements filesapi.Router: a Files API route is served like any
// other, by serve, with its faults, kill rules, hooks and request log.
func (s *Server) HandleFiles(method, path string, handler filesapi.HandlerFunc) {
	s.Handle(method, path, func(req Request) any {
		filesReq := filesapi.Request{
			Method:  req.Method,
			URL:     req.URL,
			Headers: req.Headers,
			Body:    req.Body,
			Vars:    req.Vars,
			Token:   req.Token,
		}
		// A nil *FakeWorkspace must be a nil Store, not a Store holding nil.
		if req.Workspace != nil {
			filesReq.Workspace = req.Workspace
		}
		return Response(handler(filesReq))
	})
}

// PresignKeys implements filesapi.Router.
func (s *Server) PresignKeys() *filesapi.PresignKeys {
	return &s.presignKeys
}
