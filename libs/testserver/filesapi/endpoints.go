package testserver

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
