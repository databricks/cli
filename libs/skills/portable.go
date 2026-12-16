package skills

import (
	"fmt"
	"path"
	"strings"
)

// UnportableSkill returns why a skill that stays inside its directory still
// cannot be installed the same way on every OS, or "" if it can. Install skips
// such a skill and update keeps the installed copy, the way both treat a skill
// that needs a newer CLI. Each file must be a clean slash-separated path, so
// the paths recorded in the install state match the ones update walks on disk.
// No path element may use a character Windows forbids in a file name, end in a
// dot or a space, or be a Windows device name. No two paths, folders included,
// may differ only in case, and no path may be both a file and a folder: either
// would merge or collide on a case-insensitive filesystem.
func UnportableSkill(name string, files []string) string {
	if problem := SkillNameProblem(name); problem != "" {
		return problem
	}
	type seenPath struct {
		path string
		dir  bool
	}
	seen := make(map[string]seenPath, len(files))
	for _, file := range files {
		if file == "." || path.Clean(file) != file {
			return fmt.Sprintf("file %q is not a clean slash-separated path", file)
		}
		elems := strings.Split(file, "/")
		for i, elem := range elems {
			if strings.ContainsFunc(elem, isUnportableRune) || strings.HasSuffix(elem, ".") || strings.HasSuffix(elem, " ") {
				return fmt.Sprintf("file %q has a path element that is not portable", file)
			}
			if IsWindowsDeviceFile(elem) {
				return fmt.Sprintf("file %q names a reserved Windows device", file)
			}
			p := strings.Join(elems[:i+1], "/")
			dir := i < len(elems)-1
			folded := strings.ToLower(p)
			prev, ok := seen[folded]
			switch {
			case !ok:
				seen[folded] = seenPath{path: p, dir: dir}
			case prev.path != p:
				return fmt.Sprintf("paths %q and %q differ only in case", prev.path, p)
			case prev.dir != dir:
				return fmt.Sprintf("path %q is both a file and a folder", p)
			}
		}
	}
	return ""
}

// isUnportableRune reports whether r cannot appear in a file name on Windows:
// a control character or one of <>:"/\|?*.
func isUnportableRune(r rune) bool {
	return r < 0x20 || r == 0x7f || strings.ContainsRune(`<>:"\|?*`, r)
}
