package template

import (
	"context"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sync/atomic"
	"testing"

	"github.com/databricks/cli/internal/testutil"
	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/dbr"
	"github.com/databricks/cli/libs/filer"
	"github.com/databricks/cli/libs/jsonschema"
	"github.com/databricks/cli/libs/telemetry"
	"github.com/databricks/cli/libs/telemetry/protos"
	"github.com/databricks/cli/libs/testserver"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/client"
	workspaceConfig "github.com/databricks/databricks-sdk-go/config"
	"github.com/databricks/databricks-sdk-go/service/workspace"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDefaultWriterConfigure(t *testing.T) {
	// Test on local file system.
	w := &defaultWriter{}
	err := w.Configure(t.Context(), "/foo/bar", "/out/abc")
	assert.NoError(t, err)

	assert.Equal(t, "/foo/bar", w.configPath)
	assert.IsType(t, &filer.LocalClient{}, w.outputFiler)
}

func TestDefaultWriterConfigureOnDBR(t *testing.T) {
	// This test is not valid on windows because a DBR image is always based on
	// Linux.
	if runtime.GOOS == "windows" {
		t.Skip("Skipping test on Windows")
	}

	ctx := dbr.MockRuntime(t.Context(), dbr.Environment{IsDbr: true, Version: "15.4"})
	ctx = cmdctx.SetWorkspaceClient(ctx, &databricks.WorkspaceClient{
		Config: &workspaceConfig.Config{Host: "https://myhost.test"},
	})
	w := &defaultWriter{}
	err := w.Configure(ctx, "/foo/bar", "/Workspace/out/abc")
	assert.NoError(t, err)

	assert.Equal(t, "/foo/bar", w.configPath)
	assert.IsType(t, &filer.WorkspaceFilesExtensionsClient{}, w.outputFiler)
}

func TestWriterWithFullTelemetryTemplateEnumArgs(t *testing.T) {
	// Enum values can be strings, integers or numbers; booleans are always
	// reported. Non-enum, non-boolean values are not reported.
	w := &writerWithFullTelemetry{}
	w.config = &config{
		values: map[string]any{
			"str_enum": "v2",
			"int_enum": int64(2),
			"num_enum": 1.5,
			"flag":     true,
			"freeform": "some-user-value",
		},
		schema: &jsonschema.Schema{
			Properties: map[string]*jsonschema.Schema{
				"str_enum": {Type: jsonschema.StringType, Enum: []any{"v1", "v2"}},
				"int_enum": {Type: jsonschema.IntegerType, Enum: []any{int64(1), int64(2)}},
				"num_enum": {Type: jsonschema.NumberType, Enum: []any{1.5, 2.5}},
				"flag":     {Type: jsonschema.BooleanType},
				"freeform": {Type: jsonschema.StringType},
			},
		},
	}

	assert.Equal(t, []protos.BundleInitTemplateEnumArg{
		{Key: "flag", Value: "true"},
		{Key: "int_enum", Value: "2"},
		{Key: "num_enum", Value: "1.5"},
		{Key: "str_enum", Value: "v2"},
	}, w.templateEnumArgs())
}

func TestGitCopyDirectoryOutputPlacement(t *testing.T) {
	for _, tc := range []struct {
		name        string
		gitURL      string
		templateDir string
		outputDir   string
		wantPath    string
		wantOutput  string
		wantError   bool
	}{
		{
			name:        "default nested directory",
			gitURL:      "https://example.test/org/repo.git",
			templateDir: "nested/recipe/",
			wantPath:    "recipe/file.txt",
			wantOutput:  "recipe/file.txt",
		},
		{
			name:       "default repository root",
			gitURL:     "https://example.test/org/repo.git/",
			wantPath:   "repo/file.txt",
			wantOutput: "repo/file.txt",
		},
		{
			name:        "explicit output directory",
			gitURL:      "https://example.test/org/repo.git",
			templateDir: "recipe",
			outputDir:   "output",
			wantPath:    "output/recipe/file.txt",
			wantOutput:  "recipe/file.txt",
		},
		{
			name:        "explicit current directory",
			gitURL:      "https://example.test/org/repo.git",
			templateDir: "recipe",
			outputDir:   ".",
			wantPath:    "recipe/file.txt",
			wantOutput:  "recipe/file.txt",
		},
		{
			name:      "underivable default name",
			gitURL:    "https://example.test/",
			wantError: true,
		},
		{
			name:      "explicit output still requires a repository name",
			gitURL:    "https://example.test/",
			outputDir: "output",
			wantError: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			ctx := cmdio.MockDiscard(t.Context())
			reader := &gitReader{
				gitUrl:        tc.gitURL,
				templateDir:   tc.templateDir,
				copyDirectory: true,
				cloneFunc: func(ctx context.Context, url, reference, targetPath string) error {
					testutil.WriteFile(t, filepath.Join(targetPath, tc.templateDir, "file.txt"), "content")
					return nil
				},
			}
			defer reader.Cleanup(ctx)
			writer := &defaultWriter{}
			require.NoError(t, writer.Configure(ctx, "", tc.outputDir))
			err := writer.Materialize(ctx, reader)
			if tc.wantError {
				assert.EqualError(t, err, "cannot determine the source directory name; select a named directory or repository")
				entries, err := os.ReadDir(".")
				require.NoError(t, err)
				assert.Empty(t, entries)
				return
			}
			require.NoError(t, err)
			content, err := os.ReadFile(filepath.FromSlash(tc.wantPath))
			require.NoError(t, err)
			assert.Equal(t, "content", string(content))
			assert.Equal(t, []string{tc.wantOutput}, writer.InitResult().Outputs)
		})
	}
}

func TestGitCopyDirectoryUsesCustomTelemetry(t *testing.T) {
	ctx := telemetry.WithNewLogger(cmdio.MockDiscard(t.Context()))
	ctx = cmdctx.SetWorkspaceClient(ctx, &databricks.WorkspaceClient{
		Config: &workspaceConfig.Config{Host: "https://example.test"},
	})
	reader := &gitReader{
		gitUrl:        "https://github.com/databricks/bundle-examples",
		copyDirectory: true,
		cloneFunc: func(ctx context.Context, url, reference, targetPath string) error {
			testutil.WriteFile(t, filepath.Join(targetPath, "file"), "content")
			return nil
		},
	}
	defer reader.Cleanup(ctx)
	writer := customWriter(reader.gitUrl, "", true)
	require.IsType(t, &writerWithFullTelemetry{}, writer)
	require.NoError(t, writer.Configure(ctx, "", t.TempDir()))
	require.NoError(t, writer.Materialize(ctx, reader))
	writer.LogTelemetry(ctx)
	events := telemetry.BufferedEvents(ctx)
	require.Len(t, events, 1)
	require.NotNil(t, events[0].BundleInitEvent)
	assert.Equal(t, "custom", events[0].BundleInitEvent.TemplateName)
}

func TestGitCopyDirectoryDoesNotWriteBundleMarkers(t *testing.T) {
	ctx := dbr.MockRuntime(t.Context(), dbr.Environment{IsDbr: true, Version: "15.4"})
	writer := &defaultWriter{
		outputDir: "/Workspace/out",
		renderer:  &renderer{copyGitDirectory: true, persistedPaths: []string{"databricks.yml"}},
	}
	assert.NotPanics(t, func() { writer.WriteLocalBundleMarkers(ctx) })
}

func TestAirBasicDoesNotWriteBundleMarkersWithoutWorkspaceClient(t *testing.T) {
	ctx := dbr.MockRuntime(t.Context(), dbr.Environment{IsDbr: true})
	writer := &defaultWriter{
		outputDir: "/Workspace/out",
		renderer: &renderer{persistedPaths: []string{
			"python-quickstart/README.md",
			"python-quickstart/main.py",
			"python-quickstart/workload.yaml",
		}},
	}
	assert.NotPanics(t, func() { writer.WriteLocalBundleMarkers(ctx) })
}

func TestMaterializeForNonTemplateDirectory(t *testing.T) {
	tmpDir1 := t.TempDir()
	tmpDir2 := t.TempDir()
	ctx := t.Context()

	w := &defaultWriter{}
	err := w.Configure(ctx, "/foo/bar", tmpDir1)
	require.NoError(t, err)

	// Try to materialize a non-template directory.
	err = w.Materialize(ctx, &localReader{path: tmpDir2})
	assert.EqualError(t, err, "not a bundle template: expected to find a template schema file at databricks_template_schema.json")
}

func TestWriteLocalBundleMarkers(t *testing.T) {
	// This test is not valid on windows because a DBR image is always based on
	// Linux.
	if runtime.GOOS == "windows" {
		t.Skip("Skipping test on Windows")
	}

	server := testserver.New(t)
	testserver.AddDefaultHandlers(server)
	var lookups atomic.Int32
	server.RequestCallback = func(r *testserver.Request) {
		if r.URL.Path == "/api/2.0/workspace/get-status" && r.URL.Query().Get("return_git_info") == "true" {
			lookups.Add(1)
		}
	}
	w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "testtoken"})
	require.NoError(t, err)
	_, err = w.Repos.Create(t.Context(), workspace.CreateRepoRequest{
		Url:      "https://github.com/databricks/cli",
		Provider: "gitHub",
		Path:     "/Workspace/Users/me/gitfolder",
	})
	require.NoError(t, err)

	apiClient, err := client.New(w.Config)
	require.NoError(t, err)
	err = apiClient.Do(t.Context(), http.MethodPost, "/__testserver/fault", nil, nil, map[string]any{
		"pattern":     "POST /api/2.0/workspace-files/import-file/Workspace/Users/me/denied/my_project/.databricks/.local_bundle",
		"status_code": http.StatusForbidden,
		"body":        `{"error_code": "PERMISSION_DENIED", "message": "denied"}`,
		"times":       1,
	}, nil)
	require.NoError(t, err)

	templateDir := t.TempDir()
	testutil.WriteFile(t, filepath.Join(templateDir, "databricks_template_schema.json"), `{"properties": {}}`)
	testutil.WriteFile(t, filepath.Join(templateDir, "template", "my_project", "databricks.yml"), "bundle:\n  name: my_project\n")

	// The workspace UI runs init on DBR with a relative --output-dir.
	t.Chdir("/")

	for _, tc := range []struct {
		name       string
		dbr        bool
		outputDir  string
		wantLookup bool
		wantMarker bool
	}{
		{
			name:       "workspace on DBR",
			dbr:        true,
			outputDir:  "/Workspace/Users/me/out",
			wantLookup: true,
			wantMarker: true,
		},
		{
			name:       "relative path to the workspace on DBR",
			dbr:        true,
			outputDir:  "Workspace/Users/me/relative",
			wantLookup: true,
			wantMarker: true,
		},
		{
			name:       "Git folder on DBR",
			dbr:        true,
			outputDir:  "/Workspace/Users/me/gitfolder/out",
			wantLookup: true,
		},
		{
			name:       "marker write fails on DBR",
			dbr:        true,
			outputDir:  "/Workspace/Users/me/denied",
			wantLookup: true,
		},
		{
			name:      "local path on DBR",
			dbr:       true,
			outputDir: t.TempDir(),
		},
		{
			name:      "local",
			outputDir: t.TempDir(),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := dbr.MockRuntime(t.Context(), dbr.Environment{IsDbr: tc.dbr})
			ctx = cmdctx.SetWorkspaceClient(ctx, w)
			ctx = cmdio.MockDiscard(ctx)

			writer := &defaultWriter{}
			require.NoError(t, writer.Configure(ctx, "", tc.outputDir))
			require.NoError(t, writer.Materialize(ctx, &localReader{path: templateDir}))

			// pipelines init only materializes, so it gets no marker.
			_, err := writer.outputFiler.Stat(ctx, "my_project/.databricks/.local_bundle")
			assert.ErrorIs(t, err, fs.ErrNotExist)

			lookups.Store(0)
			writer.WriteLocalBundleMarkers(cmdctx.SetWorkspaceClient(dbr.MockRuntime(t.Context(), dbr.Environment{}), w))
			assert.Zero(t, lookups.Load(), "Git folder lookup off DBR")
			_, err = writer.outputFiler.Stat(ctx, "my_project/.databricks/.local_bundle")
			assert.ErrorIs(t, err, fs.ErrNotExist)

			writer.WriteLocalBundleMarkers(ctx)
			assert.Equal(t, tc.wantLookup, lookups.Load() > 0, "Git folder lookup")
			assert.Equal(t, []string{"my_project/databricks.yml"}, writer.InitResult().Outputs)

			info, err := writer.outputFiler.Stat(ctx, "my_project/.databricks/.local_bundle")
			if tc.wantMarker {
				require.NoError(t, err)
				assert.Equal(t, int64(0), info.Size())
			} else {
				assert.ErrorIs(t, err, fs.ErrNotExist)
			}
		})
	}
}
