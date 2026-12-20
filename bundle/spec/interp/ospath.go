package interp

import (
	pathpkg "path"
	"strings"
)

// The paths of an expression are slash paths on every OS (LANG "Paths"), and a path the machine gives
// or a user wrote may be absolute for the OS only: on Windows a drive path (C:/x, C:\x) or a UNC path.
// These helpers are the OS rules of the builtins abs, slash and is_os_abs, with the OS as an argument,
// so a test feeds the paths of Windows through them on any machine.

// osAbs reports whether p is absolute for the OS (Go filepath.IsAbs): with windows a drive letter, a
// colon and a separator, or a UNC path, with either separator; otherwise a leading slash.
func osAbs(p string, windows bool) bool {
	if !windows {
		return strings.HasPrefix(p, "/")
	}
	p = strings.ReplaceAll(p, `\`, "/")
	if len(p) >= 3 && isLetter(p[0]) && p[1] == ':' && p[2] == '/' {
		return true
	}
	return strings.HasPrefix(p, "//")
}

func isLetter(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

// osSlash is p with the separators of the OS as slashes (Go filepath.ToSlash).
func osSlash(p string, windows bool) string {
	if windows {
		return strings.ReplaceAll(p, `\`, "/")
	}
	return p
}

// absPath is abs(p) for the folder dir: p cleaned when it is absolute for the OS, else dir joined with
// p and cleaned; a slash path either way. A path that is absolute is never joined to a folder.
func absPath(dir, p string, windows bool) string {
	p = osSlash(p, windows)
	if !osAbs(p, windows) {
		p = dir + "/" + p
	}
	if windows && strings.HasPrefix(p, "//") {
		// path.Clean would fold the two slashes of a UNC path into one
		return "/" + pathpkg.Clean(p)
	}
	return pathpkg.Clean(p)
}
