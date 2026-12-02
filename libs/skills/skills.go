// Package skills lists and reads Databricks skills from any source that serves
// a skills release: a published release, a bundled snapshot or a local folder.
//
// The catalog and source code is source-neutral. The release lookup in ref.go
// and the fetch helpers in fetch.go are the only code here that talks to GitHub.
// Only ref.go and cache.go read DATABRICKS_SKILLS_REF and DATABRICKS_SKILLS_BASE_URL;
// cache.go reads them to keep a pinned source out of the release folder: it
// stores nothing for one or, in tests, stores it in a folder of its own. They
// sit in this package for now, next to the installer code that already uses
// them.
package skills

import (
	"context"
	"errors"
	"fmt"
	"time"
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
	// The match is exact: a skill for "bundle" is not shown on "bundle deployment".
	Commands []string

	Experimental bool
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
	// branch or commit is reported as given). A local folder and the
	// bundled copy have no release tag and report the manifest's version field.
	Version string

	// Label says where the catalog came from.
	Label string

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
