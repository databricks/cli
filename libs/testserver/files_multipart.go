package testserver

// The Files API multipart upload, as the files/v2 upload engine drives it:
//
//	GET  /api/2.0/fs/endpoints                                   which hosts to use
//	POST /api/2.0/fs/files/{path}?action=initiate-upload         open a session
//	POST /api/2.0/fs/create-upload-part-urls                     mint part URLs
//	PUT  <part URL>                                              send one part
//	POST /api/2.0/fs/files/{path}?action=complete-upload&...     commit the parts
//	POST /api/2.0/fs/files/{path}?action=abort-upload&...        drop the session
//
// Requests and answers follow a real workspace (AWS, checked 2026-12-01), except
// where a comment says the fake differs.

import (
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// presignedUploadPath is where the fake's part URLs point. Real part URLs go to
// cloud storage; this server stands in for it.
const presignedUploadPath = "/testserver/presigned-upload"

// presignKey returns the key that names token's workspace in part URLs. Like
// presigned URLs, part URLs carry no credentials, so the key in their path tells
// serve which workspace, faults included, a part belongs to. Keys are numbered in
// order of first use, so they are stable in a test's recorded requests.
func (s *Server) presignKey(token string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if key, ok := s.presignKeys[token]; ok {
		return key
	}
	if s.presignKeys == nil {
		s.presignKeys = map[string]string{}
		s.presignTokens = map[string]string{}
	}
	key := "w" + strconv.Itoa(len(s.presignKeys)+1)
	s.presignKeys[token] = key
	s.presignTokens[key] = token
	return key
}

// presignedToken returns the token of the workspace a part or download URL
// path names, or "".
func (s *Server) presignedToken(urlPath string) string {
	rest, ok := strings.CutPrefix(urlPath, presignedUploadPath+"/")
	if !ok {
		rest, ok = strings.CutPrefix(urlPath, presignedDownloadPath+"/")
	}
	if !ok {
		return ""
	}
	key, _, _ := strings.Cut(rest, "/")
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.presignTokens[key]
}

// maxPartNumber is the highest part number, as in S3 multipart uploads.
const maxPartNumber = 10000

// fakeMultipartUpload is an open multipart upload session.
type fakeMultipartUpload struct {
	path      string
	overwrite bool
	parts     map[int]fakeUploadPart
}

type fakeUploadPart struct {
	data []byte
	etag string
}

func filesAPIError(status int, code, message string) Response {
	return Response{
		StatusCode: status,
		Body:       map[string]string{"error_code": code, "message": message},
	}
}

// filesAPIFileExists is what the Files API returns for an upload onto an existing
// file without overwrite, on PUT /api/2.0/fs/files, PUT /api/3.0/fs/files and a
// multipart complete-upload alike (checked against a workspace).
func filesAPIFileExists(string) Response {
	return Response{
		StatusCode: http.StatusConflict,
		Body: map[string]any{
			"error_code": "ALREADY_EXISTS",
			"message":    "The file being created already exists.",
			"details": []map[string]string{{
				"@type":  "type.googleapis.com/google.rpc.ErrorInfo",
				"domain": "filesystem.databricks.com",
				"reason": "FILES_API_FILE_ALREADY_EXISTS",
			}},
		},
	}
}

// filesAPIImportLocked stores a Files API upload through the workspace import,
// answering an existing file without overwrite with the Files API's 409 rather
// than the import endpoint's. A missing parent directory is reported first, as
// the import does. The caller must hold the lock.
func (s *FakeWorkspace) filesAPIImportLocked(filePath string, body []byte, overwrite bool) Response {
	if _, parentExists := s.requireParentDirectory(filePath); parentExists && !overwrite {
		if _, exists := s.files[filePath]; exists {
			return filesAPIFileExists(filePath)
		}
	}
	return s.importFileLocked(filePath, body, overwrite, nil, importFileConflicts)
}

// FilesEndpoints implements GET /api/2.0/fs/endpoints: presigned URLs that take
// multipart uploads, then the Files API, both on the workspace host. A workspace
// also lists Files API 3.0 on another host between them, which the fake leaves
// out: the engine uses 3.0 only over https, and this server is plain http.
func (s *FakeWorkspace) FilesEndpoints() Response {
	u, err := url.Parse(s.url)
	if err != nil {
		return filesAPIError(http.StatusInternalServerError, "INTERNAL_ERROR", err.Error())
	}
	return Response{Body: map[string]any{
		"endpoints": []map[string]any{
			{"api": "IO_OFFLOAD", "scheme": u.Scheme, "hostname": u.Host, "multipart_upload_supported": true},
			{"api": "FILES_API", "api_version": "2.0", "scheme": u.Scheme, "hostname": u.Host, "multipart_upload_supported": false},
		},
	}}
}

// FilesUploadAction dispatches POST /api/2.0/fs/files/{path} on its action.
func (s *FakeWorkspace) FilesUploadAction(filePath string, query url.Values, body []byte) Response {
	filePath = cleanFilesPath(filePath)
	switch action := query.Get("action"); action {
	case "initiate-upload":
		return s.initiateUpload(filePath, query.Get("overwrite") == "true")
	case "complete-upload":
		return s.completeUpload(filePath, query.Get("session_token"), body)
	case "abort-upload":
		return s.abortUpload(filePath, query.Get("session_token"))
	default:
		return filesAPIError(http.StatusBadRequest, "INVALID_PARAMETER_VALUE", fmt.Sprintf("unsupported action %q", action))
	}
}

// initiateUpload opens a session. Like the Files API, it does not check whether
// the file exists: that is reported when the upload completes.
func (s *FakeWorkspace) initiateUpload(filePath string, overwrite bool) Response {
	defer s.LockUnlock()()
	if s.multipartUploads == nil {
		s.multipartUploads = map[string]*fakeMultipartUpload{}
	}
	s.nextMultipartUpload++
	token := "session-" + strconv.Itoa(s.nextMultipartUpload)
	s.multipartUploads[token] = &fakeMultipartUpload{path: filePath, overwrite: overwrite, parts: map[int]fakeUploadPart{}}
	return Response{Body: map[string]any{"multipart_upload": map[string]string{"session_token": token}}}
}

// session returns the open session named token for filePath. The caller must
// hold the lock.
func (s *FakeWorkspace) session(filePath, token string) (*fakeMultipartUpload, Response, bool) {
	upload, ok := s.multipartUploads[token]
	if !ok || upload.path != filePath {
		return nil, filesAPIError(http.StatusNotFound, "NOT_FOUND", "upload session not found"), false
	}
	return upload, Response{}, true
}

type createPartURLsRequest struct {
	Path            string `json:"path"`
	SessionToken    string `json:"session_token"`
	StartPartNumber int    `json:"start_part_number"`
	Count           int    `json:"count"`
}

// FilesCreateUploadPartURLs implements POST /api/2.0/fs/create-upload-part-urls.
// The URLs point back at this server and, as on AWS, come without headers. Real
// ones authenticate with a signature in their query; the fake's name the
// workspace by key in their path instead (see presignKey). Kill rules, which
// match requests before routing, don't see a part's token.
func (s *FakeWorkspace) FilesCreateUploadPartURLs(key string, body []byte) Response {
	var req createPartURLsRequest
	if err := json.Unmarshal(body, &req); err != nil {
		return filesAPIError(http.StatusBadRequest, "MALFORMED_REQUEST", err.Error())
	}
	if req.StartPartNumber < 1 || req.Count < 1 || req.Count > maxPartNumber || req.StartPartNumber > maxPartNumber-req.Count+1 {
		return filesAPIError(http.StatusBadRequest, "INVALID_PARAMETER_VALUE", fmt.Sprintf("parts must be numbered 1 to %d", maxPartNumber))
	}
	req.Path = cleanFilesPath(req.Path)

	defer s.LockUnlock()()
	if _, resp, ok := s.session(req.Path, req.SessionToken); !ok {
		return resp
	}
	urls := make([]map[string]any, 0, req.Count)
	for n := req.StartPartNumber; n < req.StartPartNumber+req.Count; n++ {
		urls = append(urls, map[string]any{
			"url":         fmt.Sprintf("%s%s/%s/%s/%d", s.url, presignedUploadPath, key, url.PathEscape(req.SessionToken), n),
			"part_number": n,
		})
	}
	return Response{Body: map[string]any{"upload_part_urls": urls}}
}

// PresignedUploadPart stores one part sent to a part URL and answers with its
// ETag, as cloud storage does.
func (s *FakeWorkspace) PresignedUploadPart(token, part string, body []byte) Response {
	n, err := strconv.Atoi(part)
	if err != nil || n < 1 || n > maxPartNumber {
		return Response{StatusCode: http.StatusBadRequest, Body: "invalid part number"}
	}

	defer s.LockUnlock()()
	upload, ok := s.multipartUploads[token]
	if !ok {
		return Response{StatusCode: http.StatusNotFound, Body: "no such upload"}
	}
	// The request body is not reused, so the part can keep it.
	etag := partETag(body)
	upload.parts[n] = fakeUploadPart{data: body, etag: etag}
	return Response{Headers: http.Header{"Etag": {etag}}}
}

func partETag(body []byte) string {
	sum := md5.Sum(body)
	return `"` + hex.EncodeToString(sum[:]) + `"`
}

type completeUploadRequest struct {
	Parts []struct {
		PartNumber int    `json:"part_number"`
		ETag       string `json:"etag"`
	} `json:"parts"`
}

// completeUpload joins the listed parts, in order, into the file. It reports an
// existing file the way a single-shot PUT does, and then leaves the session open
// to be aborted. It holds the lock throughout, so a concurrent complete or abort
// of the session sees it either open or gone.
func (s *FakeWorkspace) completeUpload(filePath, token string, body []byte) Response {
	var req completeUploadRequest
	if err := json.Unmarshal(body, &req); err != nil {
		return filesAPIError(http.StatusBadRequest, "MALFORMED_REQUEST", err.Error())
	}

	defer s.LockUnlock()()
	upload, resp, ok := s.session(filePath, token)
	if !ok {
		return resp
	}
	data, resp, ok := upload.join(req)
	if !ok {
		return resp
	}
	// As PUT /api/2.0/fs/files does (see FilesUpload): a path in a Volume
	// whose root is gone gets the Volume's 404, and one in an existing Volume
	// gets its missing parent directories.
	if resp, missing := s.missingVolume(filePath); missing {
		return resp
	}
	s.createVolumeParents(filePath)
	if resp := s.filesAPIImportLocked(filePath, data, upload.overwrite); resp.StatusCode != 0 && resp.StatusCode != http.StatusOK {
		return resp
	}
	delete(s.multipartUploads, token)
	return Response{Body: map[string]any{}}
}

// minPartSize is the smallest part but the last, as in S3 multipart uploads.
// The error a workspace returns for a smaller part was not checked.
const minPartSize = 5 << 20

// join returns the listed parts joined in order, or the error for a list that
// names a part that was not uploaded, out of order, or too small.
func (u *fakeMultipartUpload) join(req completeUploadRequest) ([]byte, Response, bool) {
	if len(req.Parts) == 0 {
		return nil, filesAPIError(http.StatusBadRequest, "INVALID_PARAMETER_VALUE", "no parts to complete"), false
	}
	size := 0
	for i, p := range req.Parts {
		if i > 0 && p.PartNumber <= req.Parts[i-1].PartNumber {
			return nil, filesAPIError(http.StatusBadRequest, "INVALID_PARAMETER_VALUE", "parts must be in ascending order"), false
		}
		part, ok := u.parts[p.PartNumber]
		if !ok || part.etag != p.ETag {
			return nil, filesAPIError(http.StatusBadRequest, "INVALID_PARAMETER_VALUE", fmt.Sprintf("part %d was not uploaded with ETag %s", p.PartNumber, p.ETag)), false
		}
		if i < len(req.Parts)-1 && len(part.data) < minPartSize {
			return nil, filesAPIError(http.StatusBadRequest, "INVALID_PARAMETER_VALUE", fmt.Sprintf("part %d is smaller than %d bytes", p.PartNumber, minPartSize)), false
		}
		size += len(part.data)
	}
	data := make([]byte, 0, size)
	for _, p := range req.Parts {
		data = append(data, u.parts[p.PartNumber].data...)
	}
	return data, Response{}, true
}

func (s *FakeWorkspace) abortUpload(filePath, token string) Response {
	defer s.LockUnlock()()
	if _, resp, ok := s.session(filePath, token); !ok {
		return resp
	}
	delete(s.multipartUploads, token)
	return Response{Body: map[string]any{}}
}
