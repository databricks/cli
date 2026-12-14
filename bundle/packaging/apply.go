package packaging

import (
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/dyn"
)

// Apply rewrites vendored dependencies to the files in the archive and makes
// sure deploy uploads them.
//
// Job, cluster, and environment dependencies become relative wheel or jar
// paths. The library upload already rewrites those to the workspace artifact
// path, so the cluster installs the uploaded file.
//
// A pipeline library's maven coordinates become a jar path under the synced
// files directory. Pipeline jar paths are not part of that library upload, and
// the files upload has already run by the time the pipeline is created.
func Apply(b *bundle.Bundle) error {
	manifest, err := readManifest(b.BundleRootPath)
	if err != nil {
		return err
	}

	return b.Config.Mutate(func(v dyn.Value) (dyn.Value, error) {
		// Written on the dynamic value: the next mutator reloads the typed
		// config from it, so an assignment to the typed Sync fields would be lost.
		// Maven jars for pipelines are referenced by their synced workspace path,
		// which gitignore would otherwise drop when the project ignores vendor/.
		var err error
		if manifest.hasMaven() {
			v, err = appendSyncPattern(v, "include", "vendor/maven/**")
			if err != nil {
				return dyn.InvalidValue, err
			}
		}
		v, err = appendSyncPattern(v, "exclude", ".dab/**")
		if err != nil {
			return dyn.InvalidValue, err
		}
		a := &applier{b: b, manifest: manifest}
		return dyn.Walk(v, a.rewrite)
	})
}

func appendSyncPattern(v dyn.Value, field, pattern string) (dyn.Value, error) {
	sync := dyn.GetValue(v, "sync")
	switch sync.Kind() {
	case dyn.KindInvalid, dyn.KindNil:
		var err error
		v, err = dyn.Set(v, "sync", dyn.V(map[string]dyn.Value{}))
		if err != nil {
			return dyn.InvalidValue, err
		}
	case dyn.KindMap:
	default:
		return dyn.InvalidValue, errors.New("sync must be a mapping")
	}

	var seq []dyn.Value
	cur := dyn.GetValue(v, "sync."+field)
	switch cur.Kind() {
	case dyn.KindInvalid, dyn.KindNil:
	case dyn.KindSequence:
		seq = slices.Clone(cur.MustSequence())
	default:
		return dyn.InvalidValue, fmt.Errorf("sync.%s must be a list", field)
	}
	seq = append(seq, dyn.V(pattern))
	return dyn.Set(v, "sync."+field, dyn.V(seq))
}

type applier struct {
	b        *bundle.Bundle
	manifest Manifest
}

func (a *applier) rewrite(p dyn.Path, v dyn.Value) (dyn.Value, error) {
	switch {
	case isLibraries(p):
		return a.rewriteLibraries(p, v)
	case isEnvironmentDependencies(p):
		return a.rewriteEnvDeps(v)
	default:
		return v, nil
	}
}

func (a *applier) rewriteLibraries(p dyn.Path, v dyn.Value) (dyn.Value, error) {
	seq, ok := v.AsSequence()
	if !ok {
		return v, nil
	}
	pipeline := pathHasKey(p, "pipelines")
	var out []dyn.Value
	for _, lib := range seq {
		rewritten, err := a.rewriteLibrary(lib, pipeline)
		if err != nil {
			return dyn.InvalidValue, err
		}
		out = append(out, rewritten...)
	}
	return dyn.NewValue(out, v.Locations()), dyn.ErrSkip
}

func (a *applier) rewriteLibrary(lib dyn.Value, pipeline bool) ([]dyn.Value, error) {
	m, ok := lib.AsMap()
	if !ok {
		return []dyn.Value{lib}, nil
	}
	loc := lib.Locations()
	if pv, ok := m.GetByString("pypi"); ok {
		pm, ok := pv.AsMap()
		if !ok {
			return nil, fmt.Errorf("%s: pypi library must be a mapping", lib.Location())
		}
		pkg, _ := optionalString(pm, "package")
		repo, _ := optionalString(pm, "repo")
		files, ok := a.manifest.pythonFiles(pkg, repo)
		if !ok {
			return []dyn.Value{lib}, nil
		}
		return fileLibs("whl", files, loc, false, "")
	}
	if mv, ok := m.GetByString("maven"); ok {
		mm, ok := mv.AsMap()
		if !ok {
			return nil, fmt.Errorf("%s: maven library must be a mapping", lib.Location())
		}
		coords, _ := optionalString(mm, "coordinates")
		repo, _ := optionalString(mm, "repo")
		exclusions, err := stringList(mm, "exclusions")
		if err != nil {
			return nil, err
		}
		files, ok := a.manifest.mavenFiles(coords, repo, exclusions)
		if !ok {
			return []dyn.Value{lib}, nil
		}
		prefix := ""
		if pipeline {
			prefix, err = a.pipelineFilePrefix()
			if err != nil {
				return nil, err
			}
		}
		return fileLibs("jar", files, loc, pipeline, prefix)
	}
	if rv, ok := m.GetByString("requirements"); ok {
		p, ok := rv.AsString()
		if !ok {
			return []dyn.Value{lib}, nil
		}
		files, ok := a.manifest.requirementsFiles(p, a.b.BundleRootPath, a.b.Config.Workspace.FilePath)
		if !ok {
			return []dyn.Value{lib}, nil
		}
		return fileLibs("whl", files, loc, false, "")
	}
	return []dyn.Value{lib}, nil
}

func (a *applier) rewriteEnvDeps(v dyn.Value) (dyn.Value, error) {
	seq, ok := v.AsSequence()
	if !ok {
		return v, nil
	}
	var out []dyn.Value
	for _, dep := range seq {
		s, ok := dep.AsString()
		if !ok {
			out = append(out, dep)
			continue
		}
		files, ok := a.manifest.pythonFiles(s, "")
		if !ok {
			out = append(out, dep)
			continue
		}
		for _, f := range files {
			out = append(out, dyn.NewValue("./"+f, dep.Locations()))
		}
	}
	return dyn.NewValue(out, v.Locations()), dyn.ErrSkip
}

func (a *applier) pipelineFilePrefix() (string, error) {
	base := a.b.Config.Workspace.FilePath
	if base == "" || strings.Contains(base, "${") {
		return "", fmt.Errorf("cannot place vendored Maven jars for a pipeline: workspace.file_path is %q", base)
	}
	return base, nil
}

func fileLibs(field string, files []string, loc []diag.Location, absolute bool, prefix string) ([]dyn.Value, error) {
	if len(files) == 0 {
		return nil, errors.New("vendored dependency has no files")
	}
	out := make([]dyn.Value, 0, len(files))
	for _, f := range files {
		p := "./" + f
		if absolute {
			p = path.Join(prefix, f)
		}
		out = append(out, dyn.NewValue(map[string]dyn.Value{
			field: dyn.NewValue(p, loc),
		}, loc))
	}
	return out, nil
}

func pathHasKey(p dyn.Path, key string) bool {
	for _, c := range p {
		if c.Key() == key {
			return true
		}
	}
	return false
}
