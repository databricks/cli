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
)

// endpointEntries are the entries GET /api/2.0/fs/endpoints lists for each
// endpoint, without their scheme and hostname: the workspace's.
var endpointEntries = map[string]map[string]any{
	EndpointIOOffload: {"api": "IO_OFFLOAD", "multipart_upload_supported": true},
	EndpointFilesAPI2: {"api": "FILES_API", "api_version": "2.0", "multipart_upload_supported": false},
}

// defaultEndpoints are the endpoints a workspace lists, in its order. A
// workspace also lists Files API 3.0 on another host between them, which the
// fake leaves out: the engine uses 3.0 only over https, and this server is
// plain http.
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

// filesEndpoints implements GET /api/2.0/fs/endpoints.
func filesEndpoints(s Store) Response {
	u, err := url.Parse(s.URL())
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
		maps.Copy(entry, endpointEntries[name])
		endpoints = append(endpoints, entry)
	}
	return Response{Body: map[string]any{"endpoints": endpoints}}
}
