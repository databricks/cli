package resourcemutator

import (
	"context"
	"errors"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config/mutator"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/logdiag"
)

type processStaticResources struct{}

// ProcessStaticResources is a mutator that processes all YAML resources in the bundle.
//
// Pre-condition:
// - Only static resources are loaded (e.g. YAML)
//
// Post-condition:
// - All static resources are initialized and normalized
func ProcessStaticResources() bundle.Mutator {
	return &processStaticResources{}
}

func (p processStaticResources) Name() string {
	return "ProcessStaticResources"
}

func (p processStaticResources) Apply(ctx context.Context, b *bundle.Bundle) diag.Diagnostics {
	addedResources, err := getAllResources(b)
	if err != nil {
		return diag.FromErr(err)
	}

	// only YAML resources need to have paths normalized, before normalizing paths
	// we need to resolve variables because they can change path values:
	// - variable can be used a prefix
	// - path can be part of a complex variable value

	bundle.ApplySeqContext(
		ctx,
		b,
		// Reads (dynamic): resources.* (strings), variables.*.value, workspace.*_path
		// Warns about "/Workspace" in front of references to paths that already start with it.
		// Runs right before references in resources resolve, when the values they read are resolved.
		mutator.WarnDoubledWorkspacePrefixInResources(),

		// Record on_value_change expressions before variable resolution replaces them.
		mutator.SnapshotJobRunValueTriggers(),

		// Reads (dynamic): * (strings) (searches for variable references in string values)
		// Updates (dynamic): resources.* (strings) (resolves variable references to their actual values)
		// Resolves variable references in 'resources' using bundle, workspace, and variables prefixes
		mutator.ResolveVariableReferencesOnlyResources(),

		// Reads and updates (dynamic): every field tagged bundle:"internal"
		// Warns about and removes the ones the user's configuration sets, including through a
		// complex variable, so it runs after variable resolution and before any mutator sets them.
		mutator.WarnInternalFields(),

		mutator.RecordJobRunValueTriggers(),
		mutator.NormalizePaths(),

		// Translate dashboard paths into paths in the workspace file system
		// This must occur after NormalizePaths but before normalizeAndInitialize below,
		// since the latter reads dashboard files and requires fully resolved paths.
		mutator.TranslatePathsDashboards(),
	)

	if logdiag.HasError(ctx) {
		return nil
	}

	// Runs even when the bundle has no resources: these mutators also check
	// bundle-level settings such as the top-level permissions and run_as.
	applyToResources(ctx, b, addedResources, func() {
		normalizeAndInitialize(ctx, b)
	})
	return nil
}

func getAllResources(b *bundle.Bundle) (ResourceKeySet, error) {
	set := NewResourceKeySet()
	for _, group := range b.Config.Resources.AllResources() {
		for name := range group.Resources {
			if name == "" {
				return nil, errors.New("failed to collect resources: can't parse resource key")
			}
			set.AddResourceKey(ResourceKey{Type: group.Description.PluralName, Name: name})
		}
	}
	return set, nil
}
