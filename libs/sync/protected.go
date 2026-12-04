package sync

import (
	"fmt"
	"path"
	"path/filepath"
	"strings"

	"github.com/databricks/cli/libs/fileset"
	"github.com/databricks/cli/libs/notebook"
)

// normalizeProtectedPaths cleans the protected paths, because isProtectedPath
// compares names as strings: "state/" or "./state" would otherwise protect
// nothing. An entry that names no path under the sync root is an error, since
// ignoring it would leave unprotected what the caller meant to protect.
func normalizeProtectedPaths(paths []string) ([]string, error) {
	if len(paths) == 0 {
		return nil, nil
	}
	out := make([]string, len(paths))
	for i, p := range paths {
		// On Windows, a native path (one built with filepath.Join, or with a
		// drive letter) would pass the checks below and still match nothing.
		if filepath.VolumeName(p) != "" || (filepath.Separator != '/' && strings.ContainsRune(p, filepath.Separator)) {
			return nil, fmt.Errorf("invalid protected path %q: must be a slash-separated path relative to the sync root", p)
		}
		clean := path.Clean(p)
		if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") || path.IsAbs(clean) {
			return nil, fmt.Errorf("invalid protected path %q: must be a path under the sync root, relative to it", p)
		}
		out[i] = clean
	}
	return out, nil
}

// isProtectedPath reports whether the slash-separated name is one of the
// protected paths or lies under one.
func isProtectedPath(name string, protected []string) bool {
	for _, p := range protected {
		if name == p || strings.HasPrefix(name, p+"/") {
			return true
		}
	}
	return false
}

// holdsProtectedPath reports whether the slash-separated directory name has
// one of the protected paths under it.
func holdsProtectedPath(dir string, protected []string) bool {
	for _, p := range protected {
		if strings.HasPrefix(p, dir+"/") {
			return true
		}
	}
	return false
}

// withoutProtected drops the files that would be stored at a protected path.
// A notebook "x.py" is stored as "x", so for notebooks the name without the
// extension decides too.
func withoutProtected(files []fileset.File, protected []string) []fileset.File {
	if len(protected) == 0 {
		return files
	}
	out := files[:0]
	for i := range files {
		f := &files[i]
		if isProtectedPath(f.Relative, protected) {
			continue
		}
		if stripped := notebook.StripExtension(f.Relative); stripped != f.Relative && isProtectedPath(stripped, protected) {
			// A notebook whose type cannot be read is kept here; the snapshot
			// diff does not upload it to a protected path either.
			if isNotebook, err := f.IsNotebook(); err == nil && isNotebook {
				continue
			}
		}
		out = append(out, *f)
	}
	return out
}

// forget drops the files whose local or remote name is protected, so that a
// diff against this state does not delete their remote copies. A snapshot
// written by a CLI that did not protect them can still track them.
func (fs *SnapshotState) forget(protected []string) {
	for localName, remoteName := range fs.LocalToRemoteNames {
		if isProtectedPath(localName, protected) || isProtectedPath(remoteName, protected) {
			delete(fs.LocalToRemoteNames, localName)
			delete(fs.RemoteToLocalNames, remoteName)
			delete(fs.LastModifiedTimes, localName)
		}
	}
}
