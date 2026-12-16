package template

import (
	"bytes"
	"context"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"testing/fstest"
	"text/template"

	"github.com/databricks/cli/bundle"
	bundleConfig "github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/phases"
	"github.com/databricks/cli/internal/testutil"
	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/dbr"
	"github.com/databricks/cli/libs/filer"
	"github.com/databricks/cli/libs/jsonschema"
	"github.com/databricks/cli/libs/logdiag"
	"github.com/databricks/cli/libs/tags"
	"github.com/databricks/databricks-sdk-go"
	workspaceConfig "github.com/databricks/databricks-sdk-go/config"
	"github.com/databricks/databricks-sdk-go/service/iam"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGitCopyRendererCopiesFilesLiterally(t *testing.T) {
	input := gitCopyFS{FS: fstest.MapFS{
		"{{.name}}/message.tmpl":          {Data: []byte("{{ unclosed"), Mode: 0o644},
		"library/invalid.tmpl":            {Data: []byte("{{ not a template }}"), Mode: 0o644},
		"databricks_template_schema.json": {Data: []byte("{invalid"), Mode: 0o644},
		"binary.bin":                      {Data: []byte{0, 0xff, 0x7b, 0x7d}, Mode: 0o644},
		".git/config":                     {Data: []byte("metadata"), Mode: 0o644},
	}}
	ctx := t.Context()
	r, err := newRenderer(ctx, nil, nil, input, templateDirName, libraryDirName)
	require.NoError(t, err)
	require.NoError(t, r.walk())

	outputDir := t.TempDir()
	out, err := filer.NewLocalClient(outputDir)
	require.NoError(t, err)
	require.NoError(t, r.persistToDisk(ctx, out))
	for path, want := range map[string][]byte{
		"{{.name}}/message.tmpl":          []byte("{{ unclosed"),
		"library/invalid.tmpl":            []byte("{{ not a template }}"),
		"databricks_template_schema.json": []byte("{invalid"),
		"binary.bin":                      {0, 0xff, 0x7b, 0x7d},
	} {
		got, err := os.ReadFile(filepath.Join(outputDir, path))
		require.NoError(t, err)
		assert.Equal(t, want, got)
	}
	assert.NoDirExists(t, filepath.Join(outputDir, ".git"))
}

func TestGitCopyRendererDoesNotOverwrite(t *testing.T) {
	input := gitCopyFS{FS: fstest.MapFS{
		"first.txt":  {Data: []byte("new"), Mode: 0o644},
		"second.txt": {Data: []byte("new"), Mode: 0o644},
	}}
	ctx := t.Context()
	r, err := newRenderer(ctx, nil, nil, input, templateDirName, libraryDirName)
	require.NoError(t, err)
	require.NoError(t, r.walk())
	outputDir := t.TempDir()
	testutil.WriteFile(t, filepath.Join(outputDir, "second.txt"), "existing")
	out, err := filer.NewLocalClient(outputDir)
	require.NoError(t, err)
	assert.ErrorContains(t, r.persistToDisk(ctx, out), "one or more files already exist: second.txt")
	assert.NoFileExists(t, filepath.Join(outputDir, "first.txt"))
	got, err := os.ReadFile(filepath.Join(outputDir, "second.txt"))
	require.NoError(t, err)
	assert.Equal(t, "existing", string(got))
}

func TestGitCopyRendererRejectsSymlinks(t *testing.T) {
	input := gitCopyFS{FS: fstest.MapFS{
		"sample": {Data: []byte("/outside"), Mode: fs.ModeSymlink | 0o777},
	}}
	r, err := newRenderer(t.Context(), nil, nil, input, templateDirName, libraryDirName)
	require.NoError(t, err)
	assert.EqualError(t, r.walk(), "cannot copy symbolic link sample")
}

func assertBuiltinTemplateValid(t *testing.T, template string, settings map[string]any, target string, isServicePrincipal, build bool, tempDir string) {
	ctx := dbr.MockRuntime(t.Context(), dbr.Environment{})

	templateFS, err := fs.Sub(builtinTemplates, path.Join("templates", template))
	require.NoError(t, err)

	w := &databricks.WorkspaceClient{
		Config: &workspaceConfig.Config{Host: "https://myhost.test"},
	}

	// Prepare helpers
	cachedUser = &iam.User{UserName: "user@domain.com"}
	if isServicePrincipal {
		cachedUser.UserName = "1d410060-a513-496f-a197-23cc82e5f46d"
	}
	cachedIsServicePrincipal = &isServicePrincipal
	ctx = cmdctx.SetWorkspaceClient(ctx, w)
	helpers := loadHelpers(ctx)

	renderer, err := newRenderer(ctx, settings, helpers, templateFS, templateDirName, libraryDirName)
	require.NoError(t, err)
	schema, err := jsonschema.LoadFS(templateFS, schemaFileName)
	require.NoError(t, err)
	renderer.workspace, err = loadWorkspaceContext(ctx, schema)
	require.NoError(t, err)

	// Evaluate template
	err = renderer.walk()
	require.NoError(t, err)
	out, err := filer.NewLocalClient(tempDir)
	require.NoError(t, err)
	err = renderer.persistToDisk(ctx, out)
	require.NoError(t, err)

	// Verify permissions on file and directory
	testutil.AssertFileOwnerExec(t, filepath.Join(tempDir, "my_project/README.md"), false)
	testutil.AssertDirOwnerExec(t, filepath.Join(tempDir, "my_project/resources"), true)

	b, err := bundle.Load(ctx, filepath.Join(tempDir, "my_project"))
	require.NoError(t, err)

	// Initialize logdiag context for phase functions
	ctx = logdiag.InitContext(ctx)
	logdiag.SetCollect(ctx, true)

	phases.LoadNamedTarget(ctx, b, target)
	diags := logdiag.FlushCollected(ctx)
	require.Empty(t, diags)

	// Apply initialize / validation mutators
	bundle.ApplyFuncContext(ctx, b, func(ctx context.Context, b *bundle.Bundle) {
		b.Config.Workspace.CurrentUser = &bundleConfig.User{User: cachedUser}
	})

	b.Tagging = tags.ForCloud(w.Config)
	b.SetWorkpaceClient(w)
	b.WorkspaceClient(ctx)

	phases.Initialize(ctx, b)
	diags = logdiag.FlushCollected(ctx)
	require.Empty(t, diags)

	// Apply build mutator
	if build {
		phases.Build(ctx, b)
		diags = logdiag.FlushCollected(ctx)
		require.Empty(t, diags)
	}
}

func TestBuiltinSQLTemplateValid(t *testing.T) {
	for _, personal_schemas := range []string{"yes", "no"} {
		for _, target := range []string{"dev", "prod"} {
			for _, isServicePrincipal := range []bool{true, false} {
				config := map[string]any{
					"project_name":     "my_project",
					"http_path":        "/sql/1.0/warehouses/123abc",
					"default_catalog":  "users",
					"shared_schema":    "lennart",
					"personal_schemas": personal_schemas,
				}
				build := false
				assertBuiltinTemplateValid(t, "default-sql", config, target, isServicePrincipal, build, t.TempDir())
			}
		}
	}
}

func TestBuiltinDbtTemplateValid(t *testing.T) {
	catalog := "hive_metastore"
	cachedCatalog = &catalog
	for _, personal_schemas := range []string{"yes", "no"} {
		for _, target := range []string{"dev", "prod"} {
			for _, isServicePrincipal := range []bool{true, false} {
				for _, serverless := range []string{"yes", "no"} {
					config := map[string]any{
						"project_name":     "my_project",
						"http_path":        "/sql/1.0/warehouses/123",
						"default_catalog":  "hive_metastore",
						"personal_schemas": personal_schemas,
						"shared_schema":    "lennart",
						"serverless":       serverless,
					}
					build := false
					assertBuiltinTemplateValid(t, "dbt-sql", config, target, isServicePrincipal, build, t.TempDir())
				}
			}
		}
	}
}

func TestDefaultScalaSparkVersionCombinesVersionMacros(t *testing.T) {
	tmpl, err := template.New("root").ParseFS(builtinTemplates, "templates/default-scala/library/*")
	require.NoError(t, err)

	var dbrVersion bytes.Buffer
	require.NoError(t, tmpl.ExecuteTemplate(&dbrVersion, "dbr_version", nil))
	var scalaVersion bytes.Buffer
	require.NoError(t, tmpl.ExecuteTemplate(&scalaVersion, "scala_major_minor_version", nil))
	var sparkVersion bytes.Buffer
	require.NoError(t, tmpl.ExecuteTemplate(&sparkVersion, "spark_version", nil))

	assert.Equal(t, strings.TrimSpace(dbrVersion.String()), dbrVersion.String())
	assert.Equal(t, strings.TrimSpace(scalaVersion.String()), scalaVersion.String())
	assert.Equal(t, strings.TrimSpace(sparkVersion.String()), sparkVersion.String())
	assert.Equal(t,
		dbrVersion.String()+".x-scala"+scalaVersion.String(),
		sparkVersion.String(),
	)
}

func TestDefaultScalaRenderedVersionsUseMacros(t *testing.T) {
	// Define every macro referenced by the two template files parsed below.
	tmpl := template.Must(template.New("root").Parse(`
{{define "dbr_version"}}99.9{{end}}
{{define "scala_version"}}9.9.9{{end}}
{{define "spark_version"}}99.9.x-scala9.9{{end}}
{{define "organization"}}com.example{{end}}
{{define "version"}}0.1{{end}}
{{define "main_class_name"}}com.example.Main{{end}}
`))
	tmpl, err := tmpl.ParseFS(
		builtinTemplates,
		"templates/default-scala/template/{{.project_name}}/build.sbt.tmpl",
		"templates/default-scala/template/{{.project_name}}/resources/{{.project_name}}.job.yml.tmpl",
	)
	require.NoError(t, err)

	config := map[string]any{
		"compute_type": "standard cluster",
		"project_name": "my_project",
	}
	var buildFile bytes.Buffer
	require.NoError(t, tmpl.ExecuteTemplate(&buildFile, "build.sbt.tmpl", config))
	assert.Contains(t, buildFile.String(), `"databricks-connect" % "99.9.+"`)

	var jobFile bytes.Buffer
	require.NoError(t, tmpl.ExecuteTemplate(&jobFile, "{{.project_name}}.job.yml.tmpl", config))
	assert.Contains(t, jobFile.String(), "spark_version: 99.9.x-scala9.9")
}

func TestRendererWithAssociatedTemplateInLibrary(t *testing.T) {
	tmpDir := t.TempDir()

	ctx := t.Context()
	ctx = cmdctx.SetWorkspaceClient(ctx, nil)
	helpers := loadHelpers(ctx)
	r, err := newRenderer(ctx, nil, helpers, os.DirFS("."), "./testdata/email/template", "./testdata/email/library")
	require.NoError(t, err)

	err = r.walk()
	require.NoError(t, err)
	out, err := filer.NewLocalClient(tmpDir)
	require.NoError(t, err)
	err = r.persistToDisk(ctx, out)
	require.NoError(t, err)

	b, err := os.ReadFile(filepath.Join(tmpDir, "my_email"))
	require.NoError(t, err)
	assert.Equal(t, "shreyas.goenka@databricks.com", strings.Trim(string(b), "\n\r"))
}

func TestRendererSharedLibraryAndOverride(t *testing.T) {
	tmpDir := t.TempDir()

	ctx := t.Context()
	ctx = cmdctx.SetWorkspaceClient(ctx, nil)
	helpers := loadHelpers(ctx)
	r, err := newRenderer(ctx, nil, helpers, os.DirFS("."), "./testdata/library-override/template", "./testdata/library-override/library")
	require.NoError(t, err)

	err = r.walk()
	require.NoError(t, err)
	out, err := filer.NewLocalClient(tmpDir)
	require.NoError(t, err)
	err = r.persistToDisk(ctx, out)
	require.NoError(t, err)

	b, err := os.ReadFile(filepath.Join(tmpDir, "out"))
	require.NoError(t, err)
	got := string(b)

	// agents_md is defined in both the shared library and this template's own
	// library; the template's own definition must take precedence.
	assert.Contains(t, got, "own: OWN WINS")

	r, err = newRenderer(ctx, nil, helpers, os.DirFS("."), "./testdata/library-override/template", "./testdata/library-override/no-library")
	require.NoError(t, err)
	got, err = r.executeTemplate(`{{template "agents_md" .}}`)
	require.NoError(t, err)
	assert.Contains(t, got, "# Declarative Automation Bundles Project")
}

func TestRendererExecuteTemplate(t *testing.T) {
	templateText := `"{{.count}} items are made of {{.Material}}".
{{if eq .Animal "sheep" }}
Sheep wool is the best!
{{else}}
{{.Animal}} wool is not too bad...
{{end}}
My email is {{template "email"}}
`

	r := renderer{
		config: map[string]any{
			"Material": "wool",
			"count":    1,
			"Animal":   "sheep",
		},
		baseTemplate: template.Must(template.New("base").Parse(`{{define "email"}}shreyas.goenka@databricks.com{{end}}`)),
	}

	statement, err := r.executeTemplate(templateText)
	require.NoError(t, err)
	assert.Contains(t, statement, `"1 items are made of wool"`)
	assert.NotContains(t, statement, `cat wool is not too bad.."`)
	assert.Contains(t, statement, "Sheep wool is the best!")
	assert.Contains(t, statement, `My email is shreyas.goenka@databricks.com`)

	r = renderer{
		config: map[string]any{
			"Material": "wool",
			"count":    1,
			"Animal":   "cat",
		},
		baseTemplate: template.Must(template.New("base").Parse(`{{define "email"}}hrithik.roshan@databricks.com{{end}}`)),
	}

	statement, err = r.executeTemplate(templateText)
	require.NoError(t, err)
	assert.Contains(t, statement, `"1 items are made of wool"`)
	assert.Contains(t, statement, `cat wool is not too bad...`)
	assert.NotContains(t, statement, "Sheep wool is the best!")
	assert.Contains(t, statement, `My email is hrithik.roshan@databricks.com`)
}

func TestRendererExecuteTemplateWithUnknownProperty(t *testing.T) {
	templateText := `{{.does_not_exist}}`

	r := renderer{
		config:       map[string]any{},
		baseTemplate: template.New("base"),
	}

	_, err := r.executeTemplate(templateText)
	assert.ErrorContains(t, err, "variable \"does_not_exist\" not defined")
}

func TestRendererIsSkipped(t *testing.T) {
	skipPatterns := []string{"a*", "*yz", "def", "a/b/*"}

	// skipped paths
	match, err := isSkipped("abc", skipPatterns)
	require.NoError(t, err)
	assert.True(t, match)

	match, err = isSkipped("abcd", skipPatterns)
	require.NoError(t, err)
	assert.True(t, match)

	match, err = isSkipped("a", skipPatterns)
	require.NoError(t, err)
	assert.True(t, match)

	match, err = isSkipped("xxyz", skipPatterns)
	require.NoError(t, err)
	assert.True(t, match)

	match, err = isSkipped("yz", skipPatterns)
	require.NoError(t, err)
	assert.True(t, match)

	match, err = isSkipped("a/b/c", skipPatterns)
	require.NoError(t, err)
	assert.True(t, match)

	// NOT skipped paths
	match, err = isSkipped(".", skipPatterns)
	require.NoError(t, err)
	assert.False(t, match)

	match, err = isSkipped("y", skipPatterns)
	require.NoError(t, err)
	assert.False(t, match)

	match, err = isSkipped("z", skipPatterns)
	require.NoError(t, err)
	assert.False(t, match)

	match, err = isSkipped("defg", skipPatterns)
	require.NoError(t, err)
	assert.False(t, match)

	match, err = isSkipped("cat", skipPatterns)
	require.NoError(t, err)
	assert.False(t, match)

	match, err = isSkipped("a/b/c/d", skipPatterns)
	require.NoError(t, err)
	assert.False(t, match)
}

func TestRendererPersistToDisk(t *testing.T) {
	tmpDir := t.TempDir()
	ctx := t.Context()

	r := &renderer{
		ctx:          ctx,
		skipPatterns: []string{"a/b/c", "mn*"},
		files: []file{
			&inMemoryFile{
				perm:    0o444,
				relPath: "a/b/c",
				content: nil,
			},
			&inMemoryFile{
				perm:    0o444,
				relPath: "mno",
				content: nil,
			},
			&inMemoryFile{
				perm:    0o444,
				relPath: "a/b/d",
				content: []byte("123"),
			},
			&inMemoryFile{
				perm:    0o444,
				relPath: "mmnn",
				content: []byte("456"),
			},
		},
	}

	out, err := filer.NewLocalClient(tmpDir)
	require.NoError(t, err)
	err = r.persistToDisk(ctx, out)
	require.NoError(t, err)

	assert.NoFileExists(t, filepath.Join(tmpDir, "a", "b", "c"))
	assert.NoFileExists(t, filepath.Join(tmpDir, "mno"))

	testutil.AssertFileContents(t, filepath.Join(tmpDir, "a/b/d"), "123")
	testutil.AssertFileOwnerExec(t, filepath.Join(tmpDir, "a/b/d"), false)
	testutil.AssertFileContents(t, filepath.Join(tmpDir, "mmnn"), "456")
	testutil.AssertFileOwnerExec(t, filepath.Join(tmpDir, "mmnn"), false)
}

func TestRendererWalk(t *testing.T) {
	ctx := t.Context()
	ctx = cmdctx.SetWorkspaceClient(ctx, nil)

	helpers := loadHelpers(ctx)
	r, err := newRenderer(ctx, nil, helpers, os.DirFS("."), "./testdata/walk/template", "./testdata/walk/library")
	require.NoError(t, err)

	err = r.walk()
	assert.NoError(t, err)

	getContent := func(r *renderer, path string) string {
		for _, f := range r.files {
			if f.RelPath() != path {
				continue
			}
			b, err := f.contents()
			require.NoError(t, err)
			return strings.Trim(string(b), "\r\n")
		}
		require.FailNow(t, "file is absent: "+path)
		return ""
	}

	assert.Len(t, r.files, 4)
	assert.Equal(t, "file one", getContent(r, "file1"))
	assert.Equal(t, "file two", getContent(r, "file2"))
	assert.Equal(t, "file three", getContent(r, "dir1/dir3/file3"))
	assert.Equal(t, "file four", getContent(r, "dir2/file4"))
}

func TestRendererFailFunction(t *testing.T) {
	ctx := t.Context()
	ctx = cmdctx.SetWorkspaceClient(ctx, nil)

	helpers := loadHelpers(ctx)
	r, err := newRenderer(ctx, nil, helpers, os.DirFS("."), "./testdata/fail/template", "./testdata/fail/library")
	require.NoError(t, err)

	err = r.walk()
	assert.Equal(t, "I am an error message", err.Error())
}

func TestRendererSkipsDirsEagerly(t *testing.T) {
	ctx := t.Context()
	ctx = cmdctx.SetWorkspaceClient(ctx, nil)

	helpers := loadHelpers(ctx)
	r, err := newRenderer(ctx, nil, helpers, os.DirFS("."), "./testdata/skip-dir-eagerly/template", "./testdata/skip-dir-eagerly/library")
	require.NoError(t, err)

	err = r.walk()
	assert.NoError(t, err)

	assert.Len(t, r.files, 1)
	content := string(r.files[0].(*inMemoryFile).content)
	assert.Equal(t, "I should be the only file created", strings.Trim(content, "\r\n"))
}

func TestRendererSkipAllFilesInCurrentDirectory(t *testing.T) {
	ctx := t.Context()
	ctx = cmdctx.SetWorkspaceClient(ctx, nil)
	tmpDir := t.TempDir()

	helpers := loadHelpers(ctx)
	r, err := newRenderer(ctx, nil, helpers, os.DirFS("."), "./testdata/skip-all-files-in-cwd/template", "./testdata/skip-all-files-in-cwd/library")
	require.NoError(t, err)

	err = r.walk()
	assert.NoError(t, err)
	// All 3 files are executed and have in memory representations
	require.Len(t, r.files, 3)

	out, err := filer.NewLocalClient(tmpDir)
	require.NoError(t, err)
	err = r.persistToDisk(ctx, out)
	require.NoError(t, err)

	entries, err := os.ReadDir(tmpDir)
	require.NoError(t, err)
	// Assert none of the files are persisted to disk, because of {{skip "*"}}
	assert.Empty(t, entries)
}

func TestRendererSkipPatternsAreRelativeToFileDirectory(t *testing.T) {
	ctx := t.Context()
	ctx = cmdctx.SetWorkspaceClient(ctx, nil)

	helpers := loadHelpers(ctx)
	r, err := newRenderer(ctx, nil, helpers, os.DirFS("."), "./testdata/skip-is-relative/template", "./testdata/skip-is-relative/library")
	require.NoError(t, err)

	err = r.walk()
	assert.NoError(t, err)

	assert.Len(t, r.skipPatterns, 3)
	assert.Contains(t, r.skipPatterns, "a")
	assert.Contains(t, r.skipPatterns, "dir1/b")
	assert.Contains(t, r.skipPatterns, "dir1/dir2/c")
}

func TestRendererSkip(t *testing.T) {
	ctx := t.Context()
	ctx = cmdctx.SetWorkspaceClient(ctx, nil)
	tmpDir := t.TempDir()

	helpers := loadHelpers(ctx)
	r, err := newRenderer(ctx, nil, helpers, os.DirFS("."), "./testdata/skip/template", "./testdata/skip/library")
	require.NoError(t, err)

	err = r.walk()
	assert.NoError(t, err)
	// All 6 files are computed, even though "dir2/*" is present as a skip pattern
	// This is because "dir2/*" matches the files in dir2, but not dir2 itself
	assert.Len(t, r.files, 6)

	out, err := filer.NewLocalClient(tmpDir)
	require.NoError(t, err)
	err = r.persistToDisk(ctx, out)
	require.NoError(t, err)

	assert.FileExists(t, filepath.Join(tmpDir, "file1"))
	assert.FileExists(t, filepath.Join(tmpDir, "file2"))
	assert.FileExists(t, filepath.Join(tmpDir, "dir1/file5"))

	// These files have been skipped
	assert.NoFileExists(t, filepath.Join(tmpDir, "file3"))
	assert.NoFileExists(t, filepath.Join(tmpDir, "dir1/file4"))
	// dir2 exists (visited during walk) even though all its files were skipped
	assert.DirExists(t, filepath.Join(tmpDir, "dir2"))
	assert.NoFileExists(t, filepath.Join(tmpDir, "dir2/file6"))
}

func TestRendererReadsPermissionsBits(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.SkipNow()
	}
	ctx := t.Context()
	ctx = cmdctx.SetWorkspaceClient(ctx, nil)

	helpers := loadHelpers(ctx)
	r, err := newRenderer(ctx, nil, helpers, os.DirFS("."), "./testdata/executable-bit-read/template", "./testdata/executable-bit-read/library")
	require.NoError(t, err)

	err = r.walk()
	assert.NoError(t, err)

	getPermissions := func(r *renderer, path string) fs.FileMode {
		for _, f := range r.files {
			if f.RelPath() != path {
				continue
			}
			switch v := f.(type) {
			case *inMemoryFile:
				return v.perm
			case *copyFile:
				return v.perm
			default:
				require.FailNow(t, "execution should not reach here")
			}
		}
		require.FailNow(t, "file is absent: "+path)
		return 0
	}

	assert.Len(t, r.files, 2)
	assert.NotZero(t, getPermissions(r, "script.sh")&0o100, "expected owner exec bit set for script.sh")
	assert.Zero(t, getPermissions(r, "not-a-script")&0o100, "expected owner exec bit not set for not-a-script")
}

func TestRendererErrorOnConflictingFile(t *testing.T) {
	tmpDir := t.TempDir()
	ctx := t.Context()

	f, err := os.Create(filepath.Join(tmpDir, "a"))
	require.NoError(t, err)
	err = f.Close()
	require.NoError(t, err)

	r := renderer{
		skipPatterns: []string{},
		files: []file{
			&inMemoryFile{
				perm:    0o444,
				relPath: "a",
				content: []byte("123"),
			},
		},
	}
	out, err := filer.NewLocalClient(tmpDir)
	require.NoError(t, err)
	err = r.persistToDisk(ctx, out)
	assert.EqualError(t, err, "failed to initialize template, one or more files already exist: "+"a")
}

func TestRendererNoErrorOnConflictingFileIfSkipped(t *testing.T) {
	tmpDir := t.TempDir()
	ctx := t.Context()

	f, err := os.Create(filepath.Join(tmpDir, "a"))
	require.NoError(t, err)
	err = f.Close()
	require.NoError(t, err)

	r := renderer{
		ctx:          ctx,
		skipPatterns: []string{"a"},
		files: []file{
			&inMemoryFile{
				perm:    0o444,
				relPath: "a",
				content: []byte("123"),
			},
		},
	}
	out, err := filer.NewLocalClient(tmpDir)
	require.NoError(t, err)
	err = r.persistToDisk(ctx, out)
	// No error is returned even though a conflicting file exists. This is because
	// the generated file is being skipped
	assert.NoError(t, err)
	assert.Len(t, r.files, 1)
}

func TestRendererNonTemplatesAreCreatedAsCopyFiles(t *testing.T) {
	ctx := t.Context()
	ctx = cmdctx.SetWorkspaceClient(ctx, nil)

	helpers := loadHelpers(ctx)
	r, err := newRenderer(ctx, nil, helpers, os.DirFS("."), "./testdata/copy-file-walk/template", "./testdata/copy-file-walk/library")
	require.NoError(t, err)

	err = r.walk()
	assert.NoError(t, err)

	assert.Len(t, r.files, 1)
	assert.Equal(t, "not-a-template", r.files[0].(*copyFile).srcPath)
	assert.Equal(t, "not-a-template", r.files[0].RelPath())
}

func TestRendererFileTreeRendering(t *testing.T) {
	ctx := t.Context()
	ctx = cmdctx.SetWorkspaceClient(ctx, nil)
	tmpDir := t.TempDir()

	helpers := loadHelpers(ctx)
	r, err := newRenderer(ctx, map[string]any{
		"dir_name":  "my_directory",
		"file_name": "my_file",
	}, helpers, os.DirFS("."), "./testdata/file-tree-rendering/template", "./testdata/file-tree-rendering/library")
	require.NoError(t, err)

	err = r.walk()
	assert.NoError(t, err)

	// Assert in memory representation is created.
	assert.Len(t, r.files, 1)
	assert.Equal(t, "my_directory/my_file", r.files[0].RelPath())

	out, err := filer.NewLocalClient(tmpDir)
	require.NoError(t, err)
	err = r.persistToDisk(ctx, out)
	require.NoError(t, err)

	// Assert files and directories are correctly materialized.
	testutil.AssertDirOwnerExec(t, filepath.Join(tmpDir, "my_directory"), true)
	testutil.AssertFileOwnerExec(t, filepath.Join(tmpDir, "my_directory", "my_file"), false)
}

func TestRendererSubTemplateInPath(t *testing.T) {
	ctx := t.Context()
	ctx = cmdctx.SetWorkspaceClient(ctx, nil)

	// Copy the template directory to a temporary directory where we can safely include a templated file path.
	// These paths include characters that are forbidden in Go modules, so we can't use the testdata directory.
	// Also see https://github.com/databricks/cli/pull/1671.
	templateDir := t.TempDir()
	testutil.CopyDirectory(t, "./testdata/template-in-path", templateDir)

	// Use a backtick-quoted string; double quotes are a reserved character for Windows paths:
	// https://learn.microsoft.com/en-us/windows/win32/fileio/naming-a-file.
	testutil.Touch(t, filepath.Join(templateDir, "template/{{template `dir_name`}}/{{template `file_name`}}"))

	r, err := newRenderer(ctx, nil, nil, os.DirFS(templateDir), "template", "library")
	require.NoError(t, err)

	err = r.walk()
	require.NoError(t, err)

	if assert.Len(t, r.files, 2) {
		f := r.files[1]
		assert.Equal(t, "my_directory/my_file", f.RelPath())
	}
}
