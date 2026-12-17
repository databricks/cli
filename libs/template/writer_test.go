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

func TestMaterializeDirSymlink(t *testing.T) {
	makeTemplate := func(t *testing.T, root string) {
		testutil.WriteFile(t, filepath.Join(root, "databricks_template_schema.json"), `{"properties": {}}`)
		testutil.WriteFile(t, filepath.Join(root, "shared", "common"), "shared")
		testutil.WriteFile(t, filepath.Join(root, "template", "regular"), "regular")
		require.NoError(t, os.Symlink(filepath.Join("..", "shared"), filepath.Join(root, "template", "linked")))
	}

	t.Run("local template", func(t *testing.T) {
		ctx := cmdctx.SetWorkspaceClient(cmdio.MockDiscard(t.Context()), &databricks.WorkspaceClient{
			Config: &workspaceConfig.Config{Host: "https://myhost.test"},
		})
		templateDir := t.TempDir()
		makeTemplate(t, templateDir)
		outputDir := t.TempDir()

		w := &defaultWriter{}
		require.NoError(t, w.Configure(ctx, "", outputDir))
		require.NoError(t, w.Materialize(ctx, &localReader{path: templateDir}))
		assert.FileExists(t, filepath.Join(outputDir, "linked", "common"))
	})

	t.Run("git template", func(t *testing.T) {
		ctx := cmdctx.SetWorkspaceClient(cmdio.MockDiscard(t.Context()), &databricks.WorkspaceClient{
			Config: &workspaceConfig.Config{Host: "https://myhost.test"},
		})
		outputDir := t.TempDir()
		reader := &gitReader{gitUrl: "someurl", cloneFunc: func(ctx context.Context, url, reference, targetPath string) error {
			makeTemplate(t, targetPath)
			return nil
		}}
		defer reader.Cleanup(ctx)

		w := &defaultWriter{}
		require.NoError(t, w.Configure(ctx, "", outputDir))
		err := w.Materialize(ctx, reader)
		assert.EqualError(t, err, "symlink linked points to a directory, which is supported only in local templates, not in templates from a Git repository")
		entries, err := os.ReadDir(outputDir)
		require.NoError(t, err)
		assert.Empty(t, entries)
	})
}
