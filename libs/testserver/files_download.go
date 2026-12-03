package testserver

// The Files API download, as the files/v2 download engine drives it:
//
//	GET  /api/2.0/fs/endpoints                                 which hosts to use
//	POST /api/2.0/fs/create-download-url?path=...&expire_time  mint a presigned URL
//	GET  <presigned URL>                                       read the file, or a range of it
//	GET  /api/2.0/fs/files/{path}                              read it through the workspace
//	HEAD /api/2.0/fs/files/{path}                              its length and modification time
//
// A GET takes one Range ("bytes=a-b" or "bytes=a-"), answered with a 206, and
// If-Unmodified-Since, answered with a 412 for a file changed since. Requests
// and answers follow a real workspace (AWS, checked 2026-12-03), except where a
// comment says the fake differs.

import (
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// presignedDownloadPath is where the fake's download URLs point. Real ones go
// to cloud storage; this server stands in for it.
const presignedDownloadPath = "/testserver/presigned-download"

// fakeModifiedEpoch is the first modification time the fake gives a file.
var fakeModifiedEpoch = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

// nextModifiedLocked returns the modification time of a file written now. The
// fake's clock starts at fakeModifiedEpoch and moves one second per write, so
// that every write changes Last-Modified, whose resolution is a second: a real
// file rewritten within the same second keeps it.
func (s *FakeWorkspace) nextModifiedLocked() time.Time {
	s.filesWritten++
	return fakeModifiedEpoch.Add(time.Duration(s.filesWritten) * time.Second)
}

// filesAPIErrorInfo is a Files API error with the ErrorInfo detail a
// workspace adds to it.
func filesAPIErrorInfo(status int, code, message, reason string) Response {
	return Response{
		StatusCode: status,
		Body: map[string]any{
			"error_code": code,
			"message":    message,
			"details": []map[string]string{{
				"@type":  "type.googleapis.com/google.rpc.ErrorInfo",
				"domain": "filesystem.databricks.com",
				"reason": reason,
			}},
		},
	}
}

// FilesCreateDownloadURL implements POST /api/2.0/fs/create-download-url. Like
// the Files API, it does not check that the file exists: a GET of the URL
// reports a missing file.
func (s *FakeWorkspace) FilesCreateDownloadURL(key string, query url.Values) Response {
	filePath := query.Get("path")
	if !strings.HasPrefix(filePath, "/") {
		return filesAPIError(http.StatusBadRequest, "INVALID_PARAMETER_VALUE", "path must be absolute")
	}
	return Response{Body: map[string]any{
		"url": fmt.Sprintf("%s%s/%s%s", s.url, presignedDownloadPath, key, (&url.URL{Path: filePath}).EscapedPath()),
	}}
}

// FilesHead implements HEAD /api/2.0/fs/files/{path}.
func (s *FakeWorkspace) FilesHead(filePath string) Response {
	if !strings.HasPrefix(filePath, "/") {
		filePath = "/" + filePath
	}
	defer s.LockUnlock()()
	entry, ok := s.files[filePath]
	if !ok {
		// A HEAD has no body.
		return Response{StatusCode: http.StatusNotFound}
	}
	headers := fileHeaders(entry)
	headers.Set("Content-Length", strconv.Itoa(len(entry.Data)))
	return Response{Headers: headers}
}

// FilesDownload implements a GET of the file, through the workspace or a
// presigned URL, with its Range and If-Unmodified-Since headers.
func (s *FakeWorkspace) FilesDownload(filePath string, header http.Header, presigned bool) Response {
	if !strings.HasPrefix(filePath, "/") {
		filePath = "/" + filePath
	}
	defer s.LockUnlock()()
	entry, ok := s.files[filePath]
	if !ok {
		return filesAPIErrorInfo(http.StatusNotFound, "NOT_FOUND", "The file being accessed is not found.", "FILES_API_FILE_NOT_FOUND")
	}
	if since := header.Get("If-Unmodified-Since"); since != "" && !entry.Modified.IsZero() {
		if t, err := http.ParseTime(since); err == nil && entry.Modified.Truncate(time.Second).After(t) {
			// A workspace sends the 412 with the error code BAD_REQUEST.
			return filesAPIErrorInfo(http.StatusPreconditionFailed, "BAD_REQUEST", "The request failed due to a precondition.", "FILES_API_PRECONDITION_FAILED")
		}
	}
	headers := fileHeaders(entry)
	size := int64(len(entry.Data))
	start, end, satisfiable, ok := parseByteRange(header.Get("Range"), size)
	switch {
	case !ok:
		// No Range, or one the fake doesn't parse, which HTTP lets a server
		// ignore: the whole file.
		return Response{Headers: headers, Body: entry.Data}
	case !satisfiable && presigned:
		// A presigned URL answers a range past the end with a bare 500.
		return Response{StatusCode: http.StatusInternalServerError, Body: []byte{}}
	case !satisfiable:
		return filesAPIErrorInfo(http.StatusRequestedRangeNotSatisfiable, "BAD_REQUEST", "The range requested is not satisfiable.", "FILES_API_RANGE_NOT_SATISFIABLE")
	}
	headers.Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, size))
	return Response{StatusCode: http.StatusPartialContent, Headers: headers, Body: entry.Data[start : end+1]}
}

// fileHeaders are the headers every answer about a file carries. A workspace
// also sends an ETag, which the engine doesn't read, so the fake leaves it out
// rather than hash the file on every request. A file written other than by an
// import has no modification time.
func fileHeaders(entry FileEntry) http.Header {
	headers := http.Header{}
	headers.Set("Content-Type", "application/octet-stream")
	headers.Set("Accept-Ranges", "bytes")
	if !entry.Modified.IsZero() {
		headers.Set("Last-Modified", entry.Modified.UTC().Format(http.TimeFormat))
	}
	return headers
}

// parseByteRange parses a single range of a file of size bytes: "bytes=a-b",
// "bytes=a-" or the suffix "bytes=-n". ok is false for no range, or one it
// doesn't parse, such as several ranges. satisfiable is false for a range that
// starts at or past the end, or an empty suffix. An end past the end is cut to
// it.
func parseByteRange(header string, size int64) (start, end int64, satisfiable, ok bool) {
	spec, found := strings.CutPrefix(header, "bytes=")
	if !found || strings.Contains(spec, ",") {
		return 0, 0, false, false
	}
	first, last, found := strings.Cut(spec, "-")
	if !found {
		return 0, 0, false, false
	}
	if first == "" {
		n, err := strconv.ParseInt(last, 10, 64)
		if err != nil || n < 0 {
			return 0, 0, false, false
		}
		if n == 0 || size == 0 {
			return 0, 0, false, true
		}
		return max(size-n, 0), size - 1, true, true
	}
	start, err := strconv.ParseInt(first, 10, 64)
	if err != nil || start < 0 {
		return 0, 0, false, false
	}
	end = size - 1
	if last != "" {
		if end, err = strconv.ParseInt(last, 10, 64); err != nil || end < start {
			return 0, 0, false, false
		}
		end = min(end, size-1)
	}
	if start >= size {
		return 0, 0, false, true
	}
	return start, end, true, true
}
