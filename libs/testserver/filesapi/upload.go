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

// FilesUpload mirrors PUT /api/2.0/fs/files: the Files API stores the body as
// uploaded, without turning notebooks into notebook objects or extracting zips.
// In a UC Volume the upload creates missing parent directories, which FilesClient.Write
// relies on for CreateParentDirectories. A path in a volume that doesn't exist fails with
// the volume's 404.
func (s *FakeWorkspace) FilesUpload(filePath string, body []byte, overwrite bool) Response {
	filePath = cleanFilesPath(filePath)
	defer s.LockUnlock()()
	if resp, missing := s.missingVolume(filePath); missing {
		return resp
	}
	s.createVolumeParents(filePath)
	return s.filesAPIImportLocked(filePath, body, overwrite)
}

// createVolumeParents creates the missing directories between filePath (absolute and
// clean) and the root of its UC Volume (/Volumes/<catalog>/<schema>/<volume>). It does
// nothing outside a volume, when the volume isn't registered in UC (never created, or
// deleted), or when a file is in the way. The caller must hold the lock.
func (s *FakeWorkspace) createVolumeParents(filePath string) {
	parts := strings.Split(strings.TrimPrefix(filePath, "/"), "/")
	if len(parts) < 5 || parts[0] != "Volumes" {
		return
	}
	if _, ok := s.Volumes[volumeKey(strings.Join(parts[1:4], "."))]; !ok {
		return
	}
	volumeRoot := "/" + path.Join(parts[:4]...)
	if _, ok := s.directories[volumeRoot]; !ok {
		return
	}
	var missing []string
	for dir := path.Dir(filePath); dir != volumeRoot; dir = path.Dir(dir) {
		if _, isFile := s.files[dir]; isFile {
			return
		}
		if _, isDir := s.directories[dir]; isDir {
			break
		}
		missing = append(missing, dir)
	}
	for _, dir := range missing {
		s.directories[dir] = workspace.ObjectInfo{
			ObjectType: "DIRECTORY",
			Path:       dir,
			ObjectId:   nextTreenodeID(),
		}
	}
}

// isVolumeRoot reports whether p, clean and absolute, is /Volumes/<catalog>/<schema>/<volume>.
func isVolumeRoot(p string) bool {
	parts := strings.Split(strings.TrimPrefix(p, "/"), "/")
	return len(parts) == 4 && parts[0] == "Volumes"
}

// volumeRootOf returns the volume root of a path split into its parts, at least
// ["Volumes", catalog, schema, volume].
func volumeRootOf(parts []string) string {
	return "/" + path.Join(parts[:4]...)
}

// missingVolume returns the Files API's answer for a path at or inside /Volumes/<catalog>/<schema>/<volume>
// when that volume's root doesn't exist (never created, or deleted). The caller must hold the lock.
//
// Tests also make a volume root without UC, with a Files API mkdir of the root itself, which is
// why the root's directory decides and that mkdir doesn't call this.
func (s *FakeWorkspace) missingVolume(filePath string) (Response, bool) {
	parts := strings.Split(strings.TrimPrefix(filePath, "/"), "/")
	if len(parts) < 4 || parts[0] != "Volumes" {
		return Response{}, false
	}
	if _, ok := s.directories[volumeRootOf(parts)]; ok {
		return Response{}, false
	}
	return Response{
		StatusCode: http.StatusNotFound,
		Body: map[string]string{
			"error_code": "NOT_FOUND",
			"message":    fmt.Sprintf("Volume '%s' does not exist.", strings.Join(parts[1:4], ".")),
		},
	}, true
}
