package filesapi

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
)

// The endpoints GET /api/2.0/fs/endpoints can list, by the names tests give
// them (see setEndpoints).
const (
	// EndpointIOOffload is presigned URLs, which take multipart uploads. A
	// workspace lists it at its own host, which mints them.
	EndpointIOOffload = "IO_OFFLOAD"

	// EndpointFilesAPI2 is Files API 2.0 at the workspace host.
	EndpointFilesAPI2 = "FILES_API_2.0"

	// EndpointFilesAPI3 is Files API 3.0 at a host of its own (see v3.go).
	EndpointFilesAPI3 = "FILES_API_3.0"
)

// endpointEntries are the entries GET /api/2.0/fs/endpoints lists for each
// endpoint, without their scheme and hostname: the Files API 3.0 host's for
// FILES_API_3.0, the workspace's for the others.
var endpointEntries = map[string]map[string]any{
	EndpointIOOffload: {"api": "IO_OFFLOAD", "multipart_upload_supported": true},
	EndpointFilesAPI3: {"api": "FILES_API", "api_version": "3.0", "multipart_upload_supported": true},
	EndpointFilesAPI2: {"api": "FILES_API", "api_version": "2.0", "multipart_upload_supported": false},
}

// defaultEndpoints are the endpoints the fake lists unless a test sets them. A
// workspace also lists Files API 3.0 between the two. The fake lists it only
// when a test asks, so that the recorded requests of existing tests don't
// change: tests opt into it with POST /__testserver/files/endpoints.
var defaultEndpoints = []string{EndpointIOOffload, EndpointFilesAPI2}

// setEndpoints implements POST /__testserver/files/endpoints
// {"endpoints": [...]}, a route of the test server's only: it sets the
// endpoints GET /api/2.0/fs/endpoints lists to the request's workspace, in
// order. An empty list lists none; an unknown or repeated name is refused.
func setEndpoints(s Store, body []byte) Response {
	var req struct {
		Endpoints []string `json:"endpoints"`
	}
	if s == nil {
		return filesAPIError(http.StatusUnauthorized, "UNAUTHENTICATED", "endpoints needs a workspace token")
	}
	if err := json.Unmarshal(body, &req); err != nil || req.Endpoints == nil {
		return filesAPIError(http.StatusBadRequest, "INVALID_PARAMETER_VALUE", "endpoints must be a list of endpoint names")
	}
	for i, name := range req.Endpoints {
		if _, ok := endpointEntries[name]; !ok {
			return filesAPIError(http.StatusBadRequest, "INVALID_PARAMETER_VALUE", fmt.Sprintf("unknown Files API endpoint %q: want one of %s", name, strings.Join(slices.Sorted(maps.Keys(endpointEntries)), ", ")))
		}
		// A workspace lists each endpoint once.
		if slices.Contains(req.Endpoints[:i], name) {
			return filesAPIError(http.StatusBadRequest, "INVALID_PARAMETER_VALUE", fmt.Sprintf("Files API endpoint %q is listed twice", name))
		}
	}
	defer s.LockUnlock()()
	s.FilesAPIState().endpoints = req.Endpoints
	return Response{}
}

// SetEndpoints sets the endpoints GET /api/2.0/fs/endpoints lists, as POST
// /__testserver/files/endpoints does, for a server that has no such route. The
// caller holds the workspace's lock or is its only user.
func (s *State) SetEndpoints(names []string) {
	s.endpoints = names
}

// filesEndpoints implements GET /api/2.0/fs/endpoints, with the Files API 3.0
// host at files3URL.
func filesEndpoints(s Store, files3URL string) Response {
	u, err := url.Parse(s.URL())
	if err != nil {
		return filesAPIError(http.StatusInternalServerError, "INTERNAL_ERROR", err.Error())
	}
	files3, err := url.Parse(files3URL)
	if err != nil {
		return filesAPIError(http.StatusInternalServerError, "INTERNAL_ERROR", err.Error())
	}
	unlock := s.LockUnlock()
	names := s.FilesAPIState().endpoints
	unlock()
	if names == nil {
		names = defaultEndpoints
	}
	endpoints := make([]map[string]any, 0, len(names))
	for _, name := range names {
		entry := map[string]any{"scheme": u.Scheme, "hostname": u.Host}
		if name == EndpointFilesAPI3 {
			entry = map[string]any{"scheme": files3.Scheme, "hostname": files3.Host}
		}
		maps.Copy(entry, endpointEntries[name])
		endpoints = append(endpoints, entry)
	}
	return Response{Body: map[string]any{"endpoints": endpoints}}
}
