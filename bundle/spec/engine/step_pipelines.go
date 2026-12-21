package engine

import (
	"maps"
	"net/url"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/databricks/cli/bundle/spec/rt"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/patchwheel"
	"github.com/databricks/databricks-sdk-go/service/pipelines"
)

// stepPipelineLibraries replaces each library of a pipeline whose notebook or file path is a local
// pattern by one library per file it matches (Go ExpandPipelineGlobPaths). The rule is an expand of
// the spec, written in prose; this is its behavior:
//
//   - only a library with a filled notebook.path or file.path is looked at (the notebook first), and
//     only when the path is local: not absolute, and without a scheme (Go libraries.IsLocalPath);
//   - the path is a pattern of filepath.Glob, relative to the folder of the file that wrote it. A
//     path without pattern characters matches itself when the file exists;
//   - no match keeps the library as written (the path rules report the missing file);
//   - each match, in the order Glob gives them (sorted per folder), makes a copy of the library whose
//     path is the match relative to that folder, with slashes, so "./a.py" becomes "a.py";
//   - the copies keep the location of the library that made them.
//
// Of the matches that are wheels only the latest version of each is kept, as for the files of an
// artifact (Go patchwheel.FilterLatestWheels).
//
// A local path with "**" is warned about first, at the path as it was before the expansion: Glob
// reads it as "*".
//
//spec:claims pipelines.*.libraries#expand#1
//spec:claims pipelines.*.libraries#check#1
//spec:before resources.pipelines.*.libraries[*].notebook.path resources.pipelines.*.libraries[*].file.path
func (s *state) stepPipelineLibraries() {
	rm := s.root.ResourcesMeta
	if rm == nil {
		return
	}
	// Go visits the pipelines in the order of their keys, for the order of the warnings
	for _, k := range slices.Sorted(maps.Keys(s.cfg.Resources.Pipelines)) {
		p := s.cfg.Resources.Pipelines[k]
		m := rm.PipelinesMeta[k]
		if p == nil || m == nil || len(p.Libraries) == 0 || len(m.LibrariesMeta) != len(p.Libraries) {
			continue
		}
		for i := range p.Libraries {
			s.warnDoubleStar(k, i, &p.Libraries[i])
		}
		// The list is rebuilt only from the first library that changes.
		var libs []pipelines.PipelineLibrary
		var metas []PipelineLibraryMeta
		for i := range p.Libraries {
			matches, ok := s.libraryMatches(&p.Libraries[i], &m.LibrariesMeta[i])
			if !ok {
				if libs != nil {
					libs, metas = append(libs, p.Libraries[i]), append(metas, m.LibrariesMeta[i])
				}
				continue
			}
			if libs == nil {
				libs = append(make([]pipelines.PipelineLibrary, 0, len(p.Libraries)+len(matches)), p.Libraries[:i]...)
				metas = append(make([]PipelineLibraryMeta, 0, len(p.Libraries)+len(matches)), m.LibrariesMeta[:i]...)
			}
			for _, match := range matches {
				libs, metas = append(libs, libraryAt(p.Libraries[i], match)), append(metas, m.LibrariesMeta[i])
			}
		}
		if libs != nil {
			p.Libraries, m.LibrariesMeta = libs, metas
		}
	}
}

// libraryMatches are the paths that replace the path of a library, relative to the folder of the
// file that wrote it. ok is false when the library stays as it is: it has no local path, the path
// matches nothing, or its one match is the path itself.
func (s *state) libraryMatches(lib *pipelines.PipelineLibrary, m *PipelineLibraryMeta) (matches []string, ok bool) {
	var p string
	var fm FieldMeta
	switch {
	case lib.Notebook != nil && lib.Notebook.Path != "":
		p = lib.Notebook.Path
		if m.NotebookMeta != nil {
			fm = m.NotebookMeta.F[fNotebookLibrary_Path]
		}
	case lib.File != nil && lib.File.Path != "":
		p = lib.File.Path
		if m.FileMeta != nil {
			fm = m.FileMeta.F[fFileLibrary_Path]
		}
	default:
		return nil, false
	}
	if !isLocalPath(p) {
		return nil, false
	}
	dir, pattern := s.libraryPattern(fm, p)
	found, err := filepath.Glob(s.native(pattern))
	if err != nil || len(found) == 0 {
		return nil, false
	}
	found = patchwheel.FilterLatestWheels(s.ctx, found)
	for i, f := range found {
		rel, ok := s.relTo(dir, f)
		if !ok {
			return nil, false
		}
		found[i] = rel
	}
	if len(found) == 1 && found[0] == p {
		return nil, false
	}
	return found, true
}

// warnDoubleStar warns about a "**" in the local path of library i of pipeline k (Go
// expand_pipeline_glob_paths.go doubleStarWarning).
func (s *state) warnDoubleStar(k string, i int, lib *pipelines.PipelineLibrary) {
	field, p := "", ""
	switch {
	case lib.Notebook != nil && lib.Notebook.Path != "":
		field, p = "notebook", lib.Notebook.Path
	case lib.File != nil && lib.File.Path != "":
		field, p = "file", lib.File.Path
	}
	if !strings.Contains(p, "**") || !isLocalPath(p) {
		return
	}
	s.report(stepRule("pipelines.*.libraries#check#1"), diag.Warning,
		"** in a library path matches exactly one directory level, like *; files at other depths are not included",
		Pos{}, "resources", "pipelines", k, "libraries", i, field, "path")
	s.detail("To include the files under a directory at any depth, use a glob library whose include is the directory followed by /**.")
}

// libraryAt is a copy of lib with the path p in its notebook or file.
func libraryAt(lib pipelines.PipelineLibrary, p string) pipelines.PipelineLibrary {
	if lib.Notebook != nil && lib.Notebook.Path != "" {
		notebook := *lib.Notebook
		notebook.Path = p
		lib.Notebook = &notebook
		return lib
	}
	file := *lib.File
	file.Path = p
	lib.File = &file
	return lib
}

// isLocalPath is Go libraries.IsLocalPath: a path of this machine, not an absolute path of the
// workspace and not a URL of a remote storage.
func isLocalPath(p string) bool {
	p = strings.Trim(p, `"'`)
	if strings.HasPrefix(p, "file://") {
		return false
	}
	if u, err := url.Parse(p); err == nil && u.Scheme != "" && u.Scheme != "file" && strings.HasPrefix(p, u.Scheme+":/") {
		return false
	}
	return !path.IsAbs(p)
}

// libraryPattern is the pattern of a library path as an absolute slash path, and the folder it is
// relative to: the folder of the file that wrote the path.
func (s *state) libraryPattern(fm FieldMeta, p string) (dir, pattern string) {
	dir = path.Dir(s.fileOf(fm).V)
	return dir, joinSlash(dir, s.slash(p))
}

// relTo is a path of the machine relative to the slash folder dir, as a slash path.
func (s *state) relTo(dir, file string) (string, bool) {
	rel := rt.Rel(rt.Some(dir), rt.Some(s.slash(file)))
	return rel.V, rel.Ok
}
