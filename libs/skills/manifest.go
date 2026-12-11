package skills

import (
	"errors"
	"fmt"
	"maps"
	"path"
	"regexp"
	"slices"
	"strings"
	"sync"
)

// MaxSkillNameLength is the Agent Skills limit on the length of a skill name.
const MaxSkillNameLength = 64

// skillNamePattern is the Agent Skills name format
// (https://agentskills.io/specification#name-field): lowercase letters, digits
// and single hyphens. Every name is a directory under the skills dir, next to
// the installer's state file, so the format also keeps names from aliasing each
// other on case-insensitive filesystems or through Windows trailing dots and
// spaces.
var skillNamePattern = sync.OnceValue(func() *regexp.Regexp {
	return regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
})

// IsSkillName reports whether name has the Agent Skills name format: at most
// MaxSkillNameLength lowercase letters, digits and single hyphens. It does not
// check Windows device names such as "con"; SkillNameProblem does.
func IsSkillName(name string) bool {
	return len(name) <= MaxSkillNameLength && skillNamePattern().MatchString(name)
}

const (
	// StableRepoDir is the release directory of stable skills (the repo_dir default).
	StableRepoDir = "skills"

	// ExperimentalRepoDir is the release directory of experimental skills.
	ExperimentalRepoDir = "experimental"

	// StateFileName is the install state file the installer keeps beside the
	// skill directories. No skill may take this name.
	StateFileName = ".state.json"
)

// ErrUnsafeManifestPath reports a skills manifest that names a skill directory,
// a skill file or catalog_rules outside the release. Its message keeps the
// wording install has always printed. The command layer classifies it like a
// manifest that does not parse.
var ErrUnsafeManifestPath = errors.New("skills manifest names a path outside the skills directory")

// Manifest describes the skills manifest fetched from the skills repo.
type Manifest struct {
	Version   string               `json:"version"`
	UpdatedAt string               `json:"updated_at"`
	Skills    map[string]SkillMeta `json:"skills"`

	// CatalogRules names a file in the release, relative to its root, whose text
	// the skills catalog shows above the skill list (manifest field catalog_rules).
	CatalogRules string `json:"catalog_rules,omitempty"`
}

// SkillMeta describes a single skill entry in the manifest.
type SkillMeta struct {
	Version     string   `json:"version"`
	UpdatedAt   string   `json:"updated_at"`
	Files       []string `json:"files"`
	Description string   `json:"description,omitempty"`
	MinCLIVer   string   `json:"min_cli_version,omitempty"`

	// RepoDir is "skills" or "experimental" (manifest field repo_dir).
	RepoDir string `json:"repo_dir,omitempty"`

	// Commands lists the CLI command groups the skill covers (manifest field
	// commands). Each entry is a group's path below the root command, such as
	// "fs" or "bundle deployment". Subcommands inherit it (see CommandSkills).
	Commands []string `json:"commands,omitempty"`

	// ProjectFiles are globs (path.Match syntax) for files in the working folder
	// that show the skill applies to the project (manifest field project_files).
	// See ScanProject.
	ProjectFiles []string `json:"project_files,omitempty"`

	// ProjectKind names what a folder is when its project files match the skill,
	// such as "a bundle" (manifest field project_kind). The read-time pointer
	// names the skill only when it is set.
	ProjectKind string `json:"project_kind,omitempty"`

	// SourceName is the upstream skill directory name within RepoDir.
	// Set during normalization, not from JSON.
	SourceName string `json:"-"`
}

// IsExperimental reports whether the skill lives in the experimental directory.
func (s SkillMeta) IsExperimental() bool {
	return s.RepoDir == ExperimentalRepoDir
}

// NormalizeManifest stamps SourceName and defaults RepoDir for older manifests.
func NormalizeManifest(m *Manifest) {
	if m.Skills == nil {
		m.Skills = map[string]SkillMeta{}
	}
	for name, meta := range m.Skills {
		if meta.RepoDir == "" {
			meta.RepoDir = StableRepoDir
		}
		meta.SourceName = name
		m.Skills[name] = meta
	}
}

// CheckManifestPaths fails a manifest that names a skill or file outside its
// directory, or a skill named like the state file. The manifest comes from the
// network, so it must not be able to name ../../.bashrc, and only a broken or
// tampered manifest lists such an entry. The rule is the same on every OS.
// Entries that stay inside their directory but are not portable are left to
// the installer, which skips only that skill.
func CheckManifestPaths(m *Manifest) error {
	for _, name := range slices.Sorted(maps.Keys(m.Skills)) {
		if !isName(name) || name == StateFileName {
			return fmt.Errorf("%w: skill name %q", ErrUnsafeManifestPath, name)
		}
		for _, file := range m.Skills[name].Files {
			if escapesDir(file) {
				return fmt.Errorf("%w: skill %q lists file %q", ErrUnsafeManifestPath, name, file)
			}
		}
	}
	return nil
}

// isName reports whether s is a single path element.
func isName(s string) bool {
	return s != "" && s != "." && s != ".." && !strings.ContainsAny(s, `/\`)
}

// CheckManifest fails a manifest that names a path outside the release: a skill
// or file as CheckManifestPaths reports, or a repo_dir or catalog_rules that
// escapes it. Every folder source (the bundled snapshot, DATABRICKS_SKILLS_DIR
// and the published release) checks a manifest this way before it reads the
// release, and the release build checks the paths before it downloads any file.
// It expects NormalizeManifest to have run, and it cleans catalog_rules the way
// the source reads it.
func CheckManifest(m *Manifest) error {
	if err := CheckManifestPaths(m); err != nil {
		return err
	}
	for _, name := range slices.Sorted(maps.Keys(m.Skills)) {
		if repoDir := m.Skills[name].RepoDir; escapesDir(repoDir) {
			return fmt.Errorf("%w: skill %q has repo_dir %q", ErrUnsafeManifestPath, name, repoDir)
		}
	}
	if m.CatalogRules != "" {
		// Clean the path the way skill files are cleaned by path.Join, so that
		// "./RULES.md" and "docs/../RULES.md" are read like "RULES.md".
		m.CatalogRules = path.Clean(m.CatalogRules)
	}
	// "docs/.." cleans to ".", a directory that cannot be read as rules.
	if m.CatalogRules == "." || escapesDir(m.CatalogRules) {
		return fmt.Errorf("%w: catalog_rules %q", ErrUnsafeManifestPath, m.CatalogRules)
	}
	return nil
}

// escapesDir reports whether file, joined onto a directory, names a path
// outside it on some OS: an absolute path, a Windows drive, or more ".."
// elements than the elements before them, with either slash as the separator.
func escapesDir(file string) bool {
	if strings.HasPrefix(file, "/") || strings.HasPrefix(file, `\`) || (len(file) >= 2 && file[1] == ':') {
		return true
	}
	depth := 0
	for _, elem := range strings.FieldsFunc(file, func(r rune) bool { return r == '/' || r == '\\' }) {
		switch elem {
		case ".":
		case "..":
			depth--
			if depth < 0 {
				return true
			}
		default:
			depth++
		}
	}
	return false
}

// SkillNameProblem returns why the catalog and the installer both reject a skill
// name, or "" if they accept it. It is the one place that decides which names
// those are, so a rule added here reaches the list, the lookups and install.
func SkillNameProblem(name string) string {
	if !IsSkillName(name) {
		return fmt.Sprintf("the name must be at most %d lowercase letters and digits, with single hyphens only between them", MaxSkillNameLength)
	}
	if IsWindowsDeviceName(name) {
		return "the name is a reserved Windows device name"
	}
	return ""
}

// IsWindowsDeviceName reports whether s, in any case, is a name Windows
// resolves to a device in every directory, as in Go's internal isReservedName.
func IsWindowsDeviceName(s string) bool {
	s = strings.ToLower(s)
	switch s {
	case "con", "prn", "aux", "nul", "conin$", "conout$":
		return true
	}
	rest, ok := strings.CutPrefix(s, "com")
	if !ok {
		rest, ok = strings.CutPrefix(s, "lpt")
	}
	if !ok {
		return false
	}
	switch rest {
	case "1", "2", "3", "4", "5", "6", "7", "8", "9", "\u00b9", "\u00b2", "\u00b3":
		return true
	}
	return false
}

// IsWindowsDeviceFile reports whether a file or folder name resolves to a
// Windows device: the name before its first dot, without trailing spaces, is a
// device name, so "con.txt" is one too.
func IsWindowsDeviceFile(name string) bool {
	stem, _, _ := strings.Cut(name, ".")
	return IsWindowsDeviceName(strings.TrimRight(stem, " "))
}
