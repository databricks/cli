package filer

import (
	"bytes"
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/experimental/mocks"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

// countingImportClient answers every import-file upload with err and counts them.
type countingImportClient struct {
	err     error
	uploads int
}

func (c *countingImportClient) Do(ctx context.Context, method, path string,
	headers map[string]string, queryString map[string]any, request, response any,
	visitors ...func(*http.Request) error,
) error {
	if method != http.MethodPost || !strings.HasPrefix(path, "/api/2.0/workspace-files/import-file/") {
		panic("unexpected request: " + method + " " + path)
	}
	c.uploads++
	return c.err
}

var errNotFound404 = &apierr.APIError{StatusCode: http.StatusNotFound, ErrorCode: "RESOURCE_DOES_NOT_EXIST", Message: "not found"}

// The 404 branches for a .zip that import-file extracts, against stubs that count
// uploads, get-status and mkdirs calls. The mock fails the test on any call it
// doesn't expect, so each case also shows which requests are not sent.
func TestWorkspaceFilesClientWriteZipNotFoundRequests(t *testing.T) {
	const parent = "/dir"
	tests := []struct {
		name    string
		archive []string
		mode    []WriteMode
		// The get-status answer for the parent; nil means it isn't sent.
		parentStatus error
		parentExists bool
		// The folders mkdirs is called for, in order.
		mkdirs []string
		// The folder whose mkdirs fails, if any.
		mkdirsFails string
		uploads     int
		wantErr     string
	}{
		{
			name:         "missing parent without overwrite: create it, upload once more",
			archive:      []string{"cases/one.json"},
			mode:         []WriteMode{CreateParentDirectories},
			parentStatus: errNotFound404,
			mkdirs:       []string{parent},
			uploads:      2,
			// The retry still gets a 404; without overwrite there is no third upload.
			wantErr: "unable to import /dir/fixtures.zip",
		},
		{
			name:         "missing parent without CreateParentDirectories",
			archive:      []string{"cases/one.json"},
			mode:         []WriteMode{OverwriteIfExists},
			parentStatus: errNotFound404,
			uploads:      1,
			wantErr:      "no such directory: /dir",
		},
		{
			name:         "failed status check",
			archive:      []string{"cases/one.json"},
			mode:         []WriteMode{CreateParentDirectories},
			parentStatus: &apierr.APIError{StatusCode: http.StatusInternalServerError, ErrorCode: "INTERNAL_ERROR", Message: "status check failed"},
			uploads:      1,
			wantErr:      "status check failed",
		},
		{
			name:         "existing parent without overwrite: no second upload",
			archive:      []string{"cases/one.json"},
			mode:         []WriteMode{CreateParentDirectories},
			parentExists: true,
			uploads:      1,
			wantErr:      "unable to import /dir/fixtures.zip",
		},
		{
			name:    "no folder maps: the parent's retry is the last upload",
			archive: []string{"/abs/one.json"},
			mode:    []WriteMode{CreateParentDirectories, OverwriteIfExists},
			mkdirs:  []string{parent},
			uploads: 2,
			wantErr: "unable to import /dir/fixtures.zip",
		},
		{
			name:    "the 404 persists after the folders are created: one upload each step",
			archive: []string{"cases/one.json", "a/b/c.txt"},
			mode:    []WriteMode{CreateParentDirectories, OverwriteIfExists},
			mkdirs:  []string{parent, "/dir/a/b", "/dir/cases"},
			uploads: 3,
			wantErr: "unable to import /dir/fixtures.zip",
		},
		{
			name:        "failed mkdirs of the parent: the error, no retry",
			archive:     []string{"cases/one.json"},
			mode:        []WriteMode{CreateParentDirectories, OverwriteIfExists},
			mkdirs:      []string{parent},
			mkdirsFails: parent,
			uploads:     1,
			wantErr:     "unable to mkdir to write file /dir/fixtures.zip: mkdirs failed",
		},
		{
			name:    "failed mkdirs of an entry folder: the error, no more mkdirs or uploads",
			archive: []string{"cases/one.json", "a/b/c.txt"},
			mode:    []WriteMode{CreateParentDirectories, OverwriteIfExists},
			// /dir/cases comes after /dir/a/b and is not created.
			mkdirs:      []string{parent, "/dir/a/b"},
			mkdirsFails: "/dir/a/b",
			uploads:     2,
			wantErr:     "unable to mkdir to write file /dir/fixtures.zip: mkdirs failed",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m := mocks.NewMockWorkspaceClient(t)
			api := m.GetMockWorkspaceAPI()
			if tc.parentStatus != nil {
				api.EXPECT().GetStatusByPath(mock.Anything, parent).Return(nil, tc.parentStatus).Once()
			}
			if tc.parentExists {
				api.EXPECT().GetStatusByPath(mock.Anything, parent).Return(nil, nil).Once()
			}
			var calls []string
			for _, dir := range tc.mkdirs {
				api.EXPECT().MkdirsByPath(mock.Anything, dir).RunAndReturn(func(_ context.Context, dir string) error {
					calls = append(calls, dir)
					if dir == tc.mkdirsFails {
						return &apierr.APIError{StatusCode: http.StatusInternalServerError, ErrorCode: "INTERNAL_ERROR", Message: "mkdirs failed"}
					}
					return nil
				}).Once()
			}
			stub := &countingImportClient{err: errNotFound404}
			w := &WorkspaceFilesClient{
				workspaceClient: m.WorkspaceClient,
				apiClient:       stub,
				root:            NewWorkspaceRootPath(parent),
			}

			err := w.Write(t.Context(), "fixtures.zip", bytes.NewReader(zipOf(t, tc.archive...)), tc.mode...)
			require.Error(t, err)
			assert.ErrorContains(t, err, tc.wantErr)
			assert.Equal(t, tc.uploads, stub.uploads, "uploads")
			assert.Equal(t, tc.mkdirs, calls, "mkdirs")
		})
	}
}
