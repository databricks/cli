package loader

import (
	"context"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/libs/diag"
)

type entryPoint struct{}

// EntryPoint loads the entry point configuration.
func EntryPoint() bundle.Mutator {
	return &entryPoint{}
}

func (m *entryPoint) Name() string {
	return "EntryPoint"
}

func (m *entryPoint) Apply(_ context.Context, b *bundle.Bundle) diag.Diagnostics {
	path, err := config.FileNames.FindInPath(b.BundleRootPath)
	if err != nil {
		return diag.FromErr(err)
	}
	f, diags := config.ParseFile(path)
	if diags.HasError() {
		b.Telemetry.MarkYAMLDuplicateKeys(diags)
		return diags
	}
	loaded, err := b.Config.MergeFiles([]*config.ParsedFile{f})
	diags = loaded[0]
	b.Telemetry.MarkYAMLDuplicateKeys(diags)
	if err != nil {
		diags = diags.Extend(diag.FromErr(err))
	}
	return diags
}
