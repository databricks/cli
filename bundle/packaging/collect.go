package packaging

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/databricks/cli/bundle/libraries"
	"github.com/databricks/cli/libs/dyn"
)

// dependency is one declaration to vendor. Requirements files are expanded
// into PyPI requirements at download time; the entry itself keeps the file
// path so deploy can replace that library.
type dependency struct {
	kind       string
	key        string
	repo       string
	exclusions []string
	path       string
	abs        string
	lines      []string
}

func (d dependency) id() string {
	return strings.Join([]string{d.kind, d.key, d.repo, strings.Join(d.exclusions, ",")}, "\x00")
}

// collectDependencies walks the whole configuration, including every target,
// so one archive can be deployed to any of them.
func collectDependencies(root string, v dyn.Value) ([]dependency, error) {
	var deps []dependency
	seen := map[string]bool{}
	err := dyn.WalkReadOnly(v, func(p dyn.Path, v dyn.Value) error {
		var found []dependency
		var err error
		switch {
		case isLibraries(p):
			found, err = librariesFrom(root, v)
		case isEnvironmentDependencies(p):
			found, err = envDepsFrom(v)
		default:
			return nil
		}
		if err != nil {
			return err
		}
		for _, d := range found {
			if seen[d.id()] {
				continue
			}
			seen[d.id()] = true
			deps = append(deps, d)
		}
		return dyn.ErrSkip
	})
	if err != nil {
		return nil, err
	}
	return deps, nil
}

func isLibraries(p dyn.Path) bool {
	return len(p) > 0 && p[len(p)-1].Key() == "libraries"
}

func isEnvironmentDependencies(p dyn.Path) bool {
	// Job environments use spec.dependencies. Pipeline environments use
	// environment.dependencies, including under testing.
	if len(p) < 2 || p[len(p)-1].Key() != "dependencies" {
		return false
	}
	parent := p[len(p)-2].Key()
	return parent == "spec" || parent == "environment"
}

func librariesFrom(root string, v dyn.Value) ([]dependency, error) {
	seq, ok := v.AsSequence()
	if !ok {
		return nil, nil
	}
	var deps []dependency
	for _, lib := range seq {
		m, ok := lib.AsMap()
		if !ok {
			continue
		}
		if pv, ok := m.GetByString("pypi"); ok {
			d, err := pypiDep(pv)
			if err != nil {
				return nil, err
			}
			if d.key != "" {
				deps = append(deps, d)
			}
		}
		if mv, ok := m.GetByString("maven"); ok {
			d, err := mavenDep(mv)
			if err != nil {
				return nil, err
			}
			if d.key != "" {
				deps = append(deps, d)
			}
		}
		if rv, ok := m.GetByString("requirements"); ok {
			d, err := requirementsDep(root, rv)
			if err != nil {
				return nil, err
			}
			if d.key != "" {
				deps = append(deps, d)
			}
		}
	}
	return deps, nil
}

func pypiDep(v dyn.Value) (dependency, error) {
	m, ok := v.AsMap()
	if !ok {
		return dependency{}, fmt.Errorf("%s: pypi library must be a mapping", v.Location())
	}
	pkg, err := requiredString(m, "package")
	if err != nil {
		return dependency{}, fmt.Errorf("%s: %w", v.Location(), err)
	}
	if err := rejectInterpolation("PyPI package", pkg); err != nil {
		return dependency{}, fmt.Errorf("%s: %w", v.Location(), err)
	}
	repo, err := optionalString(m, "repo")
	if err != nil {
		return dependency{}, fmt.Errorf("%s: %w", v.Location(), err)
	}
	return dependency{kind: "pypi", key: pkg, repo: repo}, nil
}

func mavenDep(v dyn.Value) (dependency, error) {
	m, ok := v.AsMap()
	if !ok {
		return dependency{}, fmt.Errorf("%s: maven library must be a mapping", v.Location())
	}
	coords, err := requiredString(m, "coordinates")
	if err != nil {
		return dependency{}, fmt.Errorf("%s: %w", v.Location(), err)
	}
	if err := rejectInterpolation("Maven coordinates", coords); err != nil {
		return dependency{}, fmt.Errorf("%s: %w", v.Location(), err)
	}
	repo, err := optionalString(m, "repo")
	if err != nil {
		return dependency{}, fmt.Errorf("%s: %w", v.Location(), err)
	}
	exclusions, err := stringList(m, "exclusions")
	if err != nil {
		return dependency{}, fmt.Errorf("%s: %w", v.Location(), err)
	}
	return dependency{
		kind:       "maven",
		key:        coords,
		repo:       repo,
		exclusions: sortedCopy(exclusions),
	}, nil
}

func requirementsDep(root string, v dyn.Value) (dependency, error) {
	p, ok := v.AsString()
	if !ok {
		return dependency{}, fmt.Errorf("%s: requirements library must be a path", v.Location())
	}
	if strings.TrimSpace(p) == "" {
		return dependency{}, nil
	}
	if err := rejectInterpolation("requirements file", p); err != nil {
		return dependency{}, fmt.Errorf("%s: %w", v.Location(), err)
	}
	rel, abs, err := bundleRelative(root, v.Location().File, p)
	if err != nil {
		return dependency{}, err
	}
	lines, err := parseRequirements(abs)
	if err != nil {
		return dependency{}, err
	}
	return dependency{kind: "requirements", key: p, path: rel, abs: abs, lines: lines}, nil
}

func envDepsFrom(v dyn.Value) ([]dependency, error) {
	seq, ok := v.AsSequence()
	if !ok {
		return nil, nil
	}
	var deps []dependency
	for _, dep := range seq {
		s, ok := dep.AsString()
		if !ok {
			continue
		}
		kind, err := classifyEnvironmentDep(s)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", dep.Location(), err)
		}
		if kind != "pypi" {
			continue
		}
		deps = append(deps, dependency{kind: "pypi", key: s})
	}
	return deps, nil
}

// classifyEnvironmentDep reports whether an environment dependency string is a
// package to vendor. Local files and remote URIs are left for the normal
// deploy. Pip flags are rejected: leaving them in would still contact an index
// at runtime, which the package is meant to avoid.
func classifyEnvironmentDep(s string) (string, error) {
	if strings.TrimSpace(s) == "" {
		return "skip", nil
	}
	if err := rejectInterpolation("environment dependency", s); err != nil {
		return "", err
	}
	if libraries.IsLibraryLocal(s) {
		return "local", nil
	}
	if strings.HasPrefix(s, "/") || strings.HasPrefix(s, "dbfs:") {
		return "remote", nil
	}
	if isPipFlag(s) {
		return "", fmt.Errorf("cannot package environment dependency %q: list the package on its own. Point pip at a private index with PIP_INDEX_URL or pip's configuration when you run package build", s)
	}
	// A bare URL is a remote file, except an http(s) URL pip can download.
	if strings.Contains(s, ":/") && !strings.HasPrefix(s, "https://") && !strings.HasPrefix(s, "http://") && !strings.Contains(s, " @ ") {
		return "remote", nil
	}
	return "pypi", nil
}

func isPipFlag(s string) bool {
	s = strings.TrimSpace(s)
	return strings.HasPrefix(s, "-") || strings.Contains(s, " -")
}

func rejectInterpolation(kind, value string) error {
	if strings.Contains(value, "${") {
		return fmt.Errorf("cannot package %s %q: a variable reference would make the archive depend on the target. Write the requirement directly", kind, value)
	}
	return nil
}

func bundleRelative(root, definedIn, p string) (string, string, error) {
	base := root
	if definedIn != "" && !filepath.IsAbs(p) {
		base = filepath.Dir(definedIn)
	}
	abs := p
	if !filepath.IsAbs(p) {
		abs = filepath.Join(base, p)
	}
	rel, err := filepath.Rel(root, abs)
	if err != nil {
		return "", "", err
	}
	if !filepath.IsLocal(rel) {
		return "", "", fmt.Errorf("requirements file %q is outside the bundle", p)
	}
	return filepath.ToSlash(rel), abs, nil
}

func parseRequirements(path string) ([]string, error) {
	buf, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("reading requirements file %s: %w", path, err)
	}
	var lines []string
	for raw := range strings.SplitSeq(string(buf), "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if i := strings.Index(line, " #"); i >= 0 {
			line = strings.TrimSpace(line[:i])
		}
		if isPipFlag(line) {
			return nil, fmt.Errorf("requirements file %s: cannot vendor %q. List package requirements directly; set the index with PIP_INDEX_URL or pip's configuration when you run package build", path, line)
		}
		if err := rejectInterpolation("requirement", line); err != nil {
			return nil, fmt.Errorf("requirements file %s: %w", path, err)
		}
		lines = append(lines, line)
	}
	return lines, nil
}

func requiredString(m dyn.Mapping, key string) (string, error) {
	v, ok := m.GetByString(key)
	if !ok {
		return "", fmt.Errorf("missing %s", key)
	}
	s, ok := v.AsString()
	if !ok || strings.TrimSpace(s) == "" {
		return "", fmt.Errorf("%s must be a non-empty string", key)
	}
	return s, nil
}

func optionalString(m dyn.Mapping, key string) (string, error) {
	v, ok := m.GetByString(key)
	if !ok || v.Kind() == dyn.KindNil {
		return "", nil
	}
	s, ok := v.AsString()
	if !ok {
		return "", fmt.Errorf("%s must be a string", key)
	}
	return s, nil
}

func stringList(m dyn.Mapping, key string) ([]string, error) {
	v, ok := m.GetByString(key)
	if !ok || v.Kind() == dyn.KindNil {
		return nil, nil
	}
	seq, ok := v.AsSequence()
	if !ok {
		return nil, fmt.Errorf("%s must be a list of strings", key)
	}
	out := make([]string, 0, len(seq))
	for _, item := range seq {
		s, ok := item.AsString()
		if !ok {
			return nil, fmt.Errorf("%s must be a list of strings", key)
		}
		out = append(out, s)
	}
	return out, nil
}
