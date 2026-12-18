package template

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/databricks/cli/internal/testutil"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBuiltInReader(t *testing.T) {
	exists := []string{
		"default-python",
		"default-sql",
		"dbt-sql",
		"pydabs",
	}

	for _, name := range exists {
		t.Run(name, func(t *testing.T) {
			r := &builtinReader{name: name}
			schema, fsys, err := r.LoadSchemaAndTemplateFS(t.Context())
			assert.NoError(t, err)
			assert.NotNil(t, fsys)
			assert.NotNil(t, schema)

			// Assert schema has a welcome message defined.
			assert.NotEmpty(t, schema.WelcomeMessage)
		})
	}

	t.Run("doesnotexist", func(t *testing.T) {
		r := &builtinReader{name: "doesnotexist"}
		_, _, err := r.LoadSchemaAndTemplateFS(t.Context())
		assert.EqualError(t, err, "builtin template doesnotexist not found")
	})
}

func TestBuiltInReaderTemplateDir(t *testing.T) {
	// Test that template_dir property works correctly
	// default-python template should use schema from default-python/ but template files from default/
	r := &builtinReader{name: "default-python"}
	schema, fsys, err := r.LoadSchemaAndTemplateFS(t.Context())
	require.NoError(t, err)
	assert.NotNil(t, schema)
	assert.NotNil(t, fsys)

	// Verify the schema contains default-python specific content
	assert.Contains(t, schema.WelcomeMessage, "default Python template")

	// Verify we can read template files (should come from default/)
	templateFiles, err := fs.ReadDir(fsys, "template")
	require.NoError(t, err)
	assert.NotEmpty(t, templateFiles)

	// Verify that a specific template file exists (this should come from default/ template)
	_, err = fs.Stat(fsys, "template/{{.project_name}}/databricks.yml.tmpl")
	assert.NoError(t, err)

	// Test that a template without template_dir works normally
	r2 := &builtinReader{name: "default-sql"}
	schema2, fsys2, err := r2.LoadSchemaAndTemplateFS(t.Context())
	require.NoError(t, err)
	assert.NotNil(t, schema2)
	assert.NotNil(t, fsys2)

	// For default-sql, the schema should not reference template_dir
	assert.Contains(t, schema2.WelcomeMessage, "default SQL template")

	// Verify that lakeflow-pipelines also uses template_dir correctly
	r3 := &builtinReader{name: "lakeflow-pipelines"}
	schema3, fsys3, err := r3.LoadSchemaAndTemplateFS(t.Context())
	require.NoError(t, err)
	assert.NotNil(t, schema3)
	assert.NotNil(t, fsys3)

	// lakeflow-pipelines should also have template files from default/
	_, err = fs.Stat(fsys3, "template/{{.project_name}}/databricks.yml.tmpl")
	assert.NoError(t, err)
}

func TestGitUrlReader(t *testing.T) {
	ctx := cmdio.MockDiscard(t.Context())

	var args []string
	numCalls := 0
	cloneFunc := func(ctx context.Context, url, reference, targetPath string) error {
		numCalls++
		args = []string{url, reference, targetPath}
		testutil.WriteFile(t, filepath.Join(targetPath, "a", "b", "c", "somefile"), "somecontent")
		testutil.WriteFile(t, filepath.Join(targetPath, "a", "b", "c", "databricks_template_schema.json"), `{"welcome_message": "test"}`)
		return nil
	}
	r := &gitReader{
		gitUrl:      "someurl",
		cloneFunc:   cloneFunc,
		ref:         "sometag",
		templateDir: "a/b/c",
	}

	// Assert cloneFunc is called with the correct args.
	schema, fsys, err := r.LoadSchemaAndTemplateFS(ctx)
	require.NoError(t, err)
	require.NotEmpty(t, r.tmpRepoDir)
	assert.Equal(t, 1, numCalls)
	assert.DirExists(t, r.tmpRepoDir)
	assert.Equal(t, []string{"someurl", "sometag", r.tmpRepoDir}, args)
	assert.NotNil(t, schema)

	// Assert the fs returned is rooted at the templateDir.
	b, err := fs.ReadFile(fsys, "somefile")
	require.NoError(t, err)
	assert.Equal(t, "somecontent", string(b))

	// Assert second call returns an error.
	_, _, err = r.LoadSchemaAndTemplateFS(ctx)
	assert.ErrorContains(t, err, "LoadSchemaAndTemplateFS called twice on git reader")

	// Assert the downloaded repository is cleaned up.
	_, err = fs.Stat(fsys, ".")
	require.NoError(t, err)
	r.Cleanup(ctx)
	_, err = fs.Stat(fsys, ".")
	assert.ErrorIs(t, err, fs.ErrNotExist)
}

func TestGitReaderCloneFailure(t *testing.T) {
	cloneErr := errors.New("clone failed")
	for _, tc := range []struct {
		name          string
		copyDirectory bool
	}{
		{
			name:          "directory copy",
			copyDirectory: true,
		},
		{
			name: "bundle template",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := cmdio.MockDiscard(t.Context())
			r := &gitReader{
				gitUrl:        "https://example.test/repo",
				copyDirectory: tc.copyDirectory,
				// Inject a clone failure without contacting a remote repository.
				cloneFunc: func(context.Context, string, string, string) error { return cloneErr },
			}
			defer r.Cleanup(ctx)
			_, _, err := r.LoadSchemaAndTemplateFS(ctx)
			require.EqualError(t, err, "clone failed")
			assert.ErrorIs(t, err, cloneErr)
			if tc.copyDirectory {
				var cloneFailure *GitCloneError
				require.ErrorAs(t, err, &cloneFailure)
			} else {
				assert.Same(t, cloneErr, err)
			}
		})
	}
}

func TestGitCopyDirectoryName(t *testing.T) {
	for _, tc := range []struct {
		name        string
		gitURL      string
		templateDir string
		want        string
		wantError   bool
	}{
		{
			name:        "nested directory",
			gitURL:      "https://example.test/org/repo.git",
			templateDir: "language-models/recipe",
			want:        "recipe",
		},
		{
			name:        "nested directory with trailing slash",
			gitURL:      "https://example.test/org/repo",
			templateDir: "language-models/recipe/",
			want:        "recipe",
		},
		{
			name:   "HTTPS repository root",
			gitURL: "https://example.test/org/repo.git/",
			want:   "repo",
		},
		{
			name:        "dot directory uses HTTPS repository name",
			gitURL:      "https://example.test/org/repo/",
			templateDir: ".",
			want:        "repo",
		},
		{
			name:        "cleaned root uses SCP repository name",
			gitURL:      "git@example.test:org/repo.git/",
			templateDir: "nested/..",
			want:        "repo",
		},
		{
			name:   "SCP repository without owner path",
			gitURL: "git@example.test:repo.git",
			want:   "repo",
		},
		{
			name:   "SSH repository root",
			gitURL: "ssh://git@example.test/org/repo.git",
			want:   "repo",
		},
		{
			name:      "missing repository path",
			gitURL:    "https://example.test/",
			wantError: true,
		},
		{
			name:      "empty repository name after suffix",
			gitURL:    "https://example.test/org/.git",
			wantError: true,
		},
		{
			name:      "SCP URL without path",
			gitURL:    "git@example.test:",
			wantError: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := gitCopyDirectoryName(tc.gitURL, tc.templateDir)
			if tc.wantError {
				assert.EqualError(t, err, "cannot determine the source directory name; select a named directory or repository")
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestGitReaderCopyDirectory(t *testing.T) {
	for _, tc := range []struct {
		name          string
		copyDirectory bool
		schema        string
		wantCopy      bool
		wantWelcome   string
		wantError     string
	}{
		{
			name:      "missing schema remains an error by default",
			wantError: "not a bundle template: expected to find a template schema file at databricks_template_schema.json",
		},
		{
			name:        "existing schema is loaded by default",
			schema:      `{"welcome_message":"hello"}`,
			wantWelcome: "hello",
		},
		{
			name:      "invalid schema remains an error by default",
			schema:    `{invalid`,
			wantError: "failed to load schema",
		},
		{
			name:          "copy directory without schema",
			copyDirectory: true,
			wantCopy:      true,
		},
		{
			name:          "copy directory with valid schema",
			copyDirectory: true,
			schema:        `{"welcome_message":"hello"}`,
			wantCopy:      true,
		},
		{
			name:          "copy directory with invalid schema",
			copyDirectory: true,
			schema:        `{invalid`,
			wantCopy:      true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := cmdio.MockDiscard(t.Context())
			r := &gitReader{
				gitUrl:        "someurl",
				templateDir:   "nested",
				copyDirectory: tc.copyDirectory,
				cloneFunc: func(ctx context.Context, url, reference, targetPath string) error {
					testutil.WriteFile(t, filepath.Join(targetPath, "nested", "file"), "content")
					if tc.schema != "" {
						testutil.WriteFile(t, filepath.Join(targetPath, "nested", schemaFileName), tc.schema)
					}
					return nil
				},
			}
			defer r.Cleanup(ctx)
			schema, fsys, err := r.LoadSchemaAndTemplateFS(ctx)
			if tc.wantError != "" {
				assert.ErrorContains(t, err, tc.wantError)
				return
			}
			require.NoError(t, err)
			require.NotNil(t, schema)
			assert.Equal(t, tc.wantWelcome, schema.WelcomeMessage)
			_, isCopy := fsys.(gitCopyFS)
			assert.Equal(t, tc.wantCopy, isCopy)
			contents, err := fs.ReadFile(fsys, "file")
			require.NoError(t, err)
			assert.Equal(t, "content", string(contents))
			if tc.wantCopy && tc.schema != "" {
				contents, err := fs.ReadFile(fsys, schemaFileName)
				require.NoError(t, err)
				assert.Equal(t, tc.schema, string(contents))
			}
		})
	}
}

func TestGitReaderRejectsMissingDirectory(t *testing.T) {
	for _, tc := range []struct {
		name          string
		copyDirectory bool
		wantError     string
	}{
		{
			name:      "default schema behavior",
			wantError: "not a bundle template: expected to find a template schema file at databricks_template_schema.json",
		},
		{
			name:          "Git copy behavior",
			copyDirectory: true,
			wantError:     `directory "missing/recipe" does not exist in the repository`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := cmdio.MockDiscard(t.Context())
			r := &gitReader{
				gitUrl:        "https://user:token@example.test/org/repo",
				templateDir:   "missing/recipe",
				copyDirectory: tc.copyDirectory,
				cloneFunc: func(ctx context.Context, url, reference, targetPath string) error {
					return nil
				},
			}
			defer r.Cleanup(ctx)
			_, _, err := r.LoadSchemaAndTemplateFS(ctx)
			require.EqualError(t, err, tc.wantError)
			if tc.copyDirectory {
				var missing *GitDirectoryNotFoundError
				require.ErrorAs(t, err, &missing)
				assert.ErrorIs(t, err, fs.ErrNotExist)
				assert.Equal(t, "missing/recipe", missing.Directory)
			}
			assert.NotContains(t, err.Error(), r.gitUrl)
			assert.NotContains(t, err.Error(), r.tmpRepoDir)
		})
	}
}

func TestGitReaderRejectsGitMetadataDirectory(t *testing.T) {
	ctx := cmdio.MockDiscard(t.Context())
	r := &gitReader{
		gitUrl:        "someurl",
		templateDir:   ".git",
		copyDirectory: true,
		cloneFunc: func(ctx context.Context, url, reference, targetPath string) error {
			testutil.WriteFile(t, filepath.Join(targetPath, ".git", "config"), "metadata")
			return nil
		},
	}
	defer r.Cleanup(ctx)
	_, _, err := r.LoadSchemaAndTemplateFS(ctx)
	assert.EqualError(t, err, "cannot copy Git metadata")
}

func TestGitReaderRejectsCopyDirectoryOutsideRepository(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("creating symbolic links may require elevated permissions on Windows")
	}
	ctx := cmdio.MockDiscard(t.Context())
	outside := t.TempDir()
	testutil.WriteFile(t, filepath.Join(outside, "file"), "outside")
	r := &gitReader{
		gitUrl:        "someurl",
		templateDir:   "nested",
		copyDirectory: true,
		cloneFunc: func(ctx context.Context, url, reference, targetPath string) error {
			return os.Symlink(outside, filepath.Join(targetPath, "nested"))
		},
	}
	defer r.Cleanup(ctx)
	_, _, err := r.LoadSchemaAndTemplateFS(ctx)
	assert.EqualError(t, err, "plain Git directory must be within the repository")
}

func TestLocalReader(t *testing.T) {
	tmpDir := t.TempDir()
	testutil.WriteFile(t, filepath.Join(tmpDir, "somefile"), "somecontent")
	testutil.WriteFile(t, filepath.Join(tmpDir, "databricks_template_schema.json"), `{"welcome_message": "test"}`)
	ctx := t.Context()

	r := &localReader{path: tmpDir}
	schema, fsys, err := r.LoadSchemaAndTemplateFS(ctx)
	require.NoError(t, err)
	assert.NotNil(t, schema)

	// Assert the fs returned is rooted at correct location.
	b, err := fs.ReadFile(fsys, "somefile")
	require.NoError(t, err)
	assert.Equal(t, "somecontent", string(b))
}

func TestLocalReaderWithTemplateDir(t *testing.T) {
	tmpDir := t.TempDir()

	// Create a template directory with template_dir pointing to another directory
	schemaDir := filepath.Join(tmpDir, "schema-template")
	templateDir := filepath.Join(tmpDir, "actual-template")

	// Create the schema template directory with a schema that references ../actual-template
	testutil.WriteFile(t, filepath.Join(schemaDir, "databricks_template_schema.json"),
		`{"welcome_message": "test with template_dir", "template_dir": "../actual-template"}`)

	// Create the actual template directory with template files
	testutil.WriteFile(t, filepath.Join(templateDir, "template", "somefile"), "content from template_dir")
	testutil.WriteFile(t, filepath.Join(templateDir, "template", "{{.project_name}}", "test.yml.tmpl"), "test template content")

	ctx := t.Context()
	r := &localReader{path: schemaDir}
	schema, fsys, err := r.LoadSchemaAndTemplateFS(ctx)
	require.NoError(t, err)
	assert.NotNil(t, schema)
	assert.Equal(t, "test with template_dir", schema.WelcomeMessage)

	// Assert the fs returned is rooted at the template_dir location
	b, err := fs.ReadFile(fsys, "template/somefile")
	require.NoError(t, err)
	assert.Equal(t, "content from template_dir", string(b))

	// Verify we can read the templated file
	b2, err := fs.ReadFile(fsys, "template/{{.project_name}}/test.yml.tmpl")
	require.NoError(t, err)
	assert.Equal(t, "test template content", string(b2))
}

func TestGitReaderWithTemplateDir(t *testing.T) {
	ctx := cmdio.MockDiscard(t.Context())

	cloneFunc := func(ctx context.Context, url, reference, targetPath string) error {
		// Create a template with template_dir reference
		schemaDir := filepath.Join(targetPath, "a", "b", "c")
		templateDir := filepath.Join(targetPath, "a", "b", "actual-template")

		testutil.WriteFile(t, filepath.Join(schemaDir, "databricks_template_schema.json"),
			`{"welcome_message": "git test with template_dir", "template_dir": "../actual-template"}`)

		// Create the actual template directory with template files
		testutil.WriteFile(t, filepath.Join(templateDir, "template", "gitfile"), "content from git template_dir")

		return nil
	}

	r := &gitReader{
		gitUrl:      "someurl",
		cloneFunc:   cloneFunc,
		ref:         "sometag",
		templateDir: "a/b/c",
	}

	schema, fsys, err := r.LoadSchemaAndTemplateFS(ctx)
	require.NoError(t, err)
	assert.NotNil(t, schema)
	assert.Equal(t, "git test with template_dir", schema.WelcomeMessage)

	// Assert the fs returned is rooted at the template_dir location
	b, err := fs.ReadFile(fsys, "template/gitfile")
	require.NoError(t, err)
	assert.Equal(t, "content from git template_dir", string(b))

	// Cleanup
	r.Cleanup(ctx)
}
