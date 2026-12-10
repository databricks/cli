package generate

import (
	"slices"

	"github.com/databricks/cli/bundle/direct/dresources"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/dyn/yamlsaver"
	"github.com/databricks/databricks-sdk-go/service/apps"
)

func ConvertAppToValue(app *dresources.AppRemote, sourceCodePath string) (dyn.Value, error) {
	state := new(dresources.ResourceApp).RemapState(app)
	// For a git-backed app, emit git_repository + git_source instead of a
	// workspace source_code_path. Otherwise the generated bundle would silently
	// down-convert the app to workspace source and point source_code_path at a
	// local directory that has nothing downloaded into it.
	if app.GitRepository != nil {
		state.SourceCodePath = ""
		state.ForceSendFields = slices.DeleteFunc(slices.Clone(state.ForceSendFields), func(field string) bool {
			return field == "SourceCodePath"
		})
		state.GitSource = generationGitSource(&app.App)
	} else {
		state.SourceCodePath = sourceCodePath
		state.GitSource = nil
	}

	adapter, err := dresources.NewAdapter(dresources.SupportedResources["apps"], "apps", nil)
	if err != nil {
		return dyn.NilValue, err
	}
	value, _, err := resourceToValue("apps", adapter, state)
	if err != nil {
		return dyn.InvalidValue, err
	}
	orders := map[string]*yamlsaver.Order{
		"":               yamlsaver.NewOrder([]string{"name", "description", "git_repository", "git_source", "source_code_path", "resources"}),
		"git_repository": yamlsaver.NewOrder([]string{"url", "provider", "auto_deploy"}),
		"git_source":     yamlsaver.NewOrder([]string{"branch", "tag", "commit", "source_code_path"}),
	}
	return dyn.Walk(value, func(path dyn.Path, current dyn.Value) (dyn.Value, error) {
		if len(path) == 0 {
			return current, nil
		}
		order, ok := orders[path[:len(path)-1].String()]
		if !ok {
			return current, nil
		}
		return current.WithLocations([]diag.Location{{Line: order.Get(path[len(path)-1].Key())}}), nil
	})
}

// generationGitSource returns the reference the app deploys from (branch, tag, or
// commit, plus an optional repo-relative source_code_path). It prefers the
// configured git_source and falls back to the default source of the app's most
// recent deployment. System-populated fields (resolved_commit and the nested
// git_repository) are intentionally omitted.
func generationGitSource(app *apps.App) *apps.GitSource {
	src := app.GitSource
	if src == nil {
		src = app.DefaultGitSource
	}
	if src == nil {
		return nil
	}

	source := &apps.GitSource{SourceCodePath: src.SourceCodePath}
	switch {
	case src.Branch != "":
		source.Branch = src.Branch
	case src.Tag != "":
		source.Tag = src.Tag
	case src.Commit != "":
		source.Commit = src.Commit
	}
	if source.Branch == "" && source.Tag == "" && source.Commit == "" && source.SourceCodePath == "" {
		return nil
	}
	return source
}
