package skills

import (
	"context"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/databricks/cli/libs/env"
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

// databricksFiles are the bundle file names. A folder with one is a Databricks
// project. app.yaml (Google App Engine also uses it) and *.sql (any SQL
// project) are not: their matches only rank skills (see ProjectScan.MustSkills).
var databricksFiles = []string{"databricks.yml", "databricks.yaml", "bundle.yml", "bundle.yaml"}

// ProjectScan is what ScanProject found in a folder.
type ProjectScan struct {
	// Skills are the skills a project file matches. Those a bundle file matches
	// come first. Each group is sorted by name.
	Skills []string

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
// costs nothing. Errors reading a folder end its scan quietly: a hint must not
// fail.
func ScanProject(dir string, skills []Skill) ProjectScan {
	return scanProject(dir, skills, true)
}

// scanProject is ScanProject. rootFolder says whether the .databricks folder of
// dir itself counts as a Databricks signal (see LocalProjectScan).
func scanProject(dir string, skills []Skill, rootFolder bool) ProjectScan {
	var globs []projectGlob
	for _, s := range skills {
		for _, pattern := range s.ProjectFiles {
			globs = append(globs, projectGlob{skill: s.Name, pattern: pattern})
		}
	}
	if len(globs) == 0 {
		return ProjectScan{}
	}
	w := &projectWalk{globs: globs, matched: map[string]bool{}, strong: map[string]bool{}, rootFolder: rootFolder}
	w.visit(dir, "")
	return w.scan()
}

// projectWalk holds the state of one ScanProject.
type projectWalk struct {
	globs      []projectGlob
	entries    int
	matched    map[string]bool
	strong     map[string]bool
	databricks bool

	// rootFolder says whether the .databricks folder of the scanned folder counts.
	rootFolder bool
}

// visit reads the folder dir, which sits at rel below the scanned folder ("" for
// the scanned folder itself), and the folders below it within the depth limit.
// It returns false once the entry limit is reached. The files of a folder are
// read before its subfolders, so a large subfolder that sorts first cannot use
// up the budget before the top-level bundle file is seen.
func (w *projectWalk) visit(dir, rel string) bool {
	if rel != "" || w.rootFolder {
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
		w.match(child)
	}
	for _, name := range subdirs {
		if !w.visit(filepath.Join(dir, name), path.Join(rel, name)) {
			return false
		}
	}
	return true
}

// match records the skills whose globs match the file at rel. A file with a
// bundle file name is a Databricks signal, so the skills it matches are strong.
func (w *projectWalk) match(rel string) {
	bundle := slices.Contains(databricksFiles, path.Base(rel))
	if bundle {
		w.databricks = true
	}
	for _, g := range w.globs {
		// A malformed pattern matches nothing, and the other patterns still apply.
		if ok, err := path.Match(g.pattern, rel); err != nil || !ok {
			continue
		}
		w.matched[g.skill] = true
		if bundle {
			w.strong[g.skill] = true
		}
	}
}

// scan returns what the walk found, strong matches first.
func (w *projectWalk) scan() ProjectScan {
	var scan ProjectScan
	scan.Databricks = w.databricks
	var weak []string
	for name := range w.matched {
		if w.strong[name] {
			scan.Skills = append(scan.Skills, name)
		} else {
			weak = append(weak, name)
		}
	}
	slices.Sort(scan.Skills)
	slices.Sort(weak)
	scan.Skills = append(scan.Skills, weak...)
	return scan
}

// depth returns how many folder levels rel reaches: 1 for "a", 2 for "a/b".
func depth(rel string) int {
	return strings.Count(rel, "/") + 1
}

// skipProjectDir reports whether the scan leaves a folder of this name out.
func skipProjectDir(name string) bool {
	return strings.HasPrefix(name, ".") || name == "node_modules" || name == "__pycache__"
}

// LocalProjectScan scans dir for the project files of the local catalog's skills
// (see ScanProject). It finds nothing when hints are off or no local catalog is
// set. The home folder holds the CLI's own .databricks folder, the shared skills
// store, so there that folder is no Databricks signal. Otherwise every home folder
// would make its app.yaml and *.sql files name skills.
func LocalProjectScan(ctx context.Context, dir string) ProjectScan {
	catalog := hintCatalog(ctx)
	if catalog == nil {
		return ProjectScan{}
	}
	return scanProject(dir, catalog.Skills, !isHomeFolder(ctx, dir))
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
