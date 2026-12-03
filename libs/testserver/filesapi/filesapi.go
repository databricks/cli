// Package filesapi models the Files API for the test server: the fs/files and
// fs/directories routes, the endpoint list, multipart uploads and downloads
// with their presigned URLs.
//
// It imports nothing from the test server, which registers its routes (see
// Router) and keeps its files (see Store). Every request still goes through the
// test server, with its faults, kill rules, hooks and request log.
package filesapi

import (
	"net/http"
	"net/url"
	"path"
)

// Request is a request to a Files API route.
type Request struct {
	Method  string
	URL     *url.URL
	Headers http.Header
	Body    []byte
	Vars    map[string]string
	Token   string

	// Workspace is the fake workspace the request is for, or nil when the
	// request names none, such as a presigned URL with an unknown key.
	Workspace Store
}

// Response is the answer to a Request. It has the fields of the test server's
// Response, which converts to it and back.
type Response struct {
	StatusCode int
	Headers    http.Header
	Body       any
}

// cleanFilesPath returns the key a Files API path captured from a URL
// ({path...}, without its leading slash) is stored and looked up under, with
// duplicate slashes and dot segments collapsed, as the real API resolves them.
// The test server's own cleanFilesPath is the same, for the workspace routes.
func cleanFilesPath(p string) string {
	return path.Clean("/" + p)
}

// HandlerFunc answers a Request.
type HandlerFunc func(req Request) Response

// Router is the test server, as the Files API routes need it.
type Router interface {
	// HandleFiles registers handler for method and path, as the server's
	// other routes are.
	HandleFiles(method, path string, handler HandlerFunc)

	// PresignKeys returns the server's presigned URL keys.
	PresignKeys() *PresignKeys

	// Host adds the server's host called name, if it has none yet, and returns
	// its URL and the Router for its routes. A request no route matches is
	// answered by notFound.
	Host(name string, notFound HandlerFunc) (string, Router)
}
