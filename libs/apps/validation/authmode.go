package validation

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/databricks/cli/libs/apps/manifest"
	"go.yaml.in/yaml/v4"
)

type appYAML struct {
	Env []struct {
		Name  string  `yaml:"name"`
		Value *string `yaml:"value"`
	} `yaml:"env"`
}

type bundleYAML struct {
	Include   []string `yaml:"include"`
	Resources struct {
		Apps map[string]bundleAppYAML `yaml:"apps"`
	} `yaml:"resources"`
}

type bundleAppYAML struct {
	SourceCodePath *string  `yaml:"source_code_path"`
	UserAPIScopes  []string `yaml:"user_api_scopes"`
	Resources      []struct {
		Name string `yaml:"name"`
	} `yaml:"resources"`
}

// ValidateAuthModes checks that resources accessed on behalf of the user are consistent
// with the manifest. A resource is treated as accessed on behalf of the user when app.yaml
// sets one of its env vars to a literal value and the bundle configuration does not bind it.
// Such a resource must not be app-only, and its scope must be in user_api_scopes.
// Projects without appkit.plugins.json, app.yaml, or a bundle configuration are skipped.
// rootConfigNames are excluded from root-level include globs, matching bundle loading.
func ValidateAuthModes(projectPath, configFile string, rootConfigNames ...string) error {
	if !manifest.HasManifest(projectPath) {
		return nil
	}
	m, err := manifest.Load(projectPath)
	if err != nil {
		return err
	}

	var app appYAML
	if ok, err := readYAML(filepath.Join(projectPath, "app.yaml"), &app); !ok {
		return err
	}
	bundleApps, err := authModeBundleApps(projectPath, configFile, rootConfigNames)
	if err != nil || bundleApps == nil {
		return err
	}

	byEnv := make(map[string]manifest.Resource)
	for _, p := range m.GetPlugins() {
		for _, r := range append(p.Resources.Required, p.Resources.Optional...) {
			for _, f := range r.Fields {
				if f.Env != "" {
					byEnv[f.Env] = r
				}
			}
		}
	}

	var errs []error
	for _, name := range slices.Sorted(maps.Keys(bundleApps)) {
		a := bundleApps[name]
		bound := make(map[string]bool)
		for _, r := range a.Resources {
			bound[r.Name] = true
		}
		checked := make(map[string]bool)
		for _, e := range app.Env {
			r, ok := byEnv[e.Name]
			if !ok || e.Value == nil || bound[r.Key()] || checked[r.Key()] {
				continue
			}
			checked[r.Key()] = true
			var err error
			switch {
			case r.AppOnly:
				err = fmt.Errorf("resource %q must be bound to the app's service principal in %s, but app.yaml sets %s to a literal value", r.Key(), filepath.Base(configFile), e.Name)
			case r.Scope != "" && !slices.Contains(a.UserAPIScopes, r.Scope):
				err = fmt.Errorf("resource %q is accessed on behalf of the user but its scope %q is missing from user_api_scopes in %s", r.Key(), r.Scope, filepath.Base(configFile))
			}
			if err != nil {
				if len(bundleApps) > 1 {
					err = fmt.Errorf("resources.apps.%s: %w", name, err)
				}
				errs = append(errs, err)
			}
		}
	}
	return errors.Join(errs...)
}

func authModeBundleApps(projectPath, configFile string, rootConfigNames []string) (map[string]bundleAppYAML, error) {
	var root bundleYAML
	if ok, err := readYAML(configFile, &root); !ok {
		return nil, err
	}
	files := []string{configFile}
	rootNames := append([]string{filepath.Base(configFile)}, rootConfigNames...)
	for _, pattern := range root.Include {
		matches, err := filepath.Glob(filepath.Join(filepath.Dir(configFile), pattern))
		if err != nil {
			return nil, fmt.Errorf("invalid include pattern %q: %w", pattern, err)
		}
	matchLoop:
		for _, path := range matches {
			if slices.Contains(files, path) {
				continue
			}
			if filepath.Dir(path) == filepath.Dir(configFile) {
				for _, name := range rootNames {
					if !strings.EqualFold(filepath.Base(path), name) {
						continue
					}
					root, err := os.Stat(filepath.Join(filepath.Dir(configFile), name))
					if errors.Is(err, os.ErrNotExist) {
						continue
					}
					if err != nil {
						return nil, err
					}
					matched, err := os.Stat(path)
					if err != nil {
						return nil, err
					}
					if os.SameFile(root, matched) {
						continue matchLoop
					}
				}
			}
			files = append(files, path)
		}
	}

	merged := make(map[string]bundleAppYAML)
	for _, path := range files {
		var b bundleYAML
		if _, err := readYAML(path, &b); err != nil {
			return nil, err
		}
		for name, a := range b.Resources.Apps {
			current := merged[name]
			// Relative paths belong to the file defining them, even when another
			// include supplies scopes or bindings for the same app key.
			if a.SourceCodePath != nil {
				source := *a.SourceCodePath
				if source != "" && !filepath.IsAbs(source) {
					source = filepath.Join(filepath.Dir(path), source)
				}
				current.SourceCodePath = &source
			}
			current.UserAPIScopes = append(current.UserAPIScopes, a.UserAPIScopes...)
			current.Resources = append(current.Resources, a.Resources...)
			merged[name] = current
		}
	}
	project, err := os.Stat(projectPath)
	if err != nil {
		return nil, err
	}
	configDir, err := os.Stat(filepath.Dir(configFile))
	if err != nil {
		return nil, err
	}
	local := os.SameFile(project, configDir)
	// A sole local app also describes unresolved paths and build outputs.
	// Its auth settings apply before and after the output directory exists.
	if local && len(merged) == 1 {
		return merged, nil
	}
	matched := make(map[string]bundleAppYAML)
	for name, a := range merged {
		if a.SourceCodePath == nil || *a.SourceCodePath == "" {
			// Preserve local validation of bundle fragments without a source path.
			if local {
				matched[name] = a
			}
			continue
		}
		source, err := os.Stat(*a.SourceCodePath)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if os.SameFile(project, source) {
			matched[name] = a
		}
	}
	if len(matched) == 0 {
		if !local || len(merged) > 0 {
			return nil, fmt.Errorf("bundle configuration %s has no app whose source_code_path matches project %s; set source_code_path on the app being validated", filepath.ToSlash(configFile), filepath.ToSlash(projectPath))
		}
		// A local config without app resources still reports missing auth settings.
		matched[""] = bundleAppYAML{}
	}
	return matched, nil
}

// readYAML parses path into v. Returns false with a nil error if the file does not exist.
func readYAML(path string, v any) (bool, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if err := yaml.Unmarshal(data, v); err != nil {
		return false, fmt.Errorf("parse %s: %w", filepath.Base(path), err)
	}
	return true, nil
}
