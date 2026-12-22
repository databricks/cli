package engine

import (
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/spec/rt"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/patchwheel"
	"github.com/databricks/cli/libs/python"
	"github.com/databricks/databricks-sdk-go/service/compute"
)

// pythonArtifact is the name of the artifact that stepPythonArtifact adds.
const pythonArtifact = "python_artifact"

// stepSelectArtifacts merges the artifacts of the selected target into the root's: an artifact of the
// target with the name of one of the root is merged into it field by field, the target's values
// last; another one is added (Go MergeTargetOverrides). The generator compiles this rule for the
// root sections that are objects; artifacts is a map.
//
//spec:phase select
//spec:claims bundle, workspace, artifacts, resources, sync, permissions, presets#input#1 @ artifacts
//spec:reads targets bundle.target
//spec:writes artifacts
func (s *state) stepSelectArtifacts() {
	t, tm := s.cfg.Targets[s.cfg.Bundle.Target], s.root.TargetsMeta[s.cfg.Bundle.Target]
	if t == nil || tm == nil || tm.F[fTarget_Artifacts].Pres() != Set {
		return
	}
	if s.cfg.Artifacts == nil {
		s.cfg.Artifacts = make(map[string]*config.Artifact, len(t.Artifacts))
	}
	if s.root.ArtifactsMeta == nil {
		s.root.ArtifactsMeta = make(map[string]*ArtifactMeta, len(t.Artifacts))
	}
	for k, a := range t.Artifacts {
		if a == nil {
			continue
		}
		if dst := s.cfg.Artifacts[k]; dst != nil && tm.ArtifactsMeta[k] != nil {
			if s.root.ArtifactsMeta[k] == nil {
				s.root.ArtifactsMeta[k] = &ArtifactMeta{}
			}
			mergeTyped(s.meta, dst, s.root.ArtifactsMeta[k], a, tm.ArtifactsMeta[k])
		} else {
			s.cfg.Artifacts[k], s.root.ArtifactsMeta[k] = a, tm.ArtifactsMeta[k]
		}
	}
	if s.root.F[fRoot_Artifacts].Pres() == Absent {
		s.root.F[fRoot_Artifacts] = tm.F[fTarget_Artifacts]
	}
}

// stepPythonArtifact adds the artifact of a Python wheel project when the bundle declares no
// artifacts, a task has a local library, and the bundle root has a setup.py (Go
// artifacts.InsertPythonArtifact). An artifacts section that is written, even empty, is left alone.
// It runs after the library paths are translated, as Go's Prepare runs after TranslatePaths, and
// before the rules of the artifacts.
//
//spec:claims artifacts#default#1
//spec:calls is_local_library is_local_dependency
//spec:reads resources.jobs.*.tasks[*].libraries[*].whl resources.jobs.*.tasks[*].libraries[*].jar resources.jobs.*.tasks[*].libraries[*].requirements resources.jobs.*.environments[*].spec.dependencies[*]
//spec:writes artifacts
//spec:before artifacts
func (s *state) stepPythonArtifact() {
	if s.cfg.Artifacts != nil || !s.hasLocalLibraries() {
		return
	}
	if _, err := os.Stat(filepath.Join(s.dir, "setup.py")); err != nil {
		return
	}
	root, err := filepath.Abs(s.dir)
	if err != nil {
		return
	}
	m := &ArtifactMeta{Self: metaSet}
	m.F[fArtifact_Type], m.F[fArtifact_Path] = metaSet, metaSet
	s.cfg.Artifacts = map[string]*config.Artifact{pythonArtifact: {Type: config.ArtifactPythonWheel, Path: s.slash(root)}}
	s.root.ArtifactsMeta = map[string]*ArtifactMeta{pythonArtifact: m}
	s.root.F[fRoot_Artifacts] = metaSet
	s.addedArtifact = true
}

// hasLocalLibraries reports whether a task of a job has a local library, or a job with tasks has an
// environment with a local dependency (Go libraries.FindTasksWithLocalLibraries). The library of a
// task is its first filled path of whl, jar, egg and requirements; the task of a for_each_task is
// not looked at.
func (s *state) hasLocalLibraries() bool {
	for _, job := range s.cfg.Resources.Jobs {
		if job == nil || len(job.Tasks) == 0 {
			continue
		}
		for i := range job.Tasks {
			for j := range job.Tasks[i].Libraries {
				if p := libraryPath(&job.Tasks[i].Libraries[j]); p != "" && rt.Truthy(s.fn_is_local_library(rt.Some(p))) {
					return true
				}
			}
		}
		for i := range job.Environments {
			spec := job.Environments[i].Spec
			if spec == nil {
				continue
			}
			for _, d := range spec.Dependencies {
				if rt.Truthy(s.fn_is_local_dependency(rt.Some(d))) {
					return true
				}
			}
		}
	}
	return false
}

// libraryPath is the path of a library: the first of whl, jar, egg and requirements that is filled
// (Go libraries.libraryPath).
func libraryPath(l *compute.Library) string {
	switch {
	case l.Whl != "":
		return l.Whl
	case l.Jar != "":
		return l.Jar
	case l.Egg != "": //nolint:staticcheck // SA1019: egg libraries are deprecated in the SDK but remain a supported bundle config field
		return l.Egg //nolint:staticcheck // SA1019: see above
	}
	return l.Requirements
}

// stepArtifacts prepares the artifacts, in the order of their names (Go ApplyArtifactsDynamicVersion,
// then artifacts.Prepare):
//
//   - with the preset artifacts_dynamic_version, every wheel artifact a file wrote gets
//     dynamic_version true, over a written false. The artifact that stepPythonArtifact added does
//     not: Go adds it after the preset is applied;
//   - a tgz with include or git is built by the CLI: it takes no build command and needs a files
//     entry;
//   - the source of a file is made absolute from the folder of the file that wrote the artifact;
//   - a wheel with no files gets the build command, when it has none, and the files default
//     <path>/dist/*.whl. The path is not escaped: it is a pattern too;
//   - an artifact with neither a build command nor files is an error;
//   - the files of an artifact with no build command that the CLI does not build are replaced by the
//     files their patterns match (filepath.Glob), of which only the latest version of a wheel is
//     kept. A pattern without a match is an error, and then the list stays as it is.
//
// The first artifact with an error is the last one prepared. An artifact written as null is an
// error, and the others are still prepared (prepare.go:38-46).
//
//spec:claims artifacts.*.dynamic_version#rewrite#1
//spec:claims artifacts.*.build#default#1
//spec:claims artifacts.*.files#default#1
//spec:claims artifacts.*.files#rewrite#1
//spec:claims artifacts.*.files#check#1
//spec:claims artifacts.*.files#check#2
//spec:claims artifacts.*#check#1
//spec:claims artifacts.*#check#2
//spec:claims artifacts.*#check#3
//spec:reads presets.artifacts_dynamic_version artifacts.*.path artifacts.*.type artifacts.*.include artifacts.*.git
//spec:writes artifacts.*.dynamic_version artifacts.*.build artifacts.*.files
func (s *state) stepArtifacts() {
	dynamic := s.cfg.Presets.ArtifactsDynamicVersion
	for _, name := range slices.Sorted(maps.Keys(s.cfg.Artifacts)) {
		a, m := s.cfg.Artifacts[name], s.root.ArtifactsMeta[name]
		if a == nil {
			s.report(stepRule("artifacts.*#check#3"), diag.Error, "Artifact not properly configured", Pos{}, "artifacts", name)
			continue
		}
		if m == nil {
			continue
		}
		if dynamic && a.Type == config.ArtifactPythonWheel && (!s.addedArtifact || name != pythonArtifact) {
			yes := true
			a.DynamicVersion, m.F[fArtifact_DynamicVersion] = &yes, metaSet
		}
		s.prepareArtifact(name, a, m)
		if s.failed() {
			break
		}
	}
}

func (s *state) prepareArtifact(name string, a *config.Artifact, m *ArtifactMeta) {
	native := a.Type == config.ArtifactTarball && (len(a.Include) > 0 || a.Git != nil)
	if native && a.BuildCommand != "" {
		s.report(stepRule("artifacts.*#check#1"), diag.Error, "artifact \""+name+"\": `build` cannot be combined with `git`/`include`", Pos{})
	}
	if native && len(a.Files) == 0 {
		s.report(stepRule("artifacts.*#check#2"), diag.Error, "artifact \""+name+"\": a tgz artifact needs a `files` entry naming the output path", Pos{})
	}

	// Go takes the folder of the file that wrote the artifact; the artifact a step added has no
	// file, and its files are the default below, which is absolute.
	s.artifactSources(a, m)

	if a.Type == config.ArtifactPythonWheel {
		if a.BuildCommand == "" && len(a.Files) == 0 {
			a.BuildCommand, m.F[fArtifact_Build] = python.GetExecutable()+" setup.py bdist_wheel", metaSet
		}
		if len(a.Files) == 0 {
			a.Files = []config.ArtifactFile{{Source: wheelFiles(s.slash(a.Path))}}
			m.FilesMeta = []ArtifactFileMeta{{Self: metaSet}}
			m.FilesMeta[0].F[fArtifactFile_Source] = metaSet
			m.F[fArtifact_Files] = metaSet
		}
	}

	if a.BuildCommand == "" && len(a.Files) == 0 {
		s.report(stepRule("artifacts.*.files#check#1"), diag.Error, "misconfigured artifact: please specify 'build' or 'files' property", Pos{})
	}
	if len(a.Files) > 0 && a.BuildCommand == "" && !native {
		s.expandArtifactFiles(name, a, m)
	}
}

// artifactSources makes the sources of the files of an artifact absolute: a source that is not
// absolute for the machine is taken from the folder of the file that wrote the artifact (Go
// artifacts.Prepare). The paths are slash paths here; the engine writes them with the separators of
// the machine at the end (nativePaths).
func (s *state) artifactSources(a *config.Artifact, m *ArtifactMeta) {
	dir := path.Dir(s.fileOf(m.Self).V)
	for i := range a.Files {
		a.Files[i].Source = s.absIn(dir, a.Files[i].Source)
	}
}

// wheelFiles is the files default of a wheel artifact: the wheels its build leaves in dist.
func wheelFiles(artifactPath string) string {
	return joinSlash(artifactPath, "dist/*.whl")
}

// expandArtifactFiles replaces the files of an artifact by the files their patterns match (Go
// artifacts.expandGlobs). An entry whose one match is its own source is kept whole; the others
// become one entry per match, with the location of the entry that made them.
func (s *state) expandArtifactFiles(name string, a *config.Artifact, m *ArtifactMeta) {
	if len(m.FilesMeta) != len(a.Files) {
		return
	}
	files := make([]config.ArtifactFile, 0, len(a.Files))
	metas := make([]ArtifactFileMeta, 0, len(a.Files))
	failed := false
	for i := range a.Files {
		fm := m.FilesMeta[i]
		source := s.native(a.Files[i].Source)
		matches, err := filepath.Glob(source)
		if err == nil {
			matches = patchwheel.FilterLatestWheels(s.ctx, matches)
		}
		switch {
		case err != nil:
			s.reportArtifactGlob(name, i, source, fm, err.Error())
			failed = true
		case len(matches) == 1 && matches[0] == source:
			files, metas = append(files, a.Files[i]), append(metas, fm)
		case len(matches) == 0:
			s.reportArtifactGlob(name, i, source, fm, "no matching files")
			failed = true
		default:
			for _, match := range matches {
				em := ArtifactFileMeta{Self: fm.Self}
				em.F[fArtifactFile_Source] = fm.F[fArtifactFile_Source]
				files, metas = append(files, config.ArtifactFile{Source: s.slash(match)}), append(metas, em)
			}
		}
	}
	if !failed {
		a.Files, m.FilesMeta = files, metas
	}
}

// reportArtifactGlob reports a pattern of an artifact file, named relative to the folder of the file
// that wrote it, as Go's createGlobError does.
func (s *state) reportArtifactGlob(name string, i int, source string, fm ArtifactFileMeta, message string) {
	pos := fm.F[fArtifactFile_Source].Pos(s.meta)
	if pos.Line > 0 {
		if rel, err := filepath.Rel(s.native(path.Dir(s.fileOf(fm.F[fArtifactFile_Source]).V)), source); err == nil {
			source = rel
		}
	}
	s.report(stepRule("artifacts.*.files#check#2"), diag.Error, source+": "+message, pos, "artifacts", name, "files", i, "source")
}
