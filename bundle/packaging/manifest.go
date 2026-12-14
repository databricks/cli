package packaging

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

// formatVersion is the manifest this CLI writes and accepts.
// A later CLI can refuse an archive it does not understand.
const formatVersion = 1

// manifestRel is the archive path of the package manifest.
// A leading dot keeps it out of the way of bundle files.
const manifestRel = ".dab/manifest.json"

// Resolved is one dependency declaration and the files package build
// downloaded for it. Paths in Files are relative to the archive root
// and use forward slashes.
type Resolved struct {
	// Key is the requirement, Maven coordinates, or requirements path as written.
	Key string `json:"key"`

	// Repo is the index or Maven repository the config named, when it named one.
	Repo string `json:"repo,omitempty"`

	// Exclusions are Maven exclusions, sorted. They distinguish two declarations
	// of the same coordinates that resolve to different jars.
	Exclusions []string `json:"exclusions,omitempty"`

	// Path is the bundle-relative requirements file, when Key is that file.
	// Deploy matches either spelling: the path as written, or this one after
	// path translation.
	Path string `json:"path,omitempty"`

	Files []string `json:"files"`
}

// Manifest records which files belong to which dependency so deploy can
// rewrite the config to those files.
type Manifest struct {
	FormatVersion int        `json:"format_version"`
	Name          string     `json:"name"`
	Version       string     `json:"version"`
	PyPI          []Resolved `json:"pypi,omitempty"`
	Maven         []Resolved `json:"maven,omitempty"`
	Requirements  []Resolved `json:"requirements,omitempty"`
}

func (m Manifest) pythonFiles(requirement, repo string) ([]string, bool) {
	return find(m.PyPI, requirement, repo, nil)
}

func (m Manifest) mavenFiles(coordinates, repo string, exclusions []string) ([]string, bool) {
	return find(m.Maven, coordinates, repo, exclusions)
}

// requirementsFiles returns the wheels packaged for the requirements file
// written. bundleRoot and filePath let deploy match the path after translation
// has turned it into an absolute local path or a workspace path.
func (m Manifest) requirementsFiles(written, bundleRoot, filePath string) ([]string, bool) {
	for _, r := range m.Requirements {
		if requirementMatches(r, written, bundleRoot, filePath) {
			return r.Files, true
		}
	}
	return nil, false
}

// requirementMatches reports whether written is the requirements path this
// entry was packaged from. Deploy runs after path translation, which rewrites
// the local path to a workspace path under workspace.file_path.
func requirementMatches(r Resolved, written, bundleRoot, filePath string) bool {
	norm := normPath(written)
	if r.Key == written || r.Path == norm || normPath(r.Key) == norm {
		return true
	}
	if r.Path == "" {
		return false
	}
	if bundleRoot != "" && norm == normPath(filepath.Join(bundleRoot, filepath.FromSlash(r.Path))) {
		return true
	}
	if filePath != "" && path.Clean(filepath.ToSlash(written)) == path.Join(path.Clean(filePath), r.Path) {
		return true
	}
	return false
}

func (m Manifest) hasMaven() bool {
	return len(m.Maven) > 0
}

func find(items []Resolved, key, repo string, exclusions []string) ([]string, bool) {
	want := sortedCopy(exclusions)
	for _, r := range items {
		if r.Key == key && r.Repo == repo && slices.Equal(r.Exclusions, want) {
			return r.Files, true
		}
	}
	return nil, false
}

func writeManifest(dir string, m Manifest) error {
	m.FormatVersion = formatVersion
	buf, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	buf = append(buf, '\n')
	path := filepath.Join(dir, filepath.FromSlash(manifestRel))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, buf, 0o644)
}

func readManifest(dir string) (Manifest, error) {
	path := filepath.Join(dir, filepath.FromSlash(manifestRel))
	buf, err := os.ReadFile(path)
	if err != nil {
		return Manifest{}, fmt.Errorf("reading package manifest: %w", err)
	}
	dec := json.NewDecoder(bytes.NewReader(buf))
	dec.DisallowUnknownFields()
	var m Manifest
	if err := dec.Decode(&m); err != nil {
		return Manifest{}, fmt.Errorf("reading package manifest: %w", err)
	}
	if m.FormatVersion != formatVersion {
		return Manifest{}, fmt.Errorf("package format version %d is not supported (this CLI reads version %d)", m.FormatVersion, formatVersion)
	}
	return m, nil
}

func normPath(p string) string {
	p = strings.TrimPrefix(p, "./")
	return filepath.ToSlash(filepath.Clean(p))
}

func sortedCopy(s []string) []string {
	if len(s) == 0 {
		return nil
	}
	out := slices.Clone(s)
	slices.Sort(out)
	return out
}
