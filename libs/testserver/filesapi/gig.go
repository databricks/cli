package filesapi

import (
	"net/http"
	"path"
	"slices"
	"strings"

	"github.com/databricks/databricks-sdk-go/service/files"
)

// Register registers the Files API routes the workspace host serves.
func Register(server Router) {
	server.HandleFiles("HEAD", "/api/2.0/fs/directories/{path...}", func(req Request) Response {
		dirPath := CleanFilesPath(req.Vars["path"])

		defer req.Workspace.LockUnlock()()

		if _, isFile := req.Workspace.File(dirPath); isFile {
			return Response{StatusCode: 404}
		}
		if req.Workspace.IsDirectory(dirPath) {
			return Response{StatusCode: 200}
		}
		return Response{StatusCode: 404}
	})

	server.HandleFiles("GET", "/api/2.0/fs/directories/{path...}", func(req Request) Response {
		return fsListDirectory(req.Workspace, req.Vars["path"])
	})

	server.HandleFiles("DELETE", "/api/2.0/fs/directories/{path...}", func(req Request) Response {
		return fsDeleteDirectory(req.Workspace, req.Vars["path"])
	})

	server.HandleFiles("HEAD", "/api/2.0/fs/files/{path...}", func(req Request) Response {
		return filesHead(req.Workspace, req.Vars["path"])
	})

	server.HandleFiles("PUT", "/api/2.0/fs/directories/{path...}", func(req Request) Response {
		dirPath := CleanFilesPath(req.Vars["path"])

		defer req.Workspace.LockUnlock()()

		if resp, missing := missingVolume(req.Workspace, dirPath); missing && !isVolumeRoot(dirPath) {
			return resp
		}

		// The API rejects creating a directory where a file already exists, at the
		// path or above it; it is idempotent only over directories. Mirror that so
		// callers observe the 409.
		if fileAtOrAbove(req.Workspace, dirPath) {
			return Response{
				StatusCode: 409,
				Body:       map[string]string{"message": "The given path points to an existing file. This API does not support operations on files."},
			}
		}

		// Create directory and all parent directories.
		for dir := dirPath; dir != "/" && dir != ""; dir = path.Dir(dir) {
			if !req.Workspace.IsDirectory(dir) {
				req.Workspace.AddDirectory(dir)
			}
		}
		return Response{}
	})

	server.HandleFiles("PUT", "/api/2.0/fs/files/{path...}", func(req Request) Response {
		path := req.Vars["path"]
		overwrite := req.URL.Query().Get("overwrite") == "true"
		return filesUpload(req.Workspace, path, req.Body, overwrite)
	})

	server.HandleFiles("POST", "/api/2.0/fs/files/{path...}", func(req Request) Response {
		return filesUploadAction(req.Workspace, req.Vars["path"], req.URL.Query(), req.Body)
	})

	server.HandleFiles("GET", "/api/2.0/fs/endpoints", func(req Request) Response {
		return filesEndpoints(req.Workspace)
	})

	server.HandleFiles("POST", "/api/2.0/fs/create-upload-part-urls", func(req Request) Response {
		return filesCreateUploadPartURLs(req.Workspace, server.PresignKeys().Key(req.Token), req.Body)
	})

	server.HandleFiles("PUT", presignedUploadPath+"/{key}/{token}/{part}", func(req Request) Response {
		if req.Workspace == nil {
			return Response{StatusCode: http.StatusForbidden, Body: "unknown part URL"}
		}
		return presignedUploadPart(req.Workspace, req.Vars["token"], req.Vars["part"], req.Body)
	})

	server.HandleFiles("DELETE", "/api/2.0/fs/files/{path...}", func(req Request) Response {
		return fsDeleteFile(req.Workspace, req.Vars["path"])
	})

	server.HandleFiles("GET", "/api/2.0/fs/files/{path...}", func(req Request) Response {
		return filesDownload(req.Workspace, req.Vars["path"], req.Headers, false)
	})

	server.HandleFiles("POST", "/api/2.0/fs/create-download-url", func(req Request) Response {
		return filesCreateDownloadURL(req.Workspace, server.PresignKeys().Key(req.Token), req.URL.Query())
	})

	server.HandleFiles("GET", presignedDownloadPath+"/{key}/{path...}", func(req Request) Response {
		if req.Workspace == nil {
			return Response{StatusCode: http.StatusForbidden, Body: "unknown download URL"}
		}
		return filesDownload(req.Workspace, req.Vars["path"], req.Headers, true)
	})
}

// fsListDirectory implements GET /api/2.0/fs/directories/{path}. A path that is
// not a directory, including one pointing at a file, is a 404, as it is for HEAD.
func fsListDirectory(s Store, dirPath string) Response {
	dirPath = CleanFilesPath(dirPath)

	defer s.LockUnlock()()

	if !s.IsDirectory(dirPath) {
		return Response{
			StatusCode: 404,
			Body:       map[string]string{"message": "directory does not exist"},
		}
	}

	var contents []files.DirectoryEntry

	for filePath, entry := range s.Files() {
		if path.Dir(filePath) == dirPath {
			contents = append(contents, files.DirectoryEntry{
				Name:         path.Base(filePath),
				Path:         filePath,
				FileSize:     int64(len(entry.Data)),
				LastModified: entry.ModifiedAt,
			})
		}
	}
	for childPath := range s.Directories() {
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

// fsDeleteFile implements DELETE /api/2.0/fs/files/{path}.
func fsDeleteFile(s Store, filePath string) Response {
	filePath = CleanFilesPath(filePath)

	defer s.LockUnlock()()

	if _, exists := s.File(filePath); !exists {
		return Response{
			StatusCode: 404,
			Body:       map[string]string{"message": "file does not exist"},
		}
	}

	s.DeleteFile(filePath)
	return Response{}
}

// fsDeleteDirectory implements DELETE /api/2.0/fs/directories/{path}. Like the
// real API it deletes only empty directories: a non-empty one gets 400 with the
// FILES_API_DIRECTORY_IS_NOT_EMPTY reason, and a missing one gets 404.
func fsDeleteDirectory(s Store, dirPath string) Response {
	dirPath = CleanFilesPath(dirPath)

	defer s.LockUnlock()()

	if !s.IsDirectory(dirPath) {
		return Response{
			StatusCode: 404,
			Body:       map[string]string{"error_code": "NOT_FOUND", "message": "directory does not exist"},
		}
	}

	if s.HasChildren(dirPath) {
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

	s.DeleteDirectory(dirPath)
	return Response{}
}

// fileAtOrAbove reports whether a file or notebook is stored at dirPath or at one of
// its ancestors. The caller must hold the lock.
func fileAtOrAbove(s Store, dirPath string) bool {
	for dir := dirPath; dir != "/" && dir != "."; dir = path.Dir(dir) {
		if _, isFile := s.File(dir); isFile {
			return true
		}
	}
	return false
}
