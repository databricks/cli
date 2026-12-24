package mutator

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/logdiag"
)

// rewriteLibraryPathWithFallback translates a library path that used to be resolved
// against the sync root and is now resolved relative to the file that declares it, as
// other paths are: ai_runtime_task.code_source_path and the whl and jar libraries of
// cluster resources. A value written for the old resolution keeps working for now:
//   - when no file matches the new path but one matches the old one, it uses the old
//     one and warns that the value must change;
//   - when both match different files, it uses the new one and warns that the file
//     changed.
//
// A value from YAML has been through NormalizePaths, so it is relative to the bundle
// root; the value as written is recovered from the directory of its location. glob is
// false for a value that names one file, so that "[" and "*" in it are literal.
func (t *translateContext) rewriteLibraryPathWithFallback(ctx context.Context, p dyn.Path, v dyn.Value, opts translateOptions, glob bool) (dyn.Value, error) {
	nv, err := t.rewriteValue(ctx, p, v, t.b.BundleRootPath, opts)
	if err != nil {
		return dyn.InvalidValue, err
	}

	value, ok := v.AsString()
	if !ok || filepath.IsAbs(value) || strings.HasPrefix(value, "/") {
		return nv, nil
	}
	dir, written, ok := t.writtenPath(v, value)
	if !ok {
		return nv, nil
	}

	newPath := filepath.Join(t.b.BundleRootPath, filepath.FromSlash(value))
	oldPath := filepath.Join(t.b.SyncRootPath, written)
	if newPath == oldPath {
		return nv, nil
	}
	oldMatches := matchLibraryPath(oldPath, glob)
	if len(oldMatches) == 0 {
		return nv, nil
	}
	newMatches := matchLibraryPath(newPath, glob)
	if slices.Equal(newMatches, oldMatches) {
		return nv, nil
	}

	base := "bundle root"
	if t.b.SyncRootPath != t.b.BundleRootPath {
		base = "sync root"
	}
	relativeTo := "the file where it is defined"
	if isPythonLocation(v) {
		relativeTo = "the bundle root"
	}
	writtenSlash := filepath.ToSlash(written)
	if len(newMatches) == 0 {
		suggestion := filepath.ToSlash(oldPath)
		if rel, err := filepath.Rel(dir, oldPath); err == nil {
			suggestion = filepath.ToSlash(rel)
			if !strings.HasPrefix(suggestion, ".") {
				suggestion = "./" + suggestion
			}
		}
		logdiag.LogDiag(ctx, diag.Diagnostic{
			Severity:  diag.Warning,
			Summary:   fmt.Sprintf("%s is resolved relative to the %s, not to %s", writtenSlash, base, relativeTo),
			Detail:    fmt.Sprintf("Change it to %s. A future release will resolve it only relative to %s.", suggestion, relativeTo),
			Locations: v.Locations(),
			Paths:     dyn.ToStructPaths(p),
		})
		return t.rewriteValue(ctx, p, dyn.NewValue(writtenSlash, v.Locations()), t.b.SyncRootPath, opts)
	}

	logdiag.LogDiag(ctx, diag.Diagnostic{
		Severity:  diag.Warning,
		Summary:   writtenSlash + " now resolves relative to " + relativeTo,
		Detail:    fmt.Sprintf("It now names %s; before, it named %s, relative to the %s.", t.displayPath(newPath), t.displayPath(oldPath), base),
		Locations: v.Locations(),
		Paths:     dyn.ToStructPaths(p),
	})
	return nv, nil
}

// matchLibraryPath returns the files that path names: the glob matches, or path itself
// if it exists and glob is false.
func matchLibraryPath(path string, glob bool) []string {
	if glob {
		matches, _ := filepath.Glob(path)
		return matches
	}
	if _, err := os.Stat(path); err != nil {
		return nil
	}
	return []string{path}
}

// writtenPath returns the directory that v is written relative to and the value as
// written there. A value from a configuration file is relative to that file, and NormalizePaths
// made it relative to the bundle root. A value from Python code skips NormalizePaths and
// is written relative to the bundle root. It returns false for a value with no file
// location.
func (t *translateContext) writtenPath(v dyn.Value, value string) (string, string, bool) {
	dir, err := locationDirectory(v.Location())
	if err != nil {
		return "", "", false
	}
	if isPythonLocation(v) {
		return t.b.BundleRootPath, filepath.FromSlash(value), true
	}
	dirRel, err := filepath.Rel(t.b.BundleRootPath, dir)
	if err != nil {
		return "", "", false
	}
	written, err := filepath.Rel(dirRel, filepath.FromSlash(value))
	if err != nil {
		return "", "", false
	}
	return dir, written, true
}

// isPythonLocation reports whether v is set by Python code. Values from configuration
// files (YAML or JSON) go through NormalizePaths; values from Python code do not.
func isPythonLocation(v dyn.Value) bool {
	return filepath.Ext(v.Location().File) == ".py"
}

// displayPath returns path relative to the bundle root, with forward slashes.
func (t *translateContext) displayPath(path string) string {
	rel, err := filepath.Rel(t.b.BundleRootPath, path)
	if err != nil {
		return filepath.ToSlash(path)
	}
	return filepath.ToSlash(rel)
}
