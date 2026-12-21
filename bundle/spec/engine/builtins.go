package engine

import (
	"os"
	"path"
	"path/filepath"
	"strings"

	semver "github.com/Masterminds/semver/v3"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/spec/rt"
	"github.com/databricks/cli/internal/build"
	"github.com/databricks/cli/libs/notebook"
)

// These are the spec functions the generator hands over (see handBuiltins in the
// generator). Each one is a hand-written version of a spec body the skeleton does not compile.

// varFlag is var_flag(key): the value of a --var k=v flag, the text after its first "=".
func (s *state) varFlag(key rt.Opt[string]) rt.Opt[any] {
	if !key.Ok {
		return rt.Opt[any]{}
	}
	for _, kv := range s.in.Vars {
		k, v, ok := strings.Cut(kv, "=")
		if ok && k == key.V {
			return rt.Some(any(v))
		}
	}
	return rt.Opt[any]{}
}

// stat is stat(p): "absent", "file", "notebook" or "dir" for the path on this machine. A notebook is a
// file that libs/notebook detects as one (a Jupyter file, or a source file with the notebook header),
// as the old pipeline tells them apart when it translates a path.
func (s *state) stat(p rt.Opt[string]) rt.Opt[string] {
	if !p.Ok {
		return rt.Opt[string]{}
	}
	fi, err := os.Stat(p.V)
	switch {
	case err != nil:
		return rt.Some("absent")
	case fi.IsDir():
		return rt.Some("dir")
	}
	if nb, _, err := notebook.Detect(filepath.FromSlash(p.V)); err == nil && nb {
		return rt.Some("notebook")
	}
	return rt.Some("file")
}

// read is read(p): the contents of the file p. A file that cannot be read is absent.
func (s *state) read(p rt.Opt[string]) rt.Opt[string] {
	if !p.Ok {
		return rt.Opt[string]{}
	}
	b, err := os.ReadFile(p.V)
	if err != nil {
		return rt.Opt[string]{}
	}
	return rt.Some(string(b))
}

// glob is glob(p): the files that match the pattern p, in the order filepath.Glob gives them (the
// caller sorts them, as glob_in does). A malformed pattern is absent.
func (s *state) glob(p rt.Opt[string]) rt.Opt[[]string] {
	if !p.Ok {
		return rt.Opt[[]string]{}
	}
	matches, err := filepath.Glob(p.V)
	if err != nil {
		return rt.Opt[[]string]{}
	}
	for i, m := range matches {
		matches[i] = s.slash(m)
	}
	return rt.Some(matches)
}

// fileOf is file_of: the file a value was written in. A value with no location (a default, or a value
// the engine set) is taken as written in the root file: the spec's defaults are relative to the
// bundle root (sync.paths ["."]). The root file is the first file the load decodes.
func (s *state) fileOf(m FieldMeta) rt.Opt[string] {
	file, _, _ := s.meta.Loc(m.Pos(s.meta))
	if file == "" {
		file, _, _ = s.meta.Loc(Pos{File: 1})
	}
	if file == "" {
		return rt.Opt[string]{}
	}
	return rt.Some(s.slash(file))
}

// slash is a path of this machine as a spec path: with slashes (rt.SlashPath). The rules compare and
// join paths with "/", so every builtin that returns a path of the machine returns this form.
func (s *state) slash(p string) string {
	if s.sep != 0 {
		return rt.SlashSep(p, s.sep)
	}
	return rt.SlashPath(p)
}

// metaAt is the meta of element i of a list, or the zero meta when the list has none for it.
func metaAt(ms []FieldMeta, i int) FieldMeta {
	if i < len(ms) {
		return ms[i]
	}
	return FieldMeta{}
}

// bundleRoot is bundle_root: the folder that holds the root bundle file, as the caller gave it.
func (s *state) bundleRoot() rt.Opt[string] {
	return rt.Some(s.slash(s.dir))
}

// native is a spec path as a path of this machine: with its separators (filepath.FromSlash).
func (s *state) native(p string) string {
	if s.sep != 0 && s.sep != '/' {
		return strings.ReplaceAll(p, "/", string(s.sep))
	}
	if s.sep == '/' {
		return p
	}
	return filepath.FromSlash(p)
}

// windows reports whether the paths of the machine are Windows paths.
func (s *state) windows() bool {
	if s.sep != 0 {
		return s.sep == '\\'
	}
	return filepath.Separator == '\\'
}

// osAbs reports whether a slash path is absolute for the machine, as Go filepath.IsAbs: on Windows
// a drive path ("C:/x") or a UNC path ("//host/share"), where a path with only a leading slash has
// no drive and is not absolute; elsewhere a leading slash.
func (s *state) osAbs(p string) bool {
	if !s.windows() {
		return strings.HasPrefix(p, "/")
	}
	if len(p) >= 3 && p[1] == ':' && p[2] == '/' {
		return true
	}
	return strings.HasPrefix(p, "//") && len(p) > 2 && p[2] != '/'
}

// joinSlash joins a folder and a path below it, both slash paths, and cleans the result as Go
// filepath.Join does on the machine: the two leading slashes of a UNC folder stay.
func joinSlash(dir, rel string) string {
	p := path.Join(dir, rel)
	if strings.HasPrefix(dir, "//") && !strings.HasPrefix(p, "//") {
		p = "/" + p
	}
	return p
}

// absIn is a path a file wrote as an absolute slash path: a path that is not absolute for the
// machine is taken from dir. The separators of the machine in it are slashes afterwards.
func (s *state) absIn(dir, p string) string {
	p = s.slash(p)
	if s.osAbs(p) {
		return p
	}
	return joinSlash(dir, p)
}

// nativePaths writes the fields that hold a path of this machine with its separators, as the old
// pipeline does (artifacts/prepare.go joins them with filepath.Join). The rules compute them as slash
// paths.
func (s *state) nativePaths() {
	for _, a := range s.cfg.Artifacts {
		if a != nil {
			a.Path = s.native(a.Path)
			for i := range a.Files {
				a.Files[i].Source = s.native(a.Files[i].Source)
			}
		}
	}
}

// keyText is a map key of a path, for a diagnostic.
func keyText(k rt.Opt[string]) string {
	return k.V
}

// setCurrentUser writes the effect user into the tree, as the old pipeline sets it before Initialize.
// The fields the rules read are marked as written, so the accessors see them; the short names are
// not copied: the rules of workspace.current_user derive them from the effect.
func (s *state) setCurrentUser() {
	if wm := s.root.WorkspaceMeta; wm != nil && wm.CurrentUserMeta != nil && s.cfg.Workspace.CurrentUser != nil {
		// A current user that a file wrote is the current user as it stands: the workspace is not
		// asked (bundle/config/mutator/populate_current_user.go), and the steps that read the user
		// of the effect read this one.
		s.in.User = s.cfg.Workspace.CurrentUser.User
		return
	}
	if s.in.User == nil {
		s.cfg.Workspace.CurrentUser = nil
		return
	}
	s.cfg.Workspace.CurrentUser = &config.User{User: s.in.User}
	if s.root.WorkspaceMeta == nil {
		s.root.WorkspaceMeta = &WorkspaceMeta{}
	}
	um := &UserMeta{Self: metaSet}
	if s.in.User.UserName != "" {
		um.F[fUser_UserName].setPres(Set)
	}
	if s.in.User.DisplayName != "" {
		um.F[fUser_DisplayName].setPres(Set)
	}
	s.root.WorkspaceMeta.CurrentUserMeta = um
}

// resRef is res_ref(v): a value that is one whole reference to a string field of a resource is that
// string (Go initialize_volume_paths.go resolveResourceReference). The typed tree has no lookup by
// path, so this covers the references a volume path is made of: the name of a catalog, and the names
// of a schema or a volume and of their parents. Any other value is returned as it is, as Go returns
// a reference it cannot resolve. The string is not resolved further: it may be a reference itself.
func (s *state) resRef(v rt.Opt[string]) rt.Opt[string] {
	if !v.Ok || !rt.IsPure(v.V) {
		return v
	}
	segs := rt.RefSegs(rt.Refs(v.V)[0])
	if len(segs) != 4 || segs[0].Key != "resources" || segs[2].IsIndex || segs[3].IsIndex {
		return v
	}
	r := &s.cfg.Resources
	var name, catalog, schema *string
	switch segs[1].Key {
	case "catalogs":
		if c := r.Catalogs[segs[2].Key]; c != nil {
			name = &c.Name
		}
	case "schemas":
		if c := r.Schemas[segs[2].Key]; c != nil {
			name, catalog = &c.Name, &c.CatalogName
		}
	case "volumes":
		if c := r.Volumes[segs[2].Key]; c != nil {
			name, catalog, schema = &c.Name, &c.CatalogName, &c.SchemaName
		}
	}
	field := map[string]*string{"name": name, "catalog_name": catalog, "schema_name": schema}[segs[3].Key]
	// Go's lookup is of the dynamic value, which has no key for an empty string
	if field == nil || *field == "" {
		return v
	}
	return rt.Some(*field)
}

// satisfies is satisfies(v, c): the Masterminds semver constraint c accepts the version v (Go
// verify_cli_version.go). A version or a constraint that does not parse is a failure, absent here:
// the rules check the syntax of c first.
func (s *state) satisfies(v, c rt.Opt[string]) rt.Opt[bool] {
	if !v.Ok || !c.Ok {
		return rt.Opt[bool]{}
	}
	version, err := semver.NewVersion(v.V)
	if err != nil {
		return rt.Opt[bool]{}
	}
	cons, err := semver.NewConstraint(c.V)
	if err != nil {
		return rt.Opt[bool]{}
	}
	return rt.Some(cons.Check(version))
}

// cliVersion is cli_version(): the version of the CLI of this run.
func (s *state) cliVersion() rt.Opt[string] {
	if s.in.CLIVersion != "" {
		return rt.Some(s.in.CLIVersion)
	}
	return rt.Some(build.GetInfo().Version)
}

// cliIsDev is cli_is_dev(): the prerelease of the version is exactly "dev", as Masterminds reads
// it (verify_cli_version.go).
func (s *state) cliIsDev() rt.Opt[bool] {
	_, pre, _ := strings.Cut(s.cliVersion().V, "-")
	pre, _, _ = strings.Cut(pre, "+")
	return rt.Some(pre == "dev")
}

// command is command(): the command being run, absent when the caller names none.
func (s *state) command() rt.Opt[string] {
	return rt.Opt[string]{V: s.in.Command, Ok: s.in.Command != ""}
}
