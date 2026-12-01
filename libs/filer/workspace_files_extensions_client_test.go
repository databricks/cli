package filer

import (
	"context"
	"io/fs"
	"net/http"
	"testing"

	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/experimental/mocks"
	"github.com/databricks/databricks-sdk-go/service/workspace"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

// Mocks client.DatabricksClient from the databricks-sdk-go package.
type mockApiClient struct {
	mock.Mock
}

func (m *mockApiClient) Do(ctx context.Context, method, path string,
	headers map[string]string, queryString map[string]any, request, response any,
	visitors ...func(*http.Request) error,
) error {
	args := m.Called(ctx, method, path, headers, request, response, visitors)

	// Set the http response from a value provided in the mock call.
	p := response.(*wsfsFileInfo)
	*p = args.Get(1).(wsfsFileInfo)
	return args.Error(0)
}

func TestFilerWorkspaceFilesExtensionsErrorsOnDupName(t *testing.T) {
	for _, tc := range []struct {
		name                 string
		language             workspace.Language
		notebookExportFormat workspace.ExportFormat
		notebookPath         string
		filePath             string
		expectedError        string
	}{
		{
			name:                 "python source notebook and file with source extension",
			language:             workspace.LanguagePython,
			notebookExportFormat: workspace.ExportFormatSource,
			notebookPath:         "/dir/foo",
			filePath:             "/dir/foo.py",
			expectedError:        "failed to read files from the workspace file system. Duplicate paths encountered. Both NOTEBOOK at /dir/foo and FILE at /dir/foo.py resolve to the same name /foo.py. Changing the name of one of these objects will resolve this issue",
		},
		{
			name:                 "scala source notebook and file with source extension",
			language:             workspace.LanguageScala,
			notebookExportFormat: workspace.ExportFormatSource,
			notebookPath:         "/dir/foo",
			filePath:             "/dir/foo.scala",
			expectedError:        "failed to read files from the workspace file system. Duplicate paths encountered. Both NOTEBOOK at /dir/foo and FILE at /dir/foo.scala resolve to the same name /foo.scala. Changing the name of one of these objects will resolve this issue",
		},
		{
			name:                 "r source notebook and file with source extension",
			language:             workspace.LanguageR,
			notebookExportFormat: workspace.ExportFormatSource,
			notebookPath:         "/dir/foo",
			filePath:             "/dir/foo.r",
			expectedError:        "failed to read files from the workspace file system. Duplicate paths encountered. Both NOTEBOOK at /dir/foo and FILE at /dir/foo.r resolve to the same name /foo.r. Changing the name of one of these objects will resolve this issue",
		},
		{
			name:                 "sql source notebook and file with source extension",
			language:             workspace.LanguageSql,
			notebookExportFormat: workspace.ExportFormatSource,
			notebookPath:         "/dir/foo",
			filePath:             "/dir/foo.sql",
			expectedError:        "failed to read files from the workspace file system. Duplicate paths encountered. Both NOTEBOOK at /dir/foo and FILE at /dir/foo.sql resolve to the same name /foo.sql. Changing the name of one of these objects will resolve this issue",
		},
		{
			name:                 "python jupyter notebook and file with source extension",
			language:             workspace.LanguagePython,
			notebookExportFormat: workspace.ExportFormatJupyter,
			notebookPath:         "/dir/foo",
			filePath:             "/dir/foo.py",
			// Jupyter notebooks would correspond to foo.ipynb so an error is not expected.
			expectedError: "",
		},
		{
			name:                 "scala jupyter notebook and file with source extension",
			language:             workspace.LanguageScala,
			notebookExportFormat: workspace.ExportFormatJupyter,
			notebookPath:         "/dir/foo",
			filePath:             "/dir/foo.scala",
			// Jupyter notebooks would correspond to foo.ipynb so an error is not expected.
			expectedError: "",
		},
		{
			name:                 "sql jupyter notebook and file with source extension",
			language:             workspace.LanguageSql,
			notebookExportFormat: workspace.ExportFormatJupyter,
			notebookPath:         "/dir/foo",
			filePath:             "/dir/foo.sql",
			// Jupyter notebooks would correspond to foo.ipynb so an error is not expected.
			expectedError: "",
		},
		{
			name:                 "r jupyter notebook and file with source extension",
			language:             workspace.LanguageR,
			notebookExportFormat: workspace.ExportFormatJupyter,
			notebookPath:         "/dir/foo",
			filePath:             "/dir/foo.sql",
			// Jupyter notebooks would correspond to foo.ipynb so an error is not expected.
			expectedError: "",
		},
		{
			name:                 "python jupyter notebook and file with .ipynb extension",
			language:             workspace.LanguagePython,
			notebookExportFormat: workspace.ExportFormatJupyter,
			notebookPath:         "/dir/foo",
			filePath:             "/dir/foo.ipynb",
			expectedError:        "failed to read files from the workspace file system. Duplicate paths encountered. Both NOTEBOOK at /dir/foo and FILE at /dir/foo.ipynb resolve to the same name /foo.ipynb. Changing the name of one of these objects will resolve this issue",
		},
		{
			name:                 "scala jupyter notebook and file with .ipynb extension",
			language:             workspace.LanguageScala,
			notebookExportFormat: workspace.ExportFormatJupyter,
			notebookPath:         "/dir/foo",
			filePath:             "/dir/foo.ipynb",
			expectedError:        "failed to read files from the workspace file system. Duplicate paths encountered. Both NOTEBOOK at /dir/foo and FILE at /dir/foo.ipynb resolve to the same name /foo.ipynb. Changing the name of one of these objects will resolve this issue",
		},
		{
			name:                 "r jupyter notebook and file with .ipynb extension",
			language:             workspace.LanguageR,
			notebookExportFormat: workspace.ExportFormatJupyter,
			notebookPath:         "/dir/foo",
			filePath:             "/dir/foo.ipynb",
			expectedError:        "failed to read files from the workspace file system. Duplicate paths encountered. Both NOTEBOOK at /dir/foo and FILE at /dir/foo.ipynb resolve to the same name /foo.ipynb. Changing the name of one of these objects will resolve this issue",
		},
		{
			name:                 "sql jupyter notebook and file with .ipynb extension",
			language:             workspace.LanguageSql,
			notebookExportFormat: workspace.ExportFormatJupyter,
			notebookPath:         "/dir/foo",
			filePath:             "/dir/foo.ipynb",
			expectedError:        "failed to read files from the workspace file system. Duplicate paths encountered. Both NOTEBOOK at /dir/foo and FILE at /dir/foo.ipynb resolve to the same name /foo.ipynb. Changing the name of one of these objects will resolve this issue",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mockedWorkspaceClient := mocks.NewMockWorkspaceClient(t)
			mockedApiClient := mockApiClient{}

			// Mock the workspace API's ListAll method.
			workspaceApi := mockedWorkspaceClient.GetMockWorkspaceAPI()
			workspaceApi.EXPECT().ListAll(mock.Anything, workspace.ListWorkspaceRequest{
				Path: "/dir",
			}).Return([]workspace.ObjectInfo{
				{
					Path:       tc.filePath,
					Language:   tc.language,
					ObjectType: workspace.ObjectTypeFile,
				},
				{
					Path:       tc.notebookPath,
					Language:   tc.language,
					ObjectType: workspace.ObjectTypeNotebook,
				},
			}, nil)

			// Mock bespoke API calls to /api/2.0/workspace/get-status, that are
			// used to figure out the right file extension for the notebook.
			statNotebook := wsfsFileInfo{
				Path:              tc.notebookPath,
				Language:          tc.language,
				ObjectType:        workspace.ObjectTypeNotebook,
				ReposExportFormat: tc.notebookExportFormat,
			}

			mockedApiClient.On("Do", mock.Anything, http.MethodGet, "/api/2.0/workspace/get-status", map[string]string(nil), map[string]string{
				"path":               tc.notebookPath,
				"return_export_info": "true",
			}, mock.AnythingOfType("*filer.wsfsFileInfo"), []func(*http.Request) error(nil)).Return(nil, statNotebook)

			workspaceFilesClient := WorkspaceFilesClient{
				workspaceClient: mockedWorkspaceClient.WorkspaceClient,
				apiClient:       &mockedApiClient,
				root:            NewWorkspaceRootPath("/dir"),
			}

			workspaceFilesExtensionsClient := WorkspaceFilesExtensionsClient{
				workspaceClient: mockedWorkspaceClient.WorkspaceClient,
				wsfs:            &workspaceFilesClient,
			}

			_, err := workspaceFilesExtensionsClient.ReadDir(t.Context(), "/")

			if tc.expectedError == "" {
				assert.NoError(t, err)
			} else {
				assert.ErrorAs(t, err, &duplicatePathError{})
				assert.EqualError(t, err, tc.expectedError)
			}

			// assert the mocked methods were actually called, as a sanity check.
			workspaceApi.AssertNumberOfCalls(t, "ListAll", 1)
			mockedApiClient.AssertNumberOfCalls(t, "Do", 1)
		})
	}
}

func TestFilerWorkspaceFilesExtensionsReadDirWithUnmappedLanguage(t *testing.T) {
	for _, tc := range []struct {
		name                 string
		language             workspace.Language
		notebookExportFormat workspace.ExportFormat
		expectedNames        []string
	}{
		{
			name:                 "source notebook with empty language is skipped",
			language:             "",
			notebookExportFormat: workspace.ExportFormatSource,
			expectedNames:        []string{"bar.py"},
		},
		{
			name:                 "source notebook with unknown language is skipped",
			language:             workspace.Language("FUTURELANG"),
			notebookExportFormat: workspace.ExportFormatSource,
			expectedNames:        []string{"bar.py"},
		},
		{
			name:                 "jupyter notebook with unknown language keeps the .ipynb extension",
			language:             workspace.Language("FUTURELANG"),
			notebookExportFormat: workspace.ExportFormatJupyter,
			expectedNames:        []string{"bar.py", "foo.ipynb"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mockedWorkspaceClient := mocks.NewMockWorkspaceClient(t)
			mockedApiClient := mockApiClient{}

			workspaceApi := mockedWorkspaceClient.GetMockWorkspaceAPI()
			workspaceApi.EXPECT().ListAll(mock.Anything, workspace.ListWorkspaceRequest{
				Path: "/dir",
			}).Return([]workspace.ObjectInfo{
				{
					Path:       "/dir/bar.py",
					ObjectType: workspace.ObjectTypeFile,
				},
				{
					Path:       "/dir/foo",
					Language:   tc.language,
					ObjectType: workspace.ObjectTypeNotebook,
				},
			}, nil)

			// Mock the get-status call used to figure out the notebook's file extension.
			statNotebook := wsfsFileInfo{
				Path:              "/dir/foo",
				Language:          tc.language,
				ObjectType:        workspace.ObjectTypeNotebook,
				ReposExportFormat: tc.notebookExportFormat,
			}

			mockedApiClient.On("Do", mock.Anything, http.MethodGet, "/api/2.0/workspace/get-status", map[string]string(nil), map[string]string{
				"path":               "/dir/foo",
				"return_export_info": "true",
			}, mock.AnythingOfType("*filer.wsfsFileInfo"), []func(*http.Request) error(nil)).Return(nil, statNotebook)

			workspaceFilesClient := WorkspaceFilesClient{
				workspaceClient: mockedWorkspaceClient.WorkspaceClient,
				apiClient:       &mockedApiClient,
				root:            NewWorkspaceRootPath("/dir"),
			}

			workspaceFilesExtensionsClient := WorkspaceFilesExtensionsClient{
				workspaceClient: mockedWorkspaceClient.WorkspaceClient,
				wsfs:            &workspaceFilesClient,
			}

			entries, err := workspaceFilesExtensionsClient.ReadDir(t.Context(), "/")
			assert.NoError(t, err)

			names := make([]string, len(entries))
			for i, entry := range entries {
				names[i] = entry.Name()
			}
			assert.Equal(t, tc.expectedNames, names)

			workspaceApi.AssertNumberOfCalls(t, "ListAll", 1)
			mockedApiClient.AssertNumberOfCalls(t, "Do", 1)
		})
	}
}

func expectGetStatus(m *mockApiClient, path any) *mock.Call {
	return m.On("Do", mock.Anything, http.MethodGet, "/api/2.0/workspace/get-status", map[string]string(nil),
		path, mock.AnythingOfType("*filer.wsfsFileInfo"), []func(*http.Request) error(nil))
}

// newFakeExtensionsClient returns a client rooted at /dir whose get-status calls
// return objects by path and not found for any other path.
func newFakeExtensionsClient(t *testing.T, objects map[string]wsfsFileInfo) (*WorkspaceFilesExtensionsClient, *mocks.MockWorkspaceClient) {
	mockedWorkspaceClient := mocks.NewMockWorkspaceClient(t)
	mockedApiClient := &mockApiClient{}
	for p, info := range objects {
		expectGetStatus(mockedApiClient, map[string]string{"path": p, "return_export_info": "true"}).Return(nil, info)
	}
	// Expectations match in order, so any other path is not found.
	expectGetStatus(mockedApiClient, mock.Anything).Return(&apierr.APIError{StatusCode: http.StatusNotFound}, wsfsFileInfo{})

	return &WorkspaceFilesExtensionsClient{
		workspaceClient: mockedWorkspaceClient.WorkspaceClient,
		wsfs: &WorkspaceFilesClient{
			workspaceClient: mockedWorkspaceClient.WorkspaceClient,
			apiClient:       mockedApiClient,
			root:            NewWorkspaceRootPath("/dir"),
		},
		root: "/dir",
	}, mockedWorkspaceClient
}

func TestFilerWorkspaceFilesExtensionsNotebookExtensionIsCaseInsensitive(t *testing.T) {
	objects := map[string]wsfsFileInfo{
		"/dir/etl": {
			Path:              "/dir/etl",
			Language:          workspace.LanguageR,
			ObjectType:        workspace.ObjectTypeNotebook,
			ReposExportFormat: workspace.ExportFormatSource,
		},
		"/dir/job": {
			Path:              "/dir/job",
			Language:          workspace.LanguagePython,
			ObjectType:        workspace.ObjectTypeNotebook,
			ReposExportFormat: workspace.ExportFormatJupyter,
		},
	}

	// Local notebook detection accepts these extensions in any case, so a bundle
	// referencing "etl.R" must resolve on DBR too.
	for _, name := range []string{"etl.r", "etl.R", "job.ipynb", "job.IPYNB"} {
		t.Run("stat "+name, func(t *testing.T) {
			c, _ := newFakeExtensionsClient(t, objects)
			info, err := c.Stat(t.Context(), name)
			require.NoError(t, err)
			assert.Equal(t, name, info.Name())
		})
	}

	// The language and export format checks still apply.
	for _, name := range []string{"etl.PY", "etl.Sql", "job.PY"} {
		t.Run("stat "+name, func(t *testing.T) {
			c, _ := newFakeExtensionsClient(t, objects)
			_, err := c.Stat(t.Context(), name)
			assert.ErrorIs(t, err, fs.ErrNotExist)
		})
	}

	t.Run("delete etl.R deletes notebook etl", func(t *testing.T) {
		c, m := newFakeExtensionsClient(t, objects)
		workspaceApi := m.GetMockWorkspaceAPI()
		workspaceApi.EXPECT().Delete(mock.Anything, workspace.Delete{Path: "/dir/etl.R"}).
			Return(&apierr.APIError{StatusCode: http.StatusNotFound})
		workspaceApi.EXPECT().Delete(mock.Anything, workspace.Delete{Path: "/dir/etl"}).Return(nil)

		err := c.Delete(t.Context(), "etl.R")
		require.NoError(t, err)
	})
}
