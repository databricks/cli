package testserver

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

// presignedDownloadPath is where the fake's download URLs point. Real ones go
// to cloud storage; this server stands in for it.
const presignedDownloadPath = "/testserver/presigned-download"
