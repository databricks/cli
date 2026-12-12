package validate

import (
	"context"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config/engine"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/safeerr"
	"github.com/databricks/cli/libs/structs/structpath"
)

type validateEngine struct{ bundle.RO }

// ValidateEngine validates that the bundle.engine setting is valid and warns
// about the bundle.terraform setting, which has no effect since the Terraform
// deployment engine was removed.
func ValidateEngine() bundle.ReadOnlyMutator {
	return &validateEngine{}
}

func (v *validateEngine) Name() string {
	return "validate:engine"
}

func (v *validateEngine) Apply(_ context.Context, b *bundle.Bundle) diag.Diagnostics {
	var diags diag.Diagnostics
	if tf := dyn.GetValue(b.Config.Value(), "bundle.terraform"); tf.IsValid() {
		diags = diags.Append(diag.Diagnostic{
			Severity:  diag.Warning,
			Summary:   "bundle.terraform is deprecated and has no effect: " + engine.TerraformRemovedSummary,
			Locations: tf.Locations(),
			Paths:     structpath.NewPathSlice("bundle", "terraform"),
		})
	}

	configEngine := b.Config.Bundle.Engine
	if configEngine == engine.EngineNotSet {
		return diags
	}

	loc := dyn.GetValue(b.Config.Value(), "bundle.engine").Location()

	parsed, ok := engine.Parse(string(configEngine))
	if !ok {
		msg := safeerr.Sprintf("invalid value %q for bundle.engine (expected %q)", configEngine, safeerr.Safe(engine.EngineDirect))
		return diags.Append(diag.Diagnostic{
			Severity:  diag.Error,
			Summary:   msg.String(),
			Safe:      msg.SafeString(),
			Locations: []diag.Location{loc},
		})
	}

	if parsed == engine.EngineTerraform {
		severity := diag.Error
		if b.AllowTerraformEngineConfig {
			severity = diag.Warning
		}
		return diags.Append(diag.Diagnostic{
			Severity:  severity,
			Summary:   engine.TerraformRemovedSummary,
			Safe:      engine.TerraformRemovedSummary,
			Detail:    engine.TerraformRemovedConfigDetail,
			Locations: []diag.Location{loc},
		})
	}

	return diags
}
