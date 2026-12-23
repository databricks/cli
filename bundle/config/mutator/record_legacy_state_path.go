package mutator

import (
	"context"
	"slices"
	"strings"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/dyn"
)

type recordLegacyStatePath struct{}

// RecordLegacyStatePath records in b.LegacyStatePath the workspace state path earlier
// CLI versions used for this bundle, when it differs only because this version keeps
// unquoted numbers as written (`bundle.name: 2024.10` was "2024.1"). Must run after
// variable resolution of the workspace paths.
func RecordLegacyStatePath() bundle.Mutator {
	return &recordLegacyStatePath{}
}

func (*recordLegacyStatePath) Name() string {
	return "RecordLegacyStatePath"
}

func (*recordLegacyStatePath) Apply(_ context.Context, b *bundle.Bundle) diag.Diagnostics {
	statePath := b.Config.Workspace.StatePath
	// A state path built by interpolation carries the legacy text with it.
	legacy, ok := b.Config.Value().Get("workspace").Get("state_path").LegacyText()
	if !ok {
		legacy, ok = legacyDefaultStatePath(b)
	}
	if !ok {
		return nil
	}

	var causes []config.LegacyNumberText
	for _, prefix := range []dyn.Path{dyn.MustPathFromString("bundle.name"), dyn.NewPath(dyn.Key("variables"))} {
		texts, err := b.Config.LegacyNumberTexts(prefix)
		if err != nil {
			return diag.FromErr(err)
		}
		for _, t := range texts {
			if !strings.Contains(statePath, t.Text) || !strings.Contains(legacy, t.Legacy) {
				continue
			}
			// A variable's value is a copy of its default, at the same location.
			if slices.ContainsFunc(causes, func(c config.LegacyNumberText) bool { return c.Location == t.Location }) {
				continue
			}
			causes = append(causes, t)
		}
	}

	b.LegacyStatePath = legacy
	b.LegacyStatePathCauses = causes
	return nil
}

// legacyDefaultStatePath returns the default state path built from the bundle name as
// earlier CLI versions formatted it, if workspace.state_path is the default one.
func legacyDefaultStatePath(b *bundle.Bundle) (string, bool) {
	legacyName, ok := b.Config.Value().Get("bundle").Get("name").LegacyText()
	if !ok {
		return "", false
	}
	user := b.Config.Workspace.CurrentUser
	if user == nil || user.User == nil {
		return "", false
	}

	build := func(name string) string {
		root := expandWorkspaceHome(defaultWorkspaceRoot(name, b.Config.Bundle.Target), user.UserName)
		return prependWorkspacePrefixTo(defaultStatePath(root))
	}
	if build(b.Config.Bundle.Name) != b.Config.Workspace.StatePath {
		return "", false
	}
	return build(legacyName), true
}
