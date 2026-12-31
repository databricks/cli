package filesapi

import (
	"strconv"
	"strings"
	"sync"
)

// presignedUploadPath is where the fake's part URLs point. Real part URLs go to
// cloud storage; this server stands in for it.
const presignedUploadPath = "/testserver/presigned-upload"

// PresignKeys name a token's workspace in the fake's part and download URLs,
// which carry no credentials, as presigned URLs don't. The zero value is ready
// to use. The test server holds one.
type PresignKeys struct {
	mu     sync.Mutex
	keys   map[string]string
	tokens map[string]string
}

// Key returns the key that names token's workspace in part URLs. Like
// presigned URLs, part URLs carry no credentials, so the key in their path tells
// the test server which workspace, faults included, a part belongs to. Keys are numbered in
// order of first use, so they are stable in a test's recorded requests.
func (s *PresignKeys) Key(token string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if key, ok := s.keys[token]; ok {
		return key
	}
	if s.keys == nil {
		s.keys = map[string]string{}
		s.tokens = map[string]string{}
	}
	key := "w" + strconv.Itoa(len(s.keys)+1)
	s.keys[token] = key
	s.tokens[key] = token
	return key
}

// Token returns the token of the workspace a part or download URL
// path names, or "".
func (s *PresignKeys) Token(urlPath string) string {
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
	return s.tokens[key]
}

// presignedDownloadPath is where the fake's download URLs point. Real ones go
// to cloud storage; this server stands in for it.
const presignedDownloadPath = "/testserver/presigned-download"
