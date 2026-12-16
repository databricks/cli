package template

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/jsonschema"
	"github.com/databricks/cli/libs/log"
)

type Reader interface {
	// LoadSchemaAndTemplateFS loads and returns the schema and template filesystem.
	LoadSchemaAndTemplateFS(ctx context.Context) (*jsonschema.Schema, fs.FS, error)

	// This may be different from the template FS returned by LoadSchemaAndTemplateFS
	// when template_dir is set in the schema.
	SchemaFS(ctx context.Context) (fs.FS, error)

	// Cleanup releases any resources associated with the reader
	// like cleaning up temporary directories.
	Cleanup(ctx context.Context)
}

// builtinReader reads a template from the built-in templates.
type builtinReader struct {
	name string
}

func (r *builtinReader) LoadSchemaAndTemplateFS(ctx context.Context) (*jsonschema.Schema, fs.FS, error) {
	builtin, err := builtin()
	if err != nil {
		return nil, nil, err
	}

	var schemaFS fs.FS
	for _, entry := range builtin {
		if entry.Name == r.name {
			schemaFS = entry.FS
			break
		}
	}

	if schemaFS == nil {
		return nil, nil, fmt.Errorf("builtin template %s not found", r.name)
	}

	schema, err := jsonschema.LoadFS(schemaFS, schemaFileName)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil, fmt.Errorf("not a bundle template: expected to find a template schema file at %s", schemaFileName)
		}
		return nil, nil, fmt.Errorf("failed to load schema for template %s: %w", r.name, err)
	}

	// If no template_dir is specified, assume it's in the same directory as the schema
	if schema.TemplateDir == "" {
		return schema, schemaFS, nil
	}

	// Find the referenced template filesystem
	templateDirName := filepath.Base(schema.TemplateDir)
	for _, entry := range builtin {
		if entry.Name == templateDirName {
			return schema, entry.FS, nil
		}
	}

	return nil, nil, fmt.Errorf("template directory %s (referenced by %s) not found", templateDirName, r.name)
}

func (r *builtinReader) SchemaFS(ctx context.Context) (fs.FS, error) {
	builtin, err := builtin()
	if err != nil {
		return nil, err
	}

	for _, entry := range builtin {
		if entry.Name == r.name {
			return entry.FS, nil
		}
	}

	return nil, fmt.Errorf("builtin template %s not found", r.name)
}

func (r *builtinReader) Cleanup(ctx context.Context) {}

// GitDirectoryNotFoundError identifies a missing directory within a Git repository.
type GitDirectoryNotFoundError struct {
	Directory string
}

func (e *GitDirectoryNotFoundError) Error() string {
	return fmt.Sprintf("directory %q does not exist in the repository", e.Directory)
}

func (e *GitDirectoryNotFoundError) Unwrap() error {
	return fs.ErrNotExist
}

// GitCloneError identifies a failed Git clone for a directory copy.
type GitCloneError struct {
	err error
}

func (e *GitCloneError) Error() string { return e.err.Error() }

func (e *GitCloneError) Unwrap() error { return e.err }

// gitReader reads a template or copies a directory from a Git repository.
type gitReader struct {
	gitUrl        string
	copyDirectory bool
	// tag or branch to checkout
	ref string
	// subdirectory within the repository selected for initialization
	templateDir string
	// temporary directory where the repository is cloned
	tmpRepoDir string

	// Function to clone the repository. This is a function pointer to allow
	// mocking in tests.
	cloneFunc func(ctx context.Context, url, reference, targetPath string) error
}

// NewGitReader creates a reader for a Git repository.
func NewGitReader(gitUrl, ref, templateDir string, cloneFunc func(ctx context.Context, url, reference, targetPath string) error) Reader {
	return &gitReader{
		gitUrl:      gitUrl,
		ref:         ref,
		templateDir: templateDir,
		cloneFunc:   cloneFunc,
	}
}

// NewBuiltinReader creates a new reader for a built-in template.
func NewBuiltinReader(name string) Reader {
	return &builtinReader{name: name}
}

// Computes the repo name from the repo URL. Treats the last non empty word
// when splitting at '/' as the repo name. For example: for url git@github.com:databricks/cli.git
// the name would be "cli.git"
func repoName(url string) string {
	parts := strings.Split(strings.TrimRight(url, "/"), "/")
	return parts[len(parts)-1]
}

func (r *gitReader) LoadSchemaAndTemplateFS(ctx context.Context) (*jsonschema.Schema, fs.FS, error) {
	// Calling LoadSchemaAndTemplateFS twice will lead to two downloaded copies of the git repo.
	// In the future if you need to call this twice, consider adding some caching
	// logic here to avoid multiple downloads.
	if r.tmpRepoDir != "" {
		return nil, nil, errors.New("LoadSchemaAndTemplateFS called twice on git reader")
	}

	// Create a temporary directory with the name of the repository.  The '*'
	// character is replaced by a random string in the generated temporary directory.
	repoDir, err := os.MkdirTemp("", repoName(r.gitUrl)+"-*")
	if err != nil {
		return nil, nil, err
	}
	r.tmpRepoDir = repoDir

	// start the spinner
	sp := cmdio.NewSpinner(ctx)
	if r.copyDirectory {
		sp.Update("Downloading the repository\n")
	} else {
		sp.Update("Downloading the template\n")
	}

	err = r.cloneFunc(ctx, r.gitUrl, r.ref, repoDir)
	sp.Close()
	if err != nil {
		if r.copyDirectory {
			return nil, nil, &GitCloneError{err: err}
		}
		return nil, nil, err
	}

	templateDir := filepath.Join(repoDir, r.templateDir)
	if !r.copyDirectory {
		return loadSchemaAndResolveTemplateDir(templateDir)
	}

	templateFS := os.DirFS(templateDir)
	info, err := fs.Stat(templateFS, ".")
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil, &GitDirectoryNotFoundError{Directory: filepath.ToSlash(r.templateDir)}
		}
		return nil, nil, fmt.Errorf("failed to read Git directory: %w", err)
	}
	if !info.IsDir() {
		return nil, nil, fmt.Errorf("path %q in the repository is not a directory", filepath.ToSlash(r.templateDir))
	}
	root, err := filepath.EvalSymlinks(repoDir)
	if err != nil {
		return nil, nil, err
	}
	dir, err := filepath.EvalSymlinks(templateDir)
	if err != nil {
		return nil, nil, err
	}
	rel, err := filepath.Rel(root, dir)
	if err != nil || !filepath.IsLocal(rel) {
		return nil, nil, errors.New("plain Git directory must be within the repository")
	}
	if slices.Contains(strings.Split(filepath.ToSlash(rel), "/"), ".git") {
		return nil, nil, errors.New("cannot copy Git metadata")
	}
	return &jsonschema.Schema{}, gitCopyFS{FS: templateFS, gitURL: r.gitUrl, templateDir: r.templateDir}, nil
}

func (r *gitReader) SchemaFS(ctx context.Context) (fs.FS, error) {
	if r.tmpRepoDir == "" {
		return nil, errors.New("must call LoadSchemaAndTemplateFS before SchemaFS")
	}
	templateDir := filepath.Join(r.tmpRepoDir, r.templateDir)
	return os.DirFS(templateDir), nil
}

func (r *gitReader) Cleanup(ctx context.Context) {
	if r.tmpRepoDir == "" {
		return
	}

	// Cleanup is best effort. Only log errors.
	err := os.RemoveAll(r.tmpRepoDir)
	if err != nil {
		log.Debugf(ctx, "Error cleaning up tmp directory %s for git template reader for URL %s: %s", r.tmpRepoDir, r.gitUrl, err)
	}
}

// localReader reads a template from a local filesystem.
type localReader struct {
	// Path on the local filesystem that contains the template
	path string
}

// NewLocalReader creates a new reader for a local template directory.
func NewLocalReader(path string) Reader {
	return &localReader{path: path}
}

func (r *localReader) LoadSchemaAndTemplateFS(ctx context.Context) (*jsonschema.Schema, fs.FS, error) {
	return loadSchemaAndResolveTemplateDir(r.path)
}

func (r *localReader) SchemaFS(ctx context.Context) (fs.FS, error) {
	return os.DirFS(r.path), nil
}

func (r *localReader) Cleanup(ctx context.Context) {}

// gitCopyFS marks a Git directory for literal copying.
type gitCopyFS struct {
	fs.FS
	gitURL      string
	templateDir string
}

func gitCopyDirectoryName(gitURL, templateDir string) (string, error) {
	dir := filepath.Clean(templateDir)
	name := filepath.Base(dir)
	if dir == "." {
		_, repoPath, ok := gitHostAndPath(gitURL)
		// Stripping a final ".git" component can leave an empty repository name.
		if !ok || strings.HasSuffix(repoPath, "/") {
			return "", errors.New("cannot determine the source directory name; select a named directory or repository")
		}
		name = path.Base(repoPath)
	}
	if name == "." || !filepath.IsLocal(name) || filepath.Base(name) != name {
		return "", errors.New("cannot determine the source directory name; select a named directory or repository")
	}
	return name, nil
}

// loadSchemaAndResolveTemplateDir loads a schema from a local directory path
// and resolves any template_dir reference.
func loadSchemaAndResolveTemplateDir(path string) (*jsonschema.Schema, fs.FS, error) {
	templateFS := os.DirFS(path)
	schema, err := jsonschema.LoadFS(templateFS, schemaFileName)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil, fmt.Errorf("not a bundle template: expected to find a template schema file at %s", schemaFileName)
		}
		return nil, nil, fmt.Errorf("failed to load schema: %w", err)
	}

	// If no template_dir is specified, just use templateFS
	if schema.TemplateDir == "" {
		return schema, templateFS, nil
	}

	// Resolve template_dir relative to the schema location
	templateDir := filepath.Join(path, schema.TemplateDir)

	// Check if the referenced template directory exists
	if _, err := os.Stat(templateDir); errors.Is(err, fs.ErrNotExist) {
		return nil, nil, fmt.Errorf("template directory %s not found", templateDir)
	}

	return schema, os.DirFS(templateDir), nil
}
