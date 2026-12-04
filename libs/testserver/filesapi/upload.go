package filesapi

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
	"path"
	"strconv"
	"strings"
	"time"
)

// maxPartNumber is the highest part number, as in S3 multipart uploads.
const maxPartNumber = 10000

// fakeMultipartUpload is an open multipart upload session.
type fakeMultipartUpload struct {
	path      string
	overwrite bool
	// protocol is the param of the sessionProtocol that opened the session. The
	// other protocol doesn't know it: a 3.0 upload_id is not a 2.0
	// session_token, so a client that mixes them fails as on a workspace.
	protocol string
	parts    map[int]fakeUploadPart
}

type fakeUploadPart struct {
	data []byte
	etag string
}

// importFile stores a Files API upload through the workspace's import. The
// Files API answers an existing file without overwrite with its own 409, which
// it checks here, so the workspace import keeps its endpoints' answer. A missing
// parent directory is reported first, as the import does. The caller must hold
// the lock.
func importFile(s Store, filePath string, body []byte, overwrite bool) Response {
	if parent := path.Dir(filePath); !overwrite && (parent == "/" || s.IsDirectory(parent)) {
		if _, exists := s.File(filePath); exists {
			return fileAlreadyExists()
		}
	}
	return s.ImportFile(filePath, body, overwrite)
}

// sessionProtocol is how an endpoint names a multipart session: Files API 2.0
// calls it a session_token, 3.0 an upload_id.
type sessionProtocol struct {
	// param is the query parameter that names the session.
	param string
	// initiated is the answer to initiate-upload for the session token.
	initiated func(token string) map[string]any
}

var (
	files2Sessions = sessionProtocol{
		param: "session_token",
		initiated: func(token string) map[string]any {
			return map[string]any{"multipart_upload": map[string]string{"session_token": token}}
		},
	}
	files3Sessions = sessionProtocol{
		param: "upload_id",
		initiated: func(token string) map[string]any {
			return map[string]any{"upload_id": token}
		},
	}
)

// filesUploadAction dispatches POST /api/2.0/fs/files/{path} on its action.
func filesUploadAction(s Store, filePath string, query url.Values, body []byte, sessions sessionProtocol) Response {
	filePath = CleanFilesPath(filePath)
	switch action := query.Get("action"); action {
	case "initiate-upload":
		return initiateUpload(s, filePath, query.Get("overwrite") == "true", sessions)
	case "complete-upload":
		return completeUpload(s, filePath, query.Get(sessions.param), body, sessions)
	case "abort-upload":
		return abortUpload(s, filePath, query.Get(sessions.param), sessions)
	default:
		return filesAPIError(http.StatusBadRequest, "INVALID_PARAMETER_VALUE", fmt.Sprintf("unsupported action %q", action))
	}
}

// initiateUpload opens a session. Like the Files API, it does not check whether
// the file exists: that is reported when the upload completes.
func initiateUpload(s Store, filePath string, overwrite bool, sessions sessionProtocol) Response {
	defer s.LockUnlock()()
	uploads := s.FilesAPIState()
	if uploads.sessions == nil {
		uploads.sessions = map[string]*fakeMultipartUpload{}
	}
	uploads.next++
	token := "session-" + strconv.Itoa(uploads.next)
	uploads.sessions[token] = &fakeMultipartUpload{path: filePath, overwrite: overwrite, protocol: sessions.param, parts: map[int]fakeUploadPart{}}
	return Response{Body: sessions.initiated(token)}
}

// session returns the open session named token for filePath that sessions
// opened. The caller must hold the lock.
func session(s Store, filePath, token string, sessions sessionProtocol) (*fakeMultipartUpload, Response, bool) {
	upload, ok := s.FilesAPIState().sessions[token]
	if !ok || upload.path != filePath || upload.protocol != sessions.param {
		return nil, filesAPIError(http.StatusNotFound, "NOT_FOUND", "upload session not found"), false
	}
	return upload, Response{}, true
}

type createPartURLsRequest struct {
	Path            string `json:"path"`
	SessionToken    string `json:"session_token"`
	StartPartNumber int    `json:"start_part_number"`
	Count           int    `json:"count"`
	ExpireTime      string `json:"expire_time"`
}

// filesCreateUploadPartURLs implements POST /api/2.0/fs/create-upload-part-urls.
// The URLs point back at this server and, as on AWS, come without headers, but
// for one minted again after its path's last URL expired (see mintURL). Real
// ones authenticate with a signature in their query; the fake's name the
// workspace by key in their path instead (see PresignKeys).
func filesCreateUploadPartURLs(s Store, storageURL, key string, body []byte) Response {
	var req createPartURLsRequest
	if err := json.Unmarshal(body, &req); err != nil {
		return filesAPIError(http.StatusBadRequest, "MALFORMED_REQUEST", err.Error())
	}
	if req.StartPartNumber < 1 || req.Count < 1 || req.Count > maxPartNumber || req.StartPartNumber > maxPartNumber-req.Count+1 {
		return filesAPIError(http.StatusBadRequest, "INVALID_PARAMETER_VALUE", fmt.Sprintf("parts must be numbered 1 to %d", maxPartNumber))
	}
	req.Path = CleanFilesPath(req.Path)
	expires, ok := parseExpireTime(req.ExpireTime, time.Now())
	if !ok {
		return filesAPIError(http.StatusBadRequest, "INVALID_PARAMETER_VALUE", "expire_time must be an RFC 3339 time")
	}

	defer s.LockUnlock()()
	if _, resp, ok := session(s, req.Path, req.SessionToken, files2Sessions); !ok {
		return resp
	}
	urls := make([]map[string]any, 0, req.Count)
	for n := req.StartPartNumber; n < req.StartPartNumber+req.Count; n++ {
		partPath := fmt.Sprintf("%s/%s/%s/%d", presignedUploadPath, key, req.SessionToken, n)
		escapedPath := fmt.Sprintf("%s/%s/%s/%d", presignedUploadPath, key, url.PathEscape(req.SessionToken), n)
		partURL, headers := mintURL(s.FilesAPIState(), storageURL, partPath, escapedPath, expires, time.Now())
		u := map[string]any{"url": partURL, "part_number": n}
		if headers != nil {
			u["headers"] = headers
		}
		urls = append(urls, u)
	}
	return Response{Body: map[string]any{"upload_part_urls": urls}}
}

// presignedUploadPart stores one part sent to a part URL and answers with its
// ETag, as cloud storage does.
func presignedUploadPart(s Store, token, part string, body []byte) Response {
	n, err := strconv.Atoi(part)
	if err != nil || n < 1 || n > maxPartNumber {
		return Response{StatusCode: http.StatusBadRequest, Body: "invalid part number"}
	}

	defer s.LockUnlock()()
	upload, ok := s.FilesAPIState().sessions[token]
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
func completeUpload(s Store, filePath, token string, body []byte, sessions sessionProtocol) Response {
	var req completeUploadRequest
	if err := json.Unmarshal(body, &req); err != nil {
		return filesAPIError(http.StatusBadRequest, "MALFORMED_REQUEST", err.Error())
	}

	defer s.LockUnlock()()
	upload, resp, ok := session(s, filePath, token, sessions)
	if !ok {
		return resp
	}
	data, resp, ok := upload.join(req)
	if !ok {
		return resp
	}
	// As PUT /api/2.0/fs/files does (see filesUpload): a path in a Volume
	// whose root is gone gets the Volume's 404, and one in an existing Volume
	// gets its missing parent directories.
	if resp, missing := missingVolume(s, filePath); missing {
		return resp
	}
	createVolumeParents(s, filePath)
	if resp := importFile(s, filePath, data, upload.overwrite); resp.StatusCode != 0 && resp.StatusCode != http.StatusOK {
		return resp
	}
	delete(s.FilesAPIState().sessions, token)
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

func abortUpload(s Store, filePath, token string, sessions sessionProtocol) Response {
	defer s.LockUnlock()()
	if _, resp, ok := session(s, filePath, token, sessions); !ok {
		return resp
	}
	delete(s.FilesAPIState().sessions, token)
	return Response{Body: map[string]any{}}
}

// filesUpload mirrors PUT /api/2.0/fs/files: the Files API stores the body as
// uploaded, without turning notebooks into notebook objects or extracting zips.
// In a UC Volume the upload creates missing parent directories, which FilesClient.Write
// relies on for CreateParentDirectories. A path in a volume that doesn't exist fails with
// the volume's 404.
func filesUpload(s Store, filePath string, body []byte, overwrite bool) Response {
	filePath = CleanFilesPath(filePath)
	defer s.LockUnlock()()
	if resp, missing := missingVolume(s, filePath); missing {
		return resp
	}
	createVolumeParents(s, filePath)
	return importFile(s, filePath, body, overwrite)
}

// createVolumeParents creates the missing directories between filePath (absolute and
// clean) and the root of its UC Volume (/Volumes/<catalog>/<schema>/<volume>). It does
// nothing outside a volume, when the volume isn't registered in UC (never created, or
// deleted), or when a file is in the way. The caller must hold the lock.
func createVolumeParents(s Store, filePath string) {
	parts := strings.Split(strings.TrimPrefix(filePath, "/"), "/")
	if len(parts) < 5 || parts[0] != "Volumes" {
		return
	}
	if !s.VolumeExists(strings.Join(parts[1:4], ".")) {
		return
	}
	volumeRoot := "/" + path.Join(parts[:4]...)
	if !s.IsDirectory(volumeRoot) {
		return
	}
	var missing []string
	for dir := path.Dir(filePath); dir != volumeRoot; dir = path.Dir(dir) {
		if _, isFile := s.File(dir); isFile {
			return
		}
		if s.IsDirectory(dir) {
			break
		}
		missing = append(missing, dir)
	}
	for _, dir := range missing {
		s.AddDirectory(dir)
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
func missingVolume(s Store, filePath string) (Response, bool) {
	parts := strings.Split(strings.TrimPrefix(filePath, "/"), "/")
	if len(parts) < 4 || parts[0] != "Volumes" {
		return Response{}, false
	}
	if s.IsDirectory(volumeRootOf(parts)) {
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
