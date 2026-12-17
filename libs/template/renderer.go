package template

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"
	"text/template"

	"github.com/databricks/cli/libs/filer"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/databricks-sdk-go/logger"
)

const templateExtension = ".tmpl"

// Renders a databricks template as a project
type renderer struct {
	ctx context.Context

	// A config that is the "dot" value available to any template being rendered.
	// Refer to https://pkg.go.dev/text/template for how templates can use
	// this "dot" value
	config map[string]any

	// Exposed to templates as .workspace when set, see templateData.
	workspace *workspaceContext

	// A base template with helper functions and user defined templates in the
	// library directory loaded. This is cloned for each project template computation
	// during file tree walk
	baseTemplate *template.Template

	// List of in memory files generated from template
	files []file

	// Glob patterns for files and directories to skip. There are three possible
	// outcomes for skip:
	//
	// 1. File is not generated. This happens if one of the file's parent directories
	// match a glob pattern
	//
	// 2. File is generated but not persisted to disk. This happens if the file itself
	// matches a glob pattern, but none of it's parents match a glob pattern from the list
	//
	// 3. File is persisted to disk. This happens if the file and it's parent directories
	// do not match any glob patterns from this list
	skipPatterns []string

	// Directories visited during the template walk. These directories will be created
	// during persistToDisk even if they end up empty (all their files were skipped).
	//
	// WHY: The template's directory structure is part of its design and should be
	// preserved even when empty. For example, an empty 'src/' directory shows users
	// where to put their source code, and an empty 'resources/' directory indicates
	// where to define bundle resources. Empty directories are only omitted if there's
	// an explicit {{skip}} directive for that directory in the template.
	visitedDirs []string

	// Slash-separated paths of the files persisted by persistToDisk, relative to
	// the output directory. Only files that survived the skip patterns are
	// recorded, so a file removed by a {{skip}} directive is not listed here.
	persistedPaths []string

	// [fs.FS] that holds the template's file tree.
	srcFS fs.FS

	// Whether a symlink to a directory is rendered like that directory. Off for
	// downloaded templates: a link could point at any directory of the user's machine.
	followDirSymlinks bool
}

func newRenderer(
	ctx context.Context,
	config map[string]any,
	helpers template.FuncMap,
	templateFS fs.FS,
	templateDir string,
	libraryDir string,
) (*renderer, error) {
	// Initialize new template, with helper functions loaded
	tmpl := template.New("").Funcs(helpers)

	// Parse the shared library before the template's own, so a same-named
	// definition in the template's library takes precedence.
	tmpl, err := parseLibrary(tmpl, sharedLibraryFS, "*")
	if err != nil {
		return nil, err
	}

	tmpl, err = parseLibrary(tmpl, templateFS, path.Join(libraryDir, "*"))
	if err != nil {
		return nil, err
	}

	srcFS, err := fs.Sub(templateFS, path.Clean(templateDir))
	if err != nil {
		return nil, err
	}

	ctx = log.NewContext(ctx, log.GetLogger(ctx).With("action", "initialize-template"))

	return &renderer{
		ctx:          ctx,
		config:       config,
		baseTemplate: tmpl,
		files:        make([]file, 0),
		skipPatterns: make([]string, 0),
		visitedDirs:  make([]string, 0),
		srcFS:        srcFS,
	}, nil
}

// parseLibrary parses files in fsys matching pattern into tmpl, tolerating no matches
// (unlike [template.Template.ParseFS], which errors when nothing matches).
func parseLibrary(tmpl *template.Template, fsys fs.FS, pattern string) (*template.Template, error) {
	matches, err := fs.Glob(fsys, pattern)
	if err != nil {
		return nil, err
	}
	if len(matches) == 0 {
		return tmpl, nil
	}
	return tmpl.ParseFS(fsys, matches...)
}

// Executes the template by applying config on it. Returns the materialized template
// as a string
func (r *renderer) executeTemplate(templateDefinition string) (string, error) {
	// Create copy of base template so as to not overwrite it
	tmpl, err := r.baseTemplate.Clone()
	if err != nil {
		return "", err
	}

	// The template execution will error instead of printing <no value> on unknown
	// map keys if the "missingkey=error" option is set.
	// We do this here instead of doing this once for r.baseTemplate because
	// the Template.Clone() method does not clone options.
	tmpl = tmpl.Option("missingkey=error")

	// Parse the template text
	tmpl, err = tmpl.Parse(templateDefinition)
	if err != nil {
		return "", fmt.Errorf("error in %s: %w", templateDefinition, err)
	}

	// Execute template and get result
	result := strings.Builder{}
	err = tmpl.Execute(&result, templateData(r.config, r.workspace))
	if err != nil {
		// Parse and return a more readable error for missing values that are used
		// by the template definition but are not provided in the passed config.
		if target, ok := errors.AsType[template.ExecError](err); ok {
			captureRegex := regexp.MustCompile(`map has no entry for key "(.*)"`)
			matches := captureRegex.FindStringSubmatch(target.Err.Error())
			if len(matches) != 2 {
				return "", err
			}
			return "", template.ExecError{
				Name: target.Name,
				Err:  fmt.Errorf("variable %q not defined", matches[1]),
			}
		}
		return "", err
	}
	return result.String(), nil
}

func (r *renderer) computeFile(relPathTemplate string) (file, error) {
	// read file permissions
	info, err := fs.Stat(r.srcFS, relPathTemplate)
	if err != nil {
		return nil, err
	}
	perm := info.Mode().Perm()

	// Always include the write bit for the owner of the file.
	// It does not make sense to have a file that is not writable by the owner.
	perm |= 0o200

	// Execute relative path template to get destination path for the file
	relPath, err := r.executeTemplate(relPathTemplate)
	if err != nil {
		return nil, err
	}

	// If file name does not specify the `.tmpl` extension, then it is copied
	// over as is, without treating it as a template
	if !strings.HasSuffix(relPathTemplate, templateExtension) {
		return &copyFile{
			perm:    perm,
			relPath: relPath,
			srcFS:   r.srcFS,
			srcPath: relPathTemplate,
		}, nil
	} else {
		// Trim the .tmpl suffix from file name, if specified in the template
		// path
		relPath = strings.TrimSuffix(relPath, templateExtension)
	}

	// read template file's content
	templateReader, err := r.srcFS.Open(relPathTemplate)
	if err != nil {
		return nil, err
	}
	defer templateReader.Close()

	// execute the contents of the file as a template
	contentTemplate, err := io.ReadAll(templateReader)
	if err != nil {
		return nil, err
	}
	content, err := r.executeTemplate(string(contentTemplate))
	// Capture errors caused by the "fail" helper function
	if target, ok := errors.AsType[ErrFail](err); ok {
		return nil, target
	}
	if err != nil {
		return nil, fmt.Errorf("failed to compute file content for %s. %w", relPathTemplate, err)
	}

	return &inMemoryFile{
		perm:    perm,
		relPath: relPath,
		content: []byte(content),
	}, nil
}

// This function walks the template file tree to generate an in memory representation
// of a project.
//
// During file tree walk, in the current directory, we would like to determine
// all possible {{skip}} function calls before we process any of the directories
// so that we can skip them eagerly if needed. That is in the current working directory
// we would like to process all files before we process any of the directories.
//
// This is not possible using the std library WalkDir which processes the files in
// lexical order which is why this function implements BFS.
//
// BFS order (breadth-first search) also ensures that parent directories are visited
// before their children, which is important for creating empty directories during
// persistToDisk - parent directories must exist before we can create subdirectories.
func (r *renderer) walk() error {
	directories := []string{"."}
	var currentDirectory string

	// Directories reached through a symlink, by their path in the template.
	linkedDirs := map[string]bool{}

	for len(directories) > 0 {
		currentDirectory, directories = directories[0], directories[1:]

		// Skip current directory if it matches any of accumulated skip patterns
		instanceDirectory, err := r.executeTemplate(currentDirectory)
		if err != nil {
			return err
		}
		match, err := isSkipped(instanceDirectory, r.skipPatterns)
		if err != nil {
			return err
		}
		if match {
			logger.Infof(r.ctx, "skipping directory: %s", instanceDirectory)
			continue
		}

		// Checked only once the link is not skipped: a skipped link is never followed.
		if linkedDirs[currentDirectory] {
			if !r.followDirSymlinks {
				return fmt.Errorf("symlink %s points to a directory, which is supported only in local templates, not in templates from a Git repository", instanceDirectory)
			}
			err := r.checkSymlinkCycle(currentDirectory, instanceDirectory)
			if err != nil {
				return err
			}
		}

		// Track visited directory so it can be created even if empty.
		// We preserve the directory structure because it's part of the template's design,
		// guiding users where to place their files (e.g., src/ for source code).
		r.visitedDirs = append(r.visitedDirs, instanceDirectory)

		// Add skip function, which accumulates skip patterns relative to current
		// directory
		r.baseTemplate.Funcs(template.FuncMap{
			"skip": func(relPattern string) (string, error) {
				// patterns are specified relative to current directory of the file
				// the {{skip}} function is called from.
				patternRaw := path.Join(currentDirectory, relPattern)
				pattern, err := r.executeTemplate(patternRaw)
				if err != nil {
					return "", err
				}

				if !slices.Contains(r.skipPatterns, pattern) {
					logger.Infof(r.ctx, "adding skip pattern: %s", pattern)
					r.skipPatterns = append(r.skipPatterns, pattern)
				}
				// return empty string will print nothing at function call site
				// when executing the template
				return "", nil
			},
		})

		// Process all entries in current directory
		//
		// 1. For files: the templates in the file name and content are executed, and
		//     a in memory representation of the file is generated
		//
		// 2. For directories: They are appended to a slice, which acts as a queue
		//     allowing BFS traversal of the template file tree
		entries, err := fs.ReadDir(r.srcFS, currentDirectory)
		if err != nil {
			return err
		}
		// Sort by name to ensure deterministic ordering
		slices.SortFunc(entries, func(a, b fs.DirEntry) int {
			return cmp.Compare(a.Name(), b.Name())
		})
		for _, entry := range entries {
			entryPath := path.Join(currentDirectory, entry.Name())
			isDir := entry.IsDir()
			if entry.Type()&fs.ModeSymlink != 0 {
				// A link is rendered like what it points to.
				info, err := fs.Stat(r.srcFS, entryPath)
				if err != nil {
					return err
				}
				isDir = info.IsDir()
				if isDir {
					linkedDirs[entryPath] = true
				}
			}
			if isDir {
				// Add to slice, for BFS traversal
				directories = append(directories, entryPath)
				continue
			}

			// Generate in memory representation of file
			f, err := r.computeFile(entryPath)
			if err != nil {
				return err
			}
			logger.Infof(r.ctx, "added file to list of possible project files: %s", f.RelPath())
			r.files = append(r.files, f)
		}

	}
	return nil
}

// checkSymlinkCycle returns an error if the directory symlink at linkPath points to
// one of its own ancestors, which would make the walk endless. Every endless walk
// passes such a link, so checking the ancestors on the current path catches all cycles.
func (r *renderer) checkSymlinkCycle(linkPath, instancePath string) error {
	target, err := fs.Stat(r.srcFS, linkPath)
	if err != nil {
		return err
	}
	for dir := path.Dir(linkPath); ; dir = path.Dir(dir) {
		info, err := fs.Stat(r.srcFS, dir)
		if err != nil {
			return err
		}
		if os.SameFile(target, info) {
			return fmt.Errorf("symlink %s points to a directory that contains it, so the template would be infinitely deep", instancePath)
		}
		if dir == "." {
			return nil
		}
	}
}

func (r *renderer) persistToDisk(ctx context.Context, out filer.Filer) error {
	// Accumulate files which we will persist, skipping files whose path matches
	// any of the skip patterns
	var filesToPersist []file
	for _, file := range r.files {
		match, err := isSkipped(file.RelPath(), r.skipPatterns)
		if err != nil {
			return err
		}
		if match {
			log.Infof(r.ctx, "skipping file: %s", file.RelPath())
			continue
		}
		filesToPersist = append(filesToPersist, file)
	}

	// Assert no conflicting files exist
	for _, file := range filesToPersist {
		path := file.RelPath()
		_, err := out.Stat(ctx, path)
		if err == nil {
			return fmt.Errorf("failed to initialize template, one or more files already exist: %s", path)
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("error while verifying file %s does not already exist: %w", path, err)
		}
	}

	// Persist files to disk
	for _, file := range filesToPersist {
		err := file.Write(ctx, out)
		if err != nil {
			return err
		}
		r.persistedPaths = append(r.persistedPaths, file.RelPath())
	}

	// Ensure all visited directories exist, preserving the template's directory structure.
	// Empty directories (where all files were skipped) are still created because:
	// 1. The directory structure is part of the template's design
	// 2. Empty directories guide users on where to put their own files (e.g., src/, resources/)
	// 3. Only explicit {{skip}} directives should prevent directory creation
	for _, dir := range r.visitedDirs {
		// Skip the root directory (current working directory)
		if dir == "." {
			continue
		}

		// Check if directory already exists (may have been created during file writes)
		_, err := out.Stat(ctx, dir)
		if err == nil {
			// Directory already exists, nothing to do
			continue
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("error checking if directory %s exists: %w", dir, err)
		}

		// Create the directory. Since visitedDirs is in BFS order (parents before children),
		// parent directories are guaranteed to exist by the time we create children.
		err = out.Mkdir(ctx, dir)
		if err != nil {
			return fmt.Errorf("failed to create directory %s: %w", dir, err)
		}
	}

	return nil
}

func isSkipped(filePath string, patterns []string) (bool, error) {
	for _, pattern := range patterns {
		isMatch, err := path.Match(pattern, filePath)
		if err != nil {
			return false, err
		}
		if isMatch {
			return true, nil
		}
	}
	return false, nil
}
