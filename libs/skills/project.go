package skills

import (
	"cmp"
	"context"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/databricks/cli/bundle/config"
	bundleenv "github.com/databricks/cli/bundle/env"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/folders"
)

const (
	// projectScanMaxDepth is how many folder levels ScanProject reads: the
	// folder itself and the folders one level below it.
	projectScanMaxDepth = 2

	// projectScanMaxEntries bounds the entries ScanProject reads, so a hint in
	// a large tree stays quick.
	projectScanMaxEntries = 2000

	// databricksFolder is the CLI's folder for bundle state. The scan skips
	// hidden folders, so it checks for this one directly.
	databricksFolder = ".databricks"
)

// ChangedFile is a project file that matches a skill and changed after the time
// the scan was given.
type ChangedFile struct {
	// Path is relative to the scanned folder, with forward slashes.
	Path string

	// Skill is the first skill whose ProjectFiles match Path.
	Skill string

	// ModTime is when Path last changed.
	ModTime time.Time
}

// ProjectScan is what ScanProject found in a folder.
type ProjectScan struct {
	// Skills are the skills a project file matches. Those a bundle file matches
	// come first. Each group is sorted by name.
	Skills []string

	// Files holds, for each of Skills, the first project file that matches it,
	// relative to the scanned folder.
	Files map[string]string

	// Changed lists the matching project files that changed after the scan's
	// since time, newest first. LocalProjectScan keeps it only in a Databricks
	// project, where a MUST line may name the skill.
	Changed []ChangedFile

	// Databricks reports that the folder has a bundle file or a .databricks
	// folder.
	Databricks bool
}

// MustSkills returns the skills a MUST line may name. A folder that is not a
// Databricks project gets none: its app.yaml or *.sql files only rank skills.
// In a Databricks project, every match may name its skill.
func (s ProjectScan) MustSkills() []string {
	if !s.Databricks {
		return nil
	}
	return s.Skills
}

// projectGlob is one ProjectFiles pattern of a skill.
type projectGlob struct {
	skill   string
	pattern string
}

// ScanProject looks in dir, at most projectScanMaxDepth levels deep and
// projectScanMaxEntries entries, for files that match the ProjectFiles of the
// skills. Hidden folders, node_modules and __pycache__ are not read. It reads
// nothing when no skill declares project files, so a catalog without them
// costs nothing. A matching file modified after since (when it is not zero) is
// a change. Errors reading a folder end its scan quietly: a hint must not fail.
func ScanProject(dir string, skills []Skill, since time.Time) ProjectScan {
	return scanProject(dir, skills, false, since)
}

// scanProject is ScanProject. home says that dir is the home folder: its
// .databricks folder is the CLI's own store, and its bundle files are no signal
// (see LocalProjectScan).
func scanProject(dir string, skills []Skill, home bool, since time.Time) ProjectScan {
	var globs []projectGlob
	for _, s := range skills {
		for _, pattern := range s.ProjectFiles {
			globs = append(globs, projectGlob{skill: s.Name, pattern: pattern})
		}
	}
	if len(globs) == 0 {
		return ProjectScan{}
	}
	w := &projectWalk{globs: globs, files: map[string]string{}, strong: map[string]bool{}, since: since, home: home}
	w.visit(dir, "")
	return w.scan()
}

// projectWalk holds the state of one ScanProject.
type projectWalk struct {
	globs      []projectGlob
	entries    int
	files      map[string]string
	strong     map[string]bool
	changed    []ChangedFile
	databricks bool

	// since is the time after which a matching file counts as changed.
	since time.Time

	// home says that the scanned folder is the home folder (see scanProject).
	home bool
}

// visit reads the folder dir, which sits at rel below the scanned folder ("" for
// the scanned folder itself), and the folders below it within the depth limit.
// It returns false once the entry limit is reached. The files of a folder are
// read before its subfolders, so a large subfolder that sorts first cannot use
// up the budget before the top-level bundle file is seen.
func (w *projectWalk) visit(dir, rel string) bool {
	if rel != "" || !w.home {
		if fi, err := os.Stat(filepath.Join(dir, databricksFolder)); err == nil && fi.IsDir() {
			w.databricks = true
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return true
	}
	var subdirs []string
	for _, e := range entries {
		w.entries++
		if w.entries > projectScanMaxEntries {
			return false
		}
		child := path.Join(rel, e.Name())
		if e.IsDir() {
			if !skipProjectDir(e.Name()) && depth(child) < projectScanMaxDepth {
				subdirs = append(subdirs, e.Name())
			}
			continue
		}
		w.match(child, e)
	}
	for _, name := range subdirs {
		if !w.visit(filepath.Join(dir, name), path.Join(rel, name)) {
			return false
		}
	}
	return true
}

// match records the skills whose globs match the file at rel, and whether the
// file is a change. A file with a bundle file name is a Databricks signal, so the
// skills it matches are strong.
func (w *projectWalk) match(rel string, e os.DirEntry) {
	// The bundle file names are the bundle commands' own (config.FileNames). A
	// bundle file is a Databricks signal only where a skill's glob names it, so a
	// nested bundle that no glob names gets no project skill. app.yaml (Google App
	// Engine also uses it) and *.sql (any SQL project) are never a signal: their
	// matches only rank skills (see ProjectScan.MustSkills).
	// A bundle file that sits directly in the home folder is no signal.
	bundle := slices.Contains(config.FileNames, path.Base(rel)) && (!w.home || path.Dir(rel) != ".")
	first := ""
	for _, g := range w.globs {
		// A malformed pattern matches nothing, and the other patterns still apply.
		if ok, err := path.Match(g.pattern, rel); err != nil || !ok {
			continue
		}
		if _, ok := w.files[g.skill]; !ok {
			w.files[g.skill] = rel
		}
		if first == "" {
			first = g.skill
		}
		if bundle {
			w.strong[g.skill] = true
			w.databricks = true
		}
	}
	if first == "" || w.since.IsZero() {
		return
	}
	info, err := e.Info()
	if err != nil || !info.ModTime().After(w.since) {
		return
	}
	w.changed = append(w.changed, ChangedFile{Path: rel, Skill: first, ModTime: info.ModTime()})
}

// scan returns what the walk found, strong matches first.
func (w *projectWalk) scan() ProjectScan {
	scan := ProjectScan{Databricks: w.databricks, Files: w.files, Changed: w.changed}
	var weak []string
	for name := range w.files {
		if w.strong[name] {
			scan.Skills = append(scan.Skills, name)
		} else {
			weak = append(weak, name)
		}
	}
	slices.Sort(scan.Skills)
	slices.Sort(weak)
	scan.Skills = append(scan.Skills, weak...)
	sortChanged(scan.Changed)
	return scan
}

// sortChanged orders changes newest first, then by path.
func sortChanged(changed []ChangedFile) {
	slices.SortFunc(changed, func(a, b ChangedFile) int {
		return cmp.Or(b.ModTime.Compare(a.ModTime), strings.Compare(a.Path, b.Path))
	})
}

// depth returns how many folder levels rel reaches: 1 for "a", 2 for "a/b".
func depth(rel string) int {
	return strings.Count(rel, "/") + 1
}

// skipProjectDir reports whether the scan leaves a folder of this name out.
func skipProjectDir(name string) bool {
	return strings.HasPrefix(name, ".") || name == "node_modules" || name == "__pycache__"
}

// LocalProjectScan scans the project of dir for the project files of the local
// catalog's skills (see ScanProject). The project is the bundle root above dir when
// there is one (see bundleRoot), since a subfolder such as src/ is part of that
// bundle; a bundle root is a Databricks signal. Its paths are relative to the
// bundle root. It finds nothing when hints are off or no local catalog is set.
// The home folder is no project: its .databricks folder is the CLI's own shared
// store, and its bundle files are no signal. A bundle root at or above it is
// ignored too. Otherwise every home folder would make its app.yaml and *.sql
// files name skills. Changed is kept only in a Databricks project.
func LocalProjectScan(ctx context.Context, dir string, since time.Time) ProjectScan {
	catalog := hintCatalog(ctx)
	if catalog == nil {
		return ProjectScan{}
	}
	root, found := bundleRoot(ctx, dir)
	scan := scanProject(root, catalog.Skills, isHomeFolder(ctx, root), since)
	if found {
		scan.Databricks = true
	}
	// The working folder may sit below the root's second level, where the root scan
	// does not reach: its own files count too.
	if root != dir {
		if below, ok := folderBelow(root, dir); ok {
			scan = mergeScans(scan, scanProject(dir, catalog.Skills, isHomeFolder(ctx, dir), since), below)
		}
	}
	if !scan.Databricks {
		scan.Changed = nil
	}
	return scan
}

// folderBelow returns dir's path below root, with forward slashes, for a dir inside
// root. Both are made absolute first: filepath.Rel rejects a mix of relative and absolute paths, and
// DATABRICKS_BUNDLE_ROOT may be relative. It reports false when a path has no
// absolute form.
func folderBelow(root, dir string) (string, bool) {
	absRoot, errRoot := filepath.Abs(root)
	absDir, errDir := filepath.Abs(dir)
	if errRoot != nil || errDir != nil {
		return "", false
	}
	below, err := filepath.Rel(absRoot, absDir)
	if err != nil {
		return "", false
	}
	// A working folder outside the root is no part of the project, so its own files are
	// not merged in with "../" paths.
	if below == ".." || strings.HasPrefix(below, ".."+string(filepath.Separator)) {
		return "", false
	}
	return filepath.ToSlash(below), true
}

// mergeScans joins the scan of a project's root, a, with the scan of a folder
// below that root, b. The paths of b are relative to that folder, so they get
// prefix, the folder's path from the root.
func mergeScans(a, b ProjectScan, prefix string) ProjectScan {
	out := ProjectScan{
		Databricks: a.Databricks || b.Databricks,
		Skills:     slices.Clone(a.Skills),
		Files:      maps.Clone(a.Files),
		Changed:    slices.Clone(a.Changed),
	}
	if out.Files == nil {
		out.Files = map[string]string{}
	}
	for _, name := range b.Skills {
		if !slices.Contains(out.Skills, name) {
			out.Skills = append(out.Skills, name)
		}
	}
	for name, file := range b.Files {
		if _, ok := out.Files[name]; !ok {
			out.Files[name] = path.Join(prefix, file)
		}
	}
	for _, c := range b.Changed {
		c.Path = path.Join(prefix, c.Path)
		if !slices.ContainsFunc(out.Changed, func(o ChangedFile) bool { return o.Path == c.Path }) {
			out.Changed = append(out.Changed, c)
		}
	}
	sortChanged(out.Changed)
	return out
}

// bundleRoot returns the bundle root that the bundle commands use for dir: the
// DATABRICKS_BUNDLE_ROOT folder when it is set, else the nearest folder at or above
// dir that holds a bundle file (config.FileNames, in the same order as the bundle
// commands). It reports false when there is none, and then the root is dir.
func bundleRoot(ctx context.Context, dir string) (string, bool) {
	// As the bundle commands do, DATABRICKS_BUNDLE_ROOT counts only when it holds a
	// bundle file; otherwise the search goes on from dir. A root at or above the
	// home folder is no signal for hints, so the search stops below it.
	if root, ok := bundleenv.Root(ctx); ok && !atOrAboveHome(ctx, root) {
		if _, err := config.FileNames.FindInPath(root); err == nil {
			return root, true
		}
	}
	for _, name := range config.FileNames {
		root, err := folders.FindDirWithLeaf(dir, name)
		if err == nil && !atOrAboveHome(ctx, root) {
			return root, true
		}
	}
	return dir, false
}

// atOrAboveHome reports whether root is the home folder or one of its parents. It
// is false when the home folder is unknown.
func atOrAboveHome(ctx context.Context, root string) bool {
	home, err := env.UserHomeDir(ctx)
	if err != nil {
		return false
	}
	absRoot, errRoot := filepath.Abs(root)
	absHome, errHome := filepath.Abs(home)
	if errRoot != nil || errHome != nil {
		return false
	}
	rel, err := filepath.Rel(absRoot, absHome)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// isHomeFolder reports whether dir is the user's home folder. It is false when the
// home folder is unknown or dir does not exist.
func isHomeFolder(ctx context.Context, dir string) bool {
	home, err := env.UserHomeDir(ctx)
	if err != nil {
		return false
	}
	fi, errDir := os.Stat(dir)
	fh, errHome := os.Stat(home)
	return errDir == nil && errHome == nil && os.SameFile(fi, fh)
}
