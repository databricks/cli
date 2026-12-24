package mutator

import (
	"context"
	"fmt"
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
// v has been through NormalizePaths, so it is relative to the bundle root; the value as
// written is recovered from the directory of its location.
func (t *translateContext) rewriteLibraryPathWithFallback(ctx context.Context, p dyn.Path, v dyn.Value, opts translateOptions) (dyn.Value, error) {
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
	oldMatches, _ := filepath.Glob(oldPath)
	if len(oldMatches) == 0 {
		return nv, nil
	}
	newMatches, _ := filepath.Glob(newPath)
	if slices.Equal(newMatches, oldMatches) {
		return nv, nil
	}

	base := "bundle root"
	if t.b.SyncRootPath != t.b.BundleRootPath {
		base = "sync root"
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
			Summary:   fmt.Sprintf("%s is resolved relative to the %s, not to the file where it is defined", writtenSlash, base),
			Detail:    fmt.Sprintf("Change it to %s. A future release will resolve it only relative to the file where it is defined.", suggestion),
			Locations: v.Locations(),
			Paths:     dyn.ToStructPaths(p),
		})
		return t.rewriteValue(ctx, p, dyn.NewValue(writtenSlash, v.Locations()), t.b.SyncRootPath, opts)
	}

	logdiag.LogDiag(ctx, diag.Diagnostic{
		Severity:  diag.Warning,
		Summary:   writtenSlash + " now resolves relative to the file where it is defined",
		Detail:    fmt.Sprintf("It now names %s; before, it named %s, relative to the %s.", t.displayPath(newPath), t.displayPath(oldPath), base),
		Locations: v.Locations(),
		Paths:     dyn.ToStructPaths(p),
	})
	return nv, nil
}

// writtenPath returns the directory of the file that defines v and the value as written
// there, which NormalizePaths made relative to the bundle root. It returns false for a
// value with no file location, such as one set by Python code.
func (t *translateContext) writtenPath(v dyn.Value, value string) (string, string, bool) {
	dir, err := locationDirectory(v.Location())
	if err != nil {
		return "", "", false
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

// displayPath returns path relative to the bundle root, with forward slashes.
func (t *translateContext) displayPath(path string) string {
	rel, err := filepath.Rel(t.b.BundleRootPath, path)
	if err != nil {
		return filepath.ToSlash(path)
	}
	return filepath.ToSlash(rel)
}
