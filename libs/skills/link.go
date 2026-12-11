package skills

import (
	"fmt"
	"slices"
	"strings"
)

// ResolveFile maps a path that a skill gives for one of its files to the skill
// and the file that hold it, so links in a skill can be followed as written.
// Skills link to their own files from the skill root (`references/a.md`), with
// an optional `#anchor`, and to other skills as `../<skill>/<path>` or
// `<skill>/<path>`. A path that is a file of the skill itself always wins over
// a cross-skill reading.
//
// Nothing resolves outside the catalog: the result is always a file the catalog
// lists, and `..` is accepted only as the leading `../` of a cross-skill path.
func ResolveFile(catalog *Catalog, skill, file string) (resolvedSkill, resolvedFile string, err error) {
	own := catalog.Find(skill)
	if own == nil {
		return "", "", UnknownSkillError(skill)
	}
	if f, ok := listedFile(own, file); ok {
		return skill, f, nil
	}

	// Strip every leading "../": a link in a subfolder file reaches another
	// skill through more than one. What is left must start with a catalog skill.
	rest := file
	for strings.HasPrefix(rest, "../") {
		rest = rest[len("../"):]
	}
	stripped := rest != file
	name, target, hasFile := strings.Cut(rest, "/")
	other := catalog.Find(name)
	if other == nil || (!hasFile && !stripped) {
		return "", "", unknownFileError(own, file)
	}
	if !hasFile || target == "" {
		return "", "", fmt.Errorf("%w: %q is a skill, not a file; give a path inside it", ErrUnknownFile, file)
	}
	if f, ok := listedFile(other, target); ok {
		return name, f, nil
	}
	// A folder of the skill that is named like another skill is the skill's own,
	// so a miss in it is reported for the skill, not for the other one.
	if hasFolder(own, name) {
		return "", "", unknownFileError(own, rest)
	}
	return "", "", unknownFileError(other, target)
}

// hasFolder reports whether the skill lists a file under the folder.
func hasFolder(skill *Skill, folder string) bool {
	return slices.ContainsFunc(skill.Files, func(f string) bool { return strings.HasPrefix(f, folder+"/") })
}

// listedFile returns the file of the skill that a path names. A file name may
// itself contain "#", so the exact path is tried before the anchor, which
// starts at the last "#", is cut.
func listedFile(skill *Skill, file string) (string, bool) {
	if slices.Contains(skill.Files, file) {
		return file, true
	}
	file = cutAnchor(file)
	return file, slices.Contains(skill.Files, file)
}

func cutAnchor(file string) string {
	before, _, _ := strings.CutLast(file, "#")
	return before
}

// Find returns the catalog entry of the named skill, or nil if there is none.
func (c *Catalog) Find(name string) *Skill {
	i := slices.IndexFunc(c.Skills, func(s Skill) bool { return s.Name == name })
	if i < 0 {
		return nil
	}
	return &c.Skills[i]
}

// unknownFileError reports a file the skill does not list. When exactly one file
// of the skill ends with the path the caller gave, without its leading "../"
// and anchor, it names that file: `b.md` or `../b.md` for `references/b.md`.
func unknownFileError(skill *Skill, file string) error {
	tail := cutAnchor(file)
	for strings.HasPrefix(tail, "../") {
		tail = tail[len("../"):]
	}
	var matches []string
	for _, f := range skill.Files {
		if tail != "" && (f == tail || strings.HasSuffix(f, "/"+tail)) {
			matches = append(matches, f)
		}
	}
	if len(matches) == 1 {
		return fmt.Errorf("%w: %q in skill %q; did you mean %q?", ErrUnknownFile, file, skill.Name, matches[0])
	}
	return fmt.Errorf("%w: %q in skill %q", ErrUnknownFile, file, skill.Name)
}
