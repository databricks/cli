package skills

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"path"
	"slices"
	"sync"
	"time"

	"github.com/databricks/cli/libs/log"
)

const manifestFile = "manifest.json"

type fsSource struct {
	read func(ctx context.Context, name string) ([]byte, error)
	// stat reports the info of a file in the release. It is nil when the
	// source cannot stat its files, as for a release fetched over HTTP.
	stat  func(name string) (fs.FileInfo, error)
	label string

	// memo keeps manifests validated by catalog or file reads, so file reads
	// can reuse each release's repo_dir mappings. Local and bundled sources
	// leave it nil.
	memo *manifestMemo
}

// manifestMemo holds the validated manifest of each release a command has read,
// by release label. It lives as long as the command's source.
type manifestMemo struct {
	mu        sync.Mutex
	manifests map[string]*Manifest
}

func (m *manifestMemo) get(label string) (*Manifest, bool) {
	if m == nil {
		return nil, false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	manifest, ok := m.manifests[label]
	return manifest, ok
}

func (m *manifestMemo) put(label string, manifest *Manifest) {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.manifests == nil {
		m.manifests = map[string]*Manifest{}
	}
	m.manifests[label] = manifest
}

// NewFSSource returns a Source over fsys, laid out like a skills release:
// manifest.json at the root, and each skill's files under its repo_dir. The
// label names where the release comes from, and is kept as given. A caller
// that has a host path converts it first, as Resolve does with filepath.ToSlash.
func NewFSSource(fsys fs.FS, label string) Source {
	return &fsSource{read: func(_ context.Context, name string) ([]byte, error) {
		return fs.ReadFile(fsys, name)
	}, stat: func(name string) (fs.FileInfo, error) {
		return fs.Stat(fsys, name)
	}, label: label}
}

func (s *fsSource) Catalog(ctx context.Context) (*Catalog, error) {
	m, err := s.manifest(ctx)
	if err != nil {
		return nil, err
	}
	s.memo.put(s.label, m)
	catalog := &Catalog{Version: m.Version, Label: s.label, FetchedAt: time.Now()}
	if m.CatalogRules != "" {
		data, err := s.read(ctx, m.CatalogRules)
		if err != nil {
			return nil, fmt.Errorf("read catalog_rules: %w", err)
		}
		catalog.Rules = string(data)
	}
	for _, name := range slices.Sorted(maps.Keys(m.Skills)) {
		meta := m.Skills[name]
		catalog.Skills = append(catalog.Skills, Skill{
			Name:         name,
			Description:  meta.Description,
			Version:      meta.Version,
			MinCLIVer:    meta.MinCLIVer,
			Files:        meta.Files,
			Commands:     meta.Commands,
			ProjectFiles: meta.ProjectFiles,
			ProjectKind:  meta.ProjectKind,
			Experimental: meta.IsExperimental(),
		})
	}
	return catalog, nil
}

func (s *fsSource) ReadFile(ctx context.Context, skill, file string) ([]byte, error) {
	name, err := s.filePath(ctx, skill, file)
	if err != nil {
		return nil, err
	}
	data, err := s.read(ctx, name)
	if err != nil {
		return nil, fmt.Errorf("read %q in skill %q: %w", file, skill, err)
	}
	return data, nil
}

// FileSize returns the size of a skill file. It returns ErrNoSize for a folder,
// and for a source that cannot stat its files.
func (s *fsSource) FileSize(ctx context.Context, skill, file string) (int64, error) {
	name, err := s.filePath(ctx, skill, file)
	if err != nil {
		return 0, err
	}
	if s.stat == nil {
		return 0, fmt.Errorf("%w: %q in skill %q", ErrNoSize, file, skill)
	}
	info, err := s.stat(name)
	if err != nil {
		return 0, fmt.Errorf("stat %q in skill %q: %w", file, skill, err)
	}
	if info.IsDir() {
		return 0, fmt.Errorf("%w: %q in skill %q is a folder", ErrNoSize, file, skill)
	}
	return info.Size(), nil
}

// filePath returns the path of a skill file in the release. The manifest must
// list the file for the skill.
func (s *fsSource) filePath(ctx context.Context, skill, file string) (string, error) {
	m, ok := s.memo.get(s.label)
	if !ok {
		var err error
		m, err = s.manifest(ctx)
		if err != nil {
			return "", err
		}
		s.memo.put(s.label, m)
	}
	meta, ok := m.Skills[skill]
	if !ok {
		return "", UnknownSkillError(skill)
	}
	if !slices.Contains(meta.Files, file) {
		return "", fmt.Errorf("%w: %q in skill %q", ErrUnknownFile, file, skill)
	}
	return path.Join(meta.RepoDir, skill, file), nil
}

// manifest reads and checks the release manifest. Every path it names, the
// skill files, repo_dir and catalog_rules, must stay inside the release. It
// drops the skills whose name SkillNameProblem rejects, so every reader sees the
// same skills.
func (s *fsSource) manifest(ctx context.Context) (*Manifest, error) {
	data, err := s.read(ctx, manifestFile)
	if errors.Is(err, ErrManifestTooLarge) || errors.Is(err, errReleaseNotFound) {
		return nil, err
	}
	if err != nil {
		return nil, unreachable(err)
	}
	var m Manifest
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, fmt.Errorf("parse %s: %w", manifestFile, err)
	}
	NormalizeManifest(&m)
	if err := CheckManifest(&m); err != nil {
		return nil, err
	}
	for _, name := range slices.Sorted(maps.Keys(m.Skills)) {
		if problem := SkillNameProblem(name); problem != "" {
			log.Debugf(ctx, "skills catalog: skipping skill %q: %s", name, problem)
			delete(m.Skills, name)
		}
	}
	return &m, nil
}
