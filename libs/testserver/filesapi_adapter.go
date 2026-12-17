package testserver

import "github.com/databricks/cli/libs/testserver/filesapi"

// HandleFiles implements filesapi.Router: a Files API route is served like any
// other, by serve, with its faults, kill rules, hooks and request log.
func (s *Server) HandleFiles(method, path string, handler filesapi.HandlerFunc) {
	s.Handle(method, path, filesHandler(handler))
}

// Host implements filesapi.Router.
func (s *Server) Host(name string, notFound filesapi.HandlerFunc) (string, filesapi.Router) {
	return s.AddHost(name, filesHandler(notFound)), hostRouter{server: s, name: name}
}

// hostRouter is filesapi.Router for one of the server's named hosts.
type hostRouter struct {
	server *Server
	name   string
}

func (h hostRouter) HandleFiles(method, path string, handler filesapi.HandlerFunc) {
	h.server.HandleOn(h.name, method, path, filesHandler(handler))
}

func (h hostRouter) PresignKeys() *filesapi.PresignKeys {
	return h.server.PresignKeys()
}

func (h hostRouter) Host(name string, notFound filesapi.HandlerFunc) (string, filesapi.Router) {
	return h.server.Host(name, notFound)
}

// filesHandler serves a filesapi route as a test server one.
func filesHandler(handler filesapi.HandlerFunc) HandlerFunc {
	return func(req Request) any {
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
	}
}

// PresignKeys implements filesapi.Router.
func (s *Server) PresignKeys() *filesapi.PresignKeys {
	return &s.presignKeys
}
