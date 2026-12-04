package filesapi

// Files API 3.0: the 2.0 protocol under /api/3.0, on a host of its own (in
// production, the regional ingress in front of the data plane), reached with
// the workspace's credentials. A multipart session is an upload_id, and its
// parts go to the file's own path instead of presigned URLs:
//
//	POST /api/3.0/fs/files/{path}?action=initiate-upload             open a session
//	PUT  /api/3.0/fs/files/{path}?upload_id=...&part_number=N         send one part
//	POST /api/3.0/fs/files/{path}?action=complete-upload&upload_id=... commit the parts
//	POST /api/3.0/fs/files/{path}?action=abort-upload&upload_id=...    drop the session
//	PUT  /api/3.0/fs/files/{path}?overwrite=...                      single-shot upload
//	GET  /api/3.0/fs/files/{path}                                    download, with Range
//
// The upload and download logic is the 2.0 routes'; only the session's name
// and where its parts go differ.

import (
	"fmt"
	"net/http"
	"net/url"
	"strconv"
)

// Files3Host names the Files API 3.0 host in fault rules.
const Files3Host = "files3"

// maxFiles3PartSize is the largest part Files API 3.0 takes. It is an int64 so
// that it fits on 32-bit platforms too.
const maxFiles3PartSize int64 = 4000 << 20

const files3FilesPath = "/api/3.0/fs/files/{path...}"

// registerFiles3 adds the Files API 3.0 host and its routes, and returns its
// URL. It serves nothing but /api/3.0/fs/files.
func registerFiles3(server Router) string {
	files3URL, files3 := server.Host(Files3Host, func(req Request) Response {
		return filesAPIError(http.StatusNotFound, "ENDPOINT_NOT_FOUND", fmt.Sprintf("No API found for '%s %s'", req.Method, req.URL.Path))
	})

	files3.HandleFiles("PUT", files3FilesPath, authenticated(func(req Request) Response {
		query := req.URL.Query()
		if query.Has("upload_id") {
			return files3UploadPart(req.Workspace, req.Vars["path"], query, req.Body)
		}
		return filesUpload(req.Workspace, req.Vars["path"], req.Body, query.Get("overwrite") == "true")
	}))

	files3.HandleFiles("POST", files3FilesPath, authenticated(func(req Request) Response {
		return filesUploadAction(req.Workspace, req.Vars["path"], req.URL.Query(), req.Body, files3Sessions)
	}))

	files3.HandleFiles("GET", files3FilesPath, authenticated(func(req Request) Response {
		return filesDownload(req.Workspace, req.Vars["path"], req.Headers, false)
	}))

	files3.HandleFiles("HEAD", files3FilesPath, authenticated(func(req Request) Response {
		return filesHead(req.Workspace, req.Vars["path"])
	}))

	return files3URL
}

// authenticated serves a request with handler if it names a workspace by its
// credentials, as Files API 3.0 requires.
func authenticated(handler HandlerFunc) HandlerFunc {
	return func(req Request) Response {
		if req.Workspace == nil {
			return filesAPIError(http.StatusUnauthorized, "UNAUTHENTICATED", "Credential was not sent or was of an unsupported type for this API.")
		}
		return handler(req)
	}
}

// files3UploadPart stores a part sent to PUT /api/3.0/fs/files/{path} for the
// session the query's upload_id names, and answers with its ETag. Its errors
// are Files API errors, unlike those of a presigned part URL, which is cloud
// storage.
func files3UploadPart(s Store, filePath string, query url.Values, body []byte) Response {
	filePath = cleanFilesPath(filePath)
	n, err := strconv.Atoi(query.Get("part_number"))
	if err != nil || n < 1 || n > maxPartNumber {
		return filesAPIError(http.StatusBadRequest, "INVALID_PARAMETER_VALUE", fmt.Sprintf("part_number must be 1 to %d", maxPartNumber))
	}
	if int64(len(body)) > maxFiles3PartSize {
		return filesAPIError(http.StatusBadRequest, "INVALID_PARAMETER_VALUE", fmt.Sprintf("parts must be at most %d bytes", maxFiles3PartSize))
	}
	etag := partETag(body)

	defer s.LockUnlock()()
	upload, resp, ok := session(s, filePath, query.Get("upload_id"), files3Sessions)
	if !ok {
		return resp
	}
	// The request body is not reused, so the part can keep it.
	upload.parts[n] = fakeUploadPart{data: body, etag: etag}
	return Response{Headers: http.Header{"Etag": {etag}}}
}
