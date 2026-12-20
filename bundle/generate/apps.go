package generate

import (
	"github.com/databricks/cli/libs/yamlutil"
	"github.com/databricks/databricks-sdk-go/service/apps"
	"go.yaml.in/yaml/v4"
)

func ConvertAppToValue(app *apps.App, sourceCodePath string) (*yaml.Node, error) {
	ar, err := yamlutil.FromTyped(app.Resources)
	if err != nil {
		return nil, err
	}

	// The majority of fields of the app struct are read-only.
	// We copy the relevant fields manually.
	dv := yamlutil.Mapping()
	yamlutil.Set(dv, "name", yamlutil.String(app.Name))
	yamlutil.Set(dv, "description", yamlutil.String(app.Description))

	// For a git-backed app, emit git_repository + git_source instead of a
	// workspace source_code_path. Otherwise the generated bundle would silently
	// down-convert the app to workspace source and point source_code_path at a
	// local directory that has nothing downloaded into it.
	if app.GitRepository != nil {
		yamlutil.Set(dv, "git_repository", gitRepositoryValue(app.GitRepository))
		yamlutil.Set(dv, "git_source", gitSourceValue(app))
	} else {
		yamlutil.Set(dv, "source_code_path", yamlutil.String(sourceCodePath))
	}

	yamlutil.Set(dv, "resources", ar)

	return dv, nil
}

func gitRepositoryValue(r *apps.GitRepository) *yaml.Node {
	m := yamlutil.Mapping()
	yamlutil.Set(m, "url", yamlutil.String(r.Url))
	yamlutil.Set(m, "provider", yamlutil.String(r.Provider))
	if r.AutoDeploy {
		yamlutil.Set(m, "auto_deploy", yamlutil.Bool(r.AutoDeploy))
	}
	return m
}

// gitSourceValue returns the reference the app deploys from (branch, tag, or
// commit, plus an optional repo-relative source_code_path). It prefers the
// configured git_source and falls back to the default source of the app's most
// recent deployment. System-populated fields (resolved_commit and the nested
// git_repository) are intentionally omitted.
//
// It returns nil if there is nothing to emit.
func gitSourceValue(app *apps.App) *yaml.Node {
	src := app.GitSource
	if src == nil {
		src = app.DefaultGitSource
	}
	if src == nil {
		return nil
	}

	m := yamlutil.Mapping()
	switch {
	case src.Branch != "":
		yamlutil.Set(m, "branch", yamlutil.String(src.Branch))
	case src.Tag != "":
		yamlutil.Set(m, "tag", yamlutil.String(src.Tag))
	case src.Commit != "":
		yamlutil.Set(m, "commit", yamlutil.String(src.Commit))
	}
	if src.SourceCodePath != "" {
		yamlutil.Set(m, "source_code_path", yamlutil.String(src.SourceCodePath))
	}
	if len(m.Content) == 0 {
		return nil
	}
	return m
}
