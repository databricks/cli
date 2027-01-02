package engine

import (
	"context"
	"fmt"
	"slices"

	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/structs/structpath"
)

const EnvVar = "DATABRICKS_BUNDLE_ENGINE"

type EngineType string

const (
	EngineDirect    EngineType = "direct"
	EngineTerraform EngineType = "terraform"
	EngineNotSet    EngineType = ""
)

// Default is used when the user has not set the value, both for new bundles and
// for existing terraform deployments (whose state is migrated to it before the command runs).
const Default = EngineDirect

// TerraformRemovedConfigMessage and TerraformRemovedEnvMessage are the error text
// shown when a bundle pins the removed Terraform deployment engine via
// bundle.engine or DATABRICKS_BUNDLE_ENGINE respectively. "terraform" is still
// recognized as a value so we can point at this specific removal rather than
// reporting it as an unrecognized setting.
const (
	TerraformRemovedConfigMessage = TerraformRemovedSummary + "\n\n" + TerraformRemovedConfigDetail
	TerraformRemovedEnvMessage    = TerraformRemovedSummary + "\n\n" + TerraformRemovedEnvDetail
)

// TerraformRemovedSummary and TerraformRemovedConfigDetail are the two parts of
// TerraformRemovedConfigMessage, for callers that report it as a diagnostic.
const TerraformRemovedSummary = `the Terraform deployment engine has been removed in Databricks CLI v1.20.0`

const (
	TerraformRemovedConfigDetail = `Remove the "bundle.engine" setting (or set it to "direct") to deploy with the direct engine; ` + terraformRemovedHint
	TerraformRemovedEnvDetail    = `Unset the ` + EnvVar + ` environment variable (or set it to "direct") to deploy with the direct engine; ` + terraformRemovedHint
)

const terraformRemovedHint = `existing Terraform state is migrated automatically. To keep using Terraform, revert to Databricks CLI v1.19.x.
See https://docs.databricks.com/dev-tools/bundles/direct for details`

// Parse returns EngineType from string
func Parse(engine string) (EngineType, bool) {
	switch engine {
	case "":
		return EngineNotSet, true
	case "terraform":
		return EngineTerraform, true
	case "direct":
		return EngineDirect, true
	default:
		return EngineNotSet, false
	}
}

// Check reports an engine the CLI cannot deploy with: an invalid bundle.engine (configured, as
// written) or DATABRICKS_BUNDLE_ENGINE (envValue, read only when bundle.engine is unset), or the
// removed Terraform engine. commandVerb is the last word of the command, such as "run": summary
// and run only read a deployment or run what it deployed, so they still load a bundle that pins
// Terraform. A diagnostic of bundle.engine names that path; the caller adds its locations.
func Check(configured EngineType, envValue, commandVerb string) diag.Diagnostics {
	readsOnly := slices.Contains([]string{"summary", "run"}, commandVerb)
	if configured != EngineNotSet {
		parsed, ok := Parse(string(configured))
		var d diag.Diagnostic
		switch {
		case !ok:
			d = diag.Diagnostic{Summary: fmt.Sprintf("invalid value %q for engine (expected %q)", configured, EngineDirect)}
		case parsed == EngineTerraform && !readsOnly:
			d = diag.Diagnostic{Summary: TerraformRemovedSummary, Detail: TerraformRemovedConfigDetail}
		default:
			return nil
		}
		d.Severity = diag.Error
		d.Paths = []*structpath.PathNode{structpath.NewPath(nil, "bundle", "engine")}
		return diag.Diagnostics{d}
	}
	if readsOnly {
		return nil
	}
	parsed, ok := Parse(envValue)
	switch {
	case !ok:
		return diag.Errorf("unexpected setting for %s=%#v (expected 'direct')", EnvVar, envValue)
	case parsed == EngineTerraform:
		return diag.Diagnostics{{Severity: diag.Error, Summary: TerraformRemovedSummary, Detail: TerraformRemovedEnvDetail}}
	}
	return nil
}

// FromEnv returns engine setting from environment variable.
func FromEnv(ctx context.Context) (EngineType, error) {
	value := env.Get(ctx, EnvVar)
	engine, ok := Parse(value)
	if !ok {
		return EngineNotSet, fmt.Errorf("unexpected setting for %s=%#v (expected 'direct')", EnvVar, value)
	}
	return engine, nil
}

func (e EngineType) ThisOrDefault() EngineType {
	if e == EngineNotSet {
		return Default
	}
	return e
}

func (e EngineType) IsDirect() bool {
	return e.ThisOrDefault() == EngineDirect
}
