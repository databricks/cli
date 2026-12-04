package testserver

func Register(server *Server) {
	server.Handle("HEAD", "/api/2.0/fs/directories/{path...}", func(req Request) any {
		dirPath := req.Vars["path"]

		if req.Workspace.FileExists(dirPath) {
			return Response{StatusCode: 404}
		}
		if req.Workspace.DirectoryExists(dirPath) {
			return Response{StatusCode: 200}
		}
		return Response{StatusCode: 404}
	})

	server.Handle("GET", "/api/2.0/fs/directories/{path...}", func(req Request) any {
		return req.Workspace.FsListDirectory(req.Vars["path"])
	})

	server.Handle("DELETE", "/api/2.0/fs/directories/{path...}", func(req Request) any {
		return req.Workspace.FsDeleteDirectory(req.Vars["path"])
	})

	server.Handle("HEAD", "/api/2.0/fs/files/{path...}", func(req Request) any {
		return req.Workspace.FilesHead(req.Vars["path"])
	})

	server.Handle("PUT", "/api/2.0/fs/directories/{path...}", func(req Request) any {
		dirPath := cleanFilesPath(req.Vars["path"])

		defer req.Workspace.LockUnlock()()

		if resp, missing := req.Workspace.missingVolume(dirPath); missing && !isVolumeRoot(dirPath) {
			return resp
		}

		// The API rejects creating a directory where a file already exists, at the
		// path or above it; it is idempotent only over directories. Mirror that so
		// callers observe the 409.
		if req.Workspace.fileAtOrAbove(dirPath) {
			return Response{
				StatusCode: 409,
				Body:       map[string]string{"message": "The given path points to an existing file. This API does not support operations on files."},
			}
		}

		// Create directory and all parent directories.
		for dir := dirPath; dir != "/" && dir != ""; dir = path.Dir(dir) {
			if _, exists := req.Workspace.directories[dir]; !exists {
				req.Workspace.directories[dir] = workspace.ObjectInfo{
					ObjectType: "DIRECTORY",
					Path:       dir,
					ObjectId:   nextTreenodeID(),
				}
			}
		}
		return Response{}
	})

	server.Handle("PUT", "/api/2.0/fs/files/{path...}", func(req Request) any {
		path := req.Vars["path"]
		overwrite := req.URL.Query().Get("overwrite") == "true"
		return req.Workspace.FilesUpload(path, req.Body, overwrite)
	})

	server.Handle("POST", "/api/2.0/fs/files/{path...}", func(req Request) any {
		return req.Workspace.FilesUploadAction(req.Vars["path"], req.URL.Query(), req.Body)
	})

	server.Handle("GET", "/api/2.0/fs/endpoints", func(req Request) any {
		return req.Workspace.FilesEndpoints()
	})

	server.Handle("POST", "/api/2.0/fs/create-upload-part-urls", func(req Request) any {
		return req.Workspace.FilesCreateUploadPartURLs(server.presignKey(req.Token), req.Body)
	})

	server.Handle("PUT", presignedUploadPath+"/{key}/{token}/{part}", func(req Request) any {
		if req.Workspace == nil {
			return Response{StatusCode: http.StatusForbidden, Body: "unknown part URL"}
		}
		return req.Workspace.PresignedUploadPart(req.Vars["token"], req.Vars["part"], req.Body)
	})

	server.Handle("DELETE", "/api/2.0/fs/files/{path...}", func(req Request) any {
		return req.Workspace.FsDeleteFile(req.Vars["path"])
	})

	server.Handle("GET", "/api/2.0/fs/files/{path...}", func(req Request) any {
		return req.Workspace.FilesDownload(req.Vars["path"], req.Headers, false)
	})

	server.Handle("POST", "/api/2.0/fs/create-download-url", func(req Request) any {
		return req.Workspace.FilesCreateDownloadURL(server.presignKey(req.Token), req.URL.Query())
	})

	server.Handle("GET", presignedDownloadPath+"/{key}/{path...}", func(req Request) any {
		if req.Workspace == nil {
			return Response{StatusCode: http.StatusForbidden, Body: "unknown download URL"}
		}
		return req.Workspace.FilesDownload(req.Vars["path"], req.Headers, true)
	})
}

// FsListDirectory implements GET /api/2.0/fs/directories/{path}. A path that is
// not a directory, including one pointing at a file, is a 404, as it is for HEAD.
func (s *FakeWorkspace) FsListDirectory(dirPath string) Response {
	dirPath = cleanFilesPath(dirPath)

	defer s.LockUnlock()()

	if _, isDir := s.directories[dirPath]; !isDir {
		return Response{
			StatusCode: 404,
			Body:       map[string]string{"message": "directory does not exist"},
		}
	}

	var contents []files.DirectoryEntry

	for filePath, entry := range s.files {
		if path.Dir(filePath) == dirPath {
			contents = append(contents, files.DirectoryEntry{
				Name:         path.Base(filePath),
				Path:         filePath,
				FileSize:     int64(len(entry.Data)),
				LastModified: entry.Info.ModifiedAt,
			})
		}
	}
	for childPath := range s.directories {
		if childPath != dirPath && path.Dir(childPath) == dirPath {
			contents = append(contents, files.DirectoryEntry{
				Name:        path.Base(childPath),
				Path:        childPath,
				IsDirectory: true,
			})
		}
	}

	slices.SortFunc(contents, func(a, b files.DirectoryEntry) int {
		return strings.Compare(a.Path, b.Path)
	})

	return Response{
		Body: files.ListDirectoryResponse{Contents: contents},
	}
}

// FsDeleteFile implements DELETE /api/2.0/fs/files/{path}.
func (s *FakeWorkspace) FsDeleteFile(filePath string) Response {
	filePath = cleanFilesPath(filePath)

	defer s.LockUnlock()()

	if _, exists := s.files[filePath]; !exists {
		return Response{
			StatusCode: 404,
			Body:       map[string]string{"message": "file does not exist"},
		}
	}

	delete(s.files, filePath)
	return Response{}
}

// FsDeleteDirectory implements DELETE /api/2.0/fs/directories/{path}. Like the
// real API it deletes only empty directories: a non-empty one gets 400 with the
// FILES_API_DIRECTORY_IS_NOT_EMPTY reason, and a missing one gets 404.
func (s *FakeWorkspace) FsDeleteDirectory(dirPath string) Response {
	dirPath = cleanFilesPath(dirPath)

	defer s.LockUnlock()()

	if _, isDir := s.directories[dirPath]; !isDir {
		return Response{
			StatusCode: 404,
			Body:       map[string]string{"error_code": "NOT_FOUND", "message": "directory does not exist"},
		}
	}

	if s.hasChildren(dirPath) {
		return Response{
			StatusCode: 400,
			Body: map[string]any{
				"error_code": "INVALID_PARAMETER_VALUE",
				"message":    "directory is not empty",
				"details": []map[string]any{{
					"@type":  "type.googleapis.com/google.rpc.ErrorInfo",
					"reason": "FILES_API_DIRECTORY_IS_NOT_EMPTY",
				}},
			},
		}
	}

	delete(s.directories, dirPath)
	return Response{}
}

// fileAtOrAbove reports whether a file or notebook is stored at dirPath or at one of
// its ancestors. The caller must hold the lock.
func (s *FakeWorkspace) fileAtOrAbove(dirPath string) bool {
	for dir := dirPath; dir != "/" && dir != "."; dir = path.Dir(dir) {
		if _, isFile := s.files[dir]; isFile {
			return true
		}
	}
	return false
}
