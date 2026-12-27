package rules

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/engine"
	"github.com/databricks/cli/libs/auth"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/cli/libs/structs/structvar"
)

// The checks of the entry of initialize run on the configuration as the user wrote it, before
// variables are resolved and defaults are set. An error ends the run after the check that reports it.

// Fails if the user's configuration sets an internal resource type.
//
//spec:check resources
func rejectInternalResources(value config.Resources) diag.Diagnostics {
	if !value.HasInternalResources() {
		return nil
	}
	return diag.Diagnostics{{
		Severity: diag.Error,
		Summary:  "Internal resources cannot be set in bundle configuration",
	}}
}

// A resource declared without a body is nil, which a check on its type never sees (checks skip nil
// entries), so this one looks at every resource. Its diagnostics keep the paths and locations it sets.
//
//spec:check
//spec:arg resourceSet resources
//spec:arg root b.Config
func allResourcesHaveValues(resourceSet config.Resources, root config.Root) diag.Diagnostics {
	var diags diag.Diagnostics
	resourceSet.IterateAllResources(func(typ, rName string, res config.ConfigResource) bool {
		if res != nil {
			return true
		}
		// Type of the resource, stripped of the trailing 's' to make it singular.
		rType := strings.TrimSuffix(typ, "s")
		p := structpath.NewPath(nil, "resources", typ, rName)
		diags = append(diags, diag.Diagnostic{
			Severity:  diag.Error,
			Summary:   fmt.Sprintf("%s %s is not defined", rType, rName),
			Locations: root.GetLocationsOfExact(p),
			Paths:     []*structpath.PathNode{p},
		})
		return true
	})
	return diags
}

// The SDK reads these fields to authenticate before the bundle's variables are resolved. A field
// that is not a string (azure_use_msi) keeps a reference written there apart; @raw reads it.
//
//spec:check workspace.{host, profile, auth_type, metadata_service_url, client_id, google_service_account, azure_use_msi, azure_client_id, azure_tenant_id, azure_environment, azure_login_app_id, account_id, workspace_id}
//spec:arg raw value@raw
func noInterpolationInAuthField(raw string, path *structpath.PathNode) diag.Diagnostics {
	if !structvar.ContainsVariableReference(raw) {
		return nil
	}
	name, _ := path.StringKey()
	envVar, ok := auth.GetEnvFor(name)
	if !ok {
		return nil
	}
	return diag.Diagnostics{{
		Severity: diag.Warning,
		Summary:  "Variable interpolation is not supported for fields that configure authentication",
		Detail: fmt.Sprintf(`Interpolation is not supported for the field %s. Please set
the %s environment variable if you wish to configure this field at runtime.`, path.String(), envVar),
	}}
}

//spec:check bundle.name
func noInterpolationInBundleName(value string) diag.Diagnostics {
	if !structvar.ContainsVariableReference(value) {
		return nil
	}
	return diag.Diagnostics{{
		Severity: diag.Warning,
		Summary: `Please do not use variable interpolation in the name of your bundle. The name of your bundle
is a part of the path at which your bundle state is stored at by default. Parameterizing it at
runtime can have unexpected consequences like duplicate deployments or resources not being
cleaned up during bundle destroy.`,
	}}
}

// bundle.terraform is deprecated: the Terraform engine was removed, so the setting has no effect.
//
//spec:check bundle.terraform
//spec:arg root b.Config
func terraformDeprecated(value *config.Terraform, root config.Root) diag.Diagnostics {
	// A reference to a variable also allocates the section.
	if value == nil {
		return nil
	}
	p := structpath.NewPath(nil, "bundle", "terraform")
	return diag.Diagnostics{{
		Severity:  diag.Warning,
		Summary:   "bundle.terraform is deprecated and has no effect: " + engine.TerraformRemovedSummary,
		Locations: root.GetLocationsOfExact(p),
		Paths:     []*structpath.PathNode{p},
	}}
}

// The check sets its locations itself and keeps no path: its diagnostic points at bundle.engine.
//
//spec:check bundle.engine
//spec:arg allowTerraform b.AllowTerraformEngineConfig
func engineSetting(value engine.EngineType, location diag.Location, allowTerraform bool) diag.Diagnostics {
	if value == engine.EngineNotSet {
		return nil
	}
	parsed, ok := engine.Parse(string(value))
	if !ok {
		return diag.Diagnostics{{
			Severity:  diag.Error,
			Summary:   fmt.Sprintf("invalid value %q for bundle.engine (expected %q)", value, engine.EngineDirect),
			Locations: []diag.Location{location},
		}}
	}
	if parsed == engine.EngineTerraform {
		severity := diag.Error
		if allowTerraform {
			severity = diag.Warning
		}
		return diag.Diagnostics{{
			Severity:  severity,
			Summary:   engine.TerraformRemovedSummary,
			Detail:    engine.TerraformRemovedConfigDetail,
			Locations: []diag.Location{location},
		}}
	}
	return nil
}

// allowedEnvRefPrefixes are the variable prefixes that may appear in a
// script's "env:" section. These match the prefixes resolved before scripts
// execute (defaultPrefixes in resolve_variable_references.go); "var" is the
// shorthand for "variables".
var allowedEnvRefPrefixes = []string{"bundle", "workspace", "var", "variables"}

// The scripts are checked in the order of their keys. This check takes all of them, since a script
// without content is reported with its path and no locations.
//
//spec:check
//spec:arg scriptMap scripts
//spec:arg root b.Config
func scriptChecks(scriptMap map[string]config.Script, root config.Root) diag.Diagnostics {
	var diags diag.Diagnostics

	for _, k := range slices.Sorted(maps.Keys(scriptMap)) {
		script := scriptMap[k]
		contentPath := structpath.NewPath(nil, "scripts", k, "content")

		if script.Content == "" {
			diags = append(diags, diag.Diagnostic{
				Severity: diag.Error,
				Summary:  fmt.Sprintf("Script %s has no content", k),
				Paths:    []*structpath.PathNode{contentPath},
			})
			continue
		}

		diags = diags.Extend(validateScriptContent(root, k, script.Content, contentPath))
		diags = diags.Extend(validateScriptEnv(root, k, script.Env))
	}

	return diags
}

// validateScriptContent rejects any ${...} reference in a script's content.
// Content is passed to the shell as-is, so ${...} would be ambiguous with a
// bundle reference; reference a declared env entry with $NAME instead.
func validateScriptContent(root config.Root, key, content string, p *structpath.PathNode) diag.Diagnostics {
	ref, ok := structvar.NewRef(content)
	if !ok {
		return nil
	}

	first := ref.Matches[0][0]
	return diag.Diagnostics{{
		Severity: diag.Error,
		Summary:  fmt.Sprintf("Found %s in script %s.content. Interpolation syntax ${...} is not supported in script content", first, key),
		Detail: `The ${...} syntax is not allowed in script content. To use a bundle value,
declare an environment variable in the script's "env:" section and reference it
from "content" with $NAME:

  scripts:
    ` + key + `:
      env:
        MY_VAR: ${var.foo}
      content: echo "$MY_VAR"`,
		Locations: root.GetLocationsOfExact(p),
		Paths:     []*structpath.PathNode{p},
	}}
}

func validateScriptEnv(root config.Root, key string, env map[string]string) diag.Diagnostics {
	var diags diag.Diagnostics

	for _, name := range slices.Sorted(maps.Keys(env)) {
		ref, ok := structvar.NewRef(env[name])
		if !ok {
			continue
		}

		envValuePath := structpath.NewPath(nil, "scripts", key, "env", name)

		for _, refPath := range ref.References() {
			prefix, _, _ := strings.Cut(refPath, ".")
			if slices.Contains(allowedEnvRefPrefixes, prefix) {
				continue
			}
			diags = append(diags, diag.Diagnostic{
				Severity:  diag.Error,
				Summary:   fmt.Sprintf("${%s} cannot be used in scripts.%s.env.%s; only ${bundle.*}, ${workspace.*}, and ${var.*} are resolved before scripts execute", refPath, key, name),
				Locations: root.GetLocationsOfExact(envValuePath),
				Paths:     []*structpath.PathNode{envValuePath},
			})
		}
	}

	return diags
}
