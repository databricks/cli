package rules_test

import (
	"testing"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/engine"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/bundle/config/rules"
	"github.com/databricks/cli/bundle/internal/bundletest"
	"github.com/databricks/cli/libs/diag"
	"github.com/stretchr/testify/assert"
)

func TestEngineDirect(t *testing.T) {
	b := &bundle.Bundle{
		Config: config.Root{
			Bundle: config.Bundle{
				Engine: engine.EngineDirect,
			},
		},
	}
	bundletest.SetLocation(b, "bundle.engine", []diag.Location{{File: "databricks.yml", Line: 5, Column: 3}})
	diags := rules.EntryChecks(t.Context(), b)
	assert.Empty(t, diags)
}

func TestEngineTerraformRemoved(t *testing.T) {
	b := &bundle.Bundle{
		Config: config.Root{
			Bundle: config.Bundle{
				Engine: engine.EngineTerraform,
			},
		},
	}
	loc := diag.Location{File: "databricks.yml", Line: 5, Column: 3}
	bundletest.SetLocation(b, "bundle.engine", []diag.Location{loc})
	diags := rules.EntryChecks(t.Context(), b)
	assert.Len(t, diags, 1)
	assert.Equal(t, diag.Error, diags[0].Severity)
	assert.Contains(t, diags[0].Summary, "has been removed")
	assert.Equal(t, []diag.Location{loc}, diags[0].Locations)
	// The engine diagnostic points at its location only, as it always has.
	assert.Empty(t, diags[0].Paths)
}

func TestEngineNotSet(t *testing.T) {
	b := &bundle.Bundle{
		Config: config.Root{},
	}
	diags := rules.EntryChecks(t.Context(), b)
	assert.Empty(t, diags)
}

func TestEngineInvalid(t *testing.T) {
	b := &bundle.Bundle{
		Config: config.Root{
			Bundle: config.Bundle{
				Engine: engine.EngineType("invalid"),
			},
		},
	}
	bundletest.SetLocation(b, "bundle.engine", []diag.Location{{File: "databricks.yml", Line: 5, Column: 3}})
	diags := rules.EntryChecks(t.Context(), b)
	assert.Len(t, diags, 1)
	assert.Equal(t, diag.Error, diags[0].Severity)
	assert.Contains(t, diags[0].Summary, "invalid")
}

func TestTerraformConfigDeprecated(t *testing.T) {
	b := &bundle.Bundle{
		Config: config.Root{
			Bundle: config.Bundle{
				Terraform: &config.Terraform{ExecPath: "/usr/bin/terraform"},
			},
		},
	}
	loc := diag.Location{File: "databricks.yml", Line: 3, Column: 5}
	bundletest.SetLocation(b, "bundle.terraform", []diag.Location{loc})
	diags := rules.EntryChecks(t.Context(), b)
	assert.Len(t, diags, 1)
	assert.Equal(t, diag.Warning, diags[0].Severity)
	assert.Contains(t, diags[0].Summary, "bundle.terraform is deprecated")
	assert.Equal(t, []diag.Location{loc}, diags[0].Locations)
}

func TestTerraformEngineAllowed(t *testing.T) {
	b := &bundle.Bundle{
		Config: config.Root{
			Bundle: config.Bundle{
				Engine: engine.EngineTerraform,
			},
		},
		AllowTerraformEngineConfig: true,
	}
	bundletest.SetLocation(b, "bundle.engine", []diag.Location{{File: "databricks.yml", Line: 5, Column: 3}})
	diags := rules.EntryChecks(t.Context(), b)
	assert.Len(t, diags, 1)
	assert.Equal(t, diag.Warning, diags[0].Severity)
	assert.Contains(t, diags[0].Summary, "has been removed")
}

// A resource declared without a body is nil: it is reported where it is declared, and nothing else is.
func TestNilResourceIsNotDefined(t *testing.T) {
	b := &bundle.Bundle{
		Config: config.Root{
			Resources: config.Resources{
				Jobs: map[string]*resources.Job{"empty": nil, "set": {}},
			},
		},
	}
	bundletest.SetLocation(b, "resources.jobs.empty", []diag.Location{{File: "databricks.yml", Line: 4, Column: 3}})
	diags := rules.EntryChecks(t.Context(), b)
	assert.Len(t, diags, 1)
	assert.Equal(t, "job empty is not defined", diags[0].Summary)
	assert.Equal(t, "resources.jobs.empty", diags[0].Paths[0].String())
	assert.Equal(t, "databricks.yml:4:3", diags[0].Locations[0].String())
}
