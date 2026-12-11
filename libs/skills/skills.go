// Package skills lists and reads Databricks skills from any source that serves
// a skills release: a published release, a bundled snapshot or a local folder.
//
// The catalog and source code is source-neutral. The release lookup in ref.go
// and the fetch helpers in fetch.go are the only code here that talks to GitHub.
// DATABRICKS_SKILLS_REF and DATABRICKS_SKILLS_BASE_URL are named once, by refEnv
// and baseURLEnv in ref.go. resolve.go reads them to recognize a pinned source
// (no bundled fallback, and no cache unless a test asks for one); cache.go
// hashes them into the folder of a pinned source that a test caches. They sit in
// this package for now, next to the installer code that already uses them.
package skills

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/databricks/cli/internal/build"
	"golang.org/x/mod/semver"
)

var (
	// ErrUnknownSkill reports a skill name the catalog does not list.
	ErrUnknownSkill = errors.New("unknown skill")

	// ErrUnknownFile reports a file the catalog does not list for the skill.
	ErrUnknownFile = errors.New("unknown skill file")

	// ErrSourceUnreachable reports a source whose release cannot be read.
	ErrSourceUnreachable = errors.New("skills source unreachable")

	// ErrNoSize reports a listed path that has no known size, such as a folder.
	ErrNoSize = errors.New("skill path has no size")
)

// Skill is one skill in a catalog.
type Skill struct {
	Name        string
	Description string
	Version     string
	MinCLIVer   string

	// Files lists the skill's files relative to the skill directory, SKILL.md included.
	Files []string

	// Commands lists the CLI command groups the skill covers. Each entry is a
	// group's path below the root command, such as "fs" or "bundle deployment".
	// Help on a command shows the skills of its closest mapped path (see
	// CommandSkills): a skill for "bundle" is shown on "bundle deployment" unless
	// a skill lists "bundle deployment" itself.
	Commands []string

	// ProjectFiles are the globs of the project files that show the skill
	// applies (see ScanProject). Empty when the release declares none.
	ProjectFiles []string

	// ProjectKind is what a folder is when ProjectFiles match it, such as "a
	// bundle". Empty when the release declares none (see SkillTeaser.Kind).
	ProjectKind string

	Experimental bool
}

// NeedsNewerCLI reports whether the running CLI is older than the skill's
// min_cli_version. A development build compares below the release it builds
// toward, so it counts as older than a skill that needs that release.
func (s Skill) NeedsNewerCLI() bool {
	return s.MinCLIVer != "" && semver.Compare("v"+build.GetInfo().Version, "v"+s.MinCLIVer) < 0
}

// FileSizer is implemented by a source that can size a skill file without
// reading it. A source that does not implement it lists files without sizes.
// A path with no size returns ErrNoSize: a folder, or a source that cannot stat
// its files, such as a release fetched over HTTP.
type FileSizer interface {
	FileSize(ctx context.Context, skill, path string) (int64, error)
}

// Catalog is the set of skills a source serves.
type Catalog struct {
	// Skills are sorted by name. A skill whose name SkillNameProblem rejects is
	// left out: the installer rejects the same names, so the list shows only
	// names it can install. It also means every name here is safe to print in a
	// command. A Source must meet this. Install also skips non-portable paths;
	// the catalog does not check them yet.
	Skills []Skill

	// Version is the release version: the release tag without its leading "v"
	// for the published release (a pinned DATABRICKS_SKILLS_REF that is a
	// branch or commit is reported as given). The bundled copy reports the tag
	// its snapshot was built from, when the snapshot records one. A local
	// folder has no release tag and reports the manifest's version field, which
	// the cache never stores because a local folder bypasses it.
	Version string

	// Label says where the catalog came from. It is not stored, so a cached
	// catalog never keeps it: the cache sets it again on every read.
	Label string `json:"-"`

	// FetchedAt is when the source produced the catalog. A source that serves
	// a cached copy sets it to the time the copy was fetched. Zero means the
	// time is unknown, as for the bundled copy.
	FetchedAt time.Time

	// Stale reports that the catalog may not be the current release. The
	// source served a cached copy it could not refresh, it is the bundled copy,
	// which may be older than the release, or the release source could not
	// look the latest release up and read the fallback release. A source that
	// reads the release it resolved leaves it false. It is not stored, so a
	// cached catalog never reads back as stale.
	Stale bool `json:"-"`

	// Reason says in a few words why the live source was not used, for a stale
	// catalog. Empty otherwise. It is not stored.
	Reason string `json:"-"`

	// Rules is text shown above the catalog, empty when the release has none.
	Rules string
}

// Source serves skills. Callers list skills and their files from the catalog,
// and read file contents with ReadFile.
//
// A source that cannot reach its release returns an error that wraps
// ErrSourceUnreachable. That is the only error the chain falls back on; any
// other error is returned to the caller as it is.
type Source interface {
	Catalog(ctx context.Context) (*Catalog, error)
	ReadFile(ctx context.Context, skill, path string) ([]byte, error)
}

// UnknownSkillError is the error for a skill name the catalog does not list.
// For a name SkillNameProblem rejects it says why the catalog leaves the name
// out, since "skills list" never shows it. Either way it points at "skills list",
// because a mistyped name is the common cause.
func UnknownSkillError(name string) error {
	const hint = `run "databricks skills list" to see the available skills`
	if problem := SkillNameProblem(name); problem != "" {
		return fmt.Errorf("%w %q: %s, so the catalog leaves it out; %s", ErrUnknownSkill, name, problem, hint)
	}
	return fmt.Errorf("%w %q: %s", ErrUnknownSkill, name, hint)
}
